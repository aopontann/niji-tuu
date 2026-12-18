package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

const youtubeTopicBase = "https://www.youtube.com/xml/feeds/videos.xml"

type Service struct {
	store        StateStore
	fetcher      VideoFetcher
	channelsPath string
	secret       string
	verifyToken  string
	callbackURL  string
	hubURL       string
	httpClient   *http.Client
	now          func() time.Time
}

type atomFeed struct {
	Entries        []atomEntry        `xml:"entry"`
	DeletedEntries []atomDeletedEntry `xml:"deleted-entry"`
}

type atomEntry struct {
	VideoID   string `xml:"videoId"`
	ChannelID string `xml:"channelId"`
	Title     string `xml:"title"`
	Published string `xml:"published"`
	Author    struct {
		Name string `xml:"name"`
	} `xml:"author"`
}

type atomDeletedEntry struct {
	Ref string `xml:"ref,attr"`
}

func (s *Service) HandleWebSubVerify(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	mode := query.Get("hub.mode")
	challenge := query.Get("hub.challenge")
	topic := query.Get("hub.topic")
	if (mode != "subscribe" && mode != "unsubscribe") || challenge == "" || topic == "" {
		http.Error(w, "invalid websub verification", http.StatusBadRequest)
		return
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("hub.verify_token")), []byte(s.verifyToken)) != 1 {
		http.Error(w, "invalid websub verify token", http.StatusForbidden)
		return
	}

	channelID, err := channelIDFromTopic(topic)
	if err != nil {
		http.Error(w, "invalid websub topic", http.StatusForbidden)
		return
	}
	channels, err := loadChannels(s.channelsPath)
	if err != nil {
		http.Error(w, "failed to load channels", http.StatusInternalServerError)
		return
	}
	channel, ok := channels[channelID]
	if !ok || !channel.Enabled {
		http.Error(w, "channel is not subscribed", http.StatusForbidden)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(challenge))
}

