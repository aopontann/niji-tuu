package main

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// JST is the Japan Standard Time location used for RSS timestamps and display.
var JST = time.FixedZone("Asia/Tokyo", 9*60*60)

// VideoStatus represents the lifecycle and format classification of a managed YouTube video.
type VideoStatus string

const (
	StatusLive     VideoStatus = "live"
	StatusUpcoming VideoStatus = "upcoming"
	StatusEnded    VideoStatus = "ended"
	StatusVideo    VideoStatus = "video"
	StatusShort    VideoStatus = "short"
)

// SortPriority returns the primary sort bucket for a VideoStatus.
func (s VideoStatus) SortPriority() int {
	switch s {
	case StatusLive:
		return 0
	case StatusUpcoming:
		return 1
	case StatusEnded, StatusVideo, StatusShort:
		return 2
	default:
		return 3
	}
}

// JapaneseLabel returns the Japanese display label for a VideoStatus.
func (s VideoStatus) JapaneseLabel() string {
	switch s {
	case StatusLive:
		return "配信中"
	case StatusUpcoming:
		return "配信予定"
	case StatusEnded:
		return "配信終了"
	case StatusVideo:
		return "動画"
	case StatusShort:
		return "ショート"
	default:
		return string(s)
	}
}

// Channel represents a subscribed YouTube channel loaded from channels.csv.
type Channel struct {
	ID   string
	Name string
}

// RawVideo holds raw metadata fetched from the YouTube Data API v3 before classification.
type RawVideo struct {
	ID                      string
	ChannelID               string
	ChannelTitle            string
	Title                   string
	Description             string
	PrivacyStatus           string
	LiveBroadcastContent    string
	Duration                string
	ThumbnailURL            string
	Tags                    []string
	PublishedAt             time.Time
	HasLiveStreamingDetails bool
	ScheduledStartTime      *time.Time
	ActualStartTime         *time.Time
	ActualEndTime           *time.Time
	ViewCount               *uint64
	ConcurrentViewers       *uint64
}

// Video is a classified, filtered YouTube item managed in the RSS feed.
type Video struct {
	ID                 string
	ChannelID          string
	ChannelName        string
	Title              string
	Summary            string
	Status             VideoStatus
	PublishedAt        time.Time
	ScheduledStartTime *time.Time
	ActualStartTime    *time.Time
	ActualEndTime      *time.Time
	Duration           string
	ThumbnailURL       string
	URL                string
	ViewCount          *uint64
	ConcurrentViewers  *uint64
}

var (
	isoDurationRe = regexp.MustCompile(`^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	shortsTagRe   = regexp.MustCompile(`(?i)#shorts?(?:[^a-zA-Z0-9_]|$)`)
)

// ParseISO8601Duration parses YouTube ISO 8601 duration strings such as PT45S, PT1M30S,
// PT2H3M4S, and P1DT2H. Returns (0, false) for empty or invalid inputs.
func ParseISO8601Duration(raw string) (time.Duration, bool) {
	if raw == "" || raw == "P" || raw == "PT" {
		return 0, false
	}
	if strings.HasSuffix(raw, "T") {
		return 0, false
	}
	m := isoDurationRe.FindStringSubmatch(raw)
	if m == nil {
		return 0, false
	}

	units := []time.Duration{
		7 * 24 * time.Hour,
		24 * time.Hour,
		time.Hour,
		time.Minute,
		time.Second,
	}

	var total time.Duration
	hasComponent := false
	for i, unit := range units {
		part := m[i+1]
		if part == "" {
			continue
		}
		hasComponent = true
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n < 0 {
			return 0, false
		}
		if n > math.MaxInt64/int64(unit) {
			return 0, false
		}
		add := time.Duration(n) * unit
		if total > math.MaxInt64-add {
			return 0, false
		}
		total += add
	}
	if !hasComponent {
		return 0, false
	}
	return total, true
}

// TruncateRunes normalizes CRLF to LF, trims surrounding whitespace, and truncates to
// maxRunes runes with a trailing "..." when the input exceeds maxRunes.
func TruncateRunes(s string, maxRunes int) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(normalized)
	if len(runes) <= maxRunes {
		return normalized
	}
	return string(runes[:maxRunes]) + "..."
}

// IsShort classifies whether a non-livestream RawVideo is a YouTube Short.
func IsShort(raw RawVideo) bool {
	if raw.HasLiveStreamingDetails {
		return false
	}
	d, ok := ParseISO8601Duration(raw.Duration)
	if !ok || d <= 0 {
		return false
	}
	if d <= 60*time.Second {
		return true
	}
	if d <= 180*time.Second {
		if hasShortsHashtag(raw.Title) || hasShortsHashtag(raw.Description) {
			return true
		}
		for _, tag := range raw.Tags {
			if hasShortsHashtag(tag) {
				return true
			}
		}
	}
	return false
}

