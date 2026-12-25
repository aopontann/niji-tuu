package newvideo

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"google.golang.org/api/youtube/v3"
)

type Video struct {
	ID             string
	Snippet        youtube.VideoSnippet
	Status         youtube.VideoStatus
	ContentDetails youtube.VideoContentDetails
	Statistics     struct {
		ViewCount *uint64 `json:"viewCount,string"`
	}
	LiveStreamingDetails *LiveDetails
}

type LiveDetails struct {
	ScheduledStartTime string
	ActualStartTime    string
	ActualEndTime      string
	ConcurrentViewers  *uint64 `json:"concurrentViewers,string"`
}

func FetchVideos(key string, ids []string) ([]Video, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	var videos []Video
	for batch := range slices.Chunk(ids, 50) {
		query := url.Values{
			"part": {"snippet,contentDetails,liveStreamingDetails,statistics,status"},
			"id":   {strings.Join(batch, ",")},
		}
		req, err := http.NewRequest(http.MethodGet, "https://www.googleapis.com/youtube/v3/videos?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-Goog-Api-Key", key)
		items, err := fetchBatch(client, req)
		if err != nil {
			return nil, err
		}
		videos = append(videos, items...)
	}
	return videos, nil
}

func fetchBatch(client *http.Client, req *http.Request) ([]Video, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("YouTube videos.list: %s", resp.Status)
	}
	var result struct{ Items []Video }
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return result.Items, nil
}
