package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/api/option"
	"google.golang.org/api/transport"
)

// YouTubeClient fetches video metadata and recent channel uploads from YouTube Data API v3.
type YouTubeClient interface {
	FetchVideos(ctx context.Context, videoIDs []string) ([]RawVideo, error)
	FetchRecentVideoIDs(ctx context.Context, channelID string, maxResults int64) ([]string, error)
}

type GoogleYouTubeClient struct {
	client  *http.Client
	baseURL string
}

func NewGoogleYouTubeClient(ctx context.Context, apiKey string) (*GoogleYouTubeClient, error) {
	if apiKey == "" {
		return nil, errors.New("youtube api key is required")
	}
	client, _, err := transport.NewHTTPClient(ctx, option.WithAPIKey(apiKey))
	if err != nil {
		return nil, err
	}
	return &GoogleYouTubeClient{client: client, baseURL: "https://www.googleapis.com/youtube/v3/"}, nil
}

var errPlaylistNotFound = errors.New("uploads playlist not found")

// Only an unambiguous YouTube playlistNotFound is an empty discovery.
// Bound the error body and never propagate its contents to task logs.
func isPlaylistNotFound(body io.Reader) bool {
	const maxErrorBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(body, maxErrorBytes+1))
	if err != nil || len(data) > maxErrorBytes || !utf8.Valid(data) {
		return false
	}
	if !json.Valid(data) {
		return false
	}
	root := errorFields(data, "error")
	failure := errorFields(root["error"], "code", "errors")
	if raw, ok := failure["code"]; ok {
		var code int
		if json.Unmarshal(raw, &code) != nil || code != http.StatusNotFound {
			return false
		}
	}
	var details []json.RawMessage
	if json.Unmarshal(failure["errors"], &details) != nil || len(details) == 0 {
		return false
	}
	for _, detail := range details {
		fields := errorFields(detail, "reason")
		var reason string
		if json.Unmarshal(fields["reason"], &reason) != nil || reason != "playlistNotFound" {
			return false
		}
	}
	return true
}

// Read one validated JSON object token by token. Unmarshalling into a map
// would lose duplicate keys, and struct decoding accepts case aliases.
func errorFields(data []byte, known ...string) map[string]json.RawMessage {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] != nil {
			return nil
		}
		for _, name := range known {
			if key != name && strings.EqualFold(key, name) {
				return nil
			}
		}
		var raw json.RawMessage
		if decoder.Decode(&raw) != nil {
			return nil
		}
		fields[key] = raw
	}
	return fields
}

func (c *GoogleYouTubeClient) list(ctx context.Context, resource string, q url.Values, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+resource+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		// Do not include the authenticated URL in task logs.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("youtube %s.list: %w", resource, err)
	}
	defer resp.Body.Close()
	if resource == "playlistItems" && resp.StatusCode == http.StatusNotFound && isPlaylistNotFound(resp.Body) {
		return errPlaylistNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("youtube %s.list: HTTP %d", resource, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return errors.New("invalid YouTube response encoding")
	}
	return json.Unmarshal(data, dst)
}

// The SDK collapses absent counters and explicit "0" to the same uint64.
type videoItem struct {
	ID      string
	Snippet *struct {
		ChannelID, ChannelTitle, Title, Description, LiveBroadcastContent, PublishedAt string
		Tags                                                                           tagList
	}
	Status               *struct{ PrivacyStatus string }
	ContentDetails       *struct{ Duration string }
	Statistics           *struct{ ViewCount *string }
	LiveStreamingDetails *struct {
		ScheduledStartTime, ActualStartTime, ActualEndTime string
		ConcurrentViewers                                  *string
	}
}

const youtubeVideosBatchSize = 50

