package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestFileStoreReadMissingReturnsEmptyValidRSS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "rss.xml")
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	store := NewFileStore(path, FeedMeta{Title: "Local"}, func() time.Time { return now })

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != 0 {
		t.Fatalf("expected 0 videos, got %d", len(videos))
	}
}

func TestFileStoreConcurrentUpdatesNoLostWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "rss.xml")
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	store := NewFileStore(path, FeedMeta{Title: "Concurrent"}, func() time.Time { return now })

	const writers = 25
	var wg sync.WaitGroup
	errCh := make(chan error, writers)

	for i := range writers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			vid := fmt.Sprintf("vid-%02d", idx)
			err := store.Update(context.Background(), func(current []Video) ([]Video, bool, error) {
				next := append([]Video(nil), current...)
				next = append(next, Video{
					ID:          vid,
					ChannelID:   "UCtest",
					ChannelName: "Test",
					Title:       "Video " + vid,
					Status:      StatusVideo,
					PublishedAt: now.Add(-time.Duration(idx) * time.Minute),
					URL:         "https://www.youtube.com/watch?v=" + vid,
				})
				SortVideos(next)
				return next, true, nil
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent update failed: %v", err)
	}

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read after concurrent updates failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != writers {
		t.Fatalf("got %d videos, want %d (lost writes detected)", len(videos), writers)
	}

	seen := make(map[string]bool, writers)
	for _, v := range videos {
		seen[v.ID] = true
	}
	for i := range writers {
		id := fmt.Sprintf("vid-%02d", i)
		if !seen[id] {
			t.Errorf("missing video %q after concurrent updates", id)
		}
	}
}
