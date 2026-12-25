package newvideo

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/api/youtube/v3"
)

func TestPublicStreams(t *testing.T) {
	videos := []Video{
		{ID: "unlisted", Status: youtube.VideoStatus{PrivacyStatus: "unlisted"}},
		{ID: "public", Status: youtube.VideoStatus{PrivacyStatus: "public"}},
		{ID: "private", Status: youtube.VideoStatus{PrivacyStatus: "private"}},
	}
	got, err := publicStreams(videos)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stream{{ID: "public", Status: "video"}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}

func TestPublicStreamsMissingStatus(t *testing.T) {
	if _, err := publicStreams([]Video{{ID: "missing"}}); err == nil {
		t.Fatal("expected an error for missing privacyStatus")
	}
}

func TestStreamLifecycle(t *testing.T) {
	published := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	scheduled := published.Add(time.Hour)
	start := scheduled.Add(time.Minute)
	end := start.Add(30 * time.Second)
	views, viewers, seconds := uint64(42), uint64(7), int64(30)
	video := Video{
		ID: "id",
		Snippet: youtube.VideoSnippet{
			ChannelId:            "channel",
			Title:                "配信",
			PublishedAt:          "2026-01-01T09:00:00+09:00",
			LiveBroadcastContent: "upcoming",
		},
		LiveStreamingDetails: &LiveDetails{ScheduledStartTime: "2026-01-01T01:00:00Z"},
		ContentDetails:       youtube.VideoContentDetails{Duration: "PT30S"},
	}
	video.Statistics.ViewCount = &views
	want := Stream{
		ID: "id", ChannelID: "channel", Title: "配信", Status: "upcoming",
		PublishedAt: &published, ScheduledStartTime: &scheduled,
	}
	check := func() {
		t.Helper()
		if diff := cmp.Diff(want, toStream(video)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", want.Status, diff)
		}
	}
	check()

	video.Snippet.LiveBroadcastContent = "live"
	video.LiveStreamingDetails.ActualStartTime = "2026-01-01T01:01:00Z"
	want.Status = "live"
	want.ActualStartTime = &start
	want.ViewCount = &views
	check()

	video.LiveStreamingDetails.ConcurrentViewers = &viewers
	want.ConcurrentViewers = &viewers
	check()

	video.Snippet.LiveBroadcastContent = "none"
	video.LiveStreamingDetails.ActualEndTime = "2026-01-01T01:01:30Z"
	want.Status = "ended"
	want.ActualEndTime = &end
	want.DurationSeconds = &seconds
	want.ConcurrentViewers = nil
	check()
}

func TestUploadedStream(t *testing.T) {
	for _, tc := range []struct {
		duration, title, description, tag string
		status                            string
		seconds                           int64
	}{
		{"PT1M", "", "", "", "short", 60},
		{"PT61S", "", "", "", "video", 61},
		{"PT61S", "#Short!", "", "", "short", 61},
		{"PT2M", "", "#SHORTS", "", "short", 120},
		{"PT3M", "", "", "#shorts", "short", 180},
		{"PT3M1S", "#shorts", "", "", "video", 181},
		{"PT2M", "#shorts_extra", "", "", "video", 120},
		{"P1DT2H3M4S", "", "", "", "video", 93784},
		{"P0D", "#shorts", "", "", "video", 0},
		{"invalid", "", "", "", "video", 0},
	} {
		video := Video{
			Snippet:        youtube.VideoSnippet{Title: tc.title, Description: tc.description, Tags: []string{tc.tag}},
			ContentDetails: youtube.VideoContentDetails{Duration: tc.duration},
		}
		want := Stream{Title: tc.title, Status: tc.status}
		if tc.seconds > 0 {
			want.DurationSeconds = &tc.seconds
		}
		if diff := cmp.Diff(want, toStream(video)); diff != "" {
			t.Errorf("%+v (-want +got):\n%s", tc, diff)
		}
	}
}

func TestStreamCounterPresence(t *testing.T) {
	var video Video
	if err := json.Unmarshal([]byte(`{"snippet":{"liveBroadcastContent":"live"},"statistics":{},"liveStreamingDetails":{"concurrentViewers":"0"}}`), &video); err != nil {
		t.Fatal(err)
	}
	zero := uint64(0)
	want := Stream{Status: "live", ConcurrentViewers: &zero}
	if diff := cmp.Diff(want, toStream(video)); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}
