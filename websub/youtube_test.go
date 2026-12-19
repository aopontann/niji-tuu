package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestYouTubePartialResponse(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("key") != "test" {
			t.Error("missing API key")
		}
		if r.URL.Path == "/playlistItems" {
			if q.Get("maxResults") != "50" || q.Get("playlistId") != "UU123" {
				t.Error("wrong discovery query")
			}
			io.WriteString(w, `{"nextPageToken":"unused","items":[{"contentDetails":{"videoId":"a"}}]}`)
			return
		}
		if q.Get("id") != "a,b,c" || q.Get("part") != "snippet,contentDetails,liveStreamingDetails,statistics,status" {
			t.Error("wrong video query")
		}
		io.WriteString(w, `{"items":[
 {"id":"a","status":{"privacyStatus":"public"},"snippet":{"channelId":"UC123","liveBroadcastContent":"live","publishedAt":"2026-01-01T09:00:00+09:00"},"liveStreamingDetails":{"concurrentViewers":"0"},"statistics":{"viewCount":"0"}},
 {"id":"b","status":{"privacyStatus":"public"},"snippet":{"channelId":"UC123","publishedAt":"bad"},"liveStreamingDetails":{},"statistics":{}},
 {"id":"c","status":{"privacyStatus":"public"},"snippet":{"channelId":"UC123"},"liveStreamingDetails":{"concurrentViewers":"-1"},"statistics":{"viewCount":"18446744073709551616"}}
 ]}`)
	}))
	defer api.Close()
	client, err := NewGoogleYouTubeClient(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	client.baseURL = api.URL + "/"
	ids, err := client.FetchRecentVideoIDs(t.Context(), "UC123", 0)
	if err != nil || len(ids) != 1 || ids[0] != "a" {
		t.Fatal(ids, err)
	}
	rows, err := client.FetchVideos(t.Context(), []string{"a", "a", "b", "c"})
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	a := rows[0]
	if a.PublishedAt.Format(time.RFC3339) != "2026-01-01T00:00:00Z" || a.ViewCount == nil || *a.ViewCount != 0 || a.ConcurrentViewers == nil || *a.ConcurrentViewers != 0 {
		t.Fatal(a)
	}
	for _, v := range rows[1:] {
		if v.ViewCount != nil || v.ConcurrentViewers != nil || !v.PublishedAt.IsZero() {
			t.Fatal(v)
		}
	}
}

func TestYouTubeRejectsPartialResults(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/playlistItems" {
			w.WriteHeader(404)
			return
		}
		if len(strings.Split(r.URL.Query().Get("id"), ",")) == 50 {
			io.WriteString(w, `{"items":[{"id":"0","status":{"privacyStatus":"public"},"snippet":{"channelId":"UC"}}]}`)
			return
		}
		io.WriteString(w, `{}`)
	}))
	defer api.Close()
	client := GoogleYouTubeClient{api.Client(), api.URL + "/"}
	if _, err := client.FetchRecentVideoIDs(t.Context(), "UC123", 50); err == nil {
		t.Fatal("ignored uploads 404")
	}
	var ids []string
	for i := range 51 {
		ids = append(ids, fmt.Sprint(i))
	}
	if rows, err := client.FetchVideos(t.Context(), ids); err == nil || rows != nil {
		t.Fatal("published partial batch")
	}
}

