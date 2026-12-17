package internal

import (
	"crypto/tls"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"
)

//func init() {
//	var err error
//	if os.Getenv("ENV") != "prod" {
//		dsn := os.Getenv("DSN")
//		db, err = sqlx.Connect("mysql", dsn)
//	} else {
//		mysql.RegisterTLSConfig("register-tidb-tls", &tls.Config{
//			MinVersion: tls.VersionTLS12,
//			ServerName: os.Getenv("DB_HOST"),
//		})
//		dsn := os.Getenv("DSN") + "&tls=register-tidb-tls"
//		db, err = sqlx.Connect("mysql", dsn)
//	}
//	if err != nil {
//		panic(err)
//	}
//}

func NewDB(dsn string) *sqlx.DB {
	isProd := os.Getenv("ENV") == "prod"
	if isProd {
		mysql.RegisterTLSConfig("register-tidb-tls", &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: os.Getenv("DB_HOST"),
		})
	}
	config, err := mysql.ParseDSN(dsn)
	if err != nil {
		panic(err)
	}
	if isProd {
		config.TLSConfig = "register-tidb-tls"
	}
	// TiDBの全文検索ではプレースホルダが定数扱いされないため、クライアント側で補間する
	config.InterpolateParams = true
	return sqlx.MustConnect("mysql", config.FormatDSN())
}

