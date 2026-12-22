package newvideo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"
	"google.golang.org/api/pubsub/v1"
)

type event struct {
	VideoIDs []string `json:"video_ids"`
}

func Publish(ids []string) error {
	return publish(os.Getenv("NEW_VIDEO_TOPIC"), ids)
}

func publish(topic string, ids []string, opts ...option.ClientOption) error {
	if topic == "" {
		return errors.New("NEW_VIDEO_TOPIC is required")
	}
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

func PushHandler(job func([]string) error) http.HandlerFunc {
	return pushHandler(os.Getenv("NEW_VIDEO_PUSH_AUDIENCE"), os.Getenv("NEW_VIDEO_PUSH_EMAIL"), idtoken.Validate, job)
}

type validateToken func(context.Context, string, string) (*idtoken.Payload, error)

func pushHandler(audience, email string, validate validateToken, job func([]string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if audience == "" || email == "" {
			slog.Error("NEW_VIDEO_PUSH_AUDIENCE and NEW_VIDEO_PUSH_EMAIL are required")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		payload, err := validate(r.Context(), token, audience)
		if err != nil || payload.Issuer != "https://accounts.google.com" ||
			payload.Claims["email"] != email || payload.Claims["email_verified"] != true {
			w.WriteHeader(http.StatusForbidden)
			return
		}

		var batch event
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 10_000_000))
		if err == nil {
			err = json.Unmarshal(data, &batch)
		}
		if err == nil && (len(batch.VideoIDs) == 0 || slices.Contains(batch.VideoIDs, "")) {
			err = errors.New("video_ids must contain non-empty IDs")
		}
		if err == nil {
			err = job(batch.VideoIDs)
		}
		if err != nil {
			slog.Error("新着動画の処理に失敗しました", "video_ids", batch.VideoIDs, "error", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
