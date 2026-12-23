package newvideo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"google.golang.org/api/option"
	"google.golang.org/api/pubsub/v1"
)

type event struct {
	VideoIDs []string `json:"video_ids"`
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
