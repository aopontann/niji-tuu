package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultHubURL is YouTube's public WebSub hub endpoint.
const DefaultHubURL = "https://pubsubhubbub.appspot.com/subscribe"

const (
	youtubeTopicPrefix        = "https://www.youtube.com/xml/feeds/videos.xml?channel_id="
	youtubeDeletedRefPrefix   = "yt:video:"
	subscribeWorkerCount      = 4
	defaultSubscribeInterval  = 200 * time.Millisecond
	defaultSubscribeMaxRetry  = 3
	defaultSubscribeRetryBase = 500 * time.Millisecond
	maxRetryAfterWait         = 5 * time.Second
)

// ChannelTopicURL builds the WebSub topic URL for a YouTube channel ID.
func ChannelTopicURL(channelID string) string {
	return youtubeTopicPrefix + url.QueryEscape(channelID)
}

// ExtractChannelIDFromTopic parses the channel_id query parameter from a YouTube WebSub topic URL.
func ExtractChannelIDFromTopic(topic string) (string, bool) {
	u, err := url.Parse(topic)
	if err != nil {
		return "", false
	}
	if u.Host != "www.youtube.com" || u.Path != "/xml/feeds/videos.xml" {
		return "", false
	}
	id := strings.TrimSpace(u.Query().Get("channel_id"))
	if id == "" {
		return "", false
	}
	return id, true
}

// VerifySignature validates a WebSub X-Hub-Signature header (sha1= or sha256=) against body.
func VerifySignature(secret string, body []byte, header string) bool {
	if secret == "" || header == "" {
		return false
	}
	algo, sigHex, ok := strings.Cut(strings.TrimSpace(header), "=")
	if !ok {
		return false
	}

	var hashFn func() hash.Hash
	switch strings.ToLower(algo) {
	case "sha1":
		hashFn = sha1.New
	case "sha256":
		hashFn = sha256.New
	default:
		return false
	}

	got, err := hex.DecodeString(strings.TrimSpace(sigHex))
	if err != nil {
		return false
	}

	mac := hmac.New(hashFn, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	return hmac.Equal(expected, got)
}

// NotificationEntry represents a single <entry> in a YouTube WebSub Atom notification.
type NotificationEntry struct {
	VideoID   string
	ChannelID string
}

// Notification holds parsed video updates and deletions from a WebSub Atom payload.
type Notification struct {
	VideoIDs        []string
	DeletedVideoIDs []string
	Entries         []NotificationEntry
}

type atomFeed struct {
	XMLName        xml.Name           `xml:"http://www.w3.org/2005/Atom feed"`
	Entries        []atomEntry        `xml:"http://www.w3.org/2005/Atom entry"`
	DeletedEntries []atomDeletedEntry `xml:"http://purl.org/atompub/tombstones/1.0 deleted-entry"`
}

type atomEntry struct {
	VideoID   string `xml:"http://www.youtube.com/xml/schemas/2015 videoId"`
	ChannelID string `xml:"http://www.youtube.com/xml/schemas/2015 channelId"`
}

type atomDeletedEntry struct {
	Ref string `xml:"ref,attr"`
}

// ParseNotification parses a YouTube WebSub Atom XML body into upserted and deleted video IDs.
func ParseNotification(body []byte) (Notification, error) {
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return Notification{}, fmt.Errorf("parse websub atom xml: %w", err)
	}

	var (
		n           Notification
		seenVideos  = make(map[string]struct{})
		seenDeleted = make(map[string]struct{})
	)

	for _, e := range feed.Entries {
		vid := strings.TrimSpace(e.VideoID)
		cid := strings.TrimSpace(e.ChannelID)
		if vid == "" {
			continue
		}
		n.Entries = append(n.Entries, NotificationEntry{
			VideoID:   vid,
			ChannelID: cid,
		})
		if _, ok := seenVideos[vid]; !ok {
			seenVideos[vid] = struct{}{}
			n.VideoIDs = append(n.VideoIDs, vid)
		}
	}

	for _, d := range feed.DeletedEntries {
		ref := strings.TrimSpace(d.Ref)
		if !strings.HasPrefix(ref, youtubeDeletedRefPrefix) {
			continue
		}
		vid := strings.TrimPrefix(ref, youtubeDeletedRefPrefix)
		if vid == "" {
			continue
		}
		if _, ok := seenDeleted[vid]; !ok {
			seenDeleted[vid] = struct{}{}
			n.DeletedVideoIDs = append(n.DeletedVideoIDs, vid)
		}
	}

	return n, nil
}

// SubscribeFailure records a single channel subscription failure.
type SubscribeFailure struct {
	ChannelID  string `json:"channel_id"`
	StatusCode int    `json:"status_code,omitempty"`
	Error      string `json:"error"`
}

// SubscribeReport summarizes a batch WebSub subscription request.
type SubscribeReport struct {
	Total     int                `json:"total"`
	Succeeded int                `json:"succeeded"`
	Failed    []SubscribeFailure `json:"failed,omitempty"`
}

