package main

import (
	"strings"
	"testing"
)

func TestLoadConfigCloudTasksValidation(t *testing.T) {
	t.Setenv("DSN", "test")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("YOUTUBE_API_KEY", "youtube-key")
	t.Setenv("ADMIN_TOKEN", "admin-token")
	t.Setenv("TASKS_MODE", "cloud_tasks")
	for _, name := range []string{
		"TASKS_PROJECT_ID",
		"TASKS_LOCATION",
		"TASKS_QUEUE",
		"TASKS_WORKER_URL",
		"TASKS_OIDC_AUDIENCE",
		"TASKS_SERVICE_ACCOUNT",
	} {
		t.Setenv(name, "")
	}

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("cloud_tasks mode without task settings should fail")
	}
	for _, name := range []string{
		"TASKS_PROJECT_ID",
		"TASKS_LOCATION",
		"TASKS_QUEUE",
		"TASKS_WORKER_URL",
		"TASKS_OIDC_AUDIENCE",
		"TASKS_SERVICE_ACCOUNT",
	} {
		if !strings.Contains(err.Error(), name) {
			t.Fatalf("error %q does not contain %s", err, name)
		}
	}

	t.Setenv("TASKS_PROJECT_ID", "project")
	t.Setenv("TASKS_LOCATION", "asia-northeast1")
	t.Setenv("TASKS_QUEUE", "feed-updates")
	t.Setenv("TASKS_WORKER_URL", "https://example.run.app/tasks/update")
	t.Setenv("TASKS_OIDC_AUDIENCE", "https://example.run.app")
	t.Setenv("TASKS_SERVICE_ACCOUNT", "tasks@example.iam.gserviceaccount.com")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("valid cloud_tasks config failed: %v", err)
	}
	if cfg.TasksMode != "cloud_tasks" || cfg.TasksQueue != "feed-updates" {
		t.Fatalf("unexpected tasks config: %+v", cfg)
	}
}

func TestLoadConfigJSONStorage(t *testing.T) {
	t.Setenv("DSN", "test")
	t.Setenv("DB_HOST", "localhost")
	t.Setenv("YOUTUBE_API_KEY", "test")
	t.Setenv("ADMIN_TOKEN", "test")
	t.Setenv("STORAGE_MODE", "gcs")
	t.Setenv("GCS_BUCKET", "bucket")
	t.Setenv("GCS_OBJECT", "v1/videos.json")
	for _, path := range []string{"", "rss.xml", "v2/videos.json"} {
		t.Setenv("GCS_JSON_OBJECT", path)
		if _, err := LoadConfig(); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	t.Setenv("GCS_JSON_OBJECT", "v1/videos.json")
	if _, err := LoadConfig(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STORAGE_MODE", "file")
	t.Setenv("VIDEOS_FILE_PATH", "test.json")
	t.Setenv("K_SERVICE", "")
	if cfg, err := LoadConfig(); err != nil || cfg.VideosFilePath != "test.json" {
		t.Fatal(err)
	}
	t.Setenv("K_SERVICE", "production")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("file mode on Cloud Run")
	}
}
