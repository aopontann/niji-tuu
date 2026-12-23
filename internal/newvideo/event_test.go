package newvideo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
