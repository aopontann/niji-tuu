package main

import (
	"testing"
	"time"
)

func TestApplyRefreshedVideosRetentionRules(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	channelID := testChannelID()
	endedAt := now.Add(-23 * time.Hour)
	oldEndedAt := now.Add(-25 * time.Hour)

	state := emptyState()
	for id, video := range map[string]Video{
		"upcoming":     baseVideo("upcoming", channelID, BroadcastStatusUpcoming, now.Add(-48*time.Hour)),
		"live":         baseVideo("live", channelID, BroadcastStatusLive, now.Add(-48*time.Hour)),
		"ended-recent": baseVideo("ended-recent", channelID, BroadcastStatusEnded, now.Add(-48*time.Hour)),
		"ended-old":    baseVideo("ended-old", channelID, BroadcastStatusEnded, now.Add(-48*time.Hour)),
		"video-recent": baseVideo("video-recent", channelID, BroadcastStatusVideo, now.Add(-23*time.Hour)),
		"video-old":    baseVideo("video-old", channelID, BroadcastStatusVideo, now.Add(-25*time.Hour)),
		"unrequested":  baseVideo("unrequested", channelID, BroadcastStatusVideo, now.Add(-time.Hour)),
	} {
		video.FirstSeenAt = now.Add(-2 * time.Hour)
		state.Videos[id] = video
	}
	endedRecent := state.Videos["ended-recent"]
	endedRecent.ActualEndTime = &endedAt
	state.Videos["ended-recent"] = endedRecent
	endedOld := state.Videos["ended-old"]
	endedOld.ActualEndTime = &oldEndedAt
	state.Videos["ended-old"] = endedOld

	baseline := copyState(state)
	applyRefreshedVideos(&state, baseline, nil, nil, map[string]bool{channelID: true}, now)

	for _, id := range []string{"upcoming", "live", "ended-recent", "video-recent", "unrequested"} {
		if _, ok := state.Videos[id]; !ok {
			t.Fatalf("expected %s to remain", id)
		}
	}
	for _, id := range []string{"ended-old", "video-old"} {
		if _, ok := state.Videos[id]; ok {
			t.Fatalf("expected %s to be removed", id)
		}
	}
}

func TestApplyRefreshedVideosPreservesFirstSeen(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	firstSeen := now.Add(-2 * time.Hour)
	channelID := testChannelID()
	state := emptyState()
	existing := baseVideo("video", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	existing.FirstSeenAt = firstSeen
	state.Videos[existing.VideoID] = existing

	refreshed := baseVideo("video", channelID, BroadcastStatusVideo, now.Add(-time.Hour))
	baseline := copyState(state)
	applyRefreshedVideos(&state, baseline, []Video{refreshed}, map[string]bool{"video": true}, map[string]bool{channelID: true}, now)

	got := state.Videos["video"]
	if !got.FirstSeenAt.Equal(firstSeen) {
		t.Fatalf("FirstSeenAt = %s, want %s", got.FirstSeenAt, firstSeen)
	}
	if got.LastRefreshedAt == nil || !got.LastRefreshedAt.Equal(now) {
		t.Fatalf("LastRefreshedAt = %v, want %s", got.LastRefreshedAt, now)
	}
}

func baseVideo(id, channelID string, status BroadcastStatus, publishedAt time.Time) Video {
	return Video{
		VideoID:         id,
		ChannelID:       channelID,
		Title:           id,
		PublishedAt:     publishedAt,
		BroadcastStatus: status,
		APIConfirmed:    true,
	}
}

func testChannelID() string {
	return "UCaaaaaaaaaaaaaaaaaaaaaa"
}
