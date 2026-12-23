package main

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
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
		ids, err := videoIDs(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			logger.Error("invalid new video event", "event_id", id, "error", err)
		} else {
			logger.Info("new video event", "event_id", id, "video_ids", ids)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func videoIDs(body io.Reader) ([]string, error) {
	var envelope struct {
		Message struct {
			Data []byte `json:"data"`
		} `json:"message"`
	}
	if err := json.NewDecoder(body).Decode(&envelope); err != nil {
		return nil, err
	}
	var batch struct {
		IDs []string `json:"video_ids"`
	}
	if err := json.Unmarshal(envelope.Message.Data, &batch); err != nil {
		return nil, err
	}
	if len(batch.IDs) == 0 {
		return nil, errors.New("empty video_ids")
	}
	return batch.IDs, nil
}
