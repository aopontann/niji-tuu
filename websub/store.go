package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

// ErrNotFound is returned when a feed object cannot be found.
var ErrNotFound = errors.New("feed not found")

// FeedStore provides atomic read and read-modify-write access to the managed RSS feed.
type FeedStore interface {
	Read(ctx context.Context) ([]byte, error)
	Update(ctx context.Context, mutate func(current []Video) (next []Video, changed bool, err error)) error
}

// FileStore stores the RSS XML file on the local filesystem using atomic temp-file renames.
type FileStore struct {
	mu   sync.Mutex
	path string
	meta FeedMeta
	now  func() time.Time
}

// NewFileStore constructs a FileStore targeting path.
func NewFileStore(path string, meta FeedMeta, now func() time.Time) *FileStore {
	if now == nil {
		now = time.Now
	}
	return &FileStore{
		path: path,
		meta: meta,
		now:  now,
	}
}

// Read returns the current RSS XML bytes, or an empty valid RSS document if the file does not exist.
func (s *FileStore) Read(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return MarshalRSS(s.meta, nil, s.now())
		}
		return nil, fmt.Errorf("read rss file: %w", err)
	}
	return data, nil
}

// Update performs a serialized read-modify-write on the local RSS file using atomic rename.
func (s *FileStore) Update(ctx context.Context, mutate func(current []Video) (next []Video, changed bool, err error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create rss parent directory: %w", err)
	}

	var current []Video
	data, err := os.ReadFile(s.path)
	if err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("read rss file for update: %w", err)
		}
	} else {
		current, err = UnmarshalRSS(data)
		if err != nil {
			return fmt.Errorf("unmarshal current rss file: %w", err)
		}
	}

	next, changed, err := mutate(current)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}

	out, err := MarshalRSS(s.meta, next, s.now())
	if err != nil {
		return err
	}

	tmpFile, err := os.CreateTemp(dir, ".rss-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp rss file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(out); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp rss file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp rss file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp rss file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("rename temp rss file: %w", err)
	}
	cleanup = false
	return nil
}

const (
	defaultGCSCacheControl = "public, max-age=60"
	gcsMaxUpdateRetries    = 8
	gcsBaseRetryDelay      = 50 * time.Millisecond
)

// GCSStore stores the RSS XML file in Google Cloud Storage using GenerationMatch optimistic locking.
type GCSStore struct {
	mu           sync.Mutex
	client       *storage.Client
	bucket       string
	object       string
	cacheControl string
	meta         FeedMeta
	now          func() time.Time
}

// NewGCSStore constructs a GCSStore targeting gs://bucket/object.
func NewGCSStore(client *storage.Client, bucket, object, cacheControl string, meta FeedMeta, now func() time.Time) *GCSStore {
	if cacheControl == "" {
		cacheControl = defaultGCSCacheControl
	}
	if now == nil {
		now = time.Now
	}
	return &GCSStore{
		client:       client,
		bucket:       bucket,
		object:       object,
		cacheControl: cacheControl,
		meta:         meta,
		now:          now,
	}
}

// Read returns the current RSS XML bytes from GCS, or an empty valid RSS document if the object does not exist.
func (s *GCSStore) Read(ctx context.Context) ([]byte, error) {
	r, err := s.client.Bucket(s.bucket).Object(s.object).NewReader(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return MarshalRSS(s.meta, nil, s.now())
		}
		return nil, fmt.Errorf("open gcs rss object: %w", err)
	}
	defer r.Close()

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read gcs rss object: %w", err)
	}
	return data, nil
}

// Update performs an optimistic-locking read-modify-write on GCS with retries on HTTP 412 conflicts.
func (s *GCSStore) Update(ctx context.Context, mutate func(current []Video) (next []Video, changed bool, err error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	obj := s.client.Bucket(s.bucket).Object(s.object)

	var lastErr error
	for attempt := 0; attempt < gcsMaxUpdateRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		var (
			current []Video
			cond    storage.Conditions
		)

		attrs, err := obj.Attrs(ctx)
		if err != nil {
			if errors.Is(err, storage.ErrObjectNotExist) {
				cond = storage.Conditions{DoesNotExist: true}
			} else {
				return fmt.Errorf("get gcs rss object attrs for update: %w", err)
			}
		} else {
			gen := attrs.Generation
			// Publicly cacheable object downloads can serve an older generation. Pin the exact immutable generation so the data and precondition cannot diverge.
			r, err := obj.Generation(gen).NewReader(ctx)
			if err != nil {
				if errors.Is(err, storage.ErrObjectNotExist) || isPreconditionFailed(err) {
					lastErr = err
					if err := sleepWithBackoff(ctx, attempt); err != nil {
						return err
					}
					continue
				}
				return fmt.Errorf("open gcs rss object for update: %w", err)
			}
			data, readErr := io.ReadAll(r)
			closeErr := r.Close()
			if readErr != nil {
				return fmt.Errorf("read gcs rss object for update: %w", readErr)
			}
			if closeErr != nil {
				return fmt.Errorf("close gcs rss reader: %w", closeErr)
			}
			current, err = UnmarshalRSS(data)
			if err != nil {
				return fmt.Errorf("unmarshal gcs rss object: %w", err)
			}
			cond = storage.Conditions{GenerationMatch: gen}
		}

		next, changed, err := mutate(current)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}

		out, err := MarshalRSS(s.meta, next, s.now())
		if err != nil {
			return err
		}

		w := obj.If(cond).NewWriter(ctx)
		w.ContentType = "application/rss+xml; charset=utf-8"
		w.CacheControl = s.cacheControl

		if _, err := w.Write(out); err != nil {
			_ = w.Close()
			if isPreconditionFailed(err) {
				lastErr = err
				if err := sleepWithBackoff(ctx, attempt); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("write gcs rss object: %w", err)
		}

		if err := w.Close(); err != nil {
			if isPreconditionFailed(err) {
				lastErr = err
				if err := sleepWithBackoff(ctx, attempt); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("commit gcs rss object: %w", err)
		}
		return nil
	}

	return fmt.Errorf("gcs update conflicted after %d attempts: %w", gcsMaxUpdateRetries, lastErr)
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
