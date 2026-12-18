package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxWebSubBodyBytes  = 5 << 20 // 5 MiB
	backfillMaxResults  = 15
	backfillWorkerCount = 10
)

// ServerConfig holds Server-level runtime settings decoupled from env loading.
type ServerConfig struct {
	WebSubCallbackURL  string
	WebSubSecret       string
	WebSubHubURL       string
	WebSubLeaseSeconds int
	AdminToken         string
}

// Server handles WebSub callbacks, RSS serving, and admin maintenance endpoints.
type Server struct {
	cfg          ServerConfig
	channels     []Channel
	channelsByID map[string]Channel
	store        FeedStore
	yt           YouTubeClient
	httpClient   *http.Client
	now          func() time.Time
}

// NewServer constructs a Server with the given dependencies.
func NewServer(
	cfg ServerConfig,
	channels []Channel,
	channelsByID map[string]Channel,
	store FeedStore,
	yt YouTubeClient,
	httpClient *http.Client,
	now func() time.Time,
) *Server {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	if cfg.WebSubHubURL == "" {
		cfg.WebSubHubURL = DefaultHubURL
	}
	return &Server{
		cfg:          cfg,
		channels:     channels,
		channelsByID: channelsByID,
		store:        store,
		yt:           yt,
		httpClient:   httpClient,
		now:          now,
	}
}

