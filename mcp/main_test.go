package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func rpc(t *testing.T, handler http.Handler, body string, result any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("User-Agent", "niji-mcp/test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var response struct{ Result json.RawMessage }
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK || response.Result == nil {
		t.Fatalf("RPC failed: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		t.Fatal(err)
	}
}

func TestListStreamsSchema(t *testing.T) {
	var result struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Type                 string
				Required             []string
				Properties           map[string]struct{ Enum []string }
				AdditionalProperties *bool
			}
			OutputSchema struct{ Properties map[string]any }
			Annotations  map[string]bool
		}
	}
	rpc(t, newHandler(nil), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, &result)
	for _, tool := range result.Tools {
		if tool.Name != "list-streams" {
			continue
		}
		schema := tool.InputSchema
		if schema.Type != "object" || !slices.Equal(schema.Required, []string{"status"}) ||
			schema.AdditionalProperties == nil || *schema.AdditionalProperties || len(schema.Properties) != 1 ||
			!slices.Equal(schema.Properties["status"].Enum, []string{"live", "upcoming", "ended", "video", "short"}) {
			t.Errorf("unexpected input schema: %+v", schema)
		}
		for _, key := range []string{"fetched_at", "count", "streams"} {
			if tool.OutputSchema.Properties[key] == nil {
				t.Errorf("missing output property %q", key)
			}
		}
		hints := tool.Annotations
		if open, ok := hints["openWorldHint"]; !ok || open || !hints["readOnlyHint"] || !hints["idempotentHint"] {
			t.Errorf("unexpected annotations: %v", hints)
		}
		return
	}
	t.Fatal("list-streams missing")
}

func TestListStreamsInvalidArguments(t *testing.T) {
	calls := 0
	handler := newHandler(&streamCache{fetch: func(context.Context) ([]stream, error) {
		calls++
		return nil, nil
	}})
	for _, args := range []string{`{}`, `{"status":"unknown"}`, `{"status":"live","limit":1}`} {
		var result struct{ IsError bool }
		rpc(t, handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-streams","arguments":`+args+`}}`, &result)
		if !result.IsError || calls != 0 {
			t.Errorf("arguments %s: isError=%v, fetch calls=%d", args, result.IsError, calls)
		}
	}
}

func TestRejectInvalidUserAgent(t *testing.T) {
	handler := newHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Add("User-Agent", "niji-mcp/1")
	req.Header.Add("User-Agent", "niji-mcp/2")
	checkRejected(t, handler, req)

	for _, ua := range []string{
		"", "   ", "niji-mcp", "Niji-mcp/1", "other niji-mcp/1",
		"niji-mcp/1 (bad\tvalue)", "niji-mcp/1\x7f", "niji-mcp/1\n",
		"muse/1.0", "unknown/1.0", "curl/8", "Mozilla/5.0",
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.Header.Set("User-Agent", ua)
		checkRejected(t, handler, req)
	}
	for _, method := range []string{"GET", "POST", "DELETE", "OPTIONS", "PUT"} {
		checkRejected(t, handler, httptest.NewRequest(method, "/mcp", nil))
	}
}

func checkRejected(t *testing.T, handler http.Handler, req *http.Request) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Content-Type") != "application/json" ||
		rec.Body.String() != `{"error":"invalid_user_agent"}` {
		t.Errorf("%s UA %q: got %d %s %q", req.Method, req.UserAgent(), rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}

func TestInitializeWithNijiMCPPrefix(t *testing.T) {
	handler := newHandler(nil)
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	for _, ua := range []string{"niji-mcp/", "niji-mcp/1.0", "niji-mcp/2.0", "niji-mcp/dev (Linux)"} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"serverInfo"`) {
			t.Errorf("UA %q: got %d %s", ua, rec.Code, rec.Body)
		}
	}
}
