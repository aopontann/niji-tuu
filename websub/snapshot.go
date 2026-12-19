package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"
)

type Snapshot struct {
	SchemaVersion int       `json:"schemaVersion"`
	GeneratedAt   time.Time `json:"generatedAt"`
	Videos        []Video   `json:"videos"`
}

// Decode the exact bytes being read or published. Go's default struct decoder
// accepts missing keys and even null for non-nullable strings.
func decodeSnapshot(data []byte) (Snapshot, error) {
	var doc Snapshot
	if !utf8.Valid(data) {
		return doc, errors.New("snapshot is not UTF-8")
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return doc, err
	}
	if err := json.Unmarshal(root["schemaVersion"], &doc.SchemaVersion); err != nil || doc.SchemaVersion != 1 {
		return doc, errors.New("invalid schemaVersion")
	}
	if err := json.Unmarshal(root["generatedAt"], &doc.GeneratedAt); err != nil || doc.GeneratedAt.IsZero() || doc.GeneratedAt.Location() != time.UTC {
		return doc, errors.New("invalid generatedAt")
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(root["videos"], &rows); err != nil || rows == nil {
		return doc, errors.New("invalid videos array")
	}
	doc.Videos = make([]Video, len(rows))
	seen := make(map[string]bool, len(rows))
	for i, row := range rows {
		v := &doc.Videos[i]
		if err := decodeVideo(row, v); err != nil {
			return doc, fmt.Errorf("videos[%d]: %w", i, err)
		}
		if seen[v.ID] || !ShouldKeep(*v, doc.GeneratedAt) {
			return doc, fmt.Errorf("duplicate or ineligible video %q", v.ID)
		}
		seen[v.ID] = true
	}
	return doc, nil
}

func decodeVideo(row []byte, v *Video) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(row, &fields); err != nil {
		return err
	}
	for _, key := range []string{"videoId", "channelId", "channelName", "title", "description", "status", "tags"} {
		if fields[key] == nil || bytes.Equal(fields[key], []byte("null")) {
			return fmt.Errorf("missing or null %s", key)
		}
	}
	for _, key := range []string{"publishedAt", "scheduledStartAt", "actualStartAt", "actualEndAt", "durationSeconds", "viewCount", "concurrentViewers"} {
		if fields[key] == nil {
			return fmt.Errorf("missing %s", key)
		}
	}
	var tags []*string
	if err := json.Unmarshal(fields["tags"], &tags); err != nil {
		return err
	}
	for _, tag := range tags {
		if tag == nil {
			return errors.New("null tag")
		}
	}
	if err := json.Unmarshal(row, v); err != nil {
		return err
	}
	if v.ID == "" || v.ChannelID == "" {
		return errors.New("empty ID")
	}
	for _, t := range []*time.Time{v.PublishedAt, v.ScheduledStartTime, v.ActualStartTime, v.ActualEndTime} {
		if t != nil && (t.IsZero() || t.Location() != time.UTC) {
			return errors.New("invalid UTC timestamp")
		}
	}
	if v.DurationSeconds != nil && (*v.DurationSeconds <= 0 || v.Status == StatusLive || v.Status == StatusUpcoming) {
		return errors.New("invalid duration")
	}
	if v.Status == StatusUpcoming && v.ViewCount != nil || v.Status != StatusLive && v.ConcurrentViewers != nil {
		return errors.New("invalid metrics for status")
	}
	return nil
}
