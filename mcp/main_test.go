package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListStreamsHasNoParameters(t *testing.T) {
	const body = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("User-Agent", "niji-mcp/test")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	newHandler(nil).ServeHTTP(rec, req)
	var response struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Type                 string
					Properties           map[string]any
					AdditionalProperties *bool
				}
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	for _, tool := range response.Result.Tools {
		if tool.Name == "list-streams" {
			schema := tool.InputSchema
			if schema.Type != "object" || len(schema.Properties) != 0 || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
				t.Errorf("unexpected input schema: %+v", schema)
			}
			return
		}
	}
	t.Fatalf("list-streams missing: %s", rec.Body)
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
