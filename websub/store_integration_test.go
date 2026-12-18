package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"golang.org/x/sync/errgroup"
)

func TestGCSStateStoreConcurrentUpdates(t *testing.T) {
	if os.Getenv("STORAGE_EMULATOR_HOST") == "" {
		t.Skip("STORAGE_EMULATOR_HOST is not set")
	}

	ctx := context.Background()
	client, err := storage.NewClient(ctx, storage.WithJSONReads())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	bucket := fmt.Sprintf("websub-test-%d", time.Now().UnixNano())
	if err := client.Bucket(bucket).Create(ctx, "test-project", nil); err != nil {
		t.Fatal(err)
	}
	object := "state.json"
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	const workers = 8
	const updatesPerWorker = 5
	group, ctx := errgroup.WithContext(ctx)
	for worker := 0; worker < workers; worker++ {
		worker := worker
		group.Go(func() error {
			store := NewGCSStateStore(client, bucket, object)
			for update := 0; update < updatesPerWorker; update++ {
				id := fmt.Sprintf("worker-%d-update-%d", worker, update)
				if err := store.Update(ctx, func(state *State) error {
					state.Videos[id] = baseVideo(id, testChannelID(), BroadcastStatusVideo, now.Add(-time.Hour))
					return nil
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		t.Fatal(err)
	}

	store := NewGCSStateStore(client, bucket, object)
	state, err := store.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Videos) != workers*updatesPerWorker {
		t.Fatalf("len(state.Videos) = %d, want %d", len(state.Videos), workers*updatesPerWorker)
	}
}