func (s *Service) HandleWebSubNotify(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "failed to read notification", http.StatusBadRequest)
		return
	}
	if !validHubSignature(body, r.Header.Get("X-Hub-Signature"), s.secret) {
		http.Error(w, "invalid websub signature", http.StatusForbidden)
		return
	}

	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		http.Error(w, "invalid atom feed", http.StatusBadRequest)
		return
	}
	if len(feed.Entries) == 0 && len(feed.DeletedEntries) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	channels, err := loadChannels(s.channelsPath)
	if err != nil {
		http.Error(w, "failed to load channels", http.StatusInternalServerError)
		return
	}
	enabled := channelEnabledByID(channels)
	var ids []string
	entriesByID := map[string]atomEntry{}
	for _, entry := range feed.Entries {
		if entry.VideoID == "" || !enabled[entry.ChannelID] {
			continue
		}
		ids = append(ids, entry.VideoID)
		entriesByID[entry.VideoID] = entry
	}
	ids = uniqueStrings(ids)

	var deletedIDs []string
	for _, entry := range feed.DeletedEntries {
		if videoID, ok := strings.CutPrefix(entry.Ref, "yt:video:"); ok && videoID != "" {
			deletedIDs = append(deletedIDs, videoID)
		}
	}
	deletedIDs = uniqueStrings(deletedIDs)
	if len(ids) == 0 && len(deletedIDs) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	var videos []Video
	if len(ids) != 0 {
		videos, err = s.fetcher.FetchVideos(r.Context(), ids)
		if err != nil {
			http.Error(w, "failed to fetch videos", http.StatusBadGateway)
			return
		}
	}
	protectedIDs := map[string]bool{}
	returnedIDs := make(map[string]bool, len(videos))
	for _, video := range videos {
		returnedIDs[video.VideoID] = true
	}
	for _, id := range ids {
		if returnedIDs[id] {
			continue
		}
		video, err := videoFromAtomEntry(entriesByID[id])
		if err != nil {
			http.Error(w, "invalid atom entry", http.StatusBadRequest)
			return
		}
		videos = append(videos, video)
		protectedIDs[id] = true
	}

	now := s.now().UTC()
	err = s.store.Update(r.Context(), func(state *State) error {
		for _, videoID := range deletedIDs {
			delete(state.Videos, videoID)
		}
		for _, video := range videos {
			if enabled[video.ChannelID] {
				upsertVideo(state, video, now)
			}
		}
		pruneState(state, enabled, now, protectedIDs)
		return nil
	})
	if err != nil {
		http.Error(w, "failed to update state", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func videoFromAtomEntry(entry atomEntry) (Video, error) {
	publishedAt, err := parseTime(entry.Published)
	if err != nil {
		return Video{}, err
	}
	return Video{
		VideoID:         entry.VideoID,
		ChannelID:       entry.ChannelID,
		ChannelTitle:    entry.Author.Name,
		Title:           entry.Title,
		URL:             "https://www.youtube.com/watch?v=" + entry.VideoID,
		PublishedAt:     publishedAt,
		BroadcastStatus: BroadcastStatusVideo,
	}, nil
}

func (s *Service) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	if err := s.Refresh(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) Refresh(ctx context.Context) error {
	stateBeforeRefresh, err := s.store.Read(ctx)
	if err != nil {
		return err
	}
	channels, err := loadChannels(s.channelsPath)
	if err != nil {
		return err
	}
	enabled := channelEnabledByID(channels)

	var ids []string
	for id, video := range stateBeforeRefresh.Videos {
		if enabled[video.ChannelID] {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	requestedIDs := make(map[string]bool, len(ids))
	for _, id := range ids {
		requestedIDs[id] = true
	}

	var videos []Video
	if len(ids) != 0 {
		videos, err = s.fetcher.FetchVideos(ctx, ids)
		if err != nil {
			return err
		}
	}

	now := s.now().UTC()
	return s.store.Update(ctx, func(state *State) error {
		applyRefreshedVideos(state, stateBeforeRefresh, videos, requestedIDs, enabled, now)
		return nil
	})
}

func (s *Service) HandleSubscribe(w http.ResponseWriter, r *http.Request) {
	count, err := s.Subscribe(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]int{"requested": count})
}

func (s *Service) Subscribe(ctx context.Context) (int, error) {
	channels, err := loadChannels(s.channelsPath)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(channels))
	for id, channel := range channels {
		if channel.Enabled {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)

	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(5)
	for _, id := range ids {
		group.Go(func() error {
			return s.subscribeChannel(ctx, id)
		})
	}
	if err := group.Wait(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (s *Service) subscribeChannel(ctx context.Context, channelID string) error {
	form := url.Values{}
	form.Set("hub.mode", "subscribe")
	form.Set("hub.callback", s.callbackURL)
	form.Set("hub.topic", youtubeTopicBase+"?channel_id="+channelID)
	form.Set("hub.verify", "async")
	form.Set("hub.secret", s.secret)
	form.Set("hub.verify_token", s.verifyToken)
	form.Set("hub.lease_seconds", "864000")

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.hubURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := s.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("subscribe channel %s: %w", channelID, err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("subscribe channel %s: hub status %s", channelID, response.Status)
	}
	return nil
}

func channelIDFromTopic(rawTopic string) (string, error) {
	topic, err := url.Parse(rawTopic)
	if err != nil {
		return "", err
	}
	if topic.Scheme != "https" || topic.Host != "www.youtube.com" || topic.Path != "/xml/feeds/videos.xml" {
		return "", fmt.Errorf("unexpected topic")
	}
	channelID := topic.Query().Get("channel_id")
	if !validChannelID(channelID) {
		return "", fmt.Errorf("invalid channel id")
	}
	return channelID, nil
}

func validHubSignature(body []byte, header, secret string) bool {
	if header == "" || secret == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		algorithm, encoded, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		signature, err := hex.DecodeString(encoded)
		if err != nil {
			continue
		}
		var mac hash.Hash
		switch algorithm {
		case "sha1":
			mac = hmac.New(sha1.New, []byte(secret))
		case "sha256":
			mac = hmac.New(sha256.New, []byte(secret))
		default:
			continue
		}
		_, _ = mac.Write(body)
		if hmac.Equal(signature, mac.Sum(nil)) {
			return true
		}
	}
	return false
}

func requireAdminToken(token string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Admin-Token")), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
