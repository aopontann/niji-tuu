package main

import (
	"log/slog"
	"net/http"
	"os"

	"github.com/aopontann/niji-tuu/internal/newvideo"
)

const messagePublished = "google.cloud.pubsub.topic.v1.messagePublished"

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", receive(logger))
	if err := http.ListenAndServe(":"+port, mux); err != nil {
		logger.Error("listen failed", "error", err)
		os.Exit(1)
	}
}

func receive(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("Ce-Id")
		if id == "" || r.Header.Get("Ce-Type") != messagePublished {
			http.Error(w, "expected a Pub/Sub CloudEvent", http.StatusBadRequest)
			return
		}
		ids, err := newvideo.DecodeEventarc(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			logger.Error("invalid new video event", "event_id", id, "error", err)
		} else {
			logger.Info("new video event", "event_id", id, "video_ids", ids)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
