package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"google.golang.org/api/option"
	"google.golang.org/api/youtube/v3"
)

type VideoFetcher interface {
	FetchVideos(ctx context.Context, ids []string) ([]Video, error)
}

type YouTubeClient struct {
	service *youtube.Service
}

func NewYouTubeClient(ctx context.Context, apiKey string) (*YouTubeClient, error) {
	service, err := youtube.NewService(ctx, option.WithAPIKey(apiKey))
	if err != nil {
		return nil, err
	}
	return &YouTubeClient{service: service}, nil
}

func (c *YouTubeClient) FetchVideos(ctx context.Context, ids []string) ([]Video, error) {
	ids = uniqueStrings(ids)
	var videos []Video
	for start := 0; start < len(ids); start += 50 {
		end := start + 50
		if end > len(ids) {
			end = len(ids)
		}
		call := c.service.Videos.List([]string{"snippet", "contentDetails", "liveStreamingDetails"}).
			Id(strings.Join(ids[start:end], ",")).
			MaxResults(50).
			Context(ctx)
		response, err := call.Do()
		if err != nil {
			return nil, err
		}
		for _, item := range response.Items {
			video, err := videoFromAPI(item)
			if err != nil {
				return nil, err
			}
			videos = append(videos, video)
		}
	}
	return videos, nil
}

func videoFromAPI(item *youtube.Video) (Video, error) {
	if item == nil || item.Id == "" {
		return Video{}, fmt.Errorf("youtube video is missing an id")
	}
	if item.Snippet == nil {
		return Video{}, fmt.Errorf("youtube video %s is missing snippet", item.Id)
	}

	publishedAt, err := parseTime(item.Snippet.PublishedAt)
	if err != nil {
		return Video{}, fmt.Errorf("parse publishedAt for %s: %w", item.Id, err)
	}

	var scheduledStartTime, actualStartTime, actualEndTime *time.Time
	if item.LiveStreamingDetails != nil {
		scheduledStartTime, err = parseOptionalTime(item.LiveStreamingDetails.ScheduledStartTime)
		if err != nil {
			return Video{}, fmt.Errorf("parse scheduledStartTime for %s: %w", item.Id, err)
		}
		actualStartTime, err = parseOptionalTime(item.LiveStreamingDetails.ActualStartTime)
		if err != nil {
			return Video{}, fmt.Errorf("parse actualStartTime for %s: %w", item.Id, err)
		}
		actualEndTime, err = parseOptionalTime(item.LiveStreamingDetails.ActualEndTime)
		if err != nil {
			return Video{}, fmt.Errorf("parse actualEndTime for %s: %w", item.Id, err)
		}
	}

	duration := ""
	if item.ContentDetails != nil {
		duration = item.ContentDetails.Duration
	}

	return Video{
		VideoID:            item.Id,
		ChannelID:          item.Snippet.ChannelId,
		ChannelTitle:       item.Snippet.ChannelTitle,
		Title:              item.Snippet.Title,
		Description:        item.Snippet.Description,
		URL:                "https://www.youtube.com/watch?v=" + item.Id,
		PublishedAt:        publishedAt,
		BroadcastStatus:    broadcastStatus(item, actualStartTime, actualEndTime),
		APIConfirmed:       true,
		ScheduledStartTime: scheduledStartTime,
		ActualStartTime:    actualStartTime,
		ActualEndTime:      actualEndTime,
		Duration:           duration,
		ThumbnailURL:       thumbnailURL(item.Snippet.Thumbnails),
	}, nil
}

func broadcastStatus(item *youtube.Video, actualStartTime, actualEndTime *time.Time) BroadcastStatus {
	if actualEndTime != nil {
		return BroadcastStatusEnded
	}
	if actualStartTime != nil {
		return BroadcastStatusLive
	}
	switch item.Snippet.LiveBroadcastContent {
	case "upcoming":
		return BroadcastStatusUpcoming
	case "live":
		return BroadcastStatusLive
	}
	if item.LiveStreamingDetails != nil && item.LiveStreamingDetails.ScheduledStartTime != "" {
		return BroadcastStatusUpcoming
	}
	return BroadcastStatusVideo
}

func parseTime(value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

func parseOptionalTime(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	parsed, err := parseTime(value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func thumbnailURL(thumbnails *youtube.ThumbnailDetails) string {
	if thumbnails == nil {
		return ""
	}
	for _, thumbnail := range []*youtube.Thumbnail{
		thumbnails.Maxres,
		thumbnails.Standard,
		thumbnails.High,
		thumbnails.Medium,
		thumbnails.Default,
	} {
		if thumbnail != nil && thumbnail.Url != "" {
			return thumbnail.Url
		}
	}
	return ""
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}
