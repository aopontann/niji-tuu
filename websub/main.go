package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"

	"cloud.google.com/go/storage"
)

type Config struct {
	Port          string
	Bucket        string
	Object        string
	ChannelsPath  string
	CallbackURL   string
	Secret        string
	VerifyToken   string
	AdminToken    string
	YouTubeAPIKey string
}

func main() {
	config, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	storageClient, err := storage.NewClient(ctx, storage.WithJSONReads())
	if err != nil {
		log.Fatalf("create cloud storage client: %v", err)
	}
	defer storageClient.Close()

	youTubeClient, err := NewYouTubeClient(ctx, config.YouTubeAPIKey)
	if err != nil {
		log.Fatalf("create youtube client: %v", err)
	}

	service := &Service{
		store:        NewGCSStateStore(storageClient, config.Bucket, config.Object),
		fetcher:      youTubeClient,
		channelsPath: config.ChannelsPath,
		secret:       config.Secret,
		verifyToken:  config.VerifyToken,
		callbackURL:  config.CallbackURL,
		hubURL:       "https://pubsubhubbub.appspot.com/subscribe",
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		now:          time.Now,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /websub", service.HandleWebSubVerify)
	mux.HandleFunc("POST /websub", service.HandleWebSubNotify)
	mux.HandleFunc("POST /refresh", requireAdminToken(config.AdminToken, service.HandleRefresh))
	mux.HandleFunc("POST /subscribe", requireAdminToken(config.AdminToken, service.HandleSubscribe))

	log.Printf("serving websub service on port %s", config.Port)
	server := &http.Server{
		Addr:              ":" + config.Port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

func loadConfig() (Config, error) {
	config := Config{
		Port:          envOrDefault("PORT", "8080"),
		Bucket:        os.Getenv("GCS_BUCKET"),
		Object:        envOrDefault("GCS_OBJECT", "youtube/videos.json"),
		ChannelsPath:  os.Getenv("CHANNELS_CSV"),
		CallbackURL:   os.Getenv("WEBSUB_CALLBACK_URL"),
		Secret:        os.Getenv("WEBSUB_SECRET"),
		VerifyToken:   os.Getenv("WEBSUB_VERIFY_TOKEN"),
		AdminToken:    os.Getenv("ADMIN_TOKEN"),
		YouTubeAPIKey: os.Getenv("YOUTUBE_API_KEY"),
	}

	if config.Bucket == "" {
		return Config{}, fmt.Errorf("GCS_BUCKET is required")
	}
	if config.CallbackURL == "" {
		return Config{}, fmt.Errorf("WEBSUB_CALLBACK_URL is required")
	}
	callbackURL, err := url.Parse(config.CallbackURL)
	if err != nil || callbackURL.Scheme != "https" || callbackURL.Host == "" {
		return Config{}, fmt.Errorf("WEBSUB_CALLBACK_URL must be a valid https URL")
	}
	if config.Secret == "" {
		return Config{}, fmt.Errorf("WEBSUB_SECRET is required")
	}
	if config.VerifyToken == "" {
		return Config{}, fmt.Errorf("WEBSUB_VERIFY_TOKEN is required")
	}
	if config.AdminToken == "" {
		return Config{}, fmt.Errorf("ADMIN_TOKEN is required")
	}
	if config.YouTubeAPIKey == "" {
		return Config{}, fmt.Errorf("YOUTUBE_API_KEY is required")
	}
	return config, nil
}

func envOrDefault(name, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	return value
}
