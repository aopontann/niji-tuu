package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listInput struct {
	Status    string `json:"status,omitempty" jsonschema:"live / upcoming / ended / video / short のいずれか"`
	ChannelID string `json:"channel_id,omitempty" jsonschema:"YouTube チャンネル ID"`
	Limit     int    `json:"limit,omitempty" jsonschema:"取得件数（省略時20、最大100）"`
}

type stream struct {
	ID                    string     `json:"id"`
	Title                 string     `json:"title"`
	Status                string     `json:"status"`
	PublishedAt           *time.Time `json:"published_at"`
	PublishedAtJST        *time.Time `json:"published_at_jst"`
	ScheduledStartTime    *time.Time `json:"scheduled_start_time"`
	ScheduledStartTimeJST *time.Time `json:"scheduled_start_time_jst"`
	ActualStartTime       *time.Time `json:"actual_start_time"`
	ActualStartTimeJST    *time.Time `json:"actual_start_time_jst"`
	ActualEndTime         *time.Time `json:"actual_end_time"`
	ActualEndTimeJST      *time.Time `json:"actual_end_time_jst"`
	DurationSeconds       *uint64    `json:"duration_seconds"`
	ViewCount             *uint64    `json:"view_count"`
	ConcurrentViewers     *uint64    `json:"concurrent_viewers"`
	URL                   string     `json:"url"`
	ChannelID             string     `json:"channel_id"`
	ChannelName           *string    `json:"channel_name"`
}

type listOutput struct {
	Streams []stream `json:"streams"`
	Count   int      `json:"count"`
}

// Match websub.ShouldKeep and archiveReferenceTime. Scheduled time only
// participates in archive ordering, never in archive retention.
func streamsQuery(in listInput, now time.Time) (string, []any, error) {
	query := `SELECT s.id, s.title, s.status, s.published_at, s.scheduled_start_time,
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
	args := []any{cutoff, now.Add(30 * 24 * time.Hour), cutoff, cutoff}
	switch in.Status {
	case "":
	case "live", "upcoming", "ended", "video", "short":
		query += " AND s.status = ?"
		args = append(args, in.Status)
	default:
		return "", nil, errors.New("status は live / upcoming / ended / video / short のいずれかを指定してください")
	}
	if in.ChannelID != "" {
		query += " AND s.channel_id = ?"
		args = append(args, in.ChannelID)
	}
	if in.Limit <= 0 {
		in.Limit = 20
	}
	query += `
ORDER BY COALESCE(s.actual_end_time, s.actual_start_time, s.scheduled_start_time, s.published_at) DESC, s.id
LIMIT ?`
	return query, append(args, min(in.Limit, 100)), nil
}

var jst = time.FixedZone("JST", 9*60*60)

func inJST(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	local := t.In(jst)
	return &local
}

type streamStore struct{ db *sql.DB }

func (s streamStore) listStreams(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, listOutput, error) {
	query, args, err := streamsQuery(in, time.Now().UTC())
	if err != nil {
		return nil, listOutput{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	streams, err := s.fetch(ctx, query, args...)
	if err != nil {
		log.Printf("list-streams: %v", err)
		return nil, listOutput{}, errors.New("配信・動画の取得に失敗しました")
	}
	return nil, listOutput{Streams: streams, Count: len(streams)}, nil
}

func (s streamStore) fetch(ctx context.Context, query string, args ...any) ([]stream, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	streams := []stream{}
	for rows.Next() {
		var v stream
		if err := rows.Scan(&v.ID, &v.Title, &v.Status, &v.PublishedAt, &v.ScheduledStartTime,
			&v.ActualStartTime, &v.ActualEndTime, &v.DurationSeconds, &v.ViewCount,
			&v.ConcurrentViewers, &v.ChannelID, &v.ChannelName); err != nil {
			return nil, err
		}
		v.URL = "https://www.youtube.com/watch?v=" + v.ID
		v.PublishedAtJST = inJST(v.PublishedAt)
		v.ScheduledStartTimeJST = inJST(v.ScheduledStartTime)
		v.ActualStartTimeJST = inJST(v.ActualStartTime)
		v.ActualEndTimeJST = inJST(v.ActualEndTime)
		streams = append(streams, v)
	}
	return streams, rows.Err()
}
