package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeYouTubeClient struct {
	fetchErr        error
	mu              sync.Mutex
	videos          map[string]RawVideo
	recentByChan    map[string][]string
	recentErrByChan map[string]error
	onFetchHook     func(videoIDs []string)
}

func (f *fakeYouTubeClient) FetchVideos(_ context.Context, videoIDs []string) ([]RawVideo, error) {
	f.mu.Lock()
	hook := f.onFetchHook
	f.mu.Unlock()
	if hook != nil {
		hook(videoIDs)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]RawVideo, 0, len(videoIDs))
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	for _, id := range videoIDs {
		if raw, ok := f.videos[id]; ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

func (f *fakeYouTubeClient) FetchRecentVideoIDs(_ context.Context, channelID string, maxResults int64) ([]string, error) {
	if maxResults != 50 {
		return nil, errors.New("expected 50")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.recentErrByChan[channelID]; err != nil {
		return nil, err
	}
	return append([]string(nil), f.recentByChan[channelID]...), nil
}

func newTestEnv(t *testing.T, now time.Time) (*Server, *fakeYouTubeClient, *FileStore, *httptest.Server) {
	t.Helper()
	channels := []Channel{
		{ID: "UCchan1", Name: "Channel One"},
		{ID: "UCchan2", Name: "Channel Two"},
	}
	byID := map[string]Channel{
		"UCchan1": channels[0],
		"UCchan2": channels[1],
	}
	store := NewFileStore(filepath.Join(t.TempDir(), "nested", "videos.json"))
	var tick atomic.Int64
	yt := &fakeYouTubeClient{
		videos:          make(map[string]RawVideo),
		recentByChan:    make(map[string][]string),
		recentErrByChan: make(map[string]error),
	}
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(hub.Close)

	srv := NewServer(
		ServerConfig{
			WebSubCallbackURL:  "https://example.com/websub",
			WebSubSecret:       "webhook-secret",
			WebSubHubURL:       hub.URL,
			WebSubLeaseSeconds: defaultWebSubLeaseSeconds,
			AdminToken:         "admin-secret",
		},
		channels,
		byID,
		store,
		&fakeStreamStore{rows: make(map[string]Video)},
		yt,
		hub.Client(),
		nil,
		func() time.Time { return now.Add(time.Duration(tick.Add(1))) },
	)
	return srv, yt, store, hub
}

type fakeStreamStore struct {
	mu   sync.Mutex
	rows map[string]Video
	err  error
}

func (s *fakeStreamStore) Sync(_ context.Context, videos []Video, unavailable []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	for _, v := range videos {
		s.rows[v.ID] = v
	}
	for _, id := range unavailable {
		delete(s.rows, id)
	}
	return nil
}

func TestStreamsBackfillAndRefresh(t *testing.T) {
	now := time.Now().UTC()
	srv, yt, store, _ := newTestEnv(t, now)
	rows := srv.streams.(*fakeStreamStore).rows
	rows["missing"] = Video{ID: "missing"}
	rows["private"] = Video{ID: "private"}
	yt.recentByChan["UCchan1"] = []string{"missing", "private"}
	yt.videos["private"] = RawVideo{ID: "private", ChannelID: "UCchan1", PrivacyStatus: "private"}
	old := now.Add(-48 * time.Hour)
	for _, raw := range []RawVideo{
		{ID: "live", LiveBroadcastContent: "live"},
		{ID: "upcoming", LiveBroadcastContent: "upcoming", ScheduledStartTime: timePtr(now.Add(40 * 24 * time.Hour))},
		{ID: "ended", HasLiveStreamingDetails: true, ActualEndTime: &old},
		{ID: "video", Duration: "PT5M"},
		{ID: "short", Duration: "PT30S"},
		{ID: "unknown", ChannelID: "unregistered"},
	} {
		if raw.ChannelID == "" {
			raw.ChannelID = "UCchan1"
		}
		raw.PublishedAt = old
		raw.PrivacyStatus = "public"
		yt.videos[raw.ID] = raw
		yt.recentByChan["UCchan1"] = append(yt.recentByChan["UCchan1"], raw.ID)
	}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("unexpected streams: %v", rows)
	}
	for _, id := range []string{"live", "upcoming", "ended", "video", "short"} {
		if string(rows[id].Status) != id {
			t.Errorf("stream %s: %+v", id, rows[id])
		}
	}
	if videos := readDoc(t, store).Videos; len(videos) != 1 || videos[0].ID != "live" {
		t.Fatal(videos)
	}
	clear(yt.videos)
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindRefresh}); err != nil {
		t.Fatal(err)
	}
	if _, ok := rows["live"]; ok || len(rows) != 4 || len(readDoc(t, store).Videos) != 0 {
		t.Fatalf("refresh should remove only live: %v", rows)
	}
}

