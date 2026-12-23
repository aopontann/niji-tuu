package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestNotifyNewVideos(t *testing.T) {
	ids := []string{"a", "b"}
	const topic = "projects/example/topics/new-video-eventarc-test"
	for _, tc := range []struct {
		name, topic                        string
		ids                                []string
		failWebhook, failPublish           bool
		wantSong, wantDiscord, wantPublish int32
	}{
		{"legacy only", "", ids, false, false, 1, 1, 0},
		{"empty batch", topic, nil, false, false, 0, 0, 0},
		{"parallel", topic, ids, false, false, 1, 1, 1},
		{"publish failure", topic, ids, false, true, 1, 1, 1},
		{"webhook failure", topic, ids, true, false, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var song, discord, published atomic.Int32
			webhookStarted := make(chan struct{})
			publishStarted := make(chan struct{})
			await := func(started <-chan struct{}) {
				select {
				case <-started:
				case <-time.After(2 * time.Second):
					t.Error("webhook and publish did not overlap")
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Query().Get("v") != "a,b" {
					t.Errorf("unexpected webhook %s %s", r.Method, r.URL)
				}
				switch r.URL.Path {
				case "/song":
					if song.Add(1) == 1 && tc.wantPublish > 0 {
						close(webhookStarted)
						await(publishStarted)
					}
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
			err := notifyNewVideos(tc.ids, func(target string, batch []string) error {
				if published.Add(1) == 1 {
					close(publishStarted)
					await(webhookStarted)
				}
				if target != topic || !slices.Equal(batch, ids) {
					t.Errorf("topic=%q batch=%v", target, batch)
				}
				if tc.failPublish {
					return errors.New("publish failed")
				}
				return nil
			})
			if (err != nil) != tc.failWebhook || song.Load() != tc.wantSong || discord.Load() != tc.wantDiscord || published.Load() != tc.wantPublish {
				t.Fatalf("error=%v song=%d discord=%d publish=%d", err, song.Load(), discord.Load(), published.Load())
			}
		})
	}
}
