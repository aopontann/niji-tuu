package main

import (
	"testing"
	"time"

	"google.golang.org/api/youtube/v3"
)

func TestVideoFromAPIBroadcastStatus(t *testing.T) {
	tests := []struct {
		name   string
		video  *youtube.Video
		status BroadcastStatus
	}{
		{
			name: "upcoming",
			video: apiVideo("upcoming", &youtube.VideoLiveStreamingDetails{
				ScheduledStartTime: "2026-01-02T12:00:00Z",
			}),
			status: BroadcastStatusUpcoming,
		},
		{
			name: "live",
			video: apiVideo("live", &youtube.VideoLiveStreamingDetails{
				ActualStartTime: "2026-01-01T12:00:00Z",
			}),
			status: BroadcastStatusLive,
		},
		{
			name: "ended",
			video: apiVideo("none", &youtube.VideoLiveStreamingDetails{
				ActualStartTime: "2026-01-01T12:00:00Z",
				ActualEndTime:   "2026-01-01T13:00:00Z",
			}),
			status: BroadcastStatusEnded,
		},
		{
			name:   "video",
			video:  apiVideo("none", nil),
			status: BroadcastStatusVideo,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := videoFromAPI(tt.video)
			if err != nil {
				t.Fatal(err)
			}
			if got.BroadcastStatus != tt.status {
				t.Fatalf("BroadcastStatus = %q, want %q", got.BroadcastStatus, tt.status)
			}
		})
	}
}

func TestVideoFromAPIConvertsMetadata(t *testing.T) {
	item := apiVideo("none", nil)
	item.Id = "video-id"
	item.Snippet.Description = "description"
	item.Snippet.Thumbnails = &youtube.ThumbnailDetails{
		High: &youtube.Thumbnail{Url: "https://example.com/high.jpg"},
	}
	item.ContentDetails = &youtube.VideoContentDetails{Duration: "PT1M30S"}

	got, err := videoFromAPI(item)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://www.youtube.com/watch?v=video-id" {
		t.Fatalf("URL = %q", got.URL)
	}
	if got.PublishedAt != time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC) {
		t.Fatalf("PublishedAt = %s", got.PublishedAt)
	}
	if got.Duration != "PT1M30S" || got.ThumbnailURL != "https://example.com/high.jpg" {
		t.Fatalf("video = %+v", got)
	}
}

func apiVideo(liveBroadcastContent string, details *youtube.VideoLiveStreamingDetails) *youtube.Video {
	return &youtube.Video{
		Id: "video-id",
		Snippet: &youtube.VideoSnippet{
			PublishedAt:          "2026-01-01T12:00:00Z",
			ChannelId:            testChannelID(),
			ChannelTitle:         "channel",
			Title:                "title",
			LiveBroadcastContent: liveBroadcastContent,
		},
		ContentDetails:       &youtube.VideoContentDetails{},
		LiveStreamingDetails: details,
	}
}
