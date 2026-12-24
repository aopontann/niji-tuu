package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxWebSubBodyBytes  = 5 << 20 // 5 MiB
	backfillMaxResults  = 50
	backfillWorkerCount = 10
)

// ServerConfig holds Server-level runtime settings decoupled from env loading.
type ServerConfig struct {
	WebSubCallbackURL        string
	WebSubSecret             string
	WebSubHubURL             string
	WebSubLeaseSeconds       int
	AdminToken               string
	TasksOIDCAudience        string
	TasksServiceAccountEmail string
}

// Server handles WebSub callbacks, snapshot serving, and admin maintenance endpoints.
type Server struct {
	taskMu        sync.Mutex
	cfg           ServerConfig
	channels      []Channel
	channelsByID  map[string]Channel
	store         FeedStore
	streams       StreamStore
	yt            YouTubeClient
	httpClient    *http.Client
	taskPublisher FeedTaskPublisher
	now           func() time.Time
}

// NewServer constructs a Server with the given dependencies.
func NewServer(
	cfg ServerConfig,
	channels []Channel,
	channelsByID map[string]Channel,
	store FeedStore,
	streams StreamStore,
	yt YouTubeClient,
	httpClient *http.Client,
	taskPublisher FeedTaskPublisher,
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
	s := &Server{
		cfg:          cfg,
		channels:     channels,
		channelsByID: channelsByID,
		store:        store,
		streams:      streams,
		yt:           yt,
		httpClient:   httpClient,
		now:          now,
	}
	if taskPublisher == nil {
		taskPublisher = inlineFeedTaskPublisher{processor: s}
	}
	s.taskPublisher = taskPublisher
	return s
}

