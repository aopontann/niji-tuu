package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTempCSV(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "channels.csv")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp csv: %v", err)
	}
	return p
}

func TestLoadChannelsValidAndBlankLines(t *testing.T) {
	csvData := "\uFEFFchannel_id,name\n\n UC111 , チャンネル1 \n   ,   \nUC222,チャンネル2\n"
	path := writeTempCSV(t, csvData)

	list, byID, err := LoadChannels(path)
	if err != nil {
		t.Fatalf("LoadChannels failed: %v", err)
	}
	if len(list) != 2 || len(byID) != 2 {
		t.Fatalf("got %d list / %d map, want 2", len(list), len(byID))
	}
	if list[0].ID != "UC111" || list[0].Name != "チャンネル1" {
		t.Fatalf("list[0] = %+v", list[0])
	}
	if byID["UC222"].Name != "チャンネル2" {
		t.Fatalf("byID[UC222] = %+v", byID["UC222"])
	}
}

func TestLoadChannelsHeaderOnly(t *testing.T) {
	path := writeTempCSV(t, "channel_id,name\n")
	list, byID, err := LoadChannels(path)
	if err != nil {
		t.Fatalf("LoadChannels header-only failed: %v", err)
	}
	if len(list) != 0 || len(byID) != 0 {
		t.Fatalf("expected empty channels, got %d", len(list))
	}
}

func TestLoadChannelsEmbeddedDefault(t *testing.T) {
	list, byID, err := LoadChannels("")
	if err != nil {
		t.Fatalf("LoadChannels embedded failed: %v", err)
	}
	if len(list) != len(byID) {
		t.Fatalf("list/map length mismatch: %d vs %d", len(list), len(byID))
	}
}

func TestLoadChannelsErrors(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{name: "empty file", data: ""},
		{name: "missing header", data: "UC111,Ch1\n"},
		{name: "empty channel_id", data: "channel_id,name\n,NoID\n"},
		{name: "duplicate channel_id", data: "channel_id,name\nUC111,Ch1\nUC111,Ch1Dup\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempCSV(t, tc.data)
			if _, _, err := LoadChannels(path); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
