package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

type StreamStore interface {
	Sync(ctx context.Context, videos []Video, unavailable []string) error
}

type mysqlStreamStore struct {
	db *sql.DB
}

func openStreamDB(dsn, host string) (*sql.DB, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	cfg.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	cfg.AllowFallbackToPlaintext = false
	cfg.Loc = time.UTC
	if cfg.Params == nil {
		cfg.Params = make(map[string]string)
	}
	cfg.Params["time_zone"] = "'+00:00'"
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

const streamBatchSize = 500

func (s mysqlStreamStore) Sync(ctx context.Context, videos []Video, unavailable []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for batch := range slices.Chunk(videos, streamBatchSize) {
		args := make([]any, 0, len(batch)*11)
		for _, v := range batch {
			args = append(args, v.ID, v.ChannelID, v.Title, v.Status, v.PublishedAt,
				v.ScheduledStartTime, v.ActualStartTime, v.ActualEndTime,
				v.DurationSeconds, v.ViewCount, v.ConcurrentViewers)
		}
		const row = "(?,?,?,?,?,?,?,?,?,?,?)"
		query := `INSERT INTO streams
			(id, channel_id, title, status, published_at, scheduled_start_time, actual_start_time,
			 actual_end_time, duration_seconds, view_count, concurrent_viewers)
			VALUES ` + row + strings.Repeat(","+row, len(batch)-1) + `
			ON DUPLICATE KEY UPDATE
				channel_id = VALUES(channel_id), title = VALUES(title), status = VALUES(status),
				published_at = VALUES(published_at), scheduled_start_time = VALUES(scheduled_start_time),
				actual_start_time = VALUES(actual_start_time), actual_end_time = VALUES(actual_end_time),
				duration_seconds = VALUES(duration_seconds), view_count = VALUES(view_count),
				concurrent_viewers = VALUES(concurrent_viewers)`
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	for batch := range slices.Chunk(unavailable, streamBatchSize) {
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		query := "DELETE FROM streams WHERE id IN (?" + strings.Repeat(",?", len(batch)-1) + ")"
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
