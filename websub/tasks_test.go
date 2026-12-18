package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingFeedTaskPublisher struct {
	mu    sync.Mutex
	tasks []FeedTask
}

func (p *recordingFeedTaskPublisher) Enqueue(_ context.Context, task FeedTask) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tasks = append(p.tasks, task)
	return nil
}

func (p *recordingFeedTaskPublisher) recorded() []FeedTask {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]FeedTask(nil), p.tasks...)
}

func TestParseFeedTask(t *testing.T) {
	validNotification := `{"kind":"notification","notification":{"upsert_video_ids":["v1"],"delete_video_ids":["v2"]}}`
	task, err := parseFeedTask([]byte(validNotification))
	if err != nil {
		t.Fatalf("parse valid notification task: %v", err)
	}
	if task.Kind != FeedTaskKindNotification || task.Notification == nil {
		t.Fatalf("unexpected task: %+v", task)
	}
	if task.Notification.UpsertVideoIDs[0] != "v1" || task.Notification.DeleteVideoIDs[0] != "v2" {
		t.Fatalf("unexpected notification payload: %+v", task.Notification)
	}

	for _, kind := range []FeedTaskKind{FeedTaskKindRefresh, FeedTaskKindBackfill} {
		body := []byte(`{"kind":"` + string(kind) + `"}`)
		task, err := parseFeedTask(body)
		if err != nil {
			t.Fatalf("parse valid %s task: %v", kind, err)
		}
		if task.Kind != kind {
			t.Fatalf("kind = %q, want %q", task.Kind, kind)
		}
	}

	for name, body := range map[string]string{
		"unknown kind":              `{"kind":"unknown"}`,
		"missing notification data": `{"kind":"notification"}`,
		"empty notification ids":    `{"kind":"notification","notification":{}}`,
		"unexpected payload":        `{"kind":"refresh","notification":{"upsert_video_ids":["v1"]}}`,
		"unknown field":             `{"kind":"refresh","extra":true}`,
		"trailing JSON":             `{"kind":"refresh"} {}`,
		"invalid JSON":              `{`,
	} {
		if _, err := parseFeedTask([]byte(body)); err == nil {
			t.Fatalf("%s should be rejected", name)
		}
	}
}

func TestValidateCloudTasksIdentity(t *testing.T) {
	const serviceAccount = "tasks@example.iam.gserviceaccount.com"
	if err := validateCloudTasksIdentity(map[string]any{
		"email":          serviceAccount,
		"email_verified": true,
	}, serviceAccount); err != nil {
		t.Fatalf("valid identity rejected: %v", err)
	}

	for name, claims := range map[string]map[string]any{
		"wrong service account": {
			"email":          "other@example.iam.gserviceaccount.com",
			"email_verified": true,
		},
		"unverified email": {
			"email":          serviceAccount,
			"email_verified": false,
		},
		"missing email": {
			"email_verified": true,
		},
	} {
		if err := validateCloudTasksIdentity(claims, serviceAccount); err == nil {
			t.Fatalf("%s should be rejected", name)
		}
	}
}

func TestCloudTasksPublisherRejectsOversizedPayload(t *testing.T) {
	publisher := &CloudTasksFeedTaskPublisher{}
	task := NewNotificationFeedTask([]string{strings.Repeat("v", maxFeedTaskBodyBytes)}, nil)

	if err := publisher.Enqueue(context.Background(), task); err == nil {
		t.Fatal("oversized task should be rejected before calling Cloud Tasks")
	}
}

func TestWebSubEnqueuesNotificationWithoutProcessing(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	srv, yt, store, _ := newTestEnv(t, now)
	publisher := &recordingFeedTaskPublisher{}
	srv.taskPublisher = publisher

	yt.videos["v-async"] = RawVideo{
		ID:            "v-async",
		ChannelID:     "UCchan1",
		Title:         "Async Video",
		PrivacyStatus: "public",
		Duration:      "PT10M",
		PublishedAt:   now.Add(-time.Minute),
	}

	body := atomEntryBody("v-async", "UCchan1")
	req := httptest.NewRequest(http.MethodPost, "/websub", bytes.NewReader(body))
	req.Header.Set("X-Hub-Signature", signSHA256("webhook-secret", body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /websub status=%d body=%s", rec.Code, rec.Body.String())
	}
	tasks := publisher.recorded()
	if len(tasks) != 1 || tasks[0].Kind != FeedTaskKindNotification {
		t.Fatalf("unexpected enqueued tasks: %+v", tasks)
	}
	if tasks[0].Notification == nil || len(tasks[0].Notification.UpsertVideoIDs) != 1 || tasks[0].Notification.UpsertVideoIDs[0] != "v-async" {
		t.Fatalf("unexpected notification task: %+v", tasks[0])
	}

	data, err := store.Read(context.Background())
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	videos, err := UnmarshalRSS(data)
	if err != nil {
		t.Fatalf("UnmarshalRSS failed: %v", err)
	}
	if len(videos) != 0 {
		t.Fatalf("endpoint processed the task synchronously: %+v", videos)
	}
}

func TestAdminEndpointsEnqueueFeedTasks(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)

	for _, tc := range []struct {
		path string
		kind FeedTaskKind
	}{
		{path: "/refresh", kind: FeedTaskKindRefresh},
		{path: "/backfill", kind: FeedTaskKindBackfill},
	} {
		srv, _, _, _ := newTestEnv(t, now)
		publisher := &recordingFeedTaskPublisher{}
		srv.taskPublisher = publisher

		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Header.Set("Authorization", "Bearer admin-secret")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("POST %s status=%d body=%s", tc.path, rec.Code, rec.Body.String())
		}
		tasks := publisher.recorded()
		if len(tasks) != 1 || tasks[0].Kind != tc.kind {
			t.Fatalf("POST %s enqueued %+v, want one %s task", tc.path, tasks, tc.kind)
		}
	}
}

func TestFeedTaskEndpointRejectsMissingOIDCToken(t *testing.T) {
	now := time.Date(2026, 5, 10, 12, 0, 0, 0, JST)
	srv, _, _, _ := newTestEnv(t, now)

	req := httptest.NewRequest(http.MethodPost, "/tasks/update", bytes.NewReader([]byte(`{"kind":"refresh"}`)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /tasks/update status=%d, want 401", rec.Code)
	}
}