func (c *GoogleYouTubeClient) FetchVideos(ctx context.Context, ids []string) ([]RawVideo, error) {
	var result []RawVideo
	for batch := range slices.Chunk(dedupeNonEmpty(ids), youtubeVideosBatchSize) {
		q := url.Values{"part": {"snippet,contentDetails,liveStreamingDetails,statistics,status"}, "id": {strings.Join(batch, ",")}}
		var resp struct{ Items []videoItem }
		if err := c.list(ctx, "videos", q, &resp); err != nil {
			return nil, err
		}
		if resp.Items == nil {
			return nil, errors.New("missing videos.list items")
		}
		seen := make(map[string]bool)
		for _, item := range resp.Items {
			if !slices.Contains(batch, item.ID) || seen[item.ID] || item.Status == nil || item.Status.PrivacyStatus == "" {
				return nil, errors.New("invalid videos.list item")
			}
			seen[item.ID] = true
			if item.Status.PrivacyStatus != "public" {
				continue
			}
			if item.Snippet == nil || item.Snippet.ChannelID == "" {
				return nil, errors.New("missing public video snippet or channel")
			}
			result = append(result, convertYouTubeVideo(item))
		}
	}
	return result, nil
}

func (c *GoogleYouTubeClient) FetchRecentVideoIDs(ctx context.Context, channelID string, maxResults int64) ([]string, error) {
	playlistID, err := uploadsPlaylistID(channelID)
	if err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = backfillMaxResults
	}
	q := url.Values{"part": {"contentDetails"}, "playlistId": {playlistID}, "maxResults": {strconv.FormatInt(maxResults, 10)}}
	var resp struct {
		Items []struct{ ContentDetails struct{ VideoID string } }
	}
	if err := c.list(ctx, "playlistItems", q, &resp); err != nil {
		if errors.Is(err, errPlaylistNotFound) {
			return []string{}, nil
		}
		return nil, err
	}
	if resp.Items == nil {
		return nil, errors.New("missing playlistItems.list items")
	}
	ids := make([]string, 0, len(resp.Items))
	for _, item := range resp.Items {
		if item.ContentDetails.VideoID == "" {
			return nil, errors.New("missing uploads video ID")
		}
		ids = append(ids, item.ContentDetails.VideoID)
	}
	return ids, nil
}

func uploadsPlaylistID(channelID string) (string, error) {
	if !strings.HasPrefix(channelID, "UC") || len(channelID) <= 2 {
		return "", fmt.Errorf("invalid youtube channel id %q: expected UC prefix", channelID)
	}
	return "UU" + channelID[2:], nil
}

func convertYouTubeVideo(item videoItem) RawVideo {
	snippet := item.Snippet
	raw := RawVideo{
		ID:                   item.ID,
		ChannelID:            snippet.ChannelID,
		ChannelTitle:         snippet.ChannelTitle,
		Title:                snippet.Title,
		Description:          snippet.Description,
		Tags:                 snippet.Tags,
		PrivacyStatus:        item.Status.PrivacyStatus,
		LiveBroadcastContent: snippet.LiveBroadcastContent,
	}
	if t := parseRFC3339Ptr(snippet.PublishedAt); t != nil {
		raw.PublishedAt = *t
	}
	if item.ContentDetails != nil {
		raw.Duration = item.ContentDetails.Duration
	}
	if live := item.LiveStreamingDetails; live != nil {
		raw.HasLiveStreamingDetails = true
		raw.ScheduledStartTime = parseRFC3339Ptr(live.ScheduledStartTime)
		raw.ActualStartTime = parseRFC3339Ptr(live.ActualStartTime)
		raw.ActualEndTime = parseRFC3339Ptr(live.ActualEndTime)
		raw.ConcurrentViewers = parseCount(live.ConcurrentViewers)
	}
	if item.Statistics != nil {
		raw.ViewCount = parseCount(item.Statistics.ViewCount)
	}
	return raw
}

func parseCount(s *string) *uint64 {
	if s == nil {
		return nil
	}
	n, err := strconv.ParseUint(*s, 10, 64)
	if err != nil {
		slog.Warn("invalid YouTube counter")
		return nil
	}
	return &n
}

func parseRFC3339Ptr(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return utcTime(&t)
}

func dedupeNonEmpty(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
