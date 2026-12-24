package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const defaultWebSubLeaseSeconds = 864000 // 10 days

// Config holds runtime configuration parsed from environment variables.
type Config struct {
	Port                     string
	ChannelsCSVPath          string
	YouTubeAPIKey            string
	DSN                      string
	DBHost                   string
	StorageMode              string
	GCSBucket                string
	GCSJSONObject            string
	VideosFilePath           string
	WebSubCallbackURL        string
	WebSubSecret             string
	WebSubHubURL             string
	WebSubLeaseSeconds       int
	AdminToken               string
	TasksMode                string
	TasksProjectID           string
	TasksLocation            string
	TasksQueue               string
	TasksWorkerURL           string
	TasksOIDCAudience        string
	TasksServiceAccountEmail string
}

// LoadConfig parses and validates environment variables into Config.
func LoadConfig() (Config, error) {
	gcsBucket := strings.TrimSpace(os.Getenv("GCS_BUCKET"))
	storageMode := strings.ToLower(strings.TrimSpace(os.Getenv("STORAGE_MODE")))
	if storageMode == "" {
		if gcsBucket != "" {
			storageMode = "gcs"
		} else {
			storageMode = "file"
		}
	}

	leaseSeconds := defaultWebSubLeaseSeconds
	if raw := strings.TrimSpace(os.Getenv("WEBSUB_LEASE_SECONDS")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return Config{}, fmt.Errorf("invalid WEBSUB_LEASE_SECONDS %q: must be a positive integer", raw)
		}
		leaseSeconds = n
	}

	cfg := Config{
		Port:                     envOrDefault("PORT", "8080"),
		ChannelsCSVPath:          strings.TrimSpace(os.Getenv("CHANNELS_CSV_PATH")),
		YouTubeAPIKey:            strings.TrimSpace(os.Getenv("YOUTUBE_API_KEY")),
		DSN:                      strings.TrimSpace(os.Getenv("DSN")),
		DBHost:                   strings.TrimSpace(os.Getenv("DB_HOST")),
		StorageMode:              storageMode,
		GCSBucket:                gcsBucket,
		GCSJSONObject:            os.Getenv("GCS_JSON_OBJECT"),
		VideosFilePath:           envOrDefault("VIDEOS_FILE_PATH", "videos.json"),
		WebSubCallbackURL:        strings.TrimSpace(os.Getenv("WEBSUB_CALLBACK_URL")),
		WebSubSecret:             strings.TrimSpace(os.Getenv("WEBSUB_SECRET")),
		WebSubHubURL:             envOrDefault("WEBSUB_HUB_URL", DefaultHubURL),
		WebSubLeaseSeconds:       leaseSeconds,
		AdminToken:               strings.TrimSpace(os.Getenv("ADMIN_TOKEN")),
		TasksMode:                strings.ToLower(envOrDefault("TASKS_MODE", "inline")),
		TasksProjectID:           strings.TrimSpace(os.Getenv("TASKS_PROJECT_ID")),
		TasksLocation:            strings.TrimSpace(os.Getenv("TASKS_LOCATION")),
		TasksQueue:               strings.TrimSpace(os.Getenv("TASKS_QUEUE")),
		TasksWorkerURL:           strings.TrimSpace(os.Getenv("TASKS_WORKER_URL")),
		TasksOIDCAudience:        strings.TrimSpace(os.Getenv("TASKS_OIDC_AUDIENCE")),
		TasksServiceAccountEmail: strings.TrimSpace(os.Getenv("TASKS_SERVICE_ACCOUNT")),
	}

	if cfg.YouTubeAPIKey == "" {
		return Config{}, errors.New("YOUTUBE_API_KEY is required")
	}
	if cfg.AdminToken == "" {
		return Config{}, errors.New("ADMIN_TOKEN is required")
	}
	if cfg.DSN == "" || cfg.DBHost == "" {
		return Config{}, errors.New("DSN and DB_HOST are required")
	}
	switch cfg.StorageMode {
	case "file":
		if os.Getenv("K_SERVICE") != "" {
			return Config{}, errors.New("Cloud Run requires GCS storage")
		}
	case "gcs":
		if cfg.GCSJSONObject != "v1/videos.json" {
			return Config{}, errors.New("GCS_JSON_OBJECT must be v1/videos.json")
		}
		if cfg.GCSBucket == "" {
			return Config{}, errors.New("GCS_BUCKET is required when STORAGE_MODE=gcs")
		}
	default:
		return Config{}, fmt.Errorf("invalid STORAGE_MODE %q: must be \"gcs\" or \"file\"", cfg.StorageMode)
	}

	switch cfg.TasksMode {
	case "inline":
	case "cloud_tasks":
		required := []struct {
			name  string
			value string
		}{
			{"TASKS_PROJECT_ID", cfg.TasksProjectID},
			{"TASKS_LOCATION", cfg.TasksLocation},
			{"TASKS_QUEUE", cfg.TasksQueue},
			{"TASKS_WORKER_URL", cfg.TasksWorkerURL},
			{"TASKS_OIDC_AUDIENCE", cfg.TasksOIDCAudience},
			{"TASKS_SERVICE_ACCOUNT", cfg.TasksServiceAccountEmail},
		}
		missing := make([]string, 0, len(required))
		for _, field := range required {
			if field.value == "" {
				missing = append(missing, field.name)
			}
		}
		if len(missing) > 0 {
			return Config{}, fmt.Errorf("%s are required when TASKS_MODE=cloud_tasks", strings.Join(missing, ", "))
		}
	default:
		return Config{}, fmt.Errorf("invalid TASKS_MODE %q: must be \"cloud_tasks\" or \"inline\"", cfg.TasksMode)
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