type Category struct {
	ID        string    `db:"id"`
	Name      string    `db:"name"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type Keyword struct {
	RoleID        string    `db:"role_id"`
	Name          string    `db:"name"`
	CategoryID    string    `db:"category_id"`
	ChannelID     string    `db:"channel_id"`
	InclusionList string    `db:"inclusion_list"`
	ExclusionList string    `db:"exclusion_list"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

type User struct {
	Token     string    `db:"token"`
	Song      bool      `db:"song"`
	Info      bool      `db:"info"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

type Video struct {
	ID                 string    `db:"id"`
	Title              string    `db:"title"`
	Duration           string    `db:"duration"`
	Content            string    `db:"content"`
	ScheduledStartTime time.Time `db:"scheduled_start_time"`
	CreatedAt          time.Time `db:"created_at"`
	UpdatedAt          time.Time `db:"updated_at"`
}

type VideoSearchResult struct {
	Video
	Score float64 `db:"score"`
}

type Vtuber struct {
	ID                string    `db:"id"`
	Name              string    `db:"name"`
	ItemCount         int64     `db:"item_count"`
	PlaylistLatestUrl string    `db:"playlist_latest_url"`
	CreatedAt         time.Time `db:"created_at"`
	UpdatedAt         time.Time `db:"updated_at"`
}

type Tables struct {
	Vtubers []Vtuber
	Videos  []Video
}

const (
	InsertKeywordsQuery = "INSERT INTO keywords (role_id, name, category_id, channel_id, inclusion_list) VALUES (:role_id, :name, :category_id, :channel_id, :inclusion_list)"
	InsertVideosQuery   = "INSERT INTO videos (id, title, duration, content, scheduled_start_time) VALUES (:id, :title, :duration, :content, :scheduled_start_time)"
	UpsertVideosQuery   = "INSERT INTO videos (id, title, duration, content, scheduled_start_time) VALUES (:id, :title, :duration, :content, :scheduled_start_time) ON DUPLICATE KEY UPDATE title = :title, duration = :duration, content = :content, scheduled_start_time = :scheduled_start_time"
	UpdateVtubersQuery  = "UPDATE vtubers SET item_count = :item_count, playlist_latest_url = :playlist_latest_url WHERE id = :id"
	UpdateVideosQuery   = "UPDATE videos SET title = :title, Duration = :duration, Content = :content, scheduled_start_time = :scheduled_start_time WHERE id = :id"
)

const (
	videoColumnList        = "id, title, duration, content, scheduled_start_time, created_at, updated_at"
	aliasedVideoColumnList = "v.id, v.title, v.duration, v.content, v.scheduled_start_time, v.created_at, v.updated_at"
)

type videoTitleSearchMode int

const (
	videoTitleSearchAll videoTitleSearchMode = iota
	videoTitleSearchAny
)

func SearchVideosByTitleAll(db *sqlx.DB, query string, limit int) ([]VideoSearchResult, error) {
	return searchVideosByTitle(db, query, limit, videoTitleSearchAll)
}

func SearchVideosByTitleAny(db *sqlx.DB, query string, limit int) ([]VideoSearchResult, error) {
	return searchVideosByTitle(db, query, limit, videoTitleSearchAny)
}

func searchVideosByTitle(db *sqlx.DB, query string, limit int, mode videoTitleSearchMode) ([]VideoSearchResult, error) {
	keywords := strings.Fields(query)
	if len(keywords) == 0 {
		return nil, nil
	}

	sql, args := buildVideoTitleSearchQuery(keywords, limit, mode)
	var videos []VideoSearchResult
	err := db.Select(&videos, sql, args...)
	return videos, err
}

func buildVideoTitleSearchQuery(keywords []string, limit int, mode videoTitleSearchMode) (string, []any) {
	args := make([]any, 0, len(keywords)*2+1)
	for _, keyword := range keywords {
		args = append(args, keyword, keyword)
	}
	args = append(args, limit)

	if len(keywords) == 1 {
		return videoTitleSearchLeg(videoColumnList) + "\nORDER BY score DESC\nLIMIT ?", args
	}
	if mode == videoTitleSearchAll {
		return buildVideoTitleSearchAllQuery(keywords), args
	}
	return buildVideoTitleSearchAnyQuery(keywords), args
}

func buildVideoTitleSearchAllQuery(keywords []string) string {
	scoreParts := make([]string, len(keywords))
	for i := range keywords {
		scoreParts[i] = fmt.Sprintf("a%d.score", i)
	}

	var b strings.Builder
	b.WriteString("SELECT " + aliasedVideoColumnList + ", scored.score\n")
	b.WriteString("FROM videos v\nJOIN (\n")
	b.WriteString("SELECT a0.id, " + strings.Join(scoreParts, " + ") + " AS score\n")
	b.WriteString("FROM (\n" + videoTitleSearchLeg("id") + "\n) a0\n")
	for i := 1; i < len(keywords); i++ {
		fmt.Fprintf(&b, "JOIN (\n%s\n) a%d ON a%d.id = a0.id\n", videoTitleSearchLeg("id"), i, i)
	}
	b.WriteString(") scored ON scored.id = v.id\n")
	b.WriteString("ORDER BY scored.score DESC\nLIMIT ?")
	return b.String()
}

func buildVideoTitleSearchAnyQuery(keywords []string) string {
	var b strings.Builder
	b.WriteString("SELECT " + aliasedVideoColumnList + ", keyword_scores.score\n")
	b.WriteString("FROM videos v\nJOIN (\n")
	b.WriteString("SELECT id, SUM(score) AS score\nFROM (\n")
	for i := range keywords {
		if i > 0 {
			b.WriteString("\nUNION ALL\n")
		}
		b.WriteString(videoTitleSearchLeg("id"))
	}
	b.WriteString("\n) legs\nGROUP BY id\n")
	b.WriteString(") keyword_scores ON keyword_scores.id = v.id\n")
	b.WriteString("ORDER BY keyword_scores.score DESC\nLIMIT ?")
	return b.String()
}

func videoTitleSearchLeg(columns string) string {
	return "SELECT /*+ USE_INDEX(videos, idx_videos_title_fulltext) */ " + columns + ", FTS_MATCH_WORD(?, title) AS score\nFROM videos\nWHERE FTS_MATCH_WORD(?, title)"
}

// テストで使用
const (
	InsertVtubersQuery = "INSERT INTO vtubers (id, name, item_count, playlist_latest_url) VALUES (:id, :name, :item_count, :playlist_latest_url)"
)

func SetUp(db *sqlx.DB, t Tables) error {
	if len(t.Vtubers) != 0 {
		_, err := db.NamedExec(InsertVtubersQuery, t.Vtubers)
		if err != nil {
			return err
		}
	}
	if len(t.Videos) != 0 {
		_, err := db.NamedExec(InsertVideosQuery, t.Videos)
		if err != nil {
			return err
		}
	}
	return nil
}

func CleanUp(db *sqlx.DB) error {
	_, err := db.Exec("TRUNCATE TABLE vtubers")
	if err != nil {
		return err
	}
	_, err = db.Exec("TRUNCATE TABLE videos")
	if err != nil {
		return err
	}
	return err
}
