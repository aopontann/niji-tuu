package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
	"google.golang.org/api/youtube/v3"
)

// YouTubeClient fetches video metadata and recent channel uploads from YouTube Data API v3.
type YouTubeClient interface {
	FetchVideos(ctx context.Context, videoIDs []string) ([]RawVideo, error)
	FetchRecentVideoIDs(ctx context.Context, channelID string, maxResults int64) ([]string, error)
}

// GoogleYouTubeClient is the production YouTubeClient backed by google.golang.org/api/youtube/v3.
type GoogleYouTubeClient struct {
	service *youtube.Service
}

// NewGoogleYouTubeClient creates a YouTube Data API v3 client authenticated with apiKey.
func NewGoogleYouTubeClient(ctx context.Context, apiKey string) (*GoogleYouTubeClient, error) {
	if apiKey == "" {
		return nil, errors.New("youtube api key is required")
	}
	svc, err := youtube.NewService(ctx, option.WithAPIKey(apiKey))
	if err != nil {
		return nil, fmt.Errorf("create youtube service: %w", err)
	}
	return &GoogleYouTubeClient{service: svc}, nil
}

const youtubeVideosBatchSize = 50

// FetchVideos retrieves video metadata in batches of 50, deduplicating input IDs.
func (c *GoogleYouTubeClient) FetchVideos(ctx context.Context, videoIDs []string) ([]RawVideo, error) {
	unique := dedupeNonEmpty(videoIDs)
	if len(unique) == 0 {
		return nil, nil
	}

	result := make([]RawVideo, 0, len(unique))
	for start := 0; start < len(unique); start += youtubeVideosBatchSize {
		end := start + youtubeVideosBatchSize
		if end > len(unique) {
			end = len(unique)
		}
		batch := unique[start:end]

		resp, err := c.service.Videos.List([]string{
			"snippet",
			"contentDetails",
			"liveStreamingDetails",
			"statistics",
			"status",
		}).Id(batch...).Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("youtube videos.list: %w", err)
		}

		for _, item := range resp.Items {
			result = append(result, convertYouTubeVideo(item))
		}
	}
	return result, nil
}

// FetchRecentVideoIDs fetches up to maxResults recent video IDs from a channel's uploads playlist.
func (c *GoogleYouTubeClient) FetchRecentVideoIDs(ctx context.Context, channelID string, maxResults int64) ([]string, error) {
	playlistID, err := uploadsPlaylistID(channelID)
	if err != nil {
		return nil, err
	}
	if maxResults <= 0 {
		maxResults = 15
	}

	resp, err := c.service.PlaylistItems.List([]string{"contentDetails"}).
		PlaylistId(playlistID).
		MaxResults(maxResults).
		Context(ctx).
		Do()
	if err != nil {
		var apiErr *googleapi.Error
		if errors.As(err, &apiErr) && apiErr.Code == http.StatusNotFound {
			slog.Warn("uploads playlist not found", "channel_id", channelID, "playlist_id", playlistID)
			return nil, nil
		}
		return nil, fmt.Errorf("youtube playlistItems.list for %s: %w", channelID, err)
	}

	ids := make([]string, 0, len(resp.Items))
	for _, item := range resp.Items {
		if item.ContentDetails != nil && item.ContentDetails.VideoId != "" {
			ids = append(ids, item.ContentDetails.VideoId)
		}
	}
	return ids, nil
}

func uploadsPlaylistID(channelID string) (string, error) {
	if !strings.HasPrefix(channelID, "UC") || len(channelID) <= 2 {
		return "", fmt.Errorf("invalid youtube channel id %q: expected UC prefix", channelID)
	}
	return "UU" + channelID[2:], nil
}

func convertYouTubeVideo(item *youtube.Video) RawVideo {
	raw := RawVideo{
		ID: item.Id,
	}
	if item.Snippet != nil {
		raw.ChannelID = item.Snippet.ChannelId
		raw.ChannelTitle = item.Snippet.ChannelTitle
		raw.Title = item.Snippet.Title
		raw.Description = item.Snippet.Description
		raw.LiveBroadcastContent = item.Snippet.LiveBroadcastContent
		raw.Tags = item.Snippet.Tags
		raw.ThumbnailURL = pickBestThumbnail(item.Snippet.Thumbnails)
		if t, err := time.Parse(time.RFC3339, item.Snippet.PublishedAt); err == nil {
			raw.PublishedAt = t
		}
	}
	if item.Status != nil {
		raw.PrivacyStatus = item.Status.PrivacyStatus
	}
	if item.ContentDetails != nil {
		raw.Duration = item.ContentDetails.Duration
	}
	if item.LiveStreamingDetails != nil {
		raw.HasLiveStreamingDetails = true
		raw.ScheduledStartTime = parseRFC3339Ptr(item.LiveStreamingDetails.ScheduledStartTime)
		raw.ActualStartTime = parseRFC3339Ptr(item.LiveStreamingDetails.ActualStartTime)
		raw.ActualEndTime = parseRFC3339Ptr(item.LiveStreamingDetails.ActualEndTime)
		if item.LiveStreamingDetails.ConcurrentViewers > 0 {
			cv := item.LiveStreamingDetails.ConcurrentViewers
			raw.ConcurrentViewers = &cv
		}
	}
	if item.Statistics != nil {
		vc := item.Statistics.ViewCount
		raw.ViewCount = &vc
	}
	return raw
}

func pickBestThumbnail(t *youtube.ThumbnailDetails) string {
	if t == nil {
		return ""
	}
	for _, cand := range []*youtube.Thumbnail{t.Maxres, t.Standard, t.High, t.Medium, t.Default} {
		if cand != nil && cand.Url != "" {
			return cand.Url
		}
	}
	return ""
}

func parseRFC3339Ptr(s string) *time.Time {
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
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
