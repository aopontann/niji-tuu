package main

import (
	"os"
	"slices"
	"time"

	"github.com/aopontann/niji-tuu/internal"
	"github.com/aopontann/niji-tuu/internal/newvideo"
	"github.com/jmoiron/sqlx"
	"google.golang.org/api/youtube/v3"
)

// ConvertVideos youtube.Videoをinternal.videoに変換する関数
func ConvertVideos(videos []youtube.Video) []internal.Video {
	var res []internal.Video
	for _, v := range videos {
		var datetime string
		if v.LiveStreamingDetails != nil && v.LiveStreamingDetails.ScheduledStartTime != "" {
			datetime = v.LiveStreamingDetails.ScheduledStartTime
		} else if v.LiveStreamingDetails != nil && v.LiveStreamingDetails.ActualStartTime != "" {
			datetime = v.LiveStreamingDetails.ActualStartTime
		} else {
			datetime = v.Snippet.PublishedAt
		}

		t, _ := time.Parse("2006-01-02T15:04:05Z", datetime)
		cv := internal.Video{
			ID:                 v.Id,
			Title:              v.Snippet.Title,
			Duration:           v.ContentDetails.Duration,
			Content:            v.Snippet.LiveBroadcastContent,
			ScheduledStartTime: t,
		}
		res = append(res, cv)
	}
	return res
}

// DiffVideos FilterDiffVideos DBに登録されたデータと異なっているデータのみにフィルター
func DiffVideos(old, new []internal.Video) (res []internal.Video) {
	// oldを参照しやすいようにマップ化
	oldMap := make(map[string]internal.Video)
	for _, v := range old {
		oldMap[v.ID] = v
	}

	// 差分チェック
	for _, nv := range new {
		ov := oldMap[nv.ID]
		if ov.Title != nv.Title || ov.Duration != nv.Duration || ov.Content != nv.Content || ov.ScheduledStartTime != nv.ScheduledStartTime {
			res = append(res, nv)
		}
	}

	return res
}

func UpdateVideoJob() error {
	var oldVideos []internal.Video
	err := db.Select(&oldVideos, "SELECT * FROM videos WHERE content = 'upcoming' OR content = 'live'")
	if err != nil {
		return err
	}
	if len(oldVideos) == 0 {
		return nil
	}

	var vids []string
	for _, video := range oldVideos {
		vids = append(vids, video.ID)
	}
	yt, err := internal.NewYoutube(os.Getenv("YOUTUBE_API_KEY"))
	if err != nil {
		return err
	}

	nv, err := yt.VideosWithStatistics(vids)
	if err != nil {
		return err
	}
	if len(nv) == 0 {
		return nil
	}

	// 新しく取得した動画情報でDBを上書き
	tx := db.MustBegin()
	defer tx.Rollback()
	query, args, err := sqlx.In("SELECT * FROM videos WHERE id IN (?) FOR UPDATE", vids)
	if err != nil {
		return err
	}
	var current []internal.Video
	if err := tx.Select(&current, query, args...); err != nil {
		return err
	}
	unchanged := make(map[string]bool, len(current))
	for _, video := range current {
		if slices.Contains(oldVideos, video) {
			unchanged[video.ID] = true
		}
	}
	nv = slices.DeleteFunc(nv, func(v youtube.Video) bool { return !unchanged[v.Id] })
	diffVideos := DiffVideos(oldVideos, ConvertVideos(nv))

	stmt, err := tx.PrepareNamed(internal.UpdateVideosQuery)
	if err != nil {
		return err
	}
	for _, v := range diffVideos {
		_, err := stmt.Exec(v)
		if err != nil {
			return err
		}
	}

	if err := newvideo.UpsertStreams(tx, nv); err != nil {
		return err
	}
	return tx.Commit()
}
