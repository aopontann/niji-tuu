package main

import (
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

func TestRSSRoundTrip(t *testing.T) {
	now := time.Date(2026, 5, 10, 21, 30, 0, 0, JST)
	sched := time.Date(2026, 5, 11, 20, 0, 0, 0, JST)
	start := time.Date(2026, 5, 10, 19, 0, 0, 0, JST)
	end := time.Date(2026, 5, 10, 21, 0, 0, 0, JST)

	liveViews := uint64(123456)
	liveViewers := uint64(4567)
	endedViews := uint64(9876543)

	input := []Video{
		{
			ID:                 "live123",
			ChannelID:          "UCaaaa",
			ChannelName:        "チャンネルA",
			Title:              "雑談配信 & ゲーム",
			Summary:            "1行目\n2行目 <test>",
			Status:             StatusLive,
			PublishedAt:        time.Date(2026, 5, 10, 18, 0, 0, 0, JST),
			ScheduledStartTime: &sched,
			ActualStartTime:    &start,
			Duration:           "PT0S",
			ThumbnailURL:       "https://i.ytimg.com/vi/live123/maxresdefault.jpg",
			URL:                "https://www.youtube.com/watch?v=live123",
			ViewCount:          &liveViews,
			ConcurrentViewers:  &liveViewers,
		},
		{
			ID:              "ended456",
			ChannelID:       "UCbbbb",
			ChannelName:     "チャンネルB",
			Title:           "振り返り枠",
			Summary:         "終了しました",
			Status:          StatusEnded,
			PublishedAt:     time.Date(2026, 5, 10, 17, 0, 0, 0, JST),
			ActualStartTime: &start,
			ActualEndTime:   &end,
			Duration:        "PT2H",
			URL:             "https://www.youtube.com/watch?v=ended456",
			ViewCount:       &endedViews,
		},
	}

	meta := FeedMeta{
		Title:       "Test Feed",
		Link:        "https://example.com/",
		Description: "Managed feed",
	}

	data, err := MarshalRSS(meta, input, now)
	if err != nil {
		t.Fatalf("MarshalRSS failed: %v", err)
	}

	xmlStr := string(data)
	if !strings.HasPrefix(xmlStr, xml.Header) {
		t.Fatalf("missing XML header: %q", xmlStr[:min(40, len(xmlStr))])
	}
	if !strings.Contains(xmlStr, "+0900") || !strings.Contains(xmlStr, "+09:00") {
		t.Fatalf("expected JST offset in RSS output:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "種別: 配信中") || !strings.Contains(xmlStr, "種別: 配信終了") {
		t.Fatalf("expected Japanese status labels in description:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "視聴回数: 123,456") || !strings.Contains(xmlStr, "同時視聴者数: 4,567") || !strings.Contains(xmlStr, "視聴回数: 9,876,543") {
		t.Fatalf("expected formatted viewCount and concurrentViewers in description:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "<nt:viewCount>123456</nt:viewCount>") || !strings.Contains(xmlStr, "<nt:concurrentViewers>4567</nt:concurrentViewers>") {
		t.Fatalf("expected structured metric tags in RSS:\n%s", xmlStr)
	}

	// Verify well-formed XML via standard decoder.
	var generic any
	if err := xml.Unmarshal(data, &generic); err != nil {
		t.Fatalf("generated RSS is not valid XML: %v", err)
	}

	got, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}

	if !videosEqual(input, got) {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, input)
	}
	if got[1].ConcurrentViewers != nil {
		t.Fatalf("expected nil ConcurrentViewers for ended stream, got %v", *got[1].ConcurrentViewers)
	}
}

func TestUnmarshalRSSEmpty(t *testing.T) {
	videos, err := UnmarshalRSS(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(videos) != 0 {
		t.Fatalf("expected empty slice, got %d", len(videos))
	}

	data, err := MarshalRSS(FeedMeta{Title: "Empty"}, nil, time.Now())
	if err != nil {
		t.Fatalf("MarshalRSS empty failed: %v", err)
	}
	videos, err = UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS empty doc failed: %v", err)
	}
	if len(videos) != 0 {
		t.Fatalf("expected 0 videos, got %d", len(videos))
	}
}
