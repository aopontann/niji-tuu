package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

func seed(t *testing.T, store *FileStore, now time.Time, videos ...Video) {
	t.Helper()
	for i := range videos {
		videos[i].ChannelID = "UCchan1"
	}
	if err := updateSnapshot(t.Context(), store, true, func(Snapshot) (Snapshot, bool, error) {
		return Snapshot{SchemaVersion: 1, GeneratedAt: now, Videos: videos}, true, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func readDoc(t *testing.T, store FeedStore) Snapshot {
	t.Helper()
	obj, err := store.read(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := decodeSnapshot(obj.data)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSnapshotRouteAndInitialization(t *testing.T) {
	srv, _, store, _ := newTestEnv(t, time.Now().UTC())
	h := srv.Handler()
	request := func(method, path, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const path = "/v1/videos.json"
	for _, task := range []FeedTask{{Kind: FeedTaskKindRefresh}, NewNotificationFeedTask([]string{"id"}, nil)} {
		if err := srv.processFeedTask(t.Context(), task); !errors.Is(err, ErrNotFound) {
			t.Fatalf("uninitialized task: %v", err)
		}
	}
	if r := request("GET", path, ""); r.Code != 503 || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(r)
	}
	if r := request("GET", "/rss.xml", ""); r.Code != 404 {
		t.Fatal(r)
	}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		t.Fatal(err)
	}
	get := request("GET", path, "")
	tag := get.Header().Get("ETag")
	data, err := os.ReadFile(store.path)
	if err != nil || get.Code != 200 || tag == "" || get.Body.String() != string(data) || get.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatal(get, err)
	}
	for _, method := range []string{"GET", "HEAD"} {
		if r := request(method, path, `"other", W/`+tag); r.Code != 304 || r.Body.Len() != 0 || r.Header().Get("ETag") != tag {
			t.Fatal(r)
		}
	}
	if r := request("GET", path, `"a,*,b"`); r.Code != 200 || r.Body.String() != string(data) {
		t.Fatal(r)
	}
	if r := request("GET", path, `"a,*,b", W/`+tag); r.Code != 304 {
		t.Fatal(r)
	}
	head := request("HEAD", path, "")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") || head.Header().Get("Content-Type") != snapshotContentType {
		t.Fatal(head)
	}
	before := readDoc(t, store)
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindRefresh}); err != nil {
		t.Fatal(err)
	}
	after := readDoc(t, store)
	if after.Videos == nil || len(after.Videos) != 0 || !after.GeneratedAt.After(before.GeneratedAt) {
		t.Fatal(after)
	}
	if err := os.WriteFile(store.path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err == nil {
		t.Fatal("overwrote corrupt file")
	}
	if r := request("GET", path, ""); r.Code != 503 {
		t.Fatal(r)
	}
}

func TestRejectInvalidOutput(t *testing.T) {
	now := time.Now().UTC()
	_, _, store, _ := newTestEnv(t, now)
	seed(t, store, now, Video{ID: "v", Status: StatusLive})
	err := updateSnapshot(t.Context(), store, false, func(doc Snapshot) (Snapshot, bool, error) {
		doc.GeneratedAt = now.Add(time.Second)
		doc.Videos = append(doc.Videos, doc.Videos[0])
		return doc, true, nil
	})
	if err == nil || !readDoc(t, store).GeneratedAt.Equal(now) {
		t.Fatal("published invalid generation")
	}
}

func TestSnapshotSchema(t *testing.T) {
	v, _ := ClassifyAndFilter(RawVideo{ID: "ok", ChannelID: "ch", PrivacyStatus: "public", LiveBroadcastContent: "live"}, "", time.Now())
	data, err := json.Marshal(Snapshot{1, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), []Video{v}})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"schemaVersion":1,"generatedAt":"2026-01-01T00:00:00Z","videos":[{"videoId":"ok","channelId":"ch","channelName":"","title":"","description":"","status":"live","publishedAt":null,"scheduledStartAt":null,"actualStartAt":null,"actualEndAt":null,"durationSeconds":null,"viewCount":null,"concurrentViewers":null}]}`
	if string(data) != want {
		t.Fatal(string(data))
	}
	var row map[string]any
	if err := json.Unmarshal(data, &row); err != nil {
		t.Fatal(err)
	}
	item := row["videos"].([]any)[0].(map[string]any)
	for key, value := range item {
		delete(item, key)
		invalid, _ := json.Marshal(row)
		if _, err := decodeSnapshot(invalid); err == nil {
			t.Errorf("accepted missing %s", key)
		}
		item[key] = value
	}
}

func TestGCSCreateRaceAndPinnedReads(t *testing.T) {
	const initial = `{"schemaVersion":1,"generatedAt":"2026-01-01T00:00:00Z","videos":[]}`
	var writes, downloads atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST":
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), snapshotContentType) || !strings.Contains(string(body), snapshotCacheControl) {
				t.Errorf("upload metadata: %s %v", body, err)
			}
			if writes.Add(1) == 1 {
				if q.Get("ifGenerationMatch") != "0" {
					t.Errorf("initial write: %v", q)
				}
				w.WriteHeader(412)
				return
			}
			if q.Get("ifGenerationMatch") != "42" {
				t.Errorf("replace: %v", q)
			}
			io.WriteString(w, `{"generation":"43"}`)
		case q.Get("alt") == "media":
			if q.Get("generation") != "42" {
				t.Errorf("unpinned: %v", q)
			}
			downloads.Add(1)
			w.Header().Set("X-Goog-Generation", "42")
			fmt.Fprint(w, initial)
		case writes.Load() == 0:
			w.WriteHeader(404)
		default:
			io.WriteString(w, `{"generation":"42"}`)
		}
	}))
	defer api.Close()
	client, err := storage.NewClient(t.Context(), option.WithEndpoint(api.URL+"/"), option.WithoutAuthentication(), storage.WithJSONReads())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	store := NewGCSStore(client, "bucket", "v1/videos.json")
	attempts := 0
	err = updateSnapshot(t.Context(), store, true, func(current Snapshot) (Snapshot, bool, error) {
		if current.SchemaVersion != attempts {
			t.Fatalf("stale snapshot: %+v", current)
		}
		attempts++
		return Snapshot{1, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), []Video{}}, true, nil
	})
	if err != nil || attempts != 2 || writes.Load() != 2 {
		t.Fatal(err, attempts, writes.Load())
	}
	obj, err := store.read(t.Context(), `"excerpt-42"`)
	if err != nil || obj.etag != `"excerpt-42"` || obj.data != nil || downloads.Load() != 1 {
		t.Fatal(obj, err, downloads.Load())
	}
}

func TestSnapshotInvalidValues(t *testing.T) {
	now := time.Now().UTC()
	v := Video{ID: "ok", ChannelID: "ch", Status: StatusLive}
	valid, err := json.Marshal(Snapshot{1, now, []Video{v}})
	if err != nil {
		t.Fatal(err)
	}
	for key, replacement := range map[string]string{
		`"schemaVersion":1`:      `"schemaVersion":2`,
		`"title":""`:             `"title":null`,
		`"description":""`:       `"description":null`,
		`"status":"live"`:        `"status":"other"`,
		`"viewCount":null`:       `"viewCount":-1`,
		`"publishedAt":null`:     `"publishedAt":"2026-01-01T00:00:00+09:00"`,
		`"durationSeconds":null`: `"durationSeconds":10`,
	} {
		invalid := strings.Replace(string(valid), key, replacement, 1)
		if _, err := decodeSnapshot([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", replacement)
		}
	}
}

func TestSnapshotKeysAreCaseSensitive(t *testing.T) {
	v := Video{ID: "ok", ChannelID: "ch", Status: StatusLive}
	data, err := json.Marshal(Snapshot{1, time.Now().UTC(), []Video{v}})
	if err != nil {
		t.Fatal(err)
	}
	withExtra := strings.Replace(string(data), `"videoId":"ok"`, `"videoId":"ok","VideoID":"other","ViewCount":123`, 1)
	doc, err := decodeSnapshot([]byte(withExtra))
	if err != nil || doc.Videos[0].ID != "ok" || doc.Videos[0].ViewCount != nil {
		t.Fatalf("unknown fields affected row: %+v %v", doc, err)
	}
	onlyAlias := strings.Replace(string(data), `"videoId"`, `"VideoID"`, 1)
	if _, err := decodeSnapshot([]byte(onlyAlias)); err == nil {
		t.Fatal("accepted alias in place of required key")
	}
}

func TestLegacySnapshotMigration(t *testing.T) {
	now := time.Now().UTC()
	srv, _, store, _ := newTestEnv(t, now)
	seed(t, store, now, Video{ID: "live", Status: StatusLive, ChannelName: "Channel One"})
	obj, err := store.read(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Repeat("あ", 480)
	legacy := strings.Replace(string(obj.data), `"description":""`, `"tags":["old"],"description":"`+want+`\nhttps://example.org/long-url"`, 1)
	if err := os.WriteFile(store.path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/videos.json", nil))
	doc, err := decodeSnapshot(rec.Body.Bytes())
	if err != nil || len(doc.Videos) != 1 || doc.Videos[0].Description != want {
		t.Fatalf("legacy GET: %v %s", err, rec.Body)
	}

	// Even an unrelated notification with no public changes must migrate the stored row.
	if err := srv.processFeedTask(t.Context(), NewNotificationFeedTask([]string{"missing"}, nil)); err != nil {
		t.Fatal(err)
	}
	saved := readDoc(t, store)
	if len(saved.Videos) != 1 || saved.Videos[0].Description != want {
		t.Fatalf("migration: %+v", saved)
	}
}

func TestSnapshotResponseValidatesStoredObjects(t *testing.T) {
	now := time.Now().UTC()
	srv, _, store, _ := newTestEnv(t, now)
	seed(t, store, now, Video{ID: "live", Status: StatusLive})
	obj, err := store.read(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	valid := string(obj.data)
	get := func(t *testing.T, data string) *httptest.ResponseRecorder {
		t.Helper()
		if err := os.WriteFile(store.path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/videos.json", nil))
		return rec
	}
	for name, data := range map[string]string{
		"duplicate videos":          `{"schemaVersion":1,"generatedAt":"2026-01-01T00:00:00Z","videos":[{"tags":["old"]}],"videos":[]}`,
		"duplicate description":     strings.Replace(valid, `"description":""`, `"description":"`+strings.Repeat("あ", 501)+`","description":""`, 1),
		"escaped duplicate":         strings.Replace(valid, `"title":""`, `"title":"","titl\u0065":""`, 1),
		"trailing object":           valid + "{}",
		"missing closing delimiter": strings.TrimSuffix(valid, "}"),
	} {
		t.Run(name, func(t *testing.T) {
			rec := get(t, data)
			if rec.Code != http.StatusServiceUnavailable || rec.Body.Len() != 0 {
				t.Fatalf("unexpected response: status=%d bytes=%d", rec.Code, rec.Body.Len())
			}
		})
	}
	t.Run("unknown fields", func(t *testing.T) {
		data := strings.Replace(valid, `"title":""`, `"TAGS":["old"],"title":""`, 1)
		data = strings.Replace(data, `"videos":`, `"extra":true,"videos":`, 1)
		rec := get(t, data)
		if rec.Code != http.StatusOK || rec.Body.String() != valid {
			t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body)
		}
	})
}
