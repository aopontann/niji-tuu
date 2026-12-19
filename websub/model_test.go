package main

import (
	"strings"
	"testing"
	"time"
)

func timePtr(t time.Time) *time.Time {
	return &t
}

func TestParseISO8601Duration(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   time.Duration
		wantOK bool
	}{
		{name: "seconds only", input: "PT45S", want: 45 * time.Second, wantOK: true},
		{name: "minutes and seconds", input: "PT1M30S", want: 90 * time.Second, wantOK: true},
		{name: "hours minutes seconds", input: "PT2H3M4S", want: 2*time.Hour + 3*time.Minute + 4*time.Second, wantOK: true},
		{name: "days and hours", input: "P1DT2H", want: 26 * time.Hour, wantOK: true},
		{name: "days only", input: "P2D", want: 48 * time.Hour, wantOK: true},
		{name: "weeks", input: "P1W", want: 7 * 24 * time.Hour, wantOK: true},
		{name: "zero seconds", input: "PT0S", want: 0, wantOK: true},
		{name: "empty", input: "", want: 0, wantOK: false},
		{name: "bare P", input: "P", want: 0, wantOK: false},
		{name: "bare PT", input: "PT", want: 0, wantOK: false},
		{name: "trailing T", input: "P1DT", want: 0, wantOK: false},
		{name: "invalid format", input: "1M30S", want: 0, wantOK: false},
		{name: "garbage", input: "PTabcS", want: 0, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseISO8601Duration(tc.input)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("ParseISO8601Duration(%q) = (%v, %v), want (%v, %v)", tc.input, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestIsShort(t *testing.T) {
	tests := []struct {
		name string
		raw  RawVideo
		want bool
	}{
		{
			name: "60 seconds non-live is short",
			raw:  RawVideo{Duration: "PT60S"},
			want: true,
		},
		{
			name: "45 seconds non-live is short",
			raw:  RawVideo{Duration: "PT45S"},
			want: true,
		},
		{
			name: "120 seconds with #shorts in title is short",
			raw:  RawVideo{Duration: "PT2M", Title: "切り抜き #Shorts"},
			want: true,
		},
		{
			name: "180 seconds with #short in description is short",
			raw:  RawVideo{Duration: "PT3M", Description: "ぜひ見てね\n#short!"},
			want: true,
		},
		{
			name: "150 seconds with #shorts in tags is short",
			raw:  RawVideo{Duration: "PT2M30S", Tags: []string{"歌ってみた", "#SHORTS"}},
			want: true,
		},
		{
			name: "120 seconds with #shortage is not short",
			raw:  RawVideo{Duration: "PT2M", Title: "News #shortage update"},
			want: false,
		},
		{
			name: "120 seconds with #shorts_clip is not short",
			raw:  RawVideo{Duration: "PT2M", Description: "#shorts_clip"},
			want: false,
		},
		{
			name: "120 seconds without hashtag is not short",
			raw:  RawVideo{Duration: "PT2M", Title: "普通の2分動画"},
			want: false,
		},
		{
			name: "181 seconds even with #shorts is not short",
			raw:  RawVideo{Duration: "PT3M1S", Title: "長い動画 #shorts"},
			want: false,
		},
		{
			name: "livestream 45s is never short",
			raw:  RawVideo{Duration: "PT45S", HasLiveStreamingDetails: true, Title: "#shorts"},
			want: false,
		},
		{
			name: "zero or empty duration is not short",
			raw:  RawVideo{Duration: "PT0S"},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsShort(tc.raw); got != tc.want {
				t.Fatalf("IsShort(%+v) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestClassifyAndFilter(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	t.Run("non-public videos are excluded", func(t *testing.T) {
		for _, privacy := range []string{"private", "unlisted", ""} {
			raw := RawVideo{
				ID:                   "vid1",
				ChannelID:            "UC1",
				PrivacyStatus:        privacy,
				LiveBroadcastContent: "live",
				PublishedAt:          now,
			}
			if _, ok := ClassifyAndFilter(raw, "Ch1", now); ok {
				t.Fatalf("expected privacy %q to be excluded", privacy)
			}
		}
	})

	t.Run("live stream is always kept regardless of age", func(t *testing.T) {
		raw := RawVideo{
			ID:                      "live1",
			ChannelID:               "UC1",
			ChannelTitle:            "FallbackName",
			Title:                   "耐久配信",
			PrivacyStatus:           "public",
			LiveBroadcastContent:    "live",
			HasLiveStreamingDetails: true,
			PublishedAt:             now.Add(-72 * time.Hour),
			ActualStartTime:         timePtr(now.Add(-48 * time.Hour)),
		}
		v, ok := ClassifyAndFilter(raw, "", now)
		if !ok {
			t.Fatal("expected live video to be kept")
		}
		if v.Status != StatusLive {
			t.Fatalf("status = %q, want %q", v.Status, StatusLive)
		}
		if v.ChannelName != "FallbackName" {
			t.Fatalf("channelName = %q, want FallbackName", v.ChannelName)
		}

	})

	t.Run("upcoming retention window -24h to +30d", func(t *testing.T) {
		cases := []struct {
			name      string
			scheduled *time.Time
			wantKeep  bool
		}{
			{name: "missing scheduled start", scheduled: nil, wantKeep: false},
			{name: "exactly -24h kept", scheduled: timePtr(now.Add(-24 * time.Hour)), wantKeep: true},
			{name: "older than -24h excluded", scheduled: timePtr(now.Add(-24*time.Hour - time.Second)), wantKeep: false},
			{name: "in 2 hours kept", scheduled: timePtr(now.Add(2 * time.Hour)), wantKeep: true},
			{name: "exactly +30d kept", scheduled: timePtr(now.Add(30 * 24 * time.Hour)), wantKeep: true},
			{name: "free chat >30d excluded", scheduled: timePtr(now.Add(30*24*time.Hour + time.Second)), wantKeep: false},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				raw := RawVideo{
					ID:                      "up1",
					ChannelID:               "UC1",
					PrivacyStatus:           "public",
					LiveBroadcastContent:    "upcoming",
					HasLiveStreamingDetails: true,
					PublishedAt:             now.Add(-10 * time.Hour),
					ScheduledStartTime:      tc.scheduled,
				}
				v, ok := ClassifyAndFilter(raw, "Ch1", now)
				if ok != tc.wantKeep {
					t.Fatalf("keep = %v, want %v", ok, tc.wantKeep)
				}
				if ok && v.Status != StatusUpcoming {
					t.Fatalf("status = %q, want %q", v.Status, StatusUpcoming)
				}
			})
		}
	})

	t.Run("ended livestream 24h window and never classified as short", func(t *testing.T) {
		rawKept := RawVideo{
			ID:                      "end1",
			ChannelID:               "UC1",
			PrivacyStatus:           "public",
			LiveBroadcastContent:    "none",
			HasLiveStreamingDetails: true,
			Duration:                "PT45S",
			PublishedAt:             now.Add(-48 * time.Hour),
			ActualEndTime:           timePtr(now.Add(-23 * time.Hour)),
		}
		v, ok := ClassifyAndFilter(rawKept, "Ch1", now)
		if !ok || v.Status != StatusEnded {
			t.Fatalf("got (%+v, %v), want StatusEnded kept", v, ok)
		}

		rawExpired := rawKept
		rawExpired.ActualEndTime = timePtr(now.Add(-24*time.Hour - time.Minute))
		if _, ok := ClassifyAndFilter(rawExpired, "Ch1", now); ok {
			t.Fatal("expected ended stream older than 24h to be excluded")
		}
	})

	t.Run("video and short 24h window", func(t *testing.T) {
		rawShort := RawVideo{
			ID:            "sh1",
			ChannelID:     "UC1",
			PrivacyStatus: "public",
			Duration:      "PT50S",
			PublishedAt:   now.Add(-12 * time.Hour),
		}
		v, ok := ClassifyAndFilter(rawShort, "Ch1", now)
		if !ok || v.Status != StatusShort {
			t.Fatalf("got (%+v, %v), want StatusShort kept", v, ok)
		}

		rawOldShort := rawShort
		rawOldShort.PublishedAt = now.Add(-25 * time.Hour)
		if _, ok := ClassifyAndFilter(rawOldShort, "Ch1", now); ok {
			t.Fatal("expected short older than 24h to be excluded")
		}

		rawVideo := RawVideo{
			ID:            "vid1",
			ChannelID:     "UC1",
			PrivacyStatus: "public",
			Duration:      "PT10M",
			PublishedAt:   now.Add(-24 * time.Hour),
		}
		v, ok = ClassifyAndFilter(rawVideo, "Ch1", now)
		if !ok || v.Status != StatusVideo {
			t.Fatalf("got (%+v, %v), want StatusVideo kept", v, ok)
		}
	})

	t.Run("metrics visibility by status", func(t *testing.T) {
		views := uint64(5000)
		viewers := uint64(1200)

		liveRaw := RawVideo{
			ID:                      "m-live",
			ChannelID:               "UC1",
			PrivacyStatus:           "public",
			LiveBroadcastContent:    "live",
			HasLiveStreamingDetails: true,
			PublishedAt:             now.Add(-time.Hour),
			ActualStartTime:         timePtr(now.Add(-30 * time.Minute)),
			ViewCount:               &views,
			ConcurrentViewers:       &viewers,
		}
		liveV, ok := ClassifyAndFilter(liveRaw, "Ch1", now)
		if !ok || liveV.ViewCount == nil || *liveV.ViewCount != 5000 || liveV.ConcurrentViewers == nil || *liveV.ConcurrentViewers != 1200 {
			t.Fatalf("live metrics unexpected: %+v (ok=%v)", liveV, ok)
		}

		upcomingRaw := RawVideo{
			ID:                      "m-up",
			ChannelID:               "UC1",
			PrivacyStatus:           "public",
			LiveBroadcastContent:    "upcoming",
			HasLiveStreamingDetails: true,
			PublishedAt:             now.Add(-time.Hour),
			ScheduledStartTime:      timePtr(now.Add(2 * time.Hour)),
			ViewCount:               &views,
			ConcurrentViewers:       &viewers,
		}
		upV, ok := ClassifyAndFilter(upcomingRaw, "Ch1", now)
		if !ok || upV.ViewCount != nil || upV.ConcurrentViewers != nil {
			t.Fatalf("upcoming must omit ViewCount and ConcurrentViewers: %+v (ok=%v)", upV, ok)
		}

		endedRaw := RawVideo{
			ID:                      "m-end",
			ChannelID:               "UC1",
			PrivacyStatus:           "public",
			LiveBroadcastContent:    "none",
			HasLiveStreamingDetails: true,
			PublishedAt:             now.Add(-3 * time.Hour),
			ActualEndTime:           timePtr(now.Add(-time.Hour)),
			ViewCount:               &views,
			ConcurrentViewers:       &viewers,
		}
		endV, ok := ClassifyAndFilter(endedRaw, "Ch1", now)
		if !ok || endV.ViewCount == nil || *endV.ViewCount != 5000 || endV.ConcurrentViewers != nil {
			t.Fatalf("ended must keep ViewCount and omit ConcurrentViewers: %+v (ok=%v)", endV, ok)
		}

		videoRaw := RawVideo{
			ID:            "m-vid",
			ChannelID:     "UC1",
			PrivacyStatus: "public",
			Duration:      "PT10M",
			PublishedAt:   now.Add(-time.Hour),
			ViewCount:     &views,
		}
		vidV, ok := ClassifyAndFilter(videoRaw, "Ch1", now)
		if !ok || vidV.ViewCount == nil || *vidV.ViewCount != 5000 || vidV.ConcurrentViewers != nil {
			t.Fatalf("video must keep ViewCount and omit ConcurrentViewers: %+v (ok=%v)", vidV, ok)
		}
	})
}

func TestSortVideos(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	videos := []Video{
		{ID: "vid-old", Status: StatusVideo, PublishedAt: timePtr(now.Add(-5 * time.Hour))},
		{ID: "end-new", Status: StatusEnded, PublishedAt: timePtr(now.Add(-10 * time.Hour)), ActualEndTime: timePtr(now.Add(-1 * time.Hour))},
		{ID: "short-mid", Status: StatusShort, PublishedAt: timePtr(now.Add(-2 * time.Hour))},
		{ID: "up-later", Status: StatusUpcoming, ScheduledStartTime: timePtr(now.Add(5 * time.Hour))},
		{ID: "up-sooner-b", Status: StatusUpcoming, ScheduledStartTime: timePtr(now.Add(1 * time.Hour))},
		{ID: "up-sooner-a", Status: StatusUpcoming, ScheduledStartTime: timePtr(now.Add(1 * time.Hour))},
		{ID: "live-unknown-b", Status: StatusLive},
		{ID: "live-unknown-a", Status: StatusLive},
		{ID: "live-published", Status: StatusLive, PublishedAt: timePtr(now.Add(-time.Hour))},
		{ID: "live-older", Status: StatusLive, ActualStartTime: timePtr(now.Add(-2 * time.Hour))},
		{ID: "live-newer", Status: StatusLive, ActualStartTime: timePtr(now.Add(-10 * time.Minute))},
	}

	SortVideos(videos)

	wantOrder := []string{
		"live-newer",
		"live-published",
		"live-older",
		"live-unknown-a",
		"live-unknown-b",
		"up-sooner-a",
		"up-sooner-b",
		"up-later",
		"end-new",
		"short-mid",
		"vid-old",
	}

	if len(videos) != len(wantOrder) {
		t.Fatalf("len = %d, want %d", len(videos), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if videos[i].ID != wantID {
			t.Errorf("index %d: got %q, want %q", i, videos[i].ID, wantID)
		}
	}
}

func TestDurationSecondsAndMissingTimes(t *testing.T) {
	now := time.Now()
	raw := RawVideo{ID: "v", ChannelID: "ch", PrivacyStatus: "public", Duration: "PT1H2M3S"}
	if _, keep := ClassifyAndFilter(raw, "", now); keep {
		t.Fatal("undated video retained")
	}
	raw.PublishedAt = now
	v, ok := ClassifyAndFilter(raw, "", now)
	if !ok || v.DurationSeconds == nil || *v.DurationSeconds != 3723 {
		t.Fatal(v)
	}
	for _, d := range []string{"PT0S", "P0D", "", "bad", "PT9999999999999H"} {
		raw.Duration = d
		v, ok = ClassifyAndFilter(raw, "", now)
		if !ok || v.DurationSeconds != nil || v.Status != StatusVideo {
			t.Fatal(d, v)
		}
	}
	raw.Duration = "PT45S"
	raw.ScheduledStartTime = &now
	for _, state := range []string{"live", "upcoming"} {
		raw.LiveBroadcastContent = state
		v, ok = ClassifyAndFilter(raw, "", now)
		if !ok || v.DurationSeconds != nil || string(v.Status) != state {
			t.Fatal(v)
		}
	}
}

func TestDescriptionExcerpt(t *testing.T) {
	repeat := func(n int) string { return strings.Repeat("配", n) }
	exact := repeat(497) + "𠮷 \n"
	early := repeat(399) + "\n"
	last := repeat(420) + "\n" + repeat(65)
	for _, tc := range []struct{ name, input, want string }{
		{"exact", exact, exact},
		{"rune", repeat(499) + "𠮷続", repeat(499) + "𠮷"},
		{"early break", early + repeat(101), early + repeat(100)},
		{"below minimum after trimming", repeat(399) + " \n" + repeat(100), repeat(399) + " \n" + repeat(99)},
		{"minimum", repeat(400) + "　\r\n\r\n" + repeat(100), repeat(400)},
		{"paragraph", repeat(450) + "\u2029" + repeat(60), repeat(450)},
		{"last break before URL", last + "\nhttps://example.org/watch?v=123", last},
		{"trailing space", repeat(499) + "　続", repeat(499)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := descriptionExcerpt(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestShortClassificationBeforeExcerpt(t *testing.T) {
	now := time.Now().UTC()
	prefix := strings.Repeat("あ", 500)
	raw := RawVideo{ID: "v", ChannelID: "ch", PrivacyStatus: "public", PublishedAt: now, Duration: "PT2M", Description: prefix + " #shorts"}
	v, keep := ClassifyAndFilter(raw, "", now)
	if !keep || v.Status != StatusShort || v.Description != prefix {
		t.Fatalf("unexpected video: %+v", v)
	}
}
