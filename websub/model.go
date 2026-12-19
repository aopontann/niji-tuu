package main

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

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
	Tags                    []string
	PublishedAt             time.Time
	HasLiveStreamingDetails bool
	ScheduledStartTime      *time.Time
	ActualStartTime         *time.Time
	ActualEndTime           *time.Time
	ViewCount               *uint64
	ConcurrentViewers       *uint64
}

// Video is the complete public v1 row. Nullable fields must still be emitted.
type Video struct {
	ID                 string      `json:"videoId"`
	ChannelID          string      `json:"channelId"`
	ChannelName        string      `json:"channelName"`
	Title              string      `json:"title"`
	Description        string      `json:"description"`
	Status             VideoStatus `json:"status"`
	PublishedAt        *time.Time  `json:"publishedAt"`
	ScheduledStartTime *time.Time  `json:"scheduledStartAt"`
	ActualStartTime    *time.Time  `json:"actualStartAt"`
	ActualEndTime      *time.Time  `json:"actualEndAt"`
	DurationSeconds    *int64      `json:"durationSeconds"`
	ViewCount          *uint64     `json:"viewCount"`
	ConcurrentViewers  *uint64     `json:"concurrentViewers"`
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
	pastRetentionWindow  = 24 * time.Hour
	futureUpcomingWindow = 30 * 24 * time.Hour
)

func descriptionExcerpt(description string) string {
	const maxRunes = 500
	const minAtBreak = 400
	if utf8.RuneCountInString(description) <= maxRunes {
		return description
	}
	prefix := string([]rune(description)[:maxRunes])
	if end := strings.LastIndexAny(prefix, "\r\n\u0085\u2028\u2029"); end >= 0 {
		line := strings.TrimRightFunc(prefix[:end], unicode.IsSpace)
		if utf8.RuneCountInString(line) >= minAtBreak {
			return line
		}
	}
	return strings.TrimRightFunc(prefix, unicode.IsSpace)
}

// ClassifyAndFilter converts a RawVideo into a domain Video and decides whether it should
// be kept in the feed at time now.
func ClassifyAndFilter(raw RawVideo, channelName string, now time.Time) (Video, bool) {
	if raw.ID == "" || raw.ChannelID == "" || raw.PrivacyStatus != "public" {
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
		Description:        descriptionExcerpt(raw.Description),
		Status:             status,
		PublishedAt:        utcTime(&raw.PublishedAt),
		ScheduledStartTime: utcTime(raw.ScheduledStartTime),
		ActualStartTime:    utcTime(raw.ActualStartTime),
		ActualEndTime:      utcTime(raw.ActualEndTime),
	}
	if status != StatusLive && status != StatusUpcoming {
		if d, ok := ParseISO8601Duration(raw.Duration); ok && d > 0 {
			seconds := int64(d / time.Second)
			v.DurationSeconds = &seconds
		}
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
	case StatusEnded, StatusVideo, StatusShort:
		base := archiveReferenceTime(v)
		return !base.IsZero() && !base.Before(cutoffPast)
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
	return publishedTime(v)
}

func archiveReferenceTime(v Video) time.Time {
	if v.Status == StatusEnded {
		if v.ActualEndTime != nil {
			return *v.ActualEndTime
		}
		return liveReferenceTime(v)
	}
	return publishedTime(v)
}

func publishedTime(v Video) time.Time {
	if v.PublishedAt == nil {
		return time.Time{}
	}
	return *v.PublishedAt
}

func utcTime(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	cp := t.UTC()
	return &cp
}

func cloneUint64Ptr(v *uint64) *uint64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
