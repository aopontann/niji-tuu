package main

import (
	"reflect"
	"time"
)

type BroadcastStatus string

const (
	BroadcastStatusUpcoming BroadcastStatus = "upcoming"
	BroadcastStatusLive     BroadcastStatus = "live"
	BroadcastStatusEnded    BroadcastStatus = "ended"
	BroadcastStatusVideo    BroadcastStatus = "video"
)

const (
	stateSchemaVersion = 1
	retentionWindow    = 24 * time.Hour
)

type Video struct {
	VideoID            string          `json:"video_id"`
	ChannelID          string          `json:"channel_id"`
	ChannelTitle       string          `json:"channel_title"`
	Title              string          `json:"title"`
	Description        string          `json:"description"`
	URL                string          `json:"url"`
	PublishedAt        time.Time       `json:"published_at"`
	BroadcastStatus    BroadcastStatus `json:"broadcast_status"`
	APIConfirmed       bool            `json:"api_confirmed"`
	ScheduledStartTime *time.Time      `json:"scheduled_start_time"`
	ActualStartTime    *time.Time      `json:"actual_start_time"`
	ActualEndTime      *time.Time      `json:"actual_end_time"`
	Duration           string          `json:"duration"`
	ThumbnailURL       string          `json:"thumbnail_url"`
	FirstSeenAt        time.Time       `json:"first_seen_at"`
	LastSeenAt         time.Time       `json:"last_seen_at"`
	LastRefreshedAt    *time.Time      `json:"last_refreshed_at"`
}

type State struct {
	SchemaVersion int              `json:"schema_version"`
	UpdatedAt     time.Time        `json:"updated_at"`
	Videos        map[string]Video `json:"videos"`
}

func emptyState() State {
	return State{
		SchemaVersion: stateSchemaVersion,
		Videos:        map[string]Video{},
	}
}

func upsertVideo(state *State, video Video, now time.Time) {
	existing, ok := state.Videos[video.VideoID]
	if ok && existing.APIConfirmed && !video.APIConfirmed {
		existing.LastSeenAt = now
		state.Videos[video.VideoID] = existing
		return
	}
	if ok {
		video.FirstSeenAt = existing.FirstSeenAt
		video.LastRefreshedAt = existing.LastRefreshedAt
	}
	if video.FirstSeenAt.IsZero() {
		video.FirstSeenAt = now
	}
	video.LastSeenAt = now
	if video.APIConfirmed {
		lastRefreshedAt := now
		video.LastRefreshedAt = &lastRefreshedAt
	}
	state.Videos[video.VideoID] = video
}

func applyRefreshedVideos(state *State, baseline State, videos []Video, requestedIDs map[string]bool, enabledChannels map[string]bool, now time.Time) {
	returnedIDs := make(map[string]bool, len(videos))
	for _, video := range videos {
		returnedIDs[video.VideoID] = true
		before, existedBefore := baseline.Videos[video.VideoID]
		current, existsNow := state.Videos[video.VideoID]
		changedConcurrently := existedBefore != existsNow || (existedBefore && !reflect.DeepEqual(before, current))
		if !changedConcurrently {
			upsertVideo(state, video, now)
		}
	}

	for id, existing := range state.Videos {
		if !enabledChannels[existing.ChannelID] {
			delete(state.Videos, id)
			continue
		}
		if requestedIDs[id] && !returnedIDs[id] {
			before, existedBefore := baseline.Videos[id]
			unchanged := existedBefore && reflect.DeepEqual(before, existing)
			if unchanged {
				if existing.APIConfirmed || now.Sub(existing.FirstSeenAt) > retentionWindow {
					delete(state.Videos, id)
				}
				continue
			}
		}
		if expiredVideo(existing, now) {
			delete(state.Videos, id)
		}
	}
}

func pruneState(state *State, enabledChannels map[string]bool, now time.Time, protectedIDs map[string]bool) {
	for id, video := range state.Videos {
		if protectedIDs[id] {
			continue
		}
		if !enabledChannels[video.ChannelID] || expiredVideo(video, now) {
			delete(state.Videos, id)
		}
	}
}

func expiredVideo(video Video, now time.Time) bool {
	switch video.BroadcastStatus {
	case BroadcastStatusUpcoming, BroadcastStatusLive:
		return false
	case BroadcastStatusEnded:
		if video.ActualEndTime != nil {
			return now.Sub(*video.ActualEndTime) > retentionWindow
		}
	case BroadcastStatusVideo:
		if !video.PublishedAt.IsZero() {
			return now.Sub(video.PublishedAt) > retentionWindow
		}
	}
	return now.Sub(video.FirstSeenAt) > retentionWindow
}
