package main

import (
	"bytes"
	_ "embed"
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

//go:embed channels.csv
var embeddedChannelsCSV []byte

type Channel struct {
	ID      string
	Name    string
	Enabled bool
}

func loadChannels(path string) (map[string]Channel, error) {
	if path == "" {
		return parseChannels(bytes.NewReader(embeddedChannelsCSV))
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open channels csv: %w", err)
	}
	defer file.Close()
	return parseChannels(file)
}

func parseChannels(input io.Reader) (map[string]Channel, error) {
	reader := csv.NewReader(input)
	reader.TrimLeadingSpace = true
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("read channels csv header: %w", err)
	}
	if len(header) > 0 {
		header[0] = strings.TrimPrefix(header[0], "\ufeff")
	}
	if len(header) != 3 || header[0] != "channel_id" || header[1] != "name" || header[2] != "enabled" {
		return nil, fmt.Errorf("channels csv header must be channel_id,name,enabled")
	}

	channels := map[string]Channel{}
	for line := 2; ; line++ {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read channels csv line %d: %w", line, err)
		}
		if len(record) != 3 {
			return nil, fmt.Errorf("channels csv line %d must have 3 columns", line)
		}
		id := strings.TrimSpace(record[0])
		if !validChannelID(id) {
			return nil, fmt.Errorf("channels csv line %d has invalid channel_id %q", line, id)
		}
		if _, exists := channels[id]; exists {
			return nil, fmt.Errorf("channels csv line %d duplicates channel_id %q", line, id)
		}
		enabled, err := strconv.ParseBool(strings.TrimSpace(record[2]))
		if err != nil {
			return nil, fmt.Errorf("channels csv line %d has invalid enabled value: %w", line, err)
		}
		channels[id] = Channel{
			ID:      id,
			Name:    strings.TrimSpace(record[1]),
			Enabled: enabled,
		}
	}
	return channels, nil
}

func validChannelID(id string) bool {
	return strings.HasPrefix(id, "UC") && len(id) == 24
}

func channelEnabledByID(channels map[string]Channel) map[string]bool {
	enabled := make(map[string]bool, len(channels))
	for id, channel := range channels {
		enabled[id] = channel.Enabled
	}
	return enabled
}
