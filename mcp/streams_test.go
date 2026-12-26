package main

import (
	"context"
	"errors"
	"net/http"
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

type streamResponse struct {
	FetchedAt string           `json:"fetched_at"`
	Count     *int             `json:"count"`
	Streams   []map[string]any `json:"streams"`
}

func callStreams(t *testing.T, handler http.Handler, status string) streamResponse {
	t.Helper()
	var result struct {
		StructuredContent streamResponse
	}
	rpc(t, handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-streams","arguments":{"status":"`+status+`"}}}`, &result)
	out := result.StructuredContent
	if _, err := time.Parse(time.RFC3339, out.FetchedAt); err != nil || !strings.HasSuffix(out.FetchedAt, "+09:00") {
		t.Fatalf("invalid fetched_at: %q", out.FetchedAt)
	}
	if out.Streams == nil || out.Count == nil || *out.Count != len(out.Streams) {
		t.Fatalf("invalid response: %+v", out)
	}
	return out
}

func TestListStreamsByStatus(t *testing.T) {
	early := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	const earlyJST = "2026-12-25T23:00:00+09:00"
	const lateJST = "2026-12-26T00:00:00+09:00"
	var zero uint64
	calls := 0
	handler := newHandler(&streamCache{fetch: func(context.Context) ([]stream, error) {
		calls++
		return []stream{
			{Status: "live", ID: "l1", ActualStartTime: &early, PublishedAt: &late},
			{Status: "upcoming", ID: "u1", ScheduledStartTime: &late, PublishedAt: &early},
			{Status: "ended", ID: "e1", ActualEndTime: &early, PublishedAt: &late},
			{Status: "video", ID: "v1", PublishedAt: &early},
			{Status: "short", ID: "s1", PublishedAt: &early},
			{Status: "live", ID: "l3", PublishedAt: &late},
			{Status: "live", ID: "l2", ActualStartTime: &late, ViewCount: &zero},
			{Status: "upcoming", ID: "u3", ScheduledStartTime: &early},
			{Status: "upcoming", ID: "u2", ScheduledStartTime: &early},
			{Status: "ended", ID: "e4", PublishedAt: &late},
			{Status: "ended", ID: "e3", ActualStartTime: &late, PublishedAt: &early},
			{Status: "ended", ID: "e2", ActualEndTime: &late, ActualStartTime: &early},
			{Status: "video", ID: "v3", PublishedAt: &late},
			{Status: "video", ID: "v2", PublishedAt: &late},
			{Status: "short", ID: "s3", PublishedAt: &late},
			{Status: "short", ID: "s2", PublishedAt: &late},
		}, nil
	}})
	var fetchedAt string
	for _, tc := range []struct {
		status             string
		ids                []string
		timeKey, firstTime string
	}{
		{"live", []string{"l2", "l3", "l1"}, "actual_start_time", lateJST},
		{"upcoming", []string{"u2", "u3", "u1"}, "scheduled_start_time", earlyJST},
		{"ended", []string{"e2", "e3", "e4", "e1"}, "actual_end_time", lateJST},
		{"video", []string{"v2", "v3", "v1"}, "published_at", lateJST},
		{"short", []string{"s2", "s3", "s1"}, "published_at", lateJST},
	} {
		out := callStreams(t, handler, tc.status)
		if fetchedAt == "" {
			fetchedAt = out.FetchedAt
		}
		if calls != 1 || out.FetchedAt != fetchedAt || len(out.Streams) != len(tc.ids) {
			t.Fatalf("%s: fetch calls=%d, output=%+v", tc.status, calls, out)
		}
		if out.Streams[0][tc.timeKey] != tc.firstTime {
			t.Errorf("%s: unexpected time: %v", tc.status, out.Streams[0])
		}
		for i, id := range tc.ids {
			item := out.Streams[i]
			url := "https://www.youtube.com/watch?v=" + id
			if tc.status == "short" {
				url = "https://www.youtube.com/shorts/" + id
			}
			if item["id"] != id || item["status"] != tc.status || item["url"] != url {
				t.Errorf("want %s %s at index %d, got %v", tc.status, id, i, item)
			}
			_, published := item["published_at"]
			if published != (tc.status == "video" || tc.status == "short") {
				t.Errorf("unexpected published_at presence: %v", item)
			}
			if id == "l2" && item["view_count"] != float64(0) {
				t.Errorf("missing zero view_count: %v", item)
			}
			for key, value := range item {
				if value == nil || strings.HasSuffix(key, "_jst") {
					t.Errorf("unexpected field %s: %v", key, item)
				}
			}
		}
	}
}

func TestListStreamsEmpty(t *testing.T) {
	handler := newHandler(&streamCache{fetch: func(context.Context) ([]stream, error) {
		return []stream{{Status: "live"}}, nil
	}})
	if out := callStreams(t, handler, "short"); *out.Count != 0 {
		t.Errorf("want empty array, got %+v", out)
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
			_, out, err := cache.listStreams(t.Context(), nil, listInput{Status: status})
			if err != nil || out.Count != 1 || len(out.Streams) != 1 || out.Streams[0].Status != status || calls != wantCalls {
				t.Fatalf("want status %s after %d calls, got %+v, err %v, calls %d", status, wantCalls, out, err, calls)
			}
		}
		check("live", 1)
		time.Sleep(5*time.Minute - time.Nanosecond)
		check("live", 1)
		time.Sleep(time.Nanosecond)
		_, out, err := cache.listStreams(t.Context(), nil, listInput{Status: "live"})
		if err == nil || err.Error() != "配信・動画の取得に失敗しました" || len(out.Streams) != 0 || calls != 2 {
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
			return []stream{{Status: "live"}, {Status: "ended"}}, nil
		}}
		var wg sync.WaitGroup
		for i := range 10 {
			status := []string{"live", "ended"}[i%2]
			wg.Go(func() {
				_, out, err := cache.listStreams(t.Context(), nil, listInput{Status: status})
				if err != nil || len(out.Streams) != 1 || out.Streams[0].Status != status {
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
