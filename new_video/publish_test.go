package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNotifyNewVideos(t *testing.T) {
	ids := []string{"a", "b"}
	const topic = "projects/example/topics/new-video"
	for _, tc := range []struct {
		name, topic           string
		ids                   []string
		failWebhook           bool
		wantSong, wantDiscord int32
	}{
		{"without topic", "", ids, false, 1, 1},
		{"empty batch", topic, nil, false, 0, 0},
		{"topic ignored", topic, ids, false, 1, 1},
		{"song failure", topic, ids, true, 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var song, discord atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Query().Get("v") != "a,b" {
					t.Errorf("unexpected webhook %s %s", r.Method, r.URL)
				}
				switch r.URL.Path {
				case "/song":
					song.Add(1)
					if tc.failWebhook {
						w.WriteHeader(503)
						return
					}
				case "/discord":
					discord.Add(1)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				w.WriteHeader(204)
			}))
			defer server.Close()
			t.Setenv("NEW_VIDEO_TOPIC", tc.topic)
			t.Setenv("SONG_TASK_URL", server.URL+"/song")
			t.Setenv("DISCORD_TASK_URL", server.URL+"/discord")
			err := notifyNewVideos(tc.ids)
			if (err != nil) != tc.failWebhook || song.Load() != tc.wantSong || discord.Load() != tc.wantDiscord {
				t.Fatalf("error=%v song=%d discord=%d", err, song.Load(), discord.Load())
			}
		})
	}
}
