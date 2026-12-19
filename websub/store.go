package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

const (
	snapshotContentType  = "application/json; charset=utf-8"
	snapshotCacheControl = "public, max-age=60"
	maxAttempts          = 8
	gcsBaseRetryDelay    = 50 * time.Millisecond
)

var (
	ErrNotFound = errors.New("snapshot not initialized")
	errRetry    = errors.New("retry snapshot operation")
)

type object struct {
	data       []byte
	etag       string
	generation int64
}

type FeedStore interface {
	read(ctx context.Context, ifNoneMatch string) (object, error)
	write(ctx context.Context, previous object, data []byte) error
}

func matchesETag(header, tag string) bool {
	header = strings.TrimSpace(header)
	if header == "*" {
		return true
	}
	// An opaque entity-tag can contain commas. Only a comma following
	// its closing quote separates candidates (RFC 9110, sections 8.8.3 and 13.1.2).
	for header != "" {
		header = strings.TrimPrefix(header, "W/")
		if !strings.HasPrefix(header, `"`) {
			return false
		}
		end := strings.IndexByte(header[1:], '"')
		if end < 0 {
			return false
		}
		candidate := header[:end+2]
		header = strings.TrimSpace(header[end+2:])
		if header != "" && header[0] != ',' {
			return false
		}
		if candidate == tag {
			return true
		}
		header = strings.TrimSpace(strings.TrimPrefix(header, ","))
	}
	return false
}

// All attempts, including uncertain commits, start with fresh metadata.
func retry(ctx context.Context, operation func() error) error {
	var err error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 0 {
			if err := sleepWithBackoff(ctx, attempt-1); err != nil {
				return err
			}
		}
		err = operation()
		if !errors.Is(err, errRetry) {
			return err
		}
		slog.Warn("snapshot retry", "attempt", attempt+1, "error", err)
	}
	return fmt.Errorf("snapshot failed after %d attempts: %w", maxAttempts, err)
}

type mutation func(current Snapshot) (next Snapshot, changed bool, err error)

func updateSnapshot(ctx context.Context, store FeedStore, initialize bool, mutate mutation) error {
	return retry(ctx, func() error {
		previous, err := store.read(ctx, "")
		var current Snapshot
		var migrated bool
		switch {
		case errors.Is(err, ErrNotFound) && initialize:
		// Only a complete backfill can create the initial generation.
		case err != nil:
			return err
		default:
			current, err = decodeStoredSnapshot(previous.data, &migrated)
			if err != nil {
				return fmt.Errorf("invalid stored snapshot: %w", err)
			}
		}
		next, changed, err := mutate(current)
		if err != nil {
			return err
		}
		if !next.GeneratedAt.After(current.GeneratedAt) {
			return fmt.Errorf("%w: clock did not advance", errRetry)
		}
		if !changed && !migrated {
			// A skipped write has no generation precondition. Verify that the
			// snapshot we compared against survived the YouTube fetch.
			latest, err := store.read(ctx, previous.etag)
			if err != nil {
				return err
			}
			if latest.etag != previous.etag {
				return fmt.Errorf("%w: snapshot changed during notification", errRetry)
			}
			return nil
		}
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if _, err := decodeSnapshot(data); err != nil {
			return fmt.Errorf("invalid output: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := store.write(ctx, previous, data); err != nil {
			return err
		}
		counts := make(map[VideoStatus]int)
		for _, v := range next.Videos {
			counts[v.Status]++
		}
		slog.Info("published snapshot", "generated_at", next.GeneratedAt, "videos", len(next.Videos), "statuses", counts, "bytes", len(data))
		return nil
	})
}

// FileStore uses a content ETag and serializes compare-and-rename within the local process.
type FileStore struct {
	mu   sync.Mutex
	path string
}

func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

func (s *FileStore) read(ctx context.Context, ifNoneMatch string) (object, error) {
	if err := ctx.Err(); err != nil {
		return object{}, err
	}
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return object{}, ErrNotFound
	}
	if err != nil {
		return object{}, err
	}
	tag := fmt.Sprintf(`"excerpt-%x"`, sha256.Sum256(data))
	if matchesETag(ifNoneMatch, tag) {
		data = nil
	}
	return object{data: data, etag: tag}, nil
}

func (s *FileStore) write(ctx context.Context, previous object, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	latest, err := s.read(ctx, "")
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if latest.etag != previous.etag {
		return fmt.Errorf("%w: local snapshot changed", errRetry)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".videos-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

type GCSStore struct{ obj *storage.ObjectHandle }

func NewGCSStore(client *storage.Client, bucket, name string) *GCSStore {
	return &GCSStore{obj: client.Bucket(bucket).Object(name)}
}

func (s *GCSStore) read(ctx context.Context, ifNoneMatch string) (object, error) {
	attrs, err := s.obj.Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return object{}, ErrNotFound
	}
	if err != nil {
		return object{}, fmt.Errorf("read snapshot metadata: %w", err)
	}
	if attrs.Generation <= 0 {
		return object{}, errors.New("invalid GCS generation")
	}
	result := object{generation: attrs.Generation, etag: fmt.Sprintf(`"excerpt-%d"`, attrs.Generation)}
	if matchesETag(ifNoneMatch, result.etag) {
		return result, nil
	}

	// Public downloads may be cached. Bind both the bytes and the ETag to Attrs.
	reader, err := s.obj.Generation(attrs.Generation).NewReader(ctx)
	if err == nil {
		result.data, err = io.ReadAll(reader)
		closeErr := reader.Close()
		if err == nil {
			err = closeErr
		}
	}
	if errors.Is(err, storage.ErrObjectNotExist) || isPreconditionFailed(err) {
		return object{}, fmt.Errorf("%w: lost generation %d: %w", errRetry, attrs.Generation, err)
	}
	if err != nil {
		return object{}, fmt.Errorf("read generation %d: %w", attrs.Generation, err)
	}
	return result, nil
}

func (s *GCSStore) write(ctx context.Context, previous object, data []byte) error {
	cond := storage.Conditions{GenerationMatch: previous.generation}
	if previous.generation == 0 {
		cond = storage.Conditions{DoesNotExist: true}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := s.obj.If(cond).Retryer(storage.WithPolicy(storage.RetryNever)).NewWriter(ctx)
	w.ContentType = snapshotContentType
	w.CacheControl = snapshotCacheControl
	_, err := w.Write(data)
	if err != nil {
		cancel()
	}
	closeErr := w.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		return nil
	}
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("write snapshot: %w", err)
		}
	}
	return fmt.Errorf("%w: commit against generation %d: %w", errRetry, previous.generation, err)
}

func isPreconditionFailed(err error) bool {
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.Code == http.StatusPreconditionFailed
	}
	return false
}

func sleepWithBackoff(ctx context.Context, attempt int) error {
	base := gcsBaseRetryDelay << attempt
	jitter := time.Duration(rand.Int64N(int64(base/2) + 1))
	timer := time.NewTimer(base + jitter)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