func TestMalformedTagsPreserveSnapshot(t *testing.T) {
	for _, tags := range []string{`[null]`, `["ok",42]`} {
		t.Run(tags, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"items":[{"id":"v","status":{"privacyStatus":"public"},"snippet":{"channelId":"UCchan1","liveBroadcastContent":"live","tags":%s}}]}`, tags)
			}))
			defer api.Close()
			now := time.Now().UTC()
			srv, _, store, _ := newTestEnv(t, now)
			srv.yt = &GoogleYouTubeClient{api.Client(), api.URL + "/"}
			seed(t, store, now, Video{ID: "v", Status: StatusLive})
			if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindRefresh}); err == nil {
				t.Error("accepted malformed tags")
			}
			if !readDoc(t, store).GeneratedAt.Equal(now) {
				t.Error("overwrote previous snapshot")
			}
		})
	}
}

const missingPlaylistResponse = `{"error":{"code":404,"errors":[{"reason":"playlistNotFound"}]}}`

func TestBackfillRetainsChannelsWithoutUploads(t *testing.T) {
	_, registered, err := LoadChannels("")
	if err != nil {
		t.Fatal(err)
	}
	srv, _, store, _ := newTestEnv(t, time.Now().UTC())
	for id, name := range map[string]string{
		"UCUI1qpjJSEbgzdlwmpdVmMw": "Twisty Amanozako",
		"UCpzxZW5kghGnO5TmAFJQAVw": "Aster Arcadia",
	} {
		ch := registered[id]
		if ch.Name != name {
			t.Fatalf("missing registration for %s", name)
		}
		srv.channels = append(srv.channels, ch)
		srv.channelsByID[id] = ch
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("playlistId") {
		case "UUUI1qpjJSEbgzdlwmpdVmMw", "UUpzxZW5kghGnO5TmAFJQAVw":
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, missingPlaylistResponse)
		case "UUchan1":
			io.WriteString(w, `{"items":[{"contentDetails":{"videoId":"active"}}]}`)
		case "UUchan2":
			io.WriteString(w, `{"items":[]}`)
		default:
			if r.URL.Path != "/videos" || r.URL.Query().Get("id") != "active" {
				t.Error("unexpected request")
			}
			io.WriteString(w, `{"items":[{"id":"active","status":{"privacyStatus":"public"},"snippet":{"channelId":"UCchan1","liveBroadcastContent":"live"}}]}`)
		}
	}))
	defer api.Close()
	srv.yt = &GoogleYouTubeClient{api.Client(), api.URL + "/"}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		t.Fatal(err)
	}
	doc := readDoc(t, store)
	if len(doc.Videos) != 1 || doc.Videos[0].ID != "active" || len(srv.channelsByID) != 4 {
		t.Fatal(doc)
	}
}

func TestBackfillRejectsAmbiguousPlaylistErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"other", 404, `{"error":{"errors":[{"reason":"notFound"}]}}`},
		{"missing", 404, `{"error":{"message":"playlistNotFound"}}`},
		{"mixed", 404, `{"error":{"errors":[{"reason":"playlistNotFound"},{"reason":"quotaExceeded"}]}}`},
		{"mixed reason keys", 404, `{"error":{"errors":[{"reason":"quotaExceeded","Reason":"playlistNotFound"}]}}`},
		{"duplicate reason", 404, `{"error":{"errors":[{"reason":"quotaExceeded","reason":"playlistNotFound"}]}}`},
		{"duplicate same value", 404, `{"error":{"errors":[{"reason":"playlistNotFound","reason":"playlistNotFound"}]}}`},
		{"wrong case only", 404, `{"error":{"errors":[{"Reason":"playlistNotFound"}]}}`},
		{"mixed error keys", 404, `{"Error":{},"error":{"errors":[{"reason":"playlistNotFound"}]}}`},
		{"duplicate errors", 404, `{"error":{"errors":[],"errors":[{"reason":"playlistNotFound"}]}}`},
		{"mixed code keys", 404, `{"error":{"Code":403,"code":404,"errors":[{"reason":"playlistNotFound"}]}}`},
		{"corrupt", 404, missingPlaylistResponse + "!"},
		{"oversized", 404, missingPlaylistResponse + strings.Repeat(" ", 65537)},
		{"quota", 403, `{"error":{"errors":[{"reason":"quotaExceeded"}]}}`},
		{"wrong status", 500, missingPlaylistResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/videos" || r.URL.Query().Get("playlistId") == "UUchan1" {
					io.WriteString(w, `{"items":[]}`)
					return
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer api.Close()
			now := time.Now().UTC()
			srv, _, store, _ := newTestEnv(t, now)
			seed(t, store, now, Video{ID: "v", Status: StatusLive})
			srv.yt = &GoogleYouTubeClient{api.Client(), api.URL + "/"}
			if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err == nil {
				t.Error("unexpected success")
			}
			if !readDoc(t, store).GeneratedAt.Equal(now) {
				t.Error("overwrote previous snapshot")
			}
		})
	}
}
