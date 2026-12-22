package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/hashicorp/go-retryablehttp"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	song, keyword := os.Getenv("SONG_TASK_URL"), os.Getenv("DISCORD_TASK_URL")
	dsn := os.Getenv("DSN")
	if dsn == "" || song == "" || keyword == "" {
		slog.Error("DSN, SONG_TASK_URL and DISCORD_TASK_URL are required")
		os.Exit(1)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		slog.Error("invalid DSN")
		os.Exit(1)
	}
	cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		slog.Error("invalid database configuration")
		os.Exit(1)
	}
	db := sql.OpenDB(connector)
	defer db.Close()

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	load := func(ctx context.Context) ([]string, error) {
		return videoIDs(ctx, db)
	}
	server := http.Server{
		Addr:              ":" + port,
		ReadHeaderTimeout: 5 * time.Second,
		Handler:           handler(load, newClient(), song, keyword),
	}
	if err := server.ListenAndServe(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func videoIDs(ctx context.Context, db *sql.DB) ([]string, error) {
	const query = `
SELECT id FROM videos
WHERE created_at >= FROM_UNIXTIME(UNIX_TIMESTAMP() DIV 300 * 300 - 300)
  AND created_at <  FROM_UNIXTIME(UNIX_TIMESTAMP() DIV 300 * 300)
ORDER BY created_at, id`
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func newClient() *retryablehttp.Client {
	client := retryablehttp.NewClient()
	client.Logger = nil
	client.RetryMax = 2
	client.HTTPClient.Timeout = 30 * time.Second
	client.HTTPClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client
}

func post(ctx context.Context, client *retryablehttp.Client, name, endpoint, ids string) bool {
	req, err := retryablehttp.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		slog.Error("invalid URL", "target", name)
		return false
	}
	query := req.URL.Query()
	query.Set("v", ids)
	req.URL.RawQuery = strings.ReplaceAll(query.Encode(), "%2C", ",")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		slog.Error("POST failed", "target", name)
		return false
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)
	if err != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Error("POST failed", "target", name, "status", resp.StatusCode)
		return false
	}
	return true
}

func handler(load func(context.Context) ([]string, error), client *retryablehttp.Client, song, keyword string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		ids, err := load(ctx)
		if err != nil {
			slog.Error("video query failed")
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"error": "video query failed"})
			return
		}
		var result struct {
			Count   int  `json:"count"`
			Song    bool `json:"song"`
			Keyword bool `json:"keyword"`
		}
		result.Count = len(ids)
		status := http.StatusOK
		if len(ids) > 0 {
			joined := strings.Join(ids, ",")
			var wg sync.WaitGroup
			wg.Go(func() { result.Song = post(ctx, client, "song", song, joined) })
			wg.Go(func() { result.Keyword = post(ctx, client, "keyword", keyword, joined) })
			wg.Wait()
			if !result.Song || !result.Keyword {
				status = http.StatusBadGateway
			}
		}
		slog.Info("sync complete", "status", status, "result", result)
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(result)
	})
	return mux
}
