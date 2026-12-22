package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSync(t *testing.T) {
	for _, tt := range []struct {
		name                              string
		songStatus, wantStatus, wantCalls int
	}{
		{"success", 204, 200, 1},
		{"permanent failure", 400, 502, 1},
		{"retry limit", 503, 502, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var songs, keywords atomic.Int32
			ready := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.RawQuery != "v=a,b" || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected request: %s %s %s", r.Method, r.URL, r.Header)
				}
				switch r.URL.Path {
				case "/song/check":
					songs.Add(1)
					select {
					case <-ready:
					case <-time.After(2 * time.Second):
						t.Error("keyword did not run in parallel")
					}
					w.WriteHeader(tt.songStatus)
				case "/keyword/check":
					if keywords.Add(1) == 1 {
						close(ready)
					}
				default:
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
			}))
			defer server.Close()
			client := newClient()
			client.RetryWaitMin = 0
			client.RetryWaitMax = 0
			h := handler(func(context.Context) ([]string, error) { return []string{"a", "b"}, nil }, client, server.URL+"/song/check", server.URL+"/keyword/check")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/sync", nil))
			if w.Code != tt.wantStatus || songs.Load() != int32(tt.wantCalls) || keywords.Load() != 1 {
				t.Fatalf("status=%d song=%d keyword=%d body=%s", w.Code, songs.Load(), keywords.Load(), w.Body)
			}
		})
	}
}

func TestNoDelivery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected POST") }))
	defer server.Close()
	for _, tt := range []struct {
		method, path string
		err          error
		status       int
	}{
		{"GET", "/healthz", errors.New("offline"), 200},
		{"POST", "/sync", nil, 200},
		{"POST", "/sync", errors.New("offline"), 500},
		{"GET", "/sync", nil, 405},
	} {
		h := handler(func(context.Context) ([]string, error) { return nil, tt.err }, newClient(), server.URL, server.URL)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, nil))
		if w.Code != tt.status {
			t.Errorf("%s %s: got %d, want %d", tt.method, tt.path, w.Code, tt.status)
		}
	}
}