// Handler returns the HTTP handler with all service routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /v1/videos.json", s.handleVideos)
	mux.HandleFunc("GET /websub", s.handleWebSubVerify)
	mux.HandleFunc("POST /websub", s.handleWebSubNotify)
	mux.HandleFunc("POST /refresh", s.requireAdmin(s.handleRefresh))
	mux.HandleFunc("POST /subscribe", s.requireAdmin(s.handleSubscribe))
	mux.HandleFunc("POST /backfill", s.requireAdmin(s.handleBackfill))
	mux.HandleFunc("POST /tasks/update", s.handleFeedTask)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleVideos(w http.ResponseWriter, r *http.Request) {
	var result object
	header := strings.Join(r.Header.Values("If-None-Match"), ",")
	err := retry(r.Context(), func() error {
		var err error
		result, err = s.store.read(r.Context(), header)
		return err
	})
	matched := matchesETag(header, result.etag)
	if err == nil && !matched {
		var doc Snapshot
		var migrated bool
		doc, err = decodeStoredSnapshot(result.data, &migrated)
		if err == nil {
			result.data, err = json.Marshal(doc)
		}
	}
	if err != nil {
		slog.Error("snapshot unavailable", "error", err)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", snapshotContentType)
	w.Header().Set("Cache-Control", snapshotCacheControl)
	w.Header().Set("ETag", result.etag)
	if matched {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(result.data)))
	if r.Method != http.MethodHead {
		_, _ = w.Write(result.data)
	}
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

	task := NewNotificationFeedTask(upsertIDs, notif.DeletedVideoIDs)
	if err := s.taskPublisher.Enqueue(r.Context(), task); err != nil {
		slog.Error("failed to enqueue websub notification", "video_ids", upsertIDs, "error", err)
		http.Error(w, "failed to enqueue notification", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

type queuedResponse struct {
	Queued bool `json:"queued"`
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if err := s.taskPublisher.Enqueue(r.Context(), FeedTask{Kind: FeedTaskKindRefresh}); err != nil {
		slog.Error("failed to enqueue refresh", "error", err)
		http.Error(w, "failed to enqueue refresh", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, queuedResponse{Queued: true})
}

func (s *Server) discoverUploads(ctx context.Context) ([]string, error) {
	workers := min(backfillWorkerCount, len(s.channels))
	jobs := make(chan Channel)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		allIDs   []string
		failures int
	)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ch := range jobs {
				ids, err := s.yt.FetchRecentVideoIDs(ctx, ch.ID, backfillMaxResults)
				mu.Lock()
				if err != nil {
					failures++
					slog.Error("uploads discovery failed", "channel_id", ch.ID, "error", err)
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
			close(jobs)
			wg.Wait()
			return nil, ctx.Err()
		case jobs <- ch:
		}
	}
	close(jobs)
	wg.Wait()

	if failures > 0 {
		return nil, fmt.Errorf("backfill failed for %d channels", failures)
	}
	return dedupeNonEmpty(allIDs), ctx.Err()
}

func (s *Server) handleBackfill(w http.ResponseWriter, r *http.Request) {
	if err := s.taskPublisher.Enqueue(r.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
		slog.Error("failed to enqueue backfill", "error", err)
		http.Error(w, "failed to enqueue backfill", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusAccepted, queuedResponse{Queued: true})
}

type subscribeResponse struct {
	Subscribe      SubscribeReport `json:"subscribe"`
	BackfillQueued bool            `json:"backfill_queued,omitempty"`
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
	status := http.StatusOK
	if r.URL.Query().Get("backfill") == "true" {
		if err := s.taskPublisher.Enqueue(r.Context(), FeedTask{Kind: FeedTaskKindBackfill}); err != nil {
			slog.Error("failed to enqueue backfill during subscribe", "error", err)
			http.Error(w, "subscribe succeeded but backfill enqueue failed", http.StatusInternalServerError)
			return
		}
		resp.BackfillQueued = true
		status = http.StatusAccepted
	}

	writeJSON(w, status, resp)
}

func (s *Server) handleFeedTask(w http.ResponseWriter, r *http.Request) {
	if err := validateCloudTasksOIDC(r.Context(), r.Header.Get("Authorization"), s.cfg.TasksOIDCAudience, s.cfg.TasksServiceAccountEmail); err != nil {
		slog.Warn("rejected feed task", "error", err)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxFeedTaskBodyBytes+1))
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}
	if len(body) > maxFeedTaskBodyBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	task, err := parseFeedTask(body)
	if err != nil {
		slog.Warn("invalid feed task", "error", err)
		http.Error(w, "invalid feed task", http.StatusBadRequest)
		return
	}

	if eta, err := strconv.ParseFloat(r.Header.Get("X-CloudTasks-TaskETA"), 64); err == nil {
		slog.Info("feed task dispatched", "kind", task.Kind, "queue_delay_seconds", float64(time.Now().UnixMilli())/1000-eta)
	}
	if err := s.processFeedTask(r.Context(), task); err != nil {
		slog.Error("feed task failed", "kind", task.Kind, "error", err)
		http.Error(w, "feed task failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) processFeedTask(ctx context.Context, task FeedTask) error {
	if err := task.Validate(); err != nil {
		return err
	}
	// Updates outside the retention window can change streams without a new JSON generation.
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	started := time.Now()
	err := updateSnapshot(ctx, s.store, task.Kind == FeedTaskKindBackfill, func(current Snapshot) (Snapshot, bool, error) {
		return s.rebuild(ctx, task, current)
	})
	if err == nil {
		slog.Info("feed task completed", "kind", task.Kind, "elapsed", time.Since(started))
	}
	return err
}

// rebuild runs inside the generation retry. Never reuse targets or YouTube
// results from an attempt that lost its write precondition.
func (s *Server) rebuild(ctx context.Context, task FeedTask, current Snapshot) (Snapshot, bool, error) {
	var ids []string
	if task.Kind == FeedTaskKindNotification {
		// Deletes may arrive after republication. Recheck both kinds of notification.
		ids = append(ids, task.Notification.UpsertVideoIDs...)
		ids = append(ids, task.Notification.DeleteVideoIDs...)
	} else {
		if task.Kind == FeedTaskKindBackfill {
			discovered, err := s.discoverUploads(ctx)
			if err != nil {
				return Snapshot{}, false, err
			}
			ids = discovered
			slog.Info("uploads discovered", "channels", len(s.channels), "ids", len(ids))
		}
		for _, v := range current.Videos {
			ids = append(ids, v.ID)
		}
	}
	ids = dedupeNonEmpty(ids)
	var raws []RawVideo
	if len(ids) > 0 {
		var err error
		raws, err = s.yt.FetchVideos(ctx, ids)
		if err != nil {
			return Snapshot{}, false, fmt.Errorf("fetch videos: %w", err)
		}
	}
	now := s.now().UTC()
	next := Snapshot{SchemaVersion: 1, GeneratedAt: now, Videos: make([]Video, 0, len(raws))}
	queried := make(map[string]bool, len(ids))
	for _, id := range ids {
		queried[id] = true
	}
	if task.Kind == FeedTaskKindNotification {
		for _, v := range current.Videos {
			ch, registered := s.channelsByID[v.ChannelID]
			if !queried[v.ID] && registered && ShouldKeep(v, now) {
				if ch.Name != "" {
					v.ChannelName = ch.Name
				}
				next.Videos = append(next.Videos, v)
			}
		}
	}
	streams := make([]Video, 0, len(raws))
	for _, raw := range raws {
		if raw.PrivacyStatus != "public" {
			continue
		}
		delete(queried, raw.ID)
		ch, registered := s.channelsByID[raw.ChannelID]
		if !registered {
			continue
		}
		v, keep := ClassifyAndFilter(raw, ch.Name, now)
		streams = append(streams, v)
		if keep {
			next.Videos = append(next.Videos, v)
		}
	}
	if len(streams) > 0 || len(queried) > 0 {
		unavailable := slices.Sorted(maps.Keys(queried))
		if err := s.streams.Sync(ctx, streams, unavailable); err != nil {
			return Snapshot{}, false, fmt.Errorf("sync streams: %w", err)
		}
	}
	// Empty playlists or a fully aged-out catalog are valid. A nonempty
	// discovery with no matching public metadata needs operator investigation.
	if current.SchemaVersion == 0 && len(ids) > 0 && len(streams) == 0 {
		return Snapshot{}, false, errors.New("initial discovery returned no registered public metadata")
	}
	SortVideos(next.Videos)
	changed := task.Kind != FeedTaskKindNotification || !reflect.DeepEqual(current.Videos, next.Videos)
	return next, changed, nil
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
