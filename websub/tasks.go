package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	cloudtasks "cloud.google.com/go/cloudtasks/apiv2"
	"cloud.google.com/go/cloudtasks/apiv2/cloudtaskspb"
	"google.golang.org/api/idtoken"
)

const maxFeedTaskBodyBytes = 90 << 10 // Stay below the Cloud Tasks 100 KB task size limit.

type FeedTaskKind string

const (
	FeedTaskKindNotification FeedTaskKind = "notification"
	FeedTaskKindRefresh      FeedTaskKind = "refresh"
	FeedTaskKindBackfill     FeedTaskKind = "backfill"
)

type NotificationFeedTask struct {
	UpsertVideoIDs []string `json:"upsert_video_ids,omitempty"`
	DeleteVideoIDs []string `json:"delete_video_ids,omitempty"`
}

type FeedTask struct {
	Kind         FeedTaskKind          `json:"kind"`
	Notification *NotificationFeedTask `json:"notification,omitempty"`
}

func NewNotificationFeedTask(upsertVideoIDs, deleteVideoIDs []string) FeedTask {
	return FeedTask{
		Kind: FeedTaskKindNotification,
		Notification: &NotificationFeedTask{
			UpsertVideoIDs: upsertVideoIDs,
			DeleteVideoIDs: deleteVideoIDs,
		},
	}
}

func (t FeedTask) Validate() error {
	switch t.Kind {
	case FeedTaskKindNotification:
		if t.Notification == nil {
			return errors.New("notification task payload is required")
		}
		if len(t.Notification.UpsertVideoIDs) == 0 && len(t.Notification.DeleteVideoIDs) == 0 {
			return errors.New("notification task must contain at least one video id")
		}
	case FeedTaskKindRefresh, FeedTaskKindBackfill:
		if t.Notification != nil {
			return fmt.Errorf("%s task must not contain a notification payload", t.Kind)
		}
	default:
		return fmt.Errorf("unknown feed task kind %q", t.Kind)
	}
	return nil
}

func parseFeedTask(data []byte) (FeedTask, error) {
	var task FeedTask
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&task); err != nil {
		return FeedTask{}, fmt.Errorf("decode feed task: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return FeedTask{}, errors.New("decode feed task: trailing JSON data")
	}
	if err := task.Validate(); err != nil {
		return FeedTask{}, err
	}
	return task, nil
}

type FeedTaskPublisher interface {
	Enqueue(ctx context.Context, task FeedTask) error
}

type inlineFeedTaskPublisher struct {
	processor *Server
}

func (p inlineFeedTaskPublisher) Enqueue(ctx context.Context, task FeedTask) error {
	return p.processor.processFeedTask(ctx, task)
}

type CloudTasksFeedTaskPublisher struct {
	client    *cloudtasks.Client
	queuePath string
	workerURL string
}

func NewCloudTasksFeedTaskPublisher(client *cloudtasks.Client, projectID, location, queue, workerURL string) *CloudTasksFeedTaskPublisher {
	return &CloudTasksFeedTaskPublisher{
		client:    client,
		queuePath: fmt.Sprintf("projects/%s/locations/%s/queues/%s", projectID, location, queue),
		workerURL: workerURL,
	}
}

func (p *CloudTasksFeedTaskPublisher) Enqueue(ctx context.Context, task FeedTask) error {
	if err := task.Validate(); err != nil {
		return err
	}
	body, err := json.Marshal(task)
	if err != nil {
		return fmt.Errorf("encode feed task: %w", err)
	}
	if len(body) > maxFeedTaskBodyBytes {
		return fmt.Errorf("feed task payload is %d bytes, maximum is %d", len(body), maxFeedTaskBodyBytes)
	}

	req := &cloudtaskspb.CreateTaskRequest{
		Parent: p.queuePath,
		Task: &cloudtaskspb.Task{
			MessageType: &cloudtaskspb.Task_HttpRequest{
				HttpRequest: &cloudtaskspb.HttpRequest{
					Url:        p.workerURL,
					HttpMethod: cloudtaskspb.HttpMethod_POST,
					Headers: map[string]string{
						"Content-Type": "application/json",
					},
					Body: body,
				},
			},
		},
	}
	if _, err := p.client.CreateTask(ctx, req); err != nil {
		return fmt.Errorf("create cloud task: %w", err)
	}
	return nil
}

func validateCloudTasksOIDC(ctx context.Context, authorizationHeader, audience, serviceAccountEmail string) error {
	token, ok := strings.CutPrefix(strings.TrimSpace(authorizationHeader), "Bearer ")
	if !ok || token == "" {
		return errors.New("missing bearer token")
	}

	payload, err := idtoken.Validate(ctx, token, audience)
	if err != nil {
		return fmt.Errorf("validate oidc token: %w", err)
	}
	return validateCloudTasksIdentity(payload.Claims, serviceAccountEmail)
}

func validateCloudTasksIdentity(claims map[string]any, serviceAccountEmail string) error {
	email, _ := claims["email"].(string)
	emailVerified, _ := claims["email_verified"].(bool)
	if email != serviceAccountEmail || !emailVerified {
		return errors.New("oidc token service account mismatch")
	}
	return nil
}
