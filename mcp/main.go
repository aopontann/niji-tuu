package main

import (
	"crypto/tls"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func openDB() (*sql.DB, error) {
	dsn := os.Getenv("DSN")
	if dsn == "" {
		return nil, errors.New("DSN is required")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, errors.New("invalid DSN")
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if os.Getenv("ENV") == "prod" {
		host := os.Getenv("DB_HOST")
		if host == "" {
			return nil, errors.New("DB_HOST is required")
		}
		const name = "register-tidb-tls"
		if err := mysql.RegisterTLSConfig(name, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return nil, err
		}
		// ParseDSN may have populated TLS, which takes precedence over TLSConfig.
		cfg.TLS = nil
		cfg.TLSConfig = name
		cfg.AllowFallbackToPlaintext = false
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(10)
	db.SetConnMaxLifetime(3 * time.Minute)
	return db, nil
}

func main() {
	db, err := openDB()
	if err != nil {
		log.Fatal(err)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Fatal(http.ListenAndServe(":"+port, newHandler(db)))
}

func newHandler(db *sql.DB) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "非公式 にじMCP", Version: "0.1.0"}, nil)
	cache := &streamCache{fetch: streamStore{db}.fetch}
	mcp.AddTool(server, &mcp.Tool{
		Name: "list-streams",
		Description: "にじさんじの配信・動画を新しい順に返します。並び順には終了、実開始、開始予定、公開の順で最初に値がある時刻を使います。" +
			"配信中は全件、予定は24時間前から30日後まで、終了済み・動画・ショートは直近24時間が対象です。時刻はUTCとJSTです。",
	}, cache.listStreams)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		ua := r.Header.Values("User-Agent")
		if len(ua) != 1 || !strings.HasPrefix(ua[0], "niji-mcp/") || strings.ContainsFunc(ua[0], unicode.IsControl) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"invalid_user_agent"}`))
			return
		}
		handler.ServeHTTP(w, r)
	})
	return mux
}
