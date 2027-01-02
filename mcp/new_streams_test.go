package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestNewStreamsQuery(t *testing.T) {
	query := strings.ToLower(newStreamsQuery())
	if !strings.Contains(query, "from streams s left join vtubers v on v.id = s.channel_id") ||
		strings.Contains(query, "where") || strings.Contains(query, "scheduled_start_time between") ||
		strings.Contains(query, "published_at >=") {
		t.Fatalf("expected all streams: %s", query)
	}
}

func TestListNewStreamsSchema(t *testing.T) {
	var result struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Required             []string
				AdditionalProperties *bool
				Properties           map[string]struct {
					Type             string
					Minimum, Maximum int
				}
			}
		}
	}
	rpc(t, newHandler(nil, nil), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, &result)
	for _, tool := range result.Tools {
		if tool.Name != "list-new-streams" {
			continue
		}
		schema := tool.InputSchema
		minutes := schema.Properties["since_minutes"]
		if !slices.Equal(schema.Required, []string{"since_minutes"}) ||
			schema.AdditionalProperties == nil || *schema.AdditionalProperties || len(schema.Properties) != 1 ||
			minutes.Type != "integer" || minutes.Minimum != 1 || minutes.Maximum != 1440 {
			t.Fatalf("unexpected schema: %+v", schema)
		}
		return
	}
	t.Fatal("list-new-streams missing")
}

func callNewStreams(t *testing.T, handler http.Handler, args string) (streamResponse, bool) {
	t.Helper()
	var result struct {
		IsError           bool
		StructuredContent streamResponse
	}
	rpc(t, handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-new-streams","arguments":`+args+`}}`, &result)
	return result.StructuredContent, result.IsError
}

func TestListNewStreamsInvalidArguments(t *testing.T) {
	calls := 0
	handler := newHandler(nil, &streamCache{fetch: func(context.Context) ([]stream, error) {
		calls++
		return nil, nil
	}})
	for _, args := range []string{
		`{}`, `{"since_minutes":0}`, `{"since_minutes":1441}`,
		`{"since_minutes":1.5}`, `{"since_minutes":1,"status":"live"}`,
	} {
		if _, isError := callNewStreams(t, handler, args); !isError || calls != 0 {
			t.Errorf("arguments %s: isError=%v, fetch calls=%d", args, isError, calls)
		}
	}
}

func TestListNewStreamsCreatedAtAndCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(999 * time.Millisecond)
		boundary := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
		old := boundary.Add(-48 * time.Hour)
		future := boundary.Add(40 * 24 * time.Hour)
		regularCalls, newCalls := 0, 0
		regular := &streamCache{fetch: func(context.Context) ([]stream, error) {
			regularCalls++
			return []stream{{ID: "regular", Status: "live"}}, nil
		}}
		recent := &streamCache{fetch: func(context.Context) ([]stream, error) {
			newCalls++
			return []stream{
				{ID: "x", Status: "video", CreatedAt: boundary.Add(-time.Second)},
				{ID: "b", Status: "live", CreatedAt: boundary},
				{ID: "a", Status: "upcoming", CreatedAt: boundary, ScheduledStartTime: &future},
				{ID: "c", Status: "ended", CreatedAt: boundary.Add(time.Second)},
				{ID: "d", Status: "short", CreatedAt: boundary.Add(4 * time.Second), PublishedAt: &old},
				{ID: "e", Status: "video", CreatedAt: boundary.Add(3 * time.Second), PublishedAt: &old},
				{ID: "f", Status: "upcoming", CreatedAt: boundary.Add(2 * time.Second)},
			}, nil
		}}
		handler := newHandler(regular, recent)
		callStreams(t, handler, "live")
		first, failed := callNewStreams(t, handler, `{"since_minutes":1}`)
		want := []string{"d", "e", "f", "c", "a", "b"}
		if failed || first.Count == nil || *first.Count != len(want) || len(first.Streams) != len(want) ||
			!strings.HasSuffix(first.FetchedAt, "+09:00") {
			t.Fatalf("unexpected response: %+v", first)
		}
		for i, id := range want {
			if first.Streams[i]["id"] != id {
				t.Fatalf("expected %v, got %v", want, first.Streams)
			}
		}
		if first.Streams[0]["url"] != "https://www.youtube.com/shorts/d" ||
			first.Streams[0]["published_at"] != old.In(jst).Format(time.RFC3339) ||
			first.Streams[4]["created_at"] != boundary.In(jst).Format(time.RFC3339) {
			t.Fatalf("unexpected fields: %+v", first)
		}
		time.Sleep(5*time.Minute - time.Second)
		wider, failed := callNewStreams(t, handler, `{"since_minutes":1440}`)
		if failed || wider.FetchedAt != first.FetchedAt || len(wider.Streams) != 7 || newCalls != 1 {
			t.Fatalf("cached response: %+v, calls=%d", wider, newCalls)
		}
		if out := callStreams(t, handler, "live"); regularCalls != 1 || len(out.Streams) != 1 || out.Streams[0]["id"] != "regular" {
			t.Fatalf("list-streams cache: %+v, calls=%d", out, regularCalls)
		}
		time.Sleep(time.Second)
		empty, failed := callNewStreams(t, handler, `{"since_minutes":1}`)
		if failed || empty.Streams == nil || len(empty.Streams) != 0 || newCalls != 2 {
			t.Fatalf("refreshed response: %+v, calls=%d", empty, newCalls)
		}
	})
}

func TestListNewStreamsConcurrentRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		cache := &streamCache{fetch: func(ctx context.Context) ([]stream, error) {
			calls.Add(1)
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) != 10*time.Second {
				t.Errorf("unexpected fetch deadline: %v", deadline)
			}
			time.Sleep(time.Second)
			return []stream{{Status: "live", CreatedAt: time.Now().Add(-90 * time.Second)}}, nil
		}}
		var wg sync.WaitGroup
		for i := range 10 {
			minutes := 1 + i%2
			wg.Go(func() {
				_, out, err := cache.listNewStreams(t.Context(), nil, newStreamsInput{SinceMinutes: minutes})
				if err != nil || out.Count != minutes-1 {
					t.Errorf("since_minutes=%d: got %+v, err %v", minutes, out, err)
				}
			})
		}
		wg.Wait()
		if calls.Load() != 1 {
			t.Errorf("fetch calls = %d, want 1", calls.Load())
		}
	})
}
