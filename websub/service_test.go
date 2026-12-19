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
	"sync"
	"testing"
	"time"
)

type fakeYouTubeClient struct {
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
	for _, id := range videoIDs {
		if raw, ok := f.videos[id]; ok {
			out = append(out, raw)
		}
	}
	return out, nil
}

func (f *fakeYouTubeClient) FetchRecentVideoIDs(_ context.Context, channelID string, _ int64) ([]string, error) {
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
	store := NewFileStore(
		filepath.Join(t.TempDir(), "rss.xml"),
		FeedMeta{Title: "Test RSS", Link: "https://example.com/", Description: "desc"},
		func() time.Time { return now },
	)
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
		yt,
		hub.Client(),
		nil,
		func() time.Time { return now },
	)
	return srv, yt, store, hub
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
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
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
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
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

	// Read back via GET /rss.xml
	req := httptest.NewRequest(http.MethodGet, "/rss.xml", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /rss.xml status=%d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/rss+xml; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	videos, err := UnmarshalRSS(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != n {
		t.Fatalf("got %d videos, want %d", len(videos), n)
	}
}

func TestProcessNotificationDeleteUsesCurrentVideoState(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	srv, yt, store, _ := newTestEnv(t, now)

	err := store.Update(context.Background(), func(_ []Video) ([]Video, bool, error) {
		return []Video{{
			ID:          "v-gone",
			ChannelID:   "UCchan1",
			ChannelName: "Channel One",
			Title:       "Deleted Video",
			Status:      StatusVideo,
			PublishedAt: now.Add(-time.Hour),
			URL:         "https://www.youtube.com/watch?v=v-gone",
		}}, true, nil
	})
	if err != nil {
		t.Fatalf("seed store failed: %v", err)
	}
	yt.videos["v-republished"] = RawVideo{
		ID:            "v-republished",
		ChannelID:     "UCchan1",
		Title:         "Republished Video",
		PrivacyStatus: "public",
		Duration:      "PT10M",
		PublishedAt:   now.Add(-time.Minute),
	}

	if err := srv.processNotification(context.Background(), nil, []string{"v-republished", "v-gone"}); err != nil {
		t.Fatalf("processNotification failed: %v", err)
	}

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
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
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	srv, yt, store, _ := newTestEnv(t, now)

	// Seed store with upcoming, live, and soon-to-be-private videos.
	err := store.Update(context.Background(), func(_ []Video) ([]Video, bool, error) {
		return []Video{
			{
				ID:                 "v-up",
				ChannelID:          "UCchan1",
				ChannelName:        "Channel One",
				Title:              "Upcoming",
				Status:             StatusUpcoming,
				PublishedAt:        now.Add(-2 * time.Hour),
				ScheduledStartTime: timePtr(now.Add(1 * time.Hour)),
				URL:                "https://www.youtube.com/watch?v=v-up",
			},
			{
				ID:              "v-live",
				ChannelID:       "UCchan1",
				ChannelName:     "Channel One",
				Title:           "Live",
				Status:          StatusLive,
				PublishedAt:     now.Add(-3 * time.Hour),
				ActualStartTime: timePtr(now.Add(-2 * time.Hour)),
				URL:             "https://www.youtube.com/watch?v=v-live",
			},
			{
				ID:          "v-priv",
				ChannelID:   "UCchan1",
				ChannelName: "Channel One",
				Title:       "Going Private",
				Status:      StatusVideo,
				PublishedAt: now.Add(-1 * time.Hour),
				URL:         "https://www.youtube.com/watch?v=v-priv",
			},
		}, true, nil
	})
	if err != nil {
		t.Fatalf("seed store failed: %v", err)
	}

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
	yt.onFetchHook = func(_ []string) {
		_ = store.Update(context.Background(), func(current []Video) ([]Video, bool, error) {
			next := append([]Video(nil), current...)
			next = append(next, Video{
				ID:          "v-concurrent",
				ChannelID:   "UCchan2",
				ChannelName: "Channel Two",
				Title:       "Just Arrived",
				Status:      StatusVideo,
				PublishedAt: now.Add(-1 * time.Minute),
				URL:         "https://www.youtube.com/watch?v=v-concurrent",
			})
			return next, true, nil
		})
	}

	resp, err := srv.runRefresh(context.Background())
	if err != nil {
		t.Fatalf("runRefresh failed: %v", err)
	}
	if resp.Refreshed != 3 || resp.Kept != 3 || resp.Removed != 1 {
		t.Fatalf("unexpected refresh summary: %+v", resp)
	}

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}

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
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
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

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != 1 || videos[0].ID != "bf1" {
		t.Fatalf("successful channel results should be preserved: %+v", videos)
	}
}

func TestAdminAuthAndBackfillAndSubscribe(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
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

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != 1 || videos[0].ID != "bf1" {
		t.Fatalf("unexpected backfilled videos: %+v", videos)
	}
}
