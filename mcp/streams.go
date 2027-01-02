package main

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/singleflight"
)

const maxSinceMinutes = 1440

type listInput struct {
	Status       string  `json:"status"`
	Since        *string `json:"since,omitempty"`
	SinceMinutes *int    `json:"since_minutes,omitempty"`
}

type stream struct {
	ID                 string     `json:"id"`
	Title              string     `json:"title"`
	Status             string     `json:"status"`
	CreatedAt          time.Time  `json:"created_at"`
	PublishedAt        *time.Time `json:"published_at,omitempty"`
	ScheduledStartTime *time.Time `json:"scheduled_start_time,omitempty"`
	ActualStartTime    *time.Time `json:"actual_start_time,omitempty"`
	ActualEndTime      *time.Time `json:"actual_end_time,omitempty"`
	DurationSeconds    *uint64    `json:"duration_seconds,omitempty"`
	ViewCount          *uint64    `json:"view_count,omitempty"`
	ConcurrentViewers  *uint64    `json:"concurrent_viewers,omitempty"`
	URL                string     `json:"url"`
	ChannelID          string     `json:"channel_id"`
	ChannelName        *string    `json:"channel_name,omitempty"`
}

type listOutput struct {
	FetchedAt time.Time `json:"fetched_at"`
	Count     int       `json:"count"`
	Streams   []stream  `json:"streams"`
}

func streamsQuery(now time.Time) (string, []any) {
	query := `SELECT s.id, s.title, s.status, s.created_at, s.published_at, s.scheduled_start_time,
       s.actual_start_time, s.actual_end_time, s.duration_seconds, s.view_count,
       s.concurrent_viewers, s.channel_id, v.name
FROM streams s LEFT JOIN vtubers v ON v.id = s.channel_id
WHERE (
    s.status = 'live'
    OR (s.status = 'upcoming' AND s.scheduled_start_time BETWEEN ? AND ?)
    OR (s.status = 'ended' AND COALESCE(s.actual_end_time, s.actual_start_time, s.published_at) >= ?)
    OR (s.status IN ('video', 'short') AND s.published_at >= ?)
)`
	cutoff := now.Add(-24 * time.Hour)
	return query, []any{cutoff, now.Add(30 * 24 * time.Hour), cutoff, cutoff}
}

var jst = time.FixedZone("JST", 9*60*60)

func inJST(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	local := t.In(jst)
	return &local
}

func (v stream) referenceTime() time.Time {
	switch {
	case v.Status == "upcoming":
		return *v.ScheduledStartTime
	case v.Status == "ended" && v.ActualEndTime != nil:
		return *v.ActualEndTime
	case (v.Status == "ended" || v.Status == "live") && v.ActualStartTime != nil:
		return *v.ActualStartTime
	case v.PublishedAt != nil:
		return *v.PublishedAt
	default:
		return time.Time{}
	}
}

type snapshot struct {
	fetchedAt time.Time
	byStatus  map[string][]stream
	all       []stream // list-new-streams only, newest registrations first
}

func newSnapshot(rows []stream, fetchedAt time.Time) snapshot {
	byStatus := map[string][]stream{
		"live": {}, "upcoming": {}, "ended": {}, "video": {}, "short": {},
	}
	for _, v := range rows {
		byStatus[v.Status] = append(byStatus[v.Status], v)
	}
	for status, streams := range byStatus {
		slices.SortFunc(streams, func(a, b stream) int {
			order := a.referenceTime().Compare(b.referenceTime())
			if order == 0 {
				return cmp.Compare(a.ID, b.ID)
			}
			if status == "upcoming" {
				return order
			}
			return -order
		})
		urlPrefix := "https://www.youtube.com/watch?v="
		if status == "short" {
			urlPrefix = "https://www.youtube.com/shorts/"
		}
		for i := range streams {
			v := &streams[i]
			v.URL = urlPrefix + v.ID
			v.CreatedAt = v.CreatedAt.In(jst)
			if status == "video" || status == "short" {
				v.PublishedAt = inJST(v.PublishedAt)
			} else {
				v.PublishedAt = nil
			}
			v.ScheduledStartTime = inJST(v.ScheduledStartTime)
			v.ActualStartTime = inJST(v.ActualStartTime)
			v.ActualEndTime = inJST(v.ActualEndTime)
		}
	}
	return snapshot{fetchedAt: fetchedAt.In(jst), byStatus: byStatus}
}

type streamCache struct {
	fetch     func(context.Context) ([]stream, error)
	group     singleflight.Group
	snapshot  snapshot
	expiresAt time.Time
}