// Handler returns the HTTP handler with all service routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /rss.xml", s.handleRSS)
	mux.HandleFunc("GET /websub", s.handleWebSubVerify)
	mux.HandleFunc("POST /websub", s.handleWebSubNotify)
	mux.HandleFunc("POST /refresh", s.requireAdmin(s.handleRefresh))
	mux.HandleFunc("POST /subscribe", s.requireAdmin(s.handleSubscribe))
	mux.HandleFunc("POST /backfill", s.requireAdmin(s.handleBackfill))
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleRSS(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.Read(r.Context())
	if err != nil {
		slog.Error("failed to read rss feed", "error", err)
		http.Error(w, "failed to read feed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleWebSubVerify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("hub.mode")
	if mode != "subscribe" && mode != "unsubscribe" {
		http.Error(w, "invalid hub.mode", http.StatusBadRequest)
		return
	}
	challenge := q.Get("hub.challenge")
	if challenge == "" {
		http.Error(w, "missing hub.challenge", http.StatusBadRequest)
		return
	}
	topic := q.Get("hub.topic")
	channelID, ok := ExtractChannelIDFromTopic(topic)
	if !ok {
		http.Error(w, "unknown channel topic", http.StatusNotFound)
		return
	}
	if _, subscribed := s.channelsByID[channelID]; !subscribed {
		http.Error(w, "channel not subscribed", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(challenge))
}

func (s *Server) handleWebSubNotify(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebSubBodyBytes+1))
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	if len(body) > maxWebSubBodyBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}

	if s.cfg.WebSubSecret != "" {
		sig := r.Header.Get("X-Hub-Signature")
		if sig == "" {
			sig = r.Header.Get("X-Hub-Signature-256")
		}
		if !VerifySignature(s.cfg.WebSubSecret, body, sig) {
			http.Error(w, "invalid signature", http.StatusForbidden)
			return
		}
	}

	notif, err := ParseNotification(body)
	if err != nil {
		slog.Warn("invalid websub atom payload", "error", err)
		http.Error(w, "invalid atom payload", http.StatusBadRequest)
		return
	}

	upsertIDs := make([]string, 0, len(notif.Entries))
	seenUpsert := make(map[string]struct{}, len(notif.Entries))
	for _, entry := range notif.Entries {
		if entry.ChannelID != "" {
			if _, ok := s.channelsByID[entry.ChannelID]; !ok {
				continue
			}
		}
		if _, dup := seenUpsert[entry.VideoID]; dup {
			continue
		}
		seenUpsert[entry.VideoID] = struct{}{}
		upsertIDs = append(upsertIDs, entry.VideoID)
	}

	if len(upsertIDs) == 0 && len(notif.DeletedVideoIDs) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	fetchedByID := make(map[string]RawVideo, len(upsertIDs))
	if len(upsertIDs) > 0 {
		raws, err := s.yt.FetchVideos(r.Context(), upsertIDs)
		if err != nil {
			slog.Error("failed to fetch notified videos", "video_ids", upsertIDs, "error", err)
			http.Error(w, "failed to fetch video metadata", http.StatusInternalServerError)
			return
		}
		for _, raw := range raws {
			fetchedByID[raw.ID] = raw
		}
	}

	now := s.now()
	err = s.store.Update(r.Context(), func(current []Video) ([]Video, bool, error) {
		byID := make(map[string]Video, len(current)+len(upsertIDs))
		for _, v := range current {
			byID[v.ID] = v
		}

		for _, delID := range notif.DeletedVideoIDs {
			delete(byID, delID)
		}

		for _, vid := range upsertIDs {
			raw, found := fetchedByID[vid]
			if !found {
				delete(byID, vid)
				continue
			}
			ch, subscribed := s.channelsByID[raw.ChannelID]
			if !subscribed {
				continue
			}
			if v, keep := ClassifyAndFilter(raw, ch.Name, now); keep {
				byID[v.ID] = v
			} else {
				delete(byID, vid)
			}
		}

		next := make([]Video, 0, len(byID))
		for _, v := range byID {
			if ShouldKeep(v, now) {
				next = append(next, v)
			}
		}
		SortVideos(next)
		return next, !videosEqual(current, next), nil
	})
	if err != nil {
		slog.Error("failed to update feed on websub notification", "error", err)
		http.Error(w, "failed to update feed", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type refreshResponse struct {
	Refreshed int `json:"refreshed"`
	Kept      int `json:"kept"`
	Removed   int `json:"removed"`
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.Read(r.Context())
	if err != nil {
		slog.Error("failed to read feed for refresh", "error", err)
		http.Error(w, "failed to read feed", http.StatusInternalServerError)
		return
	}
	snapshot, err := UnmarshalRSS(data)
	if err != nil {
		slog.Error("failed to unmarshal feed for refresh", "error", err)
		http.Error(w, "failed to parse feed", http.StatusInternalServerError)
		return
	}

	if len(snapshot) == 0 {
		writeJSON(w, http.StatusOK, refreshResponse{})
		return
	}

	queriedIDs := make([]string, 0, len(snapshot))
	queriedSet := make(map[string]struct{}, len(snapshot))
	for _, v := range snapshot {
		if v.ID == "" {
			continue
		}
		if _, exists := queriedSet[v.ID]; exists {
			continue
		}
		queriedSet[v.ID] = struct{}{}
		queriedIDs = append(queriedIDs, v.ID)
	}

	raws, err := s.yt.FetchVideos(r.Context(), queriedIDs)
	if err != nil {
		slog.Error("failed to fetch videos during refresh", "count", len(queriedIDs), "error", err)
		http.Error(w, "failed to fetch videos", http.StatusInternalServerError)
		return
	}
	fetchedByID := make(map[string]RawVideo, len(raws))
	for _, raw := range raws {
		fetchedByID[raw.ID] = raw
	}

	now := s.now()
	var kept, removed int
	err = s.store.Update(r.Context(), func(latest []Video) ([]Video, bool, error) {
		kept = 0
		removed = 0
		next := make([]Video, 0, len(latest))
		for _, existing := range latest {
			if _, wasQueried := queriedSet[existing.ID]; wasQueried {
				raw, found := fetchedByID[existing.ID]
				if !found {
					removed++
					continue
				}
				chName := existing.ChannelName
				if ch, ok := s.channelsByID[raw.ChannelID]; ok && ch.Name != "" {
					chName = ch.Name
				}
				if updated, keep := ClassifyAndFilter(raw, chName, now); keep {
					next = append(next, updated)
					kept++
				} else {
					removed++
				}
				continue
			}

			// Preserve brand-new videos added concurrently while FetchVideos was in flight.
			if ShouldKeep(existing, now) {
				next = append(next, existing)
				kept++
			} else {
				removed++
			}
		}

		SortVideos(next)
		return next, !videosEqual(latest, next), nil
	})
	if err != nil {
		slog.Error("failed to save refreshed feed", "error", err)
		http.Error(w, "failed to save feed", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, refreshResponse{
		Refreshed: len(queriedIDs),
		Kept:      kept,
		Removed:   removed,
	})
}

type backfillChannelError struct {
	ChannelID string `json:"channel_id"`
	Error     string `json:"error"`
}

type backfillResponse struct {
	Channels      int                    `json:"channels"`
	DiscoveredIDs int                    `json:"discovered_ids"`
	Fetched       int                    `json:"fetched"`
	TotalManaged  int                    `json:"total_managed"`
	Errors        []backfillChannelError `json:"errors,omitempty"`
}

func (s *Server) runBackfill(ctx context.Context) (backfillResponse, error) {
	resp := backfillResponse{Channels: len(s.channels)}
	if len(s.channels) == 0 {
		return resp, nil
	}

	workers := backfillWorkerCount
	if len(s.channels) < workers {
		workers = len(s.channels)
	}

	jobs := make(chan Channel)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		allIDs   []string
		chanErrs []backfillChannelError
	)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ch := range jobs {
				ids, err := s.yt.FetchRecentVideoIDs(ctx, ch.ID, backfillMaxResults)
				mu.Lock()
				if err != nil {
					chanErrs = append(chanErrs, backfillChannelError{
						ChannelID: ch.ID,
						Error:     err.Error(),
					})
				} else {
					allIDs = append(allIDs, ids...)
				}
				mu.Unlock()
			}
		}()
	}

	for _, ch := range s.channels {
		select {
		case <-ctx.Done():
			mu.Lock()
			chanErrs = append(chanErrs, backfillChannelError{
				ChannelID: ch.ID,
				Error:     ctx.Err().Error(),
			})
			mu.Unlock()
		case jobs <- ch:
		}
	}
	close(jobs)
	wg.Wait()

	uniqueIDs := dedupeNonEmpty(allIDs)
	resp.DiscoveredIDs = len(uniqueIDs)
	resp.Errors = chanErrs

	if len(uniqueIDs) == 0 {
		return resp, nil
	}

	raws, err := s.yt.FetchVideos(ctx, uniqueIDs)
	if err != nil {
		return resp, fmt.Errorf("fetch backfill videos: %w", err)
	}
	resp.Fetched = len(raws)

	now := s.now()
	var totalManaged int
	err = s.store.Update(ctx, func(current []Video) ([]Video, bool, error) {
		byID := make(map[string]Video, len(current)+len(raws))
		for _, v := range current {
			byID[v.ID] = v
		}
		for _, raw := range raws {
			ch, subscribed := s.channelsByID[raw.ChannelID]
			if !subscribed {
				continue
			}
			if v, keep := ClassifyAndFilter(raw, ch.Name, now); keep {
				byID[v.ID] = v
			}
		}

		next := make([]Video, 0, len(byID))
		for _, v := range byID {
			if ShouldKeep(v, now) {
				next = append(next, v)
			}
		}
		SortVideos(next)
		totalManaged = len(next)
		return next, !videosEqual(current, next), nil
	})
	if err != nil {
		return resp, fmt.Errorf("update store during backfill: %w", err)
	}

	resp.TotalManaged = totalManaged
	return resp, nil
}

func (s *Server) handleBackfill(w http.ResponseWriter, r *http.Request) {
	res, err := s.runBackfill(r.Context())
	if err != nil {
		slog.Error("backfill failed", "error", err)
		http.Error(w, "backfill failed", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type subscribeResponse struct {
	Subscribe SubscribeReport   `json:"subscribe"`
	Backfill  *backfillResponse `json:"backfill,omitempty"`
}

func (s *Server) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	if s.cfg.WebSubCallbackURL == "" {
		http.Error(w, "WEBSUB_CALLBACK_URL is not configured", http.StatusInternalServerError)
		return
	}

	subReport := SubscribeChannels(
		r.Context(),
		s.httpClient,
		s.cfg.WebSubHubURL,
		s.cfg.WebSubCallbackURL,
		s.cfg.WebSubSecret,
		s.cfg.WebSubLeaseSeconds,
		s.channels,
		SubscribeOptions{},
	)

	resp := subscribeResponse{Subscribe: subReport}
	if r.URL.Query().Get("backfill") == "true" {
		bf, err := s.runBackfill(r.Context())
		if err != nil {
			slog.Error("backfill during subscribe failed", "error", err)
			http.Error(w, "subscribe succeeded but backfill failed", http.StatusInternalServerError)
			return
		}
		resp.Backfill = &bf
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.AdminToken == "" || !s.validAdminToken(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) validAdminToken(r *http.Request) bool {
	var provided string
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		provided = strings.TrimPrefix(auth, "Bearer ")
	} else {
		provided = r.Header.Get("X-Admin-Token")
	}
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.cfg.AdminToken)) == 1
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func videosEqual(a, b []Video) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !videoEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func videoEqual(a, b Video) bool {
	return a.ID == b.ID &&
		a.ChannelID == b.ChannelID &&
		a.ChannelName == b.ChannelName &&
		a.Title == b.Title &&
		a.Summary == b.Summary &&
		a.Status == b.Status &&
		a.PublishedAt.Equal(b.PublishedAt) &&
		timePtrEqual(a.ScheduledStartTime, b.ScheduledStartTime) &&
		timePtrEqual(a.ActualStartTime, b.ActualStartTime) &&
		timePtrEqual(a.ActualEndTime, b.ActualEndTime) &&
		a.Duration == b.Duration &&
		a.ThumbnailURL == b.ThumbnailURL &&
		a.URL == b.URL &&
		uint64PtrEqual(a.ViewCount, b.ViewCount) &&
		uint64PtrEqual(a.ConcurrentViewers, b.ConcurrentViewers)
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func uint64PtrEqual(a, b *uint64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