// SubscribeOptions configures pacing and retry behavior for batch WebSub subscriptions.
// Zero values apply production defaults (200ms interval, up to 3 retries, 500ms base backoff).
type SubscribeOptions struct {
	Interval       time.Duration
	MaxRetries     int
	RetryBaseDelay time.Duration
}

func (o SubscribeOptions) withDefaults() SubscribeOptions {
	if o.Interval == 0 {
		o.Interval = defaultSubscribeInterval
	}
	if o.MaxRetries == 0 {
		o.MaxRetries = defaultSubscribeMaxRetry
	}
	if o.RetryBaseDelay == 0 {
		o.RetryBaseDelay = defaultSubscribeRetryBase
	}
	return o
}

// SubscribeChannels subscribes all given channels to the WebSub hub with paced dispatch and 429/5xx retries.
func SubscribeChannels(ctx context.Context, client *http.Client, hubURL, callbackURL, secret string, leaseSeconds int, channels []Channel, opts SubscribeOptions) SubscribeReport {
	if hubURL == "" {
		hubURL = DefaultHubURL
	}
	if client == nil {
		client = http.DefaultClient
	}
	opts = opts.withDefaults()

	report := SubscribeReport{Total: len(channels)}
	if len(channels) == 0 {
		return report
	}

	workers := subscribeWorkerCount
	if len(channels) < workers {
		workers = len(channels)
	}

	jobs := make(chan Channel)
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ch := range jobs {
				statusCode, err := subscribeOneWithRetry(ctx, client, hubURL, callbackURL, secret, leaseSeconds, ch.ID, opts)
				mu.Lock()
				if err != nil {
					report.Failed = append(report.Failed, SubscribeFailure{
						ChannelID:  ch.ID,
						StatusCode: statusCode,
						Error:      err.Error(),
					})
				} else {
					report.Succeeded++
				}
				mu.Unlock()
			}
		}()
	}

	var ticker *time.Ticker
	if opts.Interval > 0 {
		ticker = time.NewTicker(opts.Interval)
		defer ticker.Stop()
	}

	for i, ch := range channels {
		if i > 0 && ticker != nil {
			select {
			case <-ctx.Done():
				mu.Lock()
				report.Failed = append(report.Failed, SubscribeFailure{
					ChannelID: ch.ID,
					Error:     ctx.Err().Error(),
				})
				mu.Unlock()
				continue
			case <-ticker.C:
			}
		}

		select {
		case <-ctx.Done():
			mu.Lock()
			report.Failed = append(report.Failed, SubscribeFailure{
				ChannelID: ch.ID,
				Error:     ctx.Err().Error(),
			})
			mu.Unlock()
		case jobs <- ch:
		}
	}
	close(jobs)
	wg.Wait()

	return report
}

func subscribeOneWithRetry(ctx context.Context, client *http.Client, hubURL, callbackURL, secret string, leaseSeconds int, channelID string, opts SubscribeOptions) (int, error) {
	maxRetries := opts.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	var (
		statusCode int
		err        error
	)
	for attempt := 0; attempt <= maxRetries; attempt++ {
		var retryAfter time.Duration
		statusCode, retryAfter, err = subscribeOne(ctx, client, hubURL, callbackURL, secret, leaseSeconds, channelID)
		if err == nil {
			return statusCode, nil
		}
		if attempt == maxRetries || ctx.Err() != nil || !isRetryableSubscribeError(statusCode) {
			return statusCode, err
		}

		wait := retryAfter
		if wait <= 0 {
			wait = opts.RetryBaseDelay << attempt
		}
		if wait > maxRetryAfterWait {
			wait = maxRetryAfterWait
		}
		if sleepErr := sleepContext(ctx, wait); sleepErr != nil {
			return statusCode, sleepErr
		}
	}
	return statusCode, err
}

func isRetryableSubscribeError(statusCode int) bool {
	return statusCode == 0 || statusCode == http.StatusTooManyRequests || statusCode >= 500
}

func parseRetryAfter(header string) time.Duration {
	raw := strings.TrimSpace(header)
	if raw == "" {
		return 0
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func subscribeOne(ctx context.Context, client *http.Client, hubURL, callbackURL, secret string, leaseSeconds int, channelID string) (int, time.Duration, error) {
	form := url.Values{}
	form.Set("hub.callback", callbackURL)
	form.Set("hub.topic", ChannelTopicURL(channelID))
	form.Set("hub.verify", "async")
	form.Set("hub.mode", "subscribe")
	if secret != "" {
		form.Set("hub.secret", secret)
	}
	if leaseSeconds > 0 {
		form.Set("hub.lease_seconds", strconv.Itoa(leaseSeconds))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hubURL, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, 0, fmt.Errorf("build subscribe request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, fmt.Errorf("send subscribe request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		return resp.StatusCode, retryAfter, fmt.Errorf("hub returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, 0, nil
}
