package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestReceive(t *testing.T) {
	data := base64.StdEncoding.EncodeToString([]byte(`{"video_ids":["a","b"]}`))
	for _, tc := range []struct {
		name, eventType, data string
		status                int
		level                 string
	}{
		{"Pub/Sub", messagePublished, data, 204, "INFO"},
		{"malformed data", messagePublished, "!", 204, "ERROR"},
		{"wrong event", "other", data, 400, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			handler := receive(slog.New(slog.NewJSONHandler(&logs, nil)))
			req := httptest.NewRequest("POST", "/", strings.NewReader(`{"message":{"data":"`+tc.data+`","messageId":"123"}}`))
			req.Header.Set("ce-id", "event-1")
			req.Header.Set("ce-type", tc.eventType)
			w := httptest.NewRecorder()
			handler(w, req)
			if w.Code != tc.status {
				t.Fatalf("status=%d", w.Code)
			}
			if tc.level == "" {
				if logs.Len() != 0 {
					t.Errorf("unexpected log: %s", logs.String())
				}
				return
			}
			var entry struct {
				Level string   `json:"level"`
				ID    string   `json:"event_id"`
				IDs   []string `json:"video_ids"`
			}
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Level != tc.level || entry.ID != "event-1" || (tc.level == "INFO" && !slices.Equal(entry.IDs, []string{"a", "b"})) {
				t.Errorf("unexpected log: %s", logs.String())
			}
		})
	}
}
