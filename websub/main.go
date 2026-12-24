package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	cloudtasks "cloud.google.com/go/cloudtasks/apiv2"
	"cloud.google.com/go/storage"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := LoadConfig()
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	channelSource := cfg.ChannelsCSVPath
	if channelSource == "" {
		channelSource = "embedded:channels.csv"
	}
	channels, channelsByID, err := LoadChannels(cfg.ChannelsCSVPath)
	if err != nil {
		slog.Error("failed to load channels", "source", channelSource, "error", err)
		os.Exit(1)
	}
	slog.Info("loaded channels", "count", len(channels), "source", channelSource)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ytClient, err := NewGoogleYouTubeClient(ctx, cfg.YouTubeAPIKey)
	if err != nil {
		slog.Error("failed to initialize youtube client", "error", err)
		os.Exit(1)
	}

	var (
		store         FeedStore
		gcsClient     *storage.Client
		taskPublisher FeedTaskPublisher
	)
	switch cfg.StorageMode {
	case "gcs":
		gcsClient, err = storage.NewClient(ctx)
		if err != nil {
			slog.Error("failed to initialize gcs client", "error", err)
			os.Exit(1)
		}
		defer gcsClient.Close()
		store = NewGCSStore(gcsClient, cfg.GCSBucket, cfg.GCSJSONObject)
		slog.Info("configured gcs store", "bucket", cfg.GCSBucket, "object", cfg.GCSJSONObject)
	default:
		store = NewFileStore(cfg.VideosFilePath)
		slog.Info("configured file store", "path", cfg.VideosFilePath)
	}

	if cfg.TasksMode == "cloud_tasks" {
		tasksClient, err := cloudtasks.NewClient(ctx)
		if err != nil {
			slog.Error("failed to initialize cloud tasks client", "error", err)
			os.Exit(1)
		}
		defer tasksClient.Close()
		taskPublisher = NewCloudTasksFeedTaskPublisher(
			tasksClient,
			cfg.TasksProjectID,
			cfg.TasksLocation,
			cfg.TasksQueue,
			cfg.TasksWorkerURL,
		)
		slog.Info("configured cloud tasks publisher", "queue", cfg.TasksQueue, "worker_url", cfg.TasksWorkerURL)
	} else {
		slog.Info("configured inline task publisher")
	}

	db, err := openStreamDB(cfg.DSN, cfg.DBHost)
	if err != nil {
		slog.Error("invalid stream database configuration")
		os.Exit(1)
	}
	defer db.Close()

	srv := NewServer(
		ServerConfig{
			WebSubCallbackURL:        cfg.WebSubCallbackURL,
			WebSubSecret:             cfg.WebSubSecret,
			WebSubHubURL:             cfg.WebSubHubURL,
			WebSubLeaseSeconds:       cfg.WebSubLeaseSeconds,
			AdminToken:               cfg.AdminToken,
			TasksOIDCAudience:        cfg.TasksOIDCAudience,
			TasksServiceAccountEmail: cfg.TasksServiceAccountEmail,
		},
		channels,
		channelsByID,
		store,
		mysqlStreamStore{db: db},
		ytClient,
		&http.Client{Timeout: 15 * time.Second},
		taskPublisher,
		time.Now,
	)

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      300 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("starting websub server", "addr", httpServer.Addr, "storage_mode", cfg.StorageMode)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutting down server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			slog.Error("server shutdown error", "error", err)
			os.Exit(1)
		}
	case err := <-errCh:
		if err != nil {
			slog.Error("server failed", "error", err)
			os.Exit(1)
		}
	}
}
