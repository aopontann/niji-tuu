package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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
				Type       string
				Required   []string
				Properties map[string]struct {
					Type, Description string
					Enum              []string
					Minimum, Maximum  int
				}
				AdditionalProperties *bool
			}
			OutputSchema struct{ Properties map[string]any }
			Annotations  map[string]bool
		}
	}
	rpc(t, newHandler(nil, nil), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, &result)
	for _, tool := range result.Tools {
		if tool.Name != "list-streams" {
			continue
		}
		schema := tool.InputSchema
		if schema.Type != "object" || !slices.Equal(schema.Required, []string{"status"}) ||
			schema.AdditionalProperties == nil || *schema.AdditionalProperties || len(schema.Properties) != 3 ||
			!slices.Equal(schema.Properties["status"].Enum, []string{"live", "upcoming", "ended", "video", "short"}) {
			t.Errorf("unexpected input schema: %+v", schema)
		}
		since := schema.Properties["since"]
		minutes := schema.Properties["since_minutes"]
		if since.Type != "string" || since.Description == "" || minutes.Type != "integer" ||
			minutes.Description == "" || minutes.Minimum != 1 || minutes.Maximum != 1440 {
			t.Errorf("unexpected filters: %+v", schema.Properties)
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
	}}, nil)
	for _, args := range []string{
		`{}`, `{"status":"unknown"}`, `{"status":"live","limit":1}`,
		`{"status":"live","since":"2026-12-27T08:00:00Z","since_minutes":1}`,
		`{"status":"live","since":""}`, `{"status":"live","since":"invalid"}`,
		`{"status":"live","since":null}`, `{"status":"live","since_minutes":null}`,
		`{"status":"live","since_minutes":-1}`, `{"status":"live","since_minutes":0}`,
		`{"status":"live","since_minutes":1441}`, `{"status":"live","since_minutes":1.5}`,
	} {
		var result struct{ IsError bool }
		rpc(t, handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-streams","arguments":`+args+`}}`, &result)
		if !result.IsError || calls != 0 {
			t.Errorf("arguments %s: isError=%v, fetch calls=%d", args, result.IsError, calls)
		}
	}
}

func TestRejectInvalidUserAgent(t *testing.T) {
	handler := newHandler(nil, nil)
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
	handler := newHandler(nil, nil)
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	for _, ua := range []string{"niji-mcp/", "niji-mcp/1.0", "niji-mcp/2.0", "niji-mcp/dev (Linux)"} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":"0.1.2"`) {
			t.Errorf("UA %q: got %d %s", ua, rec.Code, rec.Body)
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	for encoding, want := range map[string]bool{
		"br, GZip; q=0.5":     true,
		"gzip;q=0.000, *;q=1": false,
		"xgzip, br":           false,
	} {
		if got := acceptsGzip(http.Header{"Accept-Encoding": {encoding}}); got != want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", encoding, got, want)
		}
	}
}

func TestBufferedResponseAlreadyEncoded(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	serveBuffered(rec, req, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "br")
		w.Write([]byte("encoded"))
	}))
	if rec.Header().Get("Content-Encoding") != "br" || rec.Body.String() != "encoded" {
		t.Fatalf("unexpected response: %v %q", rec.Header(), rec.Body.String())
	}
}