func TestStreamsNotificationRetry(t *testing.T) {
	now := time.Now().UTC()
	srv, yt, store, _ := newTestEnv(t, now)
	seed(t, store, now, Video{ID: "gone", Status: StatusLive})
	streams := srv.streams.(*fakeStreamStore)
	streams.rows["gone"] = Video{ID: "gone"}
	task := NewNotificationFeedTask(nil, []string{"gone"})
	yt.fetchErr = errors.New("youtube unavailable")
	if err := srv.processFeedTask(t.Context(), task); !errors.Is(err, yt.fetchErr) || len(streams.rows) != 1 {
		t.Fatalf("failed fetch: %v, streams: %v", err, streams.rows)
	}
	yt.fetchErr = nil
	streams.err = errors.New("database unavailable")
	if err := srv.processFeedTask(t.Context(), task); !errors.Is(err, streams.err) || len(readDoc(t, store).Videos) != 1 {
		t.Fatalf("database failure: %v", err)
	}
	streams.err = nil
	for range 2 {
		if err := srv.processFeedTask(t.Context(), task); err != nil {
			t.Fatal(err)
		}
		if len(streams.rows) != 0 || len(readDoc(t, store).Videos) != 0 {
			t.Fatal("missing video retained")
		}
	}
}

func atomEntryBody(videoID, channelID string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <yt:videoId>%s</yt:videoId>
    <yt:channelId>%s</yt:channelId>
  </entry>
</feed>`, videoID, channelID))
}

func TestWebSubVerifyChallenge(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, _, _, _ := newTestEnv(t, now)
	h := srv.Handler()

	t.Run("valid subscribed channel", func(t *testing.T) {
		q := url.Values{}
		q.Set("hub.mode", "subscribe")
		q.Set("hub.topic", ChannelTopicURL("UCchan1"))
		q.Set("hub.challenge", "challenge-token-123")
		req := httptest.NewRequest(http.MethodGet, "/websub?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Body.String() != "challenge-token-123" {
			t.Fatalf("status=%d body=%q", rec.Code, rec.Body.String())
		}
	})

	t.Run("unknown channel returns 404", func(t *testing.T) {
		q := url.Values{}
		q.Set("hub.mode", "subscribe")
		q.Set("hub.topic", ChannelTopicURL("UCunknown"))
		q.Set("hub.challenge", "abc")
		req := httptest.NewRequest(http.MethodGet, "/websub?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status=%d, want 404", rec.Code)
		}
	})

	t.Run("missing challenge returns 400", func(t *testing.T) {
		q := url.Values{}
		q.Set("hub.mode", "subscribe")
		q.Set("hub.topic", ChannelTopicURL("UCchan1"))
		req := httptest.NewRequest(http.MethodGet, "/websub?"+q.Encode(), nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status=%d, want 400", rec.Code)
		}
	})
}

func TestWebSubNotifySignatureAndConcurrentWrites(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, yt, _, _ := newTestEnv(t, now)
	h := srv.Handler()

	t.Run("invalid signature returns 403", func(t *testing.T) {
		body := atomEntryBody("v1", "UCchan1")
		req := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
		req.Header.Set("X-Hub-Signature", signSHA1("wrong", body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status=%d, want 403", rec.Code)
		}
	})

	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		t.Fatal(err)
	}
	const n = 15
	for i := range n {
		vid := fmt.Sprintf("vid-%02d", i)
		yt.videos[vid] = RawVideo{
			ID:            vid,
			ChannelID:     "UCchan1",
			Title:         "Title " + vid,
			PrivacyStatus: "public",
			Duration:      "PT5M",
			PublishedAt:   now.Add(-time.Duration(i) * time.Minute),
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan string, n)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			vid := fmt.Sprintf("vid-%02d", idx)
			body := atomEntryBody(vid, "UCchan1")
			req := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
			req.Header.Set("X-Hub-Signature", signSHA256("webhook-secret", body))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusAccepted {
				errCh <- fmt.Sprintf("vid %s returned status %d: %s", vid, rec.Code, rec.Body.String())
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}

	// Read back via GET /v1/videos.json
	req := httptest.NewRequest(http.MethodGet, "/v1/videos.json", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/videos.json status=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	doc, err := decodeSnapshot(rec.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	videos := doc.Videos
	if len(videos) != n {
		t.Fatalf("got %d videos, want %d", len(videos), n)
	}
}

func TestProcessNotificationDeleteUsesCurrentVideoState(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, yt, store, _ := newTestEnv(t, now)

	seed(t, store, now, Video{ID: "v-gone", Status: StatusVideo, PublishedAt: timePtr(now.Add(-time.Hour))})
	yt.videos["v-republished"] = RawVideo{
		ID:            "v-republished",
		ChannelID:     "UCchan1",
		Title:         "Republished Video",
		PrivacyStatus: "public",
		Duration:      "PT10M",
		PublishedAt:   now.Add(-time.Minute),
	}

	if err := srv.processFeedTask(t.Context(), NewNotificationFeedTask(nil, []string{"v-republished", "v-gone"})); err != nil {
		t.Fatalf("processNotification failed: %v", err)
	}

	videos := readDoc(t, store).Videos
	byID := make(map[string]Video, len(videos))
	for _, video := range videos {
		byID[video.ID] = video
	}
	if _, ok := byID["v-republished"]; !ok {
		t.Fatal("republished public video should be kept")
	}
	if _, ok := byID["v-gone"]; ok {
		t.Fatal("missing video should be deleted")
	}
}

func TestRefreshTransitionsAndPreservesConcurrentAddition(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, yt, store, _ := newTestEnv(t, now)

	// Seed store with upcoming, live, and soon-to-be-private videos.
	seed(t, store, now,
		Video{ID: "v-up", Status: StatusUpcoming, ScheduledStartTime: timePtr(now.Add(time.Hour))},
		Video{ID: "v-live", Status: StatusLive},
		Video{ID: "v-priv", Status: StatusVideo, PublishedAt: timePtr(now.Add(-time.Hour))})
	// API returns: v-up transitioned to live, v-live transitioned to ended, v-priv became private.
	yt.videos["v-up"] = RawVideo{
		ID:                      "v-up",
		ChannelID:               "UCchan1",
		Title:                   "Now Live!",
		PrivacyStatus:           "public",
		LiveBroadcastContent:    "live",
		HasLiveStreamingDetails: true,
		PublishedAt:             now.Add(-2 * time.Hour),
		ActualStartTime:         timePtr(now.Add(-5 * time.Minute)),
	}
	yt.videos["v-live"] = RawVideo{
		ID:                      "v-live",
		ChannelID:               "UCchan1",
		Title:                   "Archive",
		PrivacyStatus:           "public",
		LiveBroadcastContent:    "none",
		HasLiveStreamingDetails: true,
		PublishedAt:             now.Add(-3 * time.Hour),
		ActualStartTime:         timePtr(now.Add(-2 * time.Hour)),
		ActualEndTime:           timePtr(now.Add(-10 * time.Minute)),
	}
	yt.videos["v-priv"] = RawVideo{
		ID:            "v-priv",
		ChannelID:     "UCchan1",
		Title:         "Now Private",
		PrivacyStatus: "private",
		PublishedAt:   now.Add(-1 * time.Hour),
	}

	// Simulate a brand-new video arriving via WebSub while FetchVideos is in flight.
	calls := 0
	yt.videos["v-concurrent"] = RawVideo{ID: "v-concurrent", ChannelID: "UCchan2", PrivacyStatus: "public", PublishedAt: now}
	yt.onFetchHook = func(ids []string) {
		calls++
		if calls == 1 {
			if len(ids) != 3 {
				t.Fatalf("first targets: %v", ids)
			}
			current := readDoc(t, store)
			seed(t, store, now.Add(time.Nanosecond), append(current.Videos, Video{ID: "v-concurrent", Status: StatusLive})...)
		} else if !slices.Contains(ids, "v-concurrent") {
			t.Fatalf("stale targets: %v", ids)
		}
	}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindRefresh}); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("fetch calls=%d", calls)
	}
	videos := readDoc(t, store).Videos
	byID := make(map[string]Video, len(videos))
	for _, v := range videos {
		byID[v.ID] = v
	}
	if byID["v-up"].Status != StatusLive {
		t.Fatalf("v-up status = %q, want live", byID["v-up"].Status)
	}
	if byID["v-live"].Status != StatusEnded {
		t.Fatalf("v-live status = %q, want ended", byID["v-live"].Status)
	}
	if _, exists := byID["v-priv"]; exists {
		t.Fatal("v-priv should have been removed")
	}
	if _, exists := byID["v-concurrent"]; !exists {
		t.Fatal("v-concurrent added during refresh should have been preserved")
	}
}

func TestProcessBackfillReturnsErrorForFailedChannels(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, yt, store, _ := newTestEnv(t, now)

	yt.recentByChan["UCchan1"] = []string{"bf1"}
	yt.recentErrByChan["UCchan2"] = errors.New("temporary youtube error")
	yt.videos["bf1"] = RawVideo{
		ID:            "bf1",
		ChannelID:     "UCchan1",
		Title:         "Backfill Video",
		PrivacyStatus: "public",
		Duration:      "PT10M",
		PublishedAt:   now.Add(-time.Hour),
	}

	if err := srv.processFeedTask(context.Background(), FeedTask{Kind: FeedTaskKindBackfill}); err == nil {
		t.Fatal("backfill with a failed channel should return an error")
	}

	if _, err := store.read(t.Context(), ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial write: %v", err)
	}
}

func TestAdminAuthAndBackfillAndSubscribe(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	srv, yt, store, _ := newTestEnv(t, now)
	h := srv.Handler()

	// Auth rejection on all admin endpoints.
	for _, path := range []string{"/refresh", "/subscribe", "/backfill"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s without token returned %d, want 401", path, rec.Code)
		}
	}

	yt.recentByChan["UCchan1"] = []string{"bf1"}
	yt.recentByChan["UCchan2"] = []string{"bf2"}
	yt.videos["bf1"] = RawVideo{
		ID:            "bf1",
		ChannelID:     "UCchan1",
		Title:         "Backfill Short",
		PrivacyStatus: "public",
		Duration:      "PT30S",
		PublishedAt:   now.Add(-1 * time.Hour),
	}
	yt.videos["bf2"] = RawVideo{
		ID:            "bf2",
		ChannelID:     "UCchan2",
		Title:         "Old Video",
		PrivacyStatus: "public",
		Duration:      "PT10M",
		PublishedAt:   now.Add(-48 * time.Hour),
	}

	// POST /subscribe?backfill=true using X-Admin-Token header.
	req := httptest.NewRequest(http.MethodPost, "/subscribe?backfill=true", nil)
	req.Header.Set("X-Admin-Token", "admin-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /subscribe?backfill=true status=%d body=%s", rec.Code, rec.Body.String())
	}

	var subResp subscribeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &subResp); err != nil {
		t.Fatalf("decode subscribe response: %v", err)
	}
	if subResp.Subscribe.Total != 2 || subResp.Subscribe.Succeeded != 2 {
		t.Fatalf("unexpected subscribe report: %+v", subResp.Subscribe)
	}
	if !subResp.BackfillQueued {
		t.Fatalf("expected backfill to be queued: %+v", subResp)
	}

	// Direct POST /backfill should also succeed idempotently.
	req2 := httptest.NewRequest(http.MethodPost, "/backfill", nil)
	req2.Header.Set("Authorization", "Bearer admin-secret")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusAccepted {
		t.Fatalf("POST /backfill status=%d body=%s", rec2.Code, rec2.Body.String())
	}

	videos := readDoc(t, store).Videos
	if len(videos) != 1 || videos[0].ID != "bf1" {
		t.Fatalf("unexpected backfilled videos: %+v", videos)
	}
}

func TestBackfillUnionAndNotificationChanges(t *testing.T) {
	now := time.Now().UTC()
	srv, yt, store, _ := newTestEnv(t, now)
	seed(t, store, now, Video{ID: "long", Status: StatusLive}, Video{ID: "gone", Status: StatusLive})
	yt.recentByChan["UCchan1"] = []string{"new", "new"}
	yt.videos["long"] = RawVideo{ID: "long", ChannelID: "UCchan1", PrivacyStatus: "public", LiveBroadcastContent: "live"}
	raw := RawVideo{ID: "new", ChannelID: "UCchan1", PrivacyStatus: "public", PublishedAt: now, Description: strings.Repeat("あ", 301), Tags: []string{"a", "b"}}
	yt.videos["new"] = raw
	yt.onFetchHook = func(ids []string) {
		if !slices.Equal(ids, []string{"new", "long", "gone"}) {
			t.Fatalf("backfill targets %q", ids)
		}
	}
	if err := srv.processFeedTask(t.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		t.Fatal(err)
	}
	before := readDoc(t, store)
	if len(before.Videos) != 2 || before.Videos[0].ID != "long" || before.Videos[1].ID != "new" {
		t.Fatal(before)
	}
	yt.onFetchHook = func(ids []string) {
		if !slices.Equal(ids, []string{"new"}) {
			t.Fatalf("notification targets %q", ids)
		}
	}
	notify := func() Snapshot {
		t.Helper()
		if err := srv.processFeedTask(t.Context(), NewNotificationFeedTask([]string{"new"}, []string{"new"})); err != nil {
			t.Fatal(err)
		}
		return readDoc(t, store)
	}
	raw.Tags = []string{"b", "a"}
	yt.videos["new"] = raw
	rows := srv.streams.(*fakeStreamStore).rows
	delete(rows, "new")
	if !notify().GeneratedAt.Equal(before.GeneratedAt) {
		t.Fatal("unchanged notification wrote snapshot")
	}
	if rows["new"].ID != "new" {
		t.Fatal("unchanged notification did not restore stream")
	}
	for _, change := range []func(){
		func() { raw.Description += "\r\n  https://example.org/  " },
		func() { raw.ViewCount = new(uint64) },
	} {
		change()
		yt.videos["new"] = raw
		after := notify()
		if !after.GeneratedAt.After(before.GeneratedAt) || after.Videos[1].Description != raw.Description {
			t.Fatal(after)
		}
		before = after
	}
	if views := before.Videos[1].ViewCount; views == nil || *views != 0 {
		t.Fatal("lost explicit zero")
	}
	if views := rows["new"].ViewCount; views == nil || *views != 0 {
		t.Fatal("stream view count was not updated")
	}
}

func TestUnchangedNotificationRetriesConcurrentDeletion(t *testing.T) {
	now := time.Now().UTC()
	srv, yt, store, _ := newTestEnv(t, now)
	raw := RawVideo{ID: "live", ChannelID: "UCchan1", LiveBroadcastContent: "live", PrivacyStatus: "public"}
	yt.videos[raw.ID] = raw
	video, _ := ClassifyAndFilter(raw, "Channel One", now)
	seed(t, store, now, video)
	calls := 0
	yt.onFetchHook = func(_ []string) {
		calls++
		if calls == 1 {
			// An earlier delete commits while the republication fetch is in flight.
			err := updateSnapshot(t.Context(), store, false, func(doc Snapshot) (Snapshot, bool, error) {
				doc.Videos = []Video{}
				doc.GeneratedAt = now.Add(time.Nanosecond)
				return doc, true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := srv.processFeedTask(t.Context(), NewNotificationFeedTask([]string{raw.ID}, nil)); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(readDoc(t, store).Videos) != 1 {
		t.Fatalf("lost republication after %d fetches", calls)
	}
}
