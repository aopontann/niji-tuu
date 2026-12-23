package newvideo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/option"
)

func TestPublish(t *testing.T) {
	const topic = "projects/example/topics/new-video"
	for _, status := range []int{200, 503} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.Method != "POST" || r.URL.Path != "/v1/"+topic+":publish" {
				t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			var body struct{ Messages []struct{ Data []byte } }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 ||
				string(body.Messages[0].Data) != `{"video_ids":["a","b"]}` {
				t.Errorf("unexpected publish body: %+v, err=%v", body, err)
			}
			w.WriteHeader(status)
			w.Write([]byte(`{"messageIds":["123"]}`))
		}))
		err := publish(topic, []string{"a", "b"}, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
		server.Close()
		if calls != 1 || (err != nil) != (status != 200) {
			t.Errorf("status=%d calls=%d error=%v", status, calls, err)
		}
	}
}

func TestEventarcHandler(t *testing.T) {
	validBody := eventarcBody(`{"video_ids":["a","b"]}`)
	for _, tc := range []struct {
		name       string
		eventID    string
		eventType  string
		body       string
		jobFails   bool
		wantStatus int
		wantCall   bool
	}{
		{"success", "event-1", messagePublished, validBody, false, 204, true},
		{"wrong event type", "event-1", "other", validBody, false, 400, false},
		{"missing event ID", "", messagePublished, validBody, false, 400, false},
		{"malformed JSON", "event-1", messagePublished, `{"message":`, false, 400, false},
		{"malformed data", "event-1", messagePublished, `{"message":{"data":"!"}}`, false, 400, false},
		{"empty video IDs", "event-1", messagePublished, eventarcBody(`{"video_ids":[]}`), false, 400, false},
		{"blank video ID", "event-1", messagePublished, eventarcBody(`{"video_ids":[""]}`), false, 400, false},
		{"job failure", "event-1", messagePublished, validBody, true, 500, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			handler := EventarcHandler(func(ids []string) error {
				called = true
				if !slices.Equal(ids, []string{"a", "b"}) {
					t.Errorf("video IDs=%v", ids)
				}
				if tc.jobFails {
					return errors.New("job failed")
				}
				return nil
			})
			req := httptest.NewRequest("POST", "/keyword/eventarc", strings.NewReader(tc.body))
			if tc.eventID != "" {
				req.Header.Set("ce-id", tc.eventID)
			}
			req.Header.Set("ce-type", tc.eventType)
			w := httptest.NewRecorder()
			handler(w, req)
			if w.Code != tc.wantStatus {
				t.Errorf("status=%d", w.Code)
			}
			if called != tc.wantCall {
				t.Errorf("job called=%t", called)
			}
		})
	}
}

func eventarcBody(payload string) string {
	return `{"message":{"data":"` + base64.StdEncoding.EncodeToString([]byte(payload)) + `"}}`
}