func hasShortsHashtag(s string) bool {
	return shortsTagRe.MatchString(s)
}

const (
	pastRetentionWindow   = 24 * time.Hour
	futureUpcomingWindow  = 30 * 24 * time.Hour
	summaryMaxRuneLength  = 300
	youtubeWatchURLPrefix = "https://www.youtube.com/watch?v="
)

// ClassifyAndFilter converts a RawVideo into a domain Video and decides whether it should
// be kept in the feed at time now.
func ClassifyAndFilter(raw RawVideo, channelName string, now time.Time) (Video, bool) {
	if raw.ID == "" || raw.PrivacyStatus != "public" {
		return Video{}, false
	}
	if channelName == "" {
		channelName = raw.ChannelTitle
	}

	var status VideoStatus
	switch {
	case raw.LiveBroadcastContent == "live":
		status = StatusLive
	case raw.LiveBroadcastContent == "upcoming":
		status = StatusUpcoming
	case raw.HasLiveStreamingDetails:
		status = StatusEnded
	case IsShort(raw):
		status = StatusShort
	default:
		status = StatusVideo
	}

	v := Video{
		ID:                 raw.ID,
		ChannelID:          raw.ChannelID,
		ChannelName:        channelName,
		Title:              raw.Title,
		Summary:            TruncateRunes(raw.Description, summaryMaxRuneLength),
		Status:             status,
		PublishedAt:        raw.PublishedAt,
		ScheduledStartTime: cloneTimePtr(raw.ScheduledStartTime),
		ActualStartTime:    cloneTimePtr(raw.ActualStartTime),
		ActualEndTime:      cloneTimePtr(raw.ActualEndTime),
		Duration:           raw.Duration,
		ThumbnailURL:       raw.ThumbnailURL,
		URL:                youtubeWatchURLPrefix + raw.ID,
	}
	if status != StatusUpcoming {
		v.ViewCount = cloneUint64Ptr(raw.ViewCount)
	}
	if status == StatusLive {
		v.ConcurrentViewers = cloneUint64Ptr(raw.ConcurrentViewers)
	}

	if !ShouldKeep(v, now) {
		return Video{}, false
	}
	return v, true
}

// ShouldKeep applies the retention window rules to an already-classified Video.
func ShouldKeep(v Video, now time.Time) bool {
	cutoffPast := now.Add(-pastRetentionWindow)
	switch v.Status {
	case StatusLive:
		return true
	case StatusUpcoming:
		if v.ScheduledStartTime == nil {
			return false
		}
		return !v.ScheduledStartTime.Before(cutoffPast) && !v.ScheduledStartTime.After(now.Add(futureUpcomingWindow))
	case StatusEnded:
		base := endedReferenceTime(v)
		return !base.Before(cutoffPast)
	case StatusVideo, StatusShort:
		return !v.PublishedAt.Before(cutoffPast)
	default:
		return false
	}
}

// SortVideos sorts videos in-place by status priority and status-specific timestamps.
func SortVideos(videos []Video) {
	sort.Slice(videos, func(i, j int) bool {
		a, b := videos[i], videos[j]
		pa, pb := a.Status.SortPriority(), b.Status.SortPriority()
		if pa != pb {
			return pa < pb
		}

		switch pa {
		case 0: // StatusLive: newer start first
			ta, tb := liveReferenceTime(a), liveReferenceTime(b)
			if !ta.Equal(tb) {
				return ta.After(tb)
			}
		case 1: // StatusUpcoming: earlier scheduled start first
			if a.ScheduledStartTime != nil && b.ScheduledStartTime != nil {
				if !a.ScheduledStartTime.Equal(*b.ScheduledStartTime) {
					return a.ScheduledStartTime.Before(*b.ScheduledStartTime)
				}
			} else if a.ScheduledStartTime != nil {
				return true
			} else if b.ScheduledStartTime != nil {
				return false
			}
		case 2: // StatusEnded / StatusVideo / StatusShort: newer reference time first
			ta, tb := archiveReferenceTime(a), archiveReferenceTime(b)
			if !ta.Equal(tb) {
				return ta.After(tb)
			}
		}

		return a.ID < b.ID
	})
}

func liveReferenceTime(v Video) time.Time {
	if v.ActualStartTime != nil {
		return *v.ActualStartTime
	}
	return v.PublishedAt
}

func endedReferenceTime(v Video) time.Time {
	if v.ActualEndTime != nil {
		return *v.ActualEndTime
	}
	if v.ActualStartTime != nil {
		return *v.ActualStartTime
	}
	return v.PublishedAt
}

func archiveReferenceTime(v Video) time.Time {
	if v.Status == StatusEnded {
		return endedReferenceTime(v)
	}
	return v.PublishedAt
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func cloneUint64Ptr(v *uint64) *uint64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