func (c *streamCache) listStreams(ctx context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, listOutput, error) {
	var cutoff time.Time
	if input.Since != nil {
		if input.SinceMinutes != nil {
			return nil, listOutput{}, errors.New("since と since_minutes は同時に指定できません")
		}
		parsed, err := time.Parse(time.RFC3339Nano, *input.Since)
		if err != nil {
			return nil, listOutput{}, errors.New("since は RFC 3339 形式の日時で指定してください")
		}
		cutoff = parsed
	}
	if minutes := input.SinceMinutes; minutes != nil && (*minutes < 1 || *minutes > maxSinceMinutes) {
		return nil, listOutput{}, errors.New("since_minutes は 1〜1440 の整数で指定してください")
	}

	// All cache reads and writes run under the same singleflight key.
	result, err, _ := c.group.Do("list-streams", func() (any, error) {
		if time.Now().Before(c.expiresAt) {
			return c.snapshot, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		fetchedAt := time.Now()
		streams, err := c.fetch(ctx)
		if err != nil {
			log.Printf("list-streams: %v", err)
			return nil, errors.New("配信・動画の取得に失敗しました")
		}
		c.snapshot = newSnapshot(streams, fetchedAt)
		c.expiresAt = time.Now().Add(5 * time.Minute)
		return c.snapshot, nil
	})
	if err != nil {
		return nil, listOutput{}, err
	}
	snap := result.(snapshot)
	streams := snap.byStatus[input.Status]
	if input.SinceMinutes != nil {
		cutoff = snap.fetchedAt.Add(-time.Duration(*input.SinceMinutes) * time.Minute)
	}
	if input.Since != nil || input.SinceMinutes != nil {
		// MySQL DATETIME stores whole seconds. Include the entire boundary second.
		cutoff = cutoff.Truncate(time.Second)
		filtered := make([]stream, 0, len(streams))
		for _, v := range streams {
			if !v.CreatedAt.Before(cutoff) {
				filtered = append(filtered, v)
			}
		}
		streams = filtered
	}
	return nil, listOutput{FetchedAt: snap.fetchedAt, Count: len(streams), Streams: streams}, nil
}

type streamStore struct{ db *sql.DB }

func (s streamStore) fetch(ctx context.Context) ([]stream, error) {
	query, args := streamsQuery(time.Now().UTC())
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	streams := []stream{}
	for rows.Next() {
		var v stream
		if err := rows.Scan(&v.ID, &v.Title, &v.Status, &v.CreatedAt, &v.PublishedAt, &v.ScheduledStartTime,
			&v.ActualStartTime, &v.ActualEndTime, &v.DurationSeconds, &v.ViewCount,
			&v.ConcurrentViewers, &v.ChannelID, &v.ChannelName); err != nil {
			return nil, err
		}
		streams = append(streams, v)
	}
	return streams, rows.Err()
}

type newStreamsInput struct {
	SinceMinutes int `json:"since_minutes"`
}

func newStreamsQuery() string {
	return `SELECT s.id, s.title, s.status, s.created_at, s.published_at, s.scheduled_start_time,
       s.actual_start_time, s.actual_end_time, s.duration_seconds, s.view_count,
       s.concurrent_viewers, s.channel_id, v.name
FROM streams s LEFT JOIN vtubers v ON v.id = s.channel_id`
}

type newStreamStore struct{ db *sql.DB }

func (s newStreamStore) fetch(ctx context.Context) ([]stream, error) {
	rows, err := s.db.QueryContext(ctx, newStreamsQuery())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	streams := []stream{}
	for rows.Next() {
		var v stream
		if err := rows.Scan(&v.ID, &v.Title, &v.Status, &v.CreatedAt, &v.PublishedAt, &v.ScheduledStartTime,
			&v.ActualStartTime, &v.ActualEndTime, &v.DurationSeconds, &v.ViewCount,
			&v.ConcurrentViewers, &v.ChannelID, &v.ChannelName); err != nil {
			return nil, err
		}
		streams = append(streams, v)
	}
	return streams, rows.Err()
}

func newRegistrationSnapshot(rows []stream, fetchedAt time.Time) snapshot {
	// An upcoming stream may have no scheduled time outside the list-streams window.
	all := make([]stream, len(rows))
	for i, v := range rows {
		v.URL = "https://www.youtube.com/watch?v=" + v.ID
		if v.Status == "short" {
			v.URL = "https://www.youtube.com/shorts/" + v.ID
		}
		v.CreatedAt = v.CreatedAt.In(jst)
		if v.Status == "video" || v.Status == "short" {
			v.PublishedAt = inJST(v.PublishedAt)
		} else {
			v.PublishedAt = nil
		}
		v.ScheduledStartTime = inJST(v.ScheduledStartTime)
		v.ActualStartTime = inJST(v.ActualStartTime)
		v.ActualEndTime = inJST(v.ActualEndTime)
		all[i] = v
	}
	slices.SortFunc(all, func(a, b stream) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return snapshot{fetchedAt: fetchedAt.In(jst), all: all}
}

func (c *streamCache) listNewStreams(ctx context.Context, _ *mcp.CallToolRequest, input newStreamsInput) (*mcp.CallToolResult, listOutput, error) {
	if input.SinceMinutes < 1 || input.SinceMinutes > maxSinceMinutes {
		return nil, listOutput{}, errors.New("since_minutes は 1〜1440 の整数で指定してください")
	}
	result, err, _ := c.group.Do("list-new-streams", func() (any, error) {
		if time.Now().Before(c.expiresAt) {
			return c.snapshot, nil
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		fetchedAt := time.Now()
		streams, err := c.fetch(ctx)
		if err != nil {
			log.Printf("list-new-streams: %v", err)
			return nil, errors.New("配信・動画の取得に失敗しました")
		}
		c.snapshot = newRegistrationSnapshot(streams, fetchedAt)
		c.expiresAt = time.Now().Add(5 * time.Minute)
		return c.snapshot, nil
	})
	if err != nil {
		return nil, listOutput{}, err
	}
	snap := result.(snapshot)
	cutoff := snap.fetchedAt.Add(-time.Duration(input.SinceMinutes) * time.Minute).Truncate(time.Second)
	count := sort.Search(len(snap.all), func(i int) bool {
		return snap.all[i].CreatedAt.Before(cutoff)
	})
	return nil, listOutput{FetchedAt: snap.fetchedAt, Count: count, Streams: snap.all[:count]}, nil
}
