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

// Both YouTube and stored snapshots must reject null elements. Decoding
// directly into []string silently turns them into empty strings.
type tagList []string

func (tags *tagList) UnmarshalJSON(data []byte) error {
	var values []*string
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if values == nil {
		return errors.New("expected tags array")
	}
	result := make(tagList, len(values))
	for i, value := range values {
		if value == nil {
			return errors.New("null tag")
		}
		result[i] = *value
	}
	*tags = result
	return nil
}

func decodeVideo(row []byte, v *Video) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(row, &fields); err != nil {
		return err
	}
	// Decode exact keys individually. Struct decoding also accepts case
	// variants, which would let unknown keys overwrite required fields.
	var tags tagList
	for _, field := range []struct {
		key      string
		dst      any
		nullable bool
	}{
		{"videoId", &v.ID, false},
		{"channelId", &v.ChannelID, false},
		{"channelName", &v.ChannelName, false},
		{"title", &v.Title, false},
		{"description", &v.Description, false},
		{"status", &v.Status, false},
		{"tags", &tags, false},
		{"publishedAt", &v.PublishedAt, true},
		{"scheduledStartAt", &v.ScheduledStartTime, true},
		{"actualStartAt", &v.ActualStartTime, true},
		{"actualEndAt", &v.ActualEndTime, true},
		{"durationSeconds", &v.DurationSeconds, true},
		{"viewCount", &v.ViewCount, true},
		{"concurrentViewers", &v.ConcurrentViewers, true},
	} {
		raw, ok := fields[field.key]
		if !ok || (!field.nullable && bytes.Equal(raw, []byte("null"))) {
			return fmt.Errorf("missing or null %s", field.key)
		}
		if err := json.Unmarshal(raw, field.dst); err != nil {
			return fmt.Errorf("%s: %w", field.key, err)
		}
	}
	v.Tags = tags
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
