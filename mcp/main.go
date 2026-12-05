package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aopontann/niji-tuu/internal"
	"github.com/jmoiron/sqlx"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type searchInput struct {
	Keyword string `json:"keyword" jsonschema:"動画タイトルに含まれる文字列"`
}

type scheduledVideo struct {
	ID                 string `db:"id" json:"id"`
	Title              string `db:"title" json:"title"`
	ScheduledStartTime string `db:"scheduled_start_time" json:"scheduled_start_time" jsonschema:"UTC の RFC 3339 形式の配信予定時刻"`
}

type searchOutput struct {
	Videos []scheduledVideo `json:"videos"`
}

func main() {
	dsn := os.Getenv("DSN")
	if dsn == "" {
		slog.Error("DSN を設定してください")
		os.Exit(1)
	}
	db := internal.NewDB(dsn)
	defer db.Close()

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	server := http.Server{
		Addr:              ":" + port,
		Handler:           newHandler(db),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("MCP サーバーの起動に失敗しました", "error", err)
		os.Exit(1)
	}
}

func newHandler(db *sqlx.DB) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "niji-tuu", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "search_scheduled_videos",
		Description: "タイトルにキーワードを含み、配信予定時刻が未来の動画を、予定時刻の早い順に取得します。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input searchInput) (*mcp.CallToolResult, searchOutput, error) {
		keyword := strings.TrimSpace(input.Keyword)
		if keyword == "" {
			return nil, searchOutput{}, errors.New("キーワードを指定してください")
		}

		// videos.scheduled_start_time は UTC で保存される。
		videos := make([]scheduledVideo, 0)
		err := db.SelectContext(ctx, &videos, `
			SELECT id, title,
			       DATE_FORMAT(scheduled_start_time, '%Y-%m-%dT%H:%i:%sZ') AS scheduled_start_time
			FROM videos
			WHERE scheduled_start_time > UTC_TIMESTAMP()
			  AND LOCATE(?, title) > 0
			ORDER BY videos.scheduled_start_time, id`, keyword)
		if err != nil {
			slog.Error("配信予定の検索に失敗しました", "error", err)
			return nil, searchOutput{}, errors.New("配信予定の検索に失敗しました")
		}

		return nil, searchOutput{Videos: videos}, nil
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	return http.NewCrossOriginProtection().Handler(mux)
}