func TestMCPHTTPResponse(t *testing.T) {
	title := strings.Repeat("a", 5000)
	server := httptest.NewServer(newHandler(&streamCache{fetch: func(context.Context) ([]stream, error) {
		return []stream{{Status: "live", Title: title, CreatedAt: time.Now().UTC()}}, nil
	}}, nil))
	defer server.Close()
	client := server.Client()
	client.Transport.(*http.Transport).DisableCompression = true

	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list-streams","arguments":{"status":"live"}}}`
	const notification = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	for _, tc := range []struct {
		name, request, accept, encoding string
		status                          int
	}{
		{"gzip", call, "gzip", "gzip", http.StatusOK},
		{"plain", call, "", "", http.StatusOK},
		{"refused", call, "gzip;q=0", "", http.StatusOK},
		{"empty", notification, "gzip", "", http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, server.URL+"/mcp", strings.NewReader(tc.request))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", "niji-mcp/test")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.accept != "" {
				req.Header.Set("Accept-Encoding", tc.accept)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.status || res.Header.Get("Content-Encoding") != tc.encoding || !slices.Contains(res.Header.Values("Vary"), "Accept-Encoding") {
				t.Fatalf("unexpected response: %s %v", res.Status, res.Header)
			}
			if len(res.TransferEncoding) != 0 || res.Header.Get("Content-Length") != strconv.Itoa(len(body)) {
				t.Fatalf("transfer encoding %v, length %q for %d bytes", res.TransferEncoding, res.Header.Get("Content-Length"), len(body))
			}
			if tc.status == http.StatusAccepted {
				if len(body) != 0 {
					t.Errorf("expected empty response, got %d bytes", len(body))
				}
				return
			}
			if got := res.Header.Get("Cache-Control"); got != "no-cache" {
				t.Errorf("Cache-Control = %q", got)
			}
			if tc.encoding == "gzip" {
				gz, err := gzip.NewReader(bytes.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				defer gz.Close()
				body, err = io.ReadAll(gz)
				if err != nil {
					t.Fatal(err)
				}
			}
			var rpc struct {
				JSONRPC string
				ID      int
				Result  struct{ StructuredContent listOutput }
			}
			if err := json.Unmarshal(body, &rpc); err != nil {
				t.Fatal(err)
			}
			streams := rpc.Result.StructuredContent.Streams
			if rpc.JSONRPC != "2.0" || rpc.ID != 1 || len(streams) != 1 || streams[0].Title != title {
				t.Fatal("invalid list-streams response")
			}
		})
	}
}

func TestMCPSubscriptionStreamsAcknowledgement(t *testing.T) {
	server := httptest.NewServer(newHandler(&streamCache{}, nil))
	defer server.Close()
	const body = `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{
 "_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",
 "io.modelcontextprotocol/clientInfo":{"name":"test","version":"1"},
 "io.modelcontextprotocol/clientCapabilities":{}},
 "notifications":{"toolsListChanged":true}}}`
	req, err := http.NewRequest(http.MethodPost, server.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "niji-mcp/test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "subscriptions/listen")
	client := server.Client()
	client.Timeout = 3 * time.Second
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("unexpected response: %s %v", res.Status, res.Header)
	}
	scanner := bufio.NewScanner(res.Body)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "data:") && strings.Contains(scanner.Text(), `"notifications/subscriptions/acknowledged"`) {
			return
		}
	}
	t.Fatalf("missing acknowledgment: %v", scanner.Err())
}

func TestBufferedHeaders(t *testing.T) {
	for _, tc := range []struct {
		cache []string
		want  []string
	}{
		{[]string{"No-Transform, private, max-age=60", "no-cache"}, []string{"private, max-age=60, no-cache"}},
		{[]string{"public, NO-TRANSFORM, must-revalidate"}, []string{"public, must-revalidate"}},
		{[]string{"no-transform"}, nil},
	} {
		t.Run(tc.cache[0], func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			serveBuffered(rec, req, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h := w.Header()
				h["Cache-Control"] = tc.cache
				h.Add("Vary", "Origin, accept-encoding")
				h.Add("Vary", "Accept-Encoding, User-Agent")
				h.Set("X-Test", "before")
				w.WriteHeader(http.StatusCreated)
				if rec.Header().Get("X-Test") != "" {
					t.Error("header exposed before handler returned")
				}
				h["X-Test"][0] = "after"
				w.Header().Set("Content-Encoding", "br")
				w.Write([]byte("ok"))
			}))
			h := rec.Result().Header
			if rec.Code != http.StatusCreated || h.Get("X-Test") != "before" || h.Get("Content-Encoding") != "" {
				t.Errorf("headers changed after WriteHeader: %d %v", rec.Code, h)
			}
			if !slices.Equal(h.Values("Cache-Control"), tc.want) {
				t.Errorf("Cache-Control = %v, want %q", h.Values("Cache-Control"), tc.want)
			}
			if got := h.Values("Vary"); !slices.Equal(got, []string{"Origin, Accept-Encoding, User-Agent"}) {
				t.Errorf("Vary = %q", got)
			}
		})
	}
}
