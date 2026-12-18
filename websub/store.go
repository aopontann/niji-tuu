package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"sync"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

const gcsUpdateMaxRetries = 6

type StateStore interface {
	Read(ctx context.Context) (State, error)
	Update(ctx context.Context, mutate func(*State) error) error
}

type GCSStateStore struct {
	client *storage.Client
	bucket string
	object string
	mu     sync.Mutex
}

func NewGCSStateStore(client *storage.Client, bucket, object string) *GCSStateStore {
	return &GCSStateStore{
		client: client,
		bucket: bucket,
		object: object,
	}
}

func (s *GCSStateStore) objectHandle() *storage.ObjectHandle {
	return s.client.Bucket(s.bucket).Object(s.object)
}

func (s *GCSStateStore) Read(ctx context.Context) (State, error) {
	state, _, err := s.readWithGeneration(ctx)
	return state, err
}

func (s *GCSStateStore) readWithGeneration(ctx context.Context) (State, int64, error) {
	obj := s.objectHandle()
	attrs, err := obj.Attrs(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) || googleAPIStatusCode(err) == 404 {
			return emptyState(), 0, nil
		}
		return State{}, 0, fmt.Errorf("read state object metadata: %w", err)
	}

	reader, err := obj.If(storage.Conditions{GenerationMatch: attrs.Generation}).NewReader(ctx)
	if err != nil {
		return State{}, 0, fmt.Errorf("open state object: %w", err)
	}
	body, readErr := io.ReadAll(reader)
	closeErr := reader.Close()
	if readErr != nil {
		return State{}, 0, fmt.Errorf("read state object: %w", readErr)
	}
	if closeErr != nil {
		return State{}, 0, fmt.Errorf("close state object reader: %w", closeErr)
	}
	var state State
	if err := json.Unmarshal(body, &state); err != nil {
		return State{}, 0, fmt.Errorf("parse state object: %w", err)
	}
	if state.SchemaVersion != stateSchemaVersion {
		return State{}, 0, fmt.Errorf("unsupported state schema version %d", state.SchemaVersion)
	}
	if state.Videos == nil {
		state.Videos = map[string]Video{}
	}
	return state, attrs.Generation, nil
}

func (s *GCSStateStore) Update(ctx context.Context, mutate func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var lastErr error
	for attempt := 0; attempt < gcsUpdateMaxRetries; attempt++ {
		state, generation, err := s.readWithGeneration(ctx)
		if err != nil {
			if googleAPIStatusCode(err) == 412 || errors.Is(err, storage.ErrObjectNotExist) {
				lastErr = err
				if err := sleepBeforeRetry(ctx, attempt); err != nil {
					return err
				}
				continue
			}
			return err
		}

		if err := mutate(&state); err != nil {
			return err
		}
		state.SchemaVersion = stateSchemaVersion
		state.UpdatedAt = time.Now().UTC()

		body, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			return fmt.Errorf("encode state object: %w", err)
		}
		body = append(body, '\n')

		obj := s.objectHandle()
		var writer *storage.Writer
		if generation == 0 {
			writer = obj.If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
		} else {
			writer = obj.If(storage.Conditions{GenerationMatch: generation}).NewWriter(ctx)
		}
		writer.ContentType = "application/json; charset=utf-8"
		writer.CacheControl = "no-store"

		_, writeErr := writer.Write(body)
		closeErr := writer.Close()
		if writeErr == nil && closeErr == nil {
			return nil
		}
		if writeErr != nil {
			lastErr = writeErr
		} else {
			lastErr = closeErr
		}
		if googleAPIStatusCode(lastErr) != 412 {
			return fmt.Errorf("write state object: %w", lastErr)
		}
		if err := sleepBeforeRetry(ctx, attempt); err != nil {
			return err
		}
	}

	return fmt.Errorf("update state object after %d attempts: %w", gcsUpdateMaxRetries, lastErr)
}

func sleepBeforeRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(attempt+1)*100*time.Millisecond + time.Duration(rand.Int64N(100))*time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func googleAPIStatusCode(err error) int {
	var googleErr *googleapi.Error
	if errors.As(err, &googleErr) {
		return googleErr.Code
	}
	return 0
}
