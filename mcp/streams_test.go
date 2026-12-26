package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestStreamsQueryRetention(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	query, args := streamsQuery(now)
	for _, clause := range []string{
		"WHERE ( s.status = 'live' OR",
		"s.status = 'upcoming' AND s.scheduled_start_time BETWEEN ? AND ?",
		"s.status = 'ended' AND COALESCE(s.actual_end_time, s.actual_start_time, s.published_at) >= ?",
		"s.status IN ('video', 'short') AND s.published_at >= ?",
		"ORDER BY COALESCE(s.actual_end_time, s.actual_start_time, s.scheduled_start_time, s.published_at) DESC",
	} {
		if !strings.Contains(strings.Join(strings.Fields(query), " "), clause) {
			t.Errorf("missing clause %q", clause)
		}
	}
	if strings.Contains(strings.ToUpper(query), "LIMIT") || strings.Contains(query, "s.channel_id = ?") || strings.Contains(query, "s.status = ?") {
		t.Errorf("unexpected restriction in query %q", query)
	}
	past := now.AddDate(0, 0, -1)
	future := now.AddDate(0, 0, 30)
	if want := []any{past, future, past, past}; !slices.Equal(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}
}

func TestStreamCacheFiveMinuteExpiryAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		cache := &streamCache{fetch: func(context.Context) ([]stream, error) {
			calls++
			switch calls {
			case 1:
				time.Sleep(time.Second)
				return []stream{{Status: "live"}}, nil
			case 2:
				return nil, errors.New("database unavailable")
			default:
				return []stream{{Status: "ended"}}, nil
			}
		}}
		check := func(status string, wantCalls int) {
			t.Helper()
			_, out, err := cache.listStreams(t.Context(), nil, struct{}{})
			if err != nil || out.Count != 1 || len(out.Streams) != 1 || out.Streams[0].Status != status || calls != wantCalls {
				t.Fatalf("want status %s after %d calls, got %+v, err %v, calls %d", status, wantCalls, out, err, calls)
			}
		}
		check("live", 1)
		time.Sleep(5*time.Minute - time.Nanosecond)
		check("live", 1)
		time.Sleep(time.Nanosecond)
		_, out, err := cache.listStreams(t.Context(), nil, struct{}{})
		if err == nil || len(out.Streams) != 0 || calls != 2 {
			t.Fatalf("expired cache: got %+v, err %v, calls %d", out, err, calls)
		}
		check("ended", 3)
		check("ended", 3)
	})
}

func TestStreamCacheConcurrentRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		cache := &streamCache{fetch: func(context.Context) ([]stream, error) {
			calls.Add(1)
			time.Sleep(time.Second)
			return []stream{{ID: "shared"}}, nil
		}}
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				_, out, err := cache.listStreams(t.Context(), nil, struct{}{})
				if err != nil || len(out.Streams) != 1 || out.Streams[0].ID != "shared" {
					t.Errorf("got %+v, err %v", out, err)
				}
			})
		}
		wg.Wait()
		if calls.Load() != 1 {
			t.Errorf("fetch calls = %d, want 1", calls.Load())
		}
	})
}
