package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRejectInvalidUserAgent(t *testing.T) {
	handler := newHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Add("User-Agent", "muse/1")
	req.Header.Add("User-Agent", "curl/8")
	checkRejected(t, handler, req)

	for _, ua := range []string{
		"", "   ", "muse", "/1", "muse/", "muse/1/2", "bad:name/1", "muse/1?",
		"muse/1 (bad\tvalue)", "muse/1 \x7f", "muse/1 \n",
		"Go-http-client/1.1", "python-requests/2", "python-httpx/0.28", "Python-urllib/3",
		"curl/8", "CURL/8", "Wget/1", "node", "node/22", "node-fetch", "node-fetch/3",
		"axios/1", "PostmanRuntime/7", "okhttp/4", "Scrapy/2",
		"Mozilla/5.0 (X11) Chrome/130 Safari/537", "Chrome/130", "Safari/537",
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

func TestInitializeWithClientUserAgent(t *testing.T) {
	handler := newHandler(nil)
	const body = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	for _, ua := range []string{"muse/1.0", "unknown-client/2.0-beta (Linux)", "node-assistant/1"} {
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
