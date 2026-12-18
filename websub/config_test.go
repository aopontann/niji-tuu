package main

import (
	"strings"
	"testing"
)

func TestLoadConfigCloudTasksValidation(t *testing.T) {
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
