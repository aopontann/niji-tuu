package newvideo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"google.golang.org/api/option"
	"google.golang.org/api/pubsub/v1"
)

type event struct {
	VideoIDs []string `json:"video_ids"`
}

const messagePublished = "google.cloud.pubsub.topic.v1.messagePublished"

func EventarcHandler(job func([]string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		eventID := r.Header.Get("Ce-Id")
		if eventID == "" || r.Header.Get("Ce-Type") != messagePublished {
			http.Error(w, "expected a Pub/Sub CloudEvent", http.StatusBadRequest)
			return
		}

		ids, err := eventarcVideoIDs(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			slog.Error("invalid new video event", "event_id", eventID, "error", err)
			http.Error(w, "invalid new video event", http.StatusBadRequest)
			return
		}
		if err := job(ids); err != nil {
			slog.Error("new video job failed", "event_id", eventID, "video_ids", ids, "error", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func eventarcVideoIDs(body io.Reader) ([]string, error) {
	var envelope struct {
		Message struct {
			Data []byte `json:"data"`
		} `json:"message"`
	}
	if err := json.NewDecoder(body).Decode(&envelope); err != nil {
		return nil, err
	}
	var batch event
	if err := json.Unmarshal(envelope.Message.Data, &batch); err != nil {
		return nil, err
	}
	if len(batch.VideoIDs) == 0 {
		return nil, errors.New("empty video_ids")
	}
	for _, id := range batch.VideoIDs {
		if id == "" {
			return nil, errors.New("video_ids must not contain empty IDs")
		}
	}
	return batch.VideoIDs, nil
}

func Publish(topic string, ids []string) error {
	return publish(topic, ids)
}

func publish(topic string, ids []string, opts ...option.ClientOption) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	service, err := pubsub.NewService(ctx, opts...)
	if err != nil {
		return err
	}
	data, err := json.Marshal(event{VideoIDs: ids})
	if err != nil {
		return err
	}
	_, err = service.Projects.Topics.Publish(topic, &pubsub.PublishRequest{
		Messages: []*pubsub.PubsubMessage{{Data: base64.StdEncoding.EncodeToString(data)}},
	}).Context(ctx).Do()
	return err
}
