package main

import (
	"bytes"
	_ "embed"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strings"
)

//go:embed channels.csv
var embeddedChannelsCSV []byte

// LoadChannels reads subscribed channels from path, or from the embedded channels.csv when path is empty.
func LoadChannels(path string) ([]Channel, map[string]Channel, error) {
	if path == "" {
		return ParseChannels(bytes.NewReader(embeddedChannelsCSV), "embedded:channels.csv")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open channels csv %q: %w", path, err)
	}
	defer f.Close()
	return ParseChannels(f, path)
}

// ParseChannels reads subscribed channels from a UTF-8 CSV reader with header "channel_id,name".
func ParseChannels(src io.Reader, source string) ([]Channel, map[string]Channel, error) {
	r := csv.NewReader(src)
	r.FieldsPerRecord = -1

	header, err := r.Read()
	if err != nil {
		if err == io.EOF {
			return nil, nil, fmt.Errorf("channels csv %q is empty: missing header channel_id,name", source)
		}
		return nil, nil, fmt.Errorf("read channels csv header: %w", err)
	}
	if len(header) < 2 {
		return nil, nil, fmt.Errorf("invalid channels csv header: expected channel_id,name")
	}
	col0 := strings.TrimSpace(strings.TrimPrefix(header[0], "\uFEFF"))
	col1 := strings.TrimSpace(header[1])
	if col0 != "channel_id" || col1 != "name" {
		return nil, nil, fmt.Errorf("invalid channels csv header %q,%q: expected channel_id,name", col0, col1)
	}

	var channels []Channel
	byID := make(map[string]Channel)
	lineNum := 1
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read channels csv line %d: %w", lineNum+1, err)
		}
		lineNum++

		if isBlankRecord(rec) {
			continue
		}

		id := strings.TrimSpace(rec[0])
		if id == "" {
			return nil, nil, fmt.Errorf("channels csv line %d: empty channel_id", lineNum)
		}
		var name string
		if len(rec) > 1 {
			name = strings.TrimSpace(rec[1])
		}
		if _, exists := byID[id]; exists {
			return nil, nil, fmt.Errorf("channels csv line %d: duplicate channel_id %q", lineNum, id)
		}

		ch := Channel{ID: id, Name: name}
		channels = append(channels, ch)
		byID[id] = ch
	}

	return channels, byID, nil
}

func isBlankRecord(rec []string) bool {
	for _, field := range rec {
		if strings.TrimSpace(field) != "" {
			return false
		}
	}
	return true
}
