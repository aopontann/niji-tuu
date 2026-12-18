package main

import "testing"

func TestLoadEmbeddedChannelsCSV(t *testing.T) {
	channels, err := loadChannels("")
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 0 {
		t.Fatalf("embedded channels length = %d, want 0", len(channels))
	}
}
