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
)

// DefaultHubURL is YouTube's public WebSub hub endpoint.
const DefaultHubURL = "https://pubsubhubbub.appspot.com/subscribe"

const (
	youtubeTopicPrefix      = "https://www.youtube.com/xml/feeds/videos.xml?channel_id="
	youtubeDeletedRefPrefix = "yt:video:"
	subscribeWorkerCount    = 10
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

// SubscribeChannels subscribes all given channels to the WebSub hub using bounded concurrency.
func SubscribeChannels(ctx context.Context, client *http.Client, hubURL, callbackURL, secret string, leaseSeconds int, channels []Channel) SubscribeReport {
	if hubURL == "" {
		hubURL = DefaultHubURL
	}
	if client == nil {
		client = http.DefaultClient
	}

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
				statusCode, err := subscribeOne(ctx, client, hubURL, callbackURL, secret, leaseSeconds, ch.ID)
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

	for _, ch := range channels {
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

func subscribeOne(ctx context.Context, client *http.Client, hubURL, callbackURL, secret string, leaseSeconds int, channelID string) (int, error) {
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
		return 0, fmt.Errorf("build subscribe request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("send subscribe request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return resp.StatusCode, fmt.Errorf("hub returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}
