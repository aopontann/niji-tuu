package internal

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
	"time"

	"google.golang.org/api/youtube/v3"
)

func TestTaskID(t *testing.T) {
	base := TaskInfo{
		Video:      youtube.Video{Id: "video-1"},
		URL:        "https://example.com/notify",
		MinutesAgo: time.Hour,
	}
	id := taskID(&base)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(id) {
		t.Fatalf("invalid task ID format: %q", id)
	}
	for _, start := range []string{"2026-01-01T00:00:00Z", "2026-01-02T12:00:00Z"} {
		scheduled := base
		scheduled.Video.LiveStreamingDetails = &youtube.VideoLiveStreamingDetails{ScheduledStartTime: start}
		if id != taskID(&scheduled) {
			t.Errorf("scheduled start time %q changed the task ID", start)
		}
	}
	for _, change := range []TaskInfo{
		{Video: youtube.Video{Id: "video-2"}, URL: base.URL, MinutesAgo: base.MinutesAgo},
		{Video: base.Video, URL: "https://example.com/other", MinutesAgo: base.MinutesAgo},
		{Video: base.Video, URL: base.URL, MinutesAgo: time.Minute},
	} {
		if id == taskID(&change) {
			t.Errorf("different notification produced the same task ID: %+v", change)
		}
	}
}

func TestCreateTask(t *testing.T) {
	// videos := loadTestVideos(t)

	task, err := NewTask()
	if err != nil {
		t.Fatal(err)
	}

	videos := loadTestVideos(t)

	for _, v := range videos.Items {
		err = task.Create(&TaskInfo{
			Video:      *v,
			QueueID:    os.Getenv("DISCORD_QUEUE_ID"), //SONG_QUEUE_IDは指定しないように
			URL:        os.Getenv("DISCORD_URL"),
			MinutesAgo: time.Hour,
		})
		if err != nil {
			t.Error(err)
		}
	}
}

func loadTestVideos(t *testing.T) *youtube.VideoListResponse {
	t.Helper()
	var videos youtube.VideoListResponse
	data, err := os.ReadFile("testdata/videos.json")
	if err != nil {
		t.Fatalf("Failed to read test data: %v", err)
	}
	if err := json.Unmarshal(data, &videos); err != nil {
		t.Fatalf("Failed to unmarshal test data: %v", err)
	}
	if len(videos.Items) == 0 {
		t.Fatal("Test data contains no video items")
	}
	return &videos
}
