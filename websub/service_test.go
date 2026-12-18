package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeFetcher struct {
	videos []Video
	err    error
}

func (f fakeFetcher) FetchVideos(context.Context, []string) ([]Video, error) {
	return f.videos, f.err
}

func TestWebSubNotificationStoresEnabledChannelVideo(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	channelsPath := writeChannelsCSV(t, channelID, true)
	store := NewMemoryStore(func() time.Time { return now })
	video := baseVideo("video-1", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	service := testService(store, fakeFetcher{videos: []Video{video}}, channelsPath, now)

	body := []byte(`<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns="http://www.w3.org/2005/Atom"><entry><yt:videoId>video-1</yt:videoId><yt:channelId>` + channelID + `</yt:channelId></entry></feed>`)
	request := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
	request.Header.Set("X-Hub-Signature", testSignature(body, "secret"))
	response := httptest.NewRecorder()

	service.HandleWebSubNotify(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	state, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, ok := state.Videos["video-1"]
	if !ok {
		t.Fatal("video-1 was not stored")
	}
	if got.ChannelID != channelID || !got.FirstSeenAt.Equal(now) {
		t.Fatalf("stored video = %+v", got)
	}
}

func TestWebSubNotificationStoresPlaceholderWhenVideoAPIHasNoItemYet(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	store := NewMemoryStore(func() time.Time { return now })
	service := testService(store, fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)
	publishedAt := now.Add(-time.Hour).Format(time.RFC3339)

	body := []byte(`<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns="http://www.w3.org/2005/Atom"><entry><yt:videoId>pending-video</yt:videoId><yt:channelId>` + channelID + `</yt:channelId><title>pending title</title><author><name>channel name</name></author><published>` + publishedAt + `</published></entry></feed>`)
	request := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
	request.Header.Set("X-Hub-Signature", testSignature(body, "secret"))
	response := httptest.NewRecorder()

	service.HandleWebSubNotify(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	state, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, ok := state.Videos["pending-video"]
	if !ok {
		t.Fatal("pending-video was not stored")
	}
	if got.Title != "pending title" || got.ChannelTitle != "channel name" || got.BroadcastStatus != BroadcastStatusVideo {
		t.Fatalf("stored video = %+v", got)
	}
	if got.APIConfirmed {
		t.Fatal("placeholder must not be marked as API-confirmed")
	}

	if err := service.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err = store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Videos["pending-video"]; !ok {
		t.Fatal("pending-video was removed before the YouTube API could confirm it")
	}
}

func TestRefreshDoesNotDeleteConcurrentlyUpdatedVideo(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	memoryStore := NewMemoryStore(func() time.Time { return now })
	video := baseVideo("video-1", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	video.FirstSeenAt = now.Add(-2 * time.Hour)
	lastRefreshedAt := now.Add(-2 * time.Hour)
	video.LastRefreshedAt = &lastRefreshedAt
	if err := memoryStore.Update(context.Background(), func(state *State) error {
		state.Videos[video.VideoID] = video
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	store := &updateHookStore{MemoryStore: memoryStore}
	service := testService(store, fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)
	store.beforeUpdate = func() {
		updated := video
		updated.Title = "newer title"
		if err := memoryStore.Update(context.Background(), func(state *State) error {
			upsertVideo(state, updated, now.Add(time.Second))
			return nil
		}); err != nil {
			t.Error(err)
		}
	}

	if err := service.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err := memoryStore.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got, ok := state.Videos[video.VideoID]
	if !ok {
		t.Fatal("concurrently updated video was removed")
	}
	if got.Title != "newer title" {
		t.Fatalf("title = %q, want newer title", got.Title)
	}
}

type updateHookStore struct {
	*MemoryStore
	beforeUpdate func()
}

func (s *updateHookStore) Update(ctx context.Context, mutate func(*State) error) error {
	if s.beforeUpdate != nil {
		s.beforeUpdate()
	}
	return s.MemoryStore.Update(ctx, mutate)
}

func TestWebSubDeletedEntryRemovesVideo(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	store := NewMemoryStore(func() time.Time { return now })
	video := baseVideo("deleted-video", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	if err := store.Update(context.Background(), func(state *State) error {
		state.Videos[video.VideoID] = video
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	service := testService(store, fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)

	body := []byte(`<feed xmlns:at="http://purl.org/atompub/tombstones/1.0" xmlns="http://www.w3.org/2005/Atom"><at:deleted-entry ref="yt:video:deleted-video" when="2026-01-01T11:00:00Z"/></feed>`)
	request := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
	request.Header.Set("X-Hub-Signature", testSignature(body, "secret"))
	response := httptest.NewRecorder()

	service.HandleWebSubNotify(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	state, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Videos["deleted-video"]; ok {
		t.Fatal("deleted-video was not removed")
	}
}

func TestWebSubNotificationRejectsInvalidSignature(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	service := testService(NewMemoryStore(func() time.Time { return now }), fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)
	request := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader([]byte(`<feed/>`)))
	request.Header.Set("X-Hub-Signature", "sha1=deadbeef")
	response := httptest.NewRecorder()

	service.HandleWebSubNotify(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestWebSubVerificationEchoesChallengeForEnabledChannel(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	service := testService(NewMemoryStore(func() time.Time { return now }), fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)
	request := httptest.NewRequest(http.MethodGet, "/websub?hub.mode=subscribe&hub.challenge=challenge&hub.verify_token=verify-token&hub.topic="+url.QueryEscape("https://www.youtube.com/xml/feeds/videos.xml?channel_id="+channelID), nil)
	response := httptest.NewRecorder()

	service.HandleWebSubVerify(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if response.Body.String() != "challenge" {
		t.Fatalf("body = %q, want challenge", response.Body.String())
	}
}

func TestWebSubVerificationRejectsInvalidVerifyToken(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	service := testService(NewMemoryStore(func() time.Time { return now }), fakeFetcher{}, writeChannelsCSV(t, channelID, true), now)
	request := httptest.NewRequest(http.MethodGet, "/websub?hub.mode=subscribe&hub.challenge=challenge&hub.verify_token=wrong&hub.topic="+url.QueryEscape("https://www.youtube.com/xml/feeds/videos.xml?channel_id="+channelID), nil)
	response := httptest.NewRecorder()

	service.HandleWebSubVerify(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestRefreshDeletesMissingOnlyWhenRequested(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	store := NewMemoryStore(func() time.Time { return now })
	refreshTarget := baseVideo("refresh-target", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	missing := baseVideo("missing", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	err := store.Update(context.Background(), func(state *State) error {
		state.Videos[refreshTarget.VideoID] = refreshTarget
		state.Videos[missing.VideoID] = missing
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	refreshed := refreshTarget
	refreshed.Title = "new title"
	service := testService(store, fakeFetcher{videos: []Video{refreshed}}, writeChannelsCSV(t, channelID, true), now)
	if err := service.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	state, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Videos["refresh-target"].Title; got != "new title" {
		t.Fatalf("title = %q, want new title", got)
	}
	if _, ok := state.Videos["missing"]; ok {
		t.Fatal("missing video was not deleted")
	}
}

func TestSubscribePostsEnabledChannels(t *testing.T) {
	channelID := testChannelID()
	disabledID := "UCbbbbbbbbbbbbbbbbbbbbbb"
	var mu sync.Mutex
	var topics []string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		mu.Lock()
		topics = append(topics, r.Form.Get("hub.topic"))
		mu.Unlock()
		if got := r.Form.Get("hub.secret"); got != "secret" {
			t.Errorf("hub.secret = %q, want secret", got)
		}
		if got := r.Form.Get("hub.verify_token"); got != "verify-token" {
			t.Errorf("hub.verify_token = %q, want verify-token", got)
		}
		if got := r.Form.Get("hub.lease_seconds"); got != "864000" {
			t.Errorf("hub.lease_seconds = %q, want 864000", got)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hub.Close()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	service := testService(NewMemoryStore(func() time.Time { return now }), fakeFetcher{}, writeChannelsCSV(t, channelID, true, disabledID, false), now)
	service.hubURL = hub.URL

	count, err := service.Subscribe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("count = %d, want 1", count)
	}
	if len(topics) != 1 || topics[0] != "https://www.youtube.com/xml/feeds/videos.xml?channel_id="+channelID {
		t.Fatalf("topics = %#v", topics)
	}
}

func TestRequireAdminToken(t *testing.T) {
	handler := requireAdminToken("token", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	unauthorized := httptest.NewRecorder()
	handler(unauthorized, httptest.NewRequest(http.MethodPost, "/refresh", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want %d", unauthorized.Code, http.StatusUnauthorized)
	}

	authorizedRequest := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	authorizedRequest.Header.Set("X-Admin-Token", "token")
	authorized := httptest.NewRecorder()
	handler(authorized, authorizedRequest)
	if authorized.Code != http.StatusNoContent {
		t.Fatalf("authorized status = %d, want %d", authorized.Code, http.StatusNoContent)
	}
}

func testService(store StateStore, fetcher VideoFetcher, channelsPath string, now time.Time) *Service {
	return &Service{
		store:        store,
		fetcher:      fetcher,
		channelsPath: channelsPath,
		secret:       "secret",
		verifyToken:  "verify-token",
		callbackURL:  "https://example.com/websub",
		hubURL:       "https://pubsubhubbub.appspot.com/subscribe",
		httpClient:   http.DefaultClient,
		now:          func() time.Time { return now },
	}
}

func writeChannelsCSV(t *testing.T, values ...any) string {
	t.Helper()
	if len(values)%2 != 0 {
		t.Fatal("values must be channel/enabled pairs")
	}
	content := "channel_id,name,enabled\n"
	for i := 0; i < len(values); i += 2 {
		enabled := "false"
		if values[i+1].(bool) {
			enabled = "true"
		}
		content += values[i].(string) + ",test," + enabled + "\n"
	}
	path := filepath.Join(t.TempDir(), "channels.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func testSignature(body []byte, secret string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha1=" + hex.EncodeToString(mac.Sum(nil))
}
