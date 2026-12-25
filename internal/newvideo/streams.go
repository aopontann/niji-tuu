package newvideo

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"google.golang.org/api/youtube/v3"
)

type Stream struct {
	ID                 string     `db:"id"`
	ChannelID          string     `db:"channel_id"`
	Title              string     `db:"title"`
	Status             string     `db:"status"`
	PublishedAt        *time.Time `db:"published_at"`
	ScheduledStartTime *time.Time `db:"scheduled_start_time"`
	ActualStartTime    *time.Time `db:"actual_start_time"`
	ActualEndTime      *time.Time `db:"actual_end_time"`
	DurationSeconds    *int64     `db:"duration_seconds"`
	ViewCount          *uint64    `db:"view_count"`
	ConcurrentViewers  *uint64    `db:"concurrent_viewers"`
}

func UpsertStreams(tx *sqlx.Tx, videos []Video) error {
	const query = `INSERT INTO streams
  (id, channel_id, title, status, published_at, scheduled_start_time, actual_start_time,
   actual_end_time, duration_seconds, view_count, concurrent_viewers)
  VALUES (:id, :channel_id, :title, :status, :published_at, :scheduled_start_time, :actual_start_time,
   :actual_end_time, :duration_seconds, :view_count, :concurrent_viewers)
  ON DUPLICATE KEY UPDATE
   channel_id = VALUES(channel_id), title = VALUES(title), status = VALUES(status),
   published_at = VALUES(published_at), scheduled_start_time = VALUES(scheduled_start_time),
   actual_start_time = VALUES(actual_start_time), actual_end_time = VALUES(actual_end_time),
   duration_seconds = VALUES(duration_seconds), view_count = VALUES(view_count),
   concurrent_viewers = VALUES(concurrent_viewers)`
	for batch := range slices.Chunk(videos, 500) {
		rows, err := publicStreams(batch)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			continue
		}
		if _, err := tx.NamedExec(query, rows); err != nil {
			return err
		}
	}
	return nil
}

func publicStreams(videos []Video) ([]Stream, error) {
	rows := make([]Stream, 0, len(videos))
	for _, video := range videos {
		switch video.Status.PrivacyStatus {
		case "":
			return nil, fmt.Errorf("YouTube videos.list: missing privacyStatus for %s", video.ID)
		case "public":
			rows = append(rows, toStream(video))
		}
	}
	return rows, nil
}

// websub/model.go の ClassifyAndFilter と同じ分類を使う。
func toStream(v Video) Stream {
	snippet := &v.Snippet
	s := Stream{
		ID:          v.ID,
		ChannelID:   snippet.ChannelId,
		Title:       snippet.Title,
		PublishedAt: streamTime(snippet.PublishedAt),
	}
	live := v.LiveStreamingDetails
	if live != nil {
		s.ScheduledStartTime = streamTime(live.ScheduledStartTime)
		s.ActualStartTime = streamTime(live.ActualStartTime)
		s.ActualEndTime = streamTime(live.ActualEndTime)
	}
	if snippet.LiveBroadcastContent == "upcoming" {
		s.Status = "upcoming"
		return s
	}
	s.ViewCount = v.Statistics.ViewCount
	if snippet.LiveBroadcastContent == "live" {
		s.Status = "live"
		if live != nil {
			s.ConcurrentViewers = live.ConcurrentViewers
		}
		return s
	}

	duration := parseDuration(v.ContentDetails.Duration)
	if duration > 0 {
		seconds := int64(duration / time.Second)
		s.DurationSeconds = &seconds
	}
	switch {
	case live != nil:
		s.Status = "ended"
	case duration > 0 && (duration <= time.Minute || duration <= 3*time.Minute && hasShortsTag(snippet)):
		s.Status = "short"
	default:
		s.Status = "video"
	}
	return s
}

func hasShortsTag(snippet *youtube.VideoSnippet) bool {
	return shortsTagRe.MatchString(snippet.Title) || shortsTagRe.MatchString(snippet.Description) ||
		slices.ContainsFunc(snippet.Tags, shortsTagRe.MatchString)
}

func streamTime(raw string) *time.Time {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil || t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

var (
	isoDurationRe = regexp.MustCompile(`^P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)
	shortsTagRe   = regexp.MustCompile(`(?i)#shorts?(?:[^a-zA-Z0-9_]|$)`)
)

func parseDuration(raw string) time.Duration {
	parts := isoDurationRe.FindStringSubmatch(raw)
	if parts == nil || strings.HasSuffix(raw, "T") {
		return 0
	}

	units := [...]time.Duration{7 * 24 * time.Hour, 24 * time.Hour, time.Hour, time.Minute, time.Second}
	var total time.Duration
	for i, unit := range units {
		part := parts[i+1]
		if part == "" {
			continue
		}
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n > int64((math.MaxInt64-total)/unit) {
			return 0
		}
		total += time.Duration(n) * unit
	}
	return total
}
