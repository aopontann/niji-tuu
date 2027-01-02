package main

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"database/sql"
	"errors"
	"log"
	"maps"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
	"github.com/google/jsonschema-go/jsonschema"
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
	if cfg.Params == nil {
		cfg.Params = make(map[string]string)
	}
	cfg.Params["time_zone"] = "'+00:00'"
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
	cache := &streamCache{fetch: streamStore{db}.fetch}
	newCache := &streamCache{fetch: newStreamStore{db}.fetch}
	log.Fatal(http.ListenAndServe(":"+port, newHandler(cache, newCache)))
}

func newHandler(cache, newCache *streamCache) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "非公式 にじMCP", Version: "0.1.2"}, nil)
	inSchema, err := jsonschema.For[listInput](nil)
	if err != nil {
		panic(err)
	}
	inSchema.Properties["status"].Description = "取得対象の種別。live=配信中、upcoming=配信予定、ended=直近24時間の終了済み配信、video=直近24時間の通常動画、short=直近24時間のショート動画"
	inSchema.Properties["status"].Enum = []any{"live", "upcoming", "ended", "video", "short"}
	inSchema.Properties["since"] = &jsonschema.Schema{
		Type:        "string",
		Description: "この日時以降にDBに登録されたものを取得。RFC 3339 形式で前回の fetched_at も指定可能。小数秒は切り捨て。since_minutes と併用不可。",
	}
	minMinutes, maxMinutes := 1.0, float64(maxSinceMinutes)
	inSchema.Properties["since_minutes"] = &jsonschema.Schema{
		Type: "integer", Minimum: &minMinutes, Maximum: &maxMinutes,
		Description: "fetched_at の指定分前以降にDBに登録されたものを取得（1〜1440分）。since と併用不可。",
	}
	openWorld := false
	mcp.AddTool(server, &mcp.Tool{
		Name: "list-streams",
		Description: "にじさんじの公開配信・動画を status 別に返します。複数種別を調べる場合は並列で呼び出してください。" +
			"since または since_minutes で DB 登録日時（created_at）を基準に絞り込めます。" +
			"live は現在配信中の全件を開始が新しい順、upcoming は24時間前から30日後までの予定を開始が近い順（末尾に数週間先の常設フリーチャット枠を含む）、" +
			"ended は直近24時間の配信アーカイブを終了が新しい順、video と short は直近24時間の投稿を公開が新しい順で返します。" +
			"全時刻は JST (+09:00) で、fetched_at 時点（最大5分キャッシュ）のスナップショットです。" +
			"view_count や concurrent_viewers が省略されている枠はメン限または統計非公開です。" +
			"海外ライバーは channel_name が英語表記で title に日本語名が入る場合があります。",
		InputSchema: inSchema,
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  &openWorld,
		},
	}, cache.listStreams)

	newSchema, err := jsonschema.For[newStreamsInput](nil)
	if err != nil {
		panic(err)
	}
	minutes := newSchema.Properties["since_minutes"]
	minutes.Minimum = &minMinutes
	minutes.Maximum = &maxMinutes
	minutes.Description = "fetched_at の指定分前以降にDBに登録されたものを取得（1〜1440分）"
	mcp.AddTool(server, &mcp.Tool{
		Name: "list-new-streams",
		Description: "にじさんじの新着配信・動画を status 横断で返します。新着の定期チェックにはこのツールを使ってください。" +
			"DB 登録日時（created_at）が fetched_at の since_minutes 分前以降のものを登録が新しい順に返します。" +
			"全時刻は JST (+09:00) で、fetched_at 時点（最大5分キャッシュ）のスナップショットです。",
		InputSchema: newSchema,
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  &openWorld,
		},
	}, newCache.listNewStreams)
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
		serveBuffered(w, r, handler)
	})
	return mux
}

type bufferedResponse struct {
	http.ResponseWriter
	header    http.Header
	snapshot  http.Header
	streaming bool
	status    int
	body      bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) sendHeader() {
	h := b.ResponseWriter.Header()
	clear(h)
	maps.Copy(h, b.snapshot)
	b.ResponseWriter.WriteHeader(b.status)
}

func normalizeResponseHeaders(h http.Header) {
	var directives []string
	for item := range strings.SplitSeq(strings.Join(h.Values("Cache-Control"), ","), ",") {
		token := strings.TrimSpace(item)
		if token != "" && !strings.EqualFold(token, "no-transform") {
			directives = append(directives, token)
		}
	}
	if len(directives) == 0 {
		h.Del("Cache-Control")
	} else {
		h.Set("Cache-Control", strings.Join(directives, ", "))
	}

	var vary []string
	seen := make(map[string]bool)
	for item := range strings.SplitSeq(strings.Join(h.Values("Vary"), ","), ",") {
		token := strings.TrimSpace(item)
		key := strings.ToLower(token)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if key == "accept-encoding" {
			token = "Accept-Encoding"
		}
		vary = append(vary, token)
	}
	if !seen["accept-encoding"] {
		vary = append(vary, "Accept-Encoding")
	}
	h.Set("Vary", strings.Join(vary, ", "))
}

func (b *bufferedResponse) FlushError() error {
	b.WriteHeader(http.StatusOK)
	if b.streaming {
		return http.NewResponseController(b.ResponseWriter).Flush()
	}
	return nil
}

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status != 0 {
		return
	}
	b.status = status
	b.snapshot = b.header.Clone()
	normalizeResponseHeaders(b.snapshot)
	b.streaming = b.snapshot.Get("Content-Type") == "text/event-stream"
	if b.streaming {
		b.sendHeader()
	}
}

func (b *bufferedResponse) Write(data []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	if b.streaming {
		return b.ResponseWriter.Write(data)
	}
	return b.body.Write(data)
}

func acceptsGzip(header http.Header) bool {
	for _, line := range header.Values("Accept-Encoding") {
		for item := range strings.SplitSeq(line, ",") {
			encoding, param, weighted := strings.Cut(item, ";")
			if !strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
				continue
			}
			if !weighted {
				return true
			}
			key, value, _ := strings.Cut(param, "=")
			q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			return strings.EqualFold(strings.TrimSpace(key), "q") && err == nil && q > 0 && q <= 1
		}
	}
	return false
}

func serveBuffered(w http.ResponseWriter, r *http.Request, handler http.Handler) {
	response := &bufferedResponse{ResponseWriter: w, header: w.Header().Clone()}
	handler.ServeHTTP(response, r)
	response.WriteHeader(http.StatusOK)
	if response.streaming {
		return
	}
	h := response.snapshot
	body := response.body.Bytes()
	if len(body) > 0 && h.Get("Content-Encoding") == "" && acceptsGzip(r.Header) {
		var compressed bytes.Buffer
		gz := gzip.NewWriter(&compressed)
		gz.Write(body)
		gz.Close()
		body = compressed.Bytes()
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	response.sendHeader()
	w.Write(body)
}
