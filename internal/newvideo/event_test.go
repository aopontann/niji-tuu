package newvideo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/idtoken"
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

func TestPushHandler(t *testing.T) {
	const body = `{"video_ids":["a","b"]}`
	const email = "push@example.com"
	validate := func(_ context.Context, token, audience string) (*idtoken.Payload, error) {
		if audience != "https://example.run.app" || token == "invalid" {
			return nil, errors.New("invalid token")
		}
		return &idtoken.Payload{Issuer: "https://accounts.google.com", Claims: map[string]any{"email": token, "email_verified": true}}, nil
	}
	for _, tc := range []struct {
		name, auth, body string
		status           int
		wantCalls        int
	}{
		{"success", "Bearer " + email, body, 204, 1},
		{"job error", "Bearer " + email, body, 204, 1},
		{"invalid JSON", "Bearer " + email, "{", 204, 0},
		{"empty", "Bearer " + email, `{"video_ids":[]}`, 204, 0},
		{"missing token", "", body, 401, 0},
		{"invalid token", "Bearer invalid", body, 403, 0},
		{"other account", "Bearer other@example.com", body, 403, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			handler := pushHandler("https://example.run.app", email, validate, func(ids []string) error {
				calls++
				if !slices.Equal(ids, []string{"a", "b"}) {
					t.Errorf("ids=%v", ids)
				}
				if tc.name == "job error" {
					return errors.New("job failed")
				}
				return nil
			})
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			r.Header.Set("Authorization", tc.auth)
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != tc.status || calls != tc.wantCalls {
				t.Errorf("status=%d calls=%d", w.Code, calls)
			}
		})
	}
}
