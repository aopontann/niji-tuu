package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ytNamespace = "http://www.youtube.com/xml/schemas/2015"
	ntNamespace = "https://github.com/aopontann/niji-tuu/ns/websub/1.0"
)

// FeedMeta describes top-level RSS 2.0 channel metadata.
type FeedMeta struct {
	Title       string
	Link        string
	Description string
}

type rssDocumentOut struct {
	XMLName xml.Name      `xml:"rss"`
	Version string        `xml:"version,attr"`
	XmlnsYT string        `xml:"xmlns:yt,attr"`
	XmlnsNT string        `xml:"xmlns:nt,attr"`
	Channel rssChannelOut `xml:"channel"`
}

type rssChannelOut struct {
	Title         string       `xml:"title"`
	Link          string       `xml:"link"`
	Description   string       `xml:"description"`
	LastBuildDate string       `xml:"lastBuildDate"`
	Items         []rssItemOut `xml:"item"`
}

type rssGUIDOut struct {
	IsPermaLink bool   `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type rssItemOut struct {
	Title               string     `xml:"title"`
	Link                string     `xml:"link"`
	GUID                rssGUIDOut `xml:"guid"`
	PubDate             string     `xml:"pubDate"`
	Description         string     `xml:"description"`
	YTVideoID           string     `xml:"yt:videoId"`
	YTChannelID         string     `xml:"yt:channelId"`
	NTChannelName       string     `xml:"nt:channelName"`
	NTStatus            string     `xml:"nt:status"`
	NTPublishedAt       string     `xml:"nt:publishedAt"`
	NTScheduledStart    string     `xml:"nt:scheduledStartTime,omitempty"`
	NTActualStart       string     `xml:"nt:actualStartTime,omitempty"`
	NTActualEnd         string     `xml:"nt:actualEndTime,omitempty"`
	NTDuration          string     `xml:"nt:duration,omitempty"`
	NTViewCount         string     `xml:"nt:viewCount,omitempty"`
	NTConcurrentViewers string     `xml:"nt:concurrentViewers,omitempty"`
	NTThumbnail         string     `xml:"nt:thumbnail,omitempty"`
	NTSummary           string     `xml:"nt:summary,omitempty"`
}

type rssDocumentIn struct {
	XMLName xml.Name     `xml:"rss"`
	Channel rssChannelIn `xml:"channel"`
}

type rssChannelIn struct {
	Items []rssItemIn `xml:"item"`
}

type rssItemIn struct {
	Title               string `xml:"title"`
	Link                string `xml:"link"`
	YTVideoID           string `xml:"http://www.youtube.com/xml/schemas/2015 videoId"`
	YTChannelID         string `xml:"http://www.youtube.com/xml/schemas/2015 channelId"`
	NTChannelName       string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 channelName"`
	NTStatus            string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 status"`
	NTPublishedAt       string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 publishedAt"`
	NTScheduledStart    string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 scheduledStartTime"`
	NTActualStart       string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 actualStartTime"`
	NTActualEnd         string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 actualEndTime"`
	NTDuration          string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 duration"`
	NTViewCount         string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 viewCount"`
	NTConcurrentViewers string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 concurrentViewers"`
	NTThumbnail         string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 thumbnail"`
	NTSummary           string `xml:"https://github.com/aopontann/niji-tuu/ns/websub/1.0 summary"`
}

// MarshalRSS serializes videos into a pretty-printed RSS 2.0 XML document with yt and nt extensions.
func MarshalRSS(meta FeedMeta, videos []Video, now time.Time) ([]byte, error) {
	items := make([]rssItemOut, 0, len(videos))
	for _, v := range videos {
		item := rssItemOut{
			Title:         v.Title,
			Link:          v.URL,
			GUID:          rssGUIDOut{IsPermaLink: false, Value: "yt:video:" + v.ID},
			PubDate:       v.PublishedAt.In(JST).Format(time.RFC1123Z),
			Description:   formatItemDescription(v),
			YTVideoID:     v.ID,
			YTChannelID:   v.ChannelID,
			NTChannelName: v.ChannelName,
			NTStatus:      string(v.Status),
			NTPublishedAt: v.PublishedAt.In(JST).Format(time.RFC3339),
			NTDuration:    v.Duration,
			NTThumbnail:   v.ThumbnailURL,
			NTSummary:     v.Summary,
		}
		if v.ScheduledStartTime != nil {
			item.NTScheduledStart = v.ScheduledStartTime.In(JST).Format(time.RFC3339)
		}
		if v.ActualStartTime != nil {
			item.NTActualStart = v.ActualStartTime.In(JST).Format(time.RFC3339)
		}
		if v.ActualEndTime != nil {
			item.NTActualEnd = v.ActualEndTime.In(JST).Format(time.RFC3339)
		}
		if v.ViewCount != nil {
			item.NTViewCount = strconv.FormatUint(*v.ViewCount, 10)
		}
		if v.ConcurrentViewers != nil {
			item.NTConcurrentViewers = strconv.FormatUint(*v.ConcurrentViewers, 10)
		}
		items = append(items, item)
	}

	doc := rssDocumentOut{
		Version: "2.0",
		XmlnsYT: ytNamespace,
		XmlnsNT: ntNamespace,
		Channel: rssChannelOut{
			Title:         meta.Title,
			Link:          meta.Link,
			Description:   meta.Description,
			LastBuildDate: now.In(JST).Format(time.RFC1123Z),
			Items:         items,
		},
	}

	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal rss: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	buf.Write(body)
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// UnmarshalRSS restores managed Video records from an RSS 2.0 XML document.
// Empty input returns (nil, nil).
func UnmarshalRSS(data []byte) ([]Video, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}

	var doc rssDocumentIn
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("unmarshal rss: %w", err)
	}

	if len(doc.Channel.Items) == 0 {
		return nil, nil
	}

	videos := make([]Video, 0, len(doc.Channel.Items))
	for _, it := range doc.Channel.Items {
		pub, err := parseOptionalRFC3339(it.NTPublishedAt)
		if err != nil {
			return nil, fmt.Errorf("parse publishedAt for %q: %w", it.YTVideoID, err)
		}
		scheduled, err := parseOptionalRFC3339(it.NTScheduledStart)
		if err != nil {
			return nil, fmt.Errorf("parse scheduledStartTime for %q: %w", it.YTVideoID, err)
		}
		actualStart, err := parseOptionalRFC3339(it.NTActualStart)
		if err != nil {
			return nil, fmt.Errorf("parse actualStartTime for %q: %w", it.YTVideoID, err)
		}
		actualEnd, err := parseOptionalRFC3339(it.NTActualEnd)
		if err != nil {
			return nil, fmt.Errorf("parse actualEndTime for %q: %w", it.YTVideoID, err)
		}
		viewCount, err := parseOptionalUint64(it.NTViewCount)
		if err != nil {
			return nil, fmt.Errorf("parse viewCount for %q: %w", it.YTVideoID, err)
		}
		concurrentViewers, err := parseOptionalUint64(it.NTConcurrentViewers)
		if err != nil {
			return nil, fmt.Errorf("parse concurrentViewers for %q: %w", it.YTVideoID, err)
		}

		v := Video{
			ID:                 it.YTVideoID,
			ChannelID:          it.YTChannelID,
			ChannelName:        it.NTChannelName,
			Title:              it.Title,
			Summary:            it.NTSummary,
			Status:             VideoStatus(it.NTStatus),
			ScheduledStartTime: scheduled,
			ActualStartTime:    actualStart,
			ActualEndTime:      actualEnd,
			Duration:           it.NTDuration,
			ThumbnailURL:       it.NTThumbnail,
			URL:                it.Link,
			ViewCount:          viewCount,
			ConcurrentViewers:  concurrentViewers,
		}
		if pub != nil {
			v.PublishedAt = *pub
		}
		if v.URL == "" && v.ID != "" {
			v.URL = youtubeWatchURLPrefix + v.ID
		}
		videos = append(videos, v)
	}
	return videos, nil
}

func parseOptionalRFC3339(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func parseOptionalUint64(raw string) (*uint64, error) {
	if raw == "" {
		return nil, nil
	}
	n, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func formatItemDescription(v Video) string {
	var b strings.Builder
	fmt.Fprintf(&b, "種別: %s\n", v.Status.JapaneseLabel())
	if v.ChannelName != "" {
		fmt.Fprintf(&b, "チャンネル: %s\n", v.ChannelName)
	}
	if !v.PublishedAt.IsZero() {
		fmt.Fprintf(&b, "公開日時: %s\n", formatJST(v.PublishedAt))
	}
	if v.ScheduledStartTime != nil {
		fmt.Fprintf(&b, "配信予定: %s\n", formatJST(*v.ScheduledStartTime))
	}
	if v.ActualStartTime != nil {
		fmt.Fprintf(&b, "配信開始: %s\n", formatJST(*v.ActualStartTime))
	}
	if v.ActualEndTime != nil {
		fmt.Fprintf(&b, "配信終了: %s\n", formatJST(*v.ActualEndTime))
	}
	if v.Duration != "" {
		fmt.Fprintf(&b, "長さ: %s\n", v.Duration)
	}
	if v.ViewCount != nil {
		fmt.Fprintf(&b, "視聴回数: %s\n", formatUint64Comma(*v.ViewCount))
	}
	if v.ConcurrentViewers != nil {
		fmt.Fprintf(&b, "同時視聴者数: %s\n", formatUint64Comma(*v.ConcurrentViewers))
	}
	if v.ThumbnailURL != "" {
		fmt.Fprintf(&b, "サムネイル: %s\n", v.ThumbnailURL)
	}
	if v.Summary != "" {
		fmt.Fprintf(&b, "\n%s", v.Summary)
	}
	return strings.TrimRight(b.String(), "\n")
}

func formatUint64Comma(n uint64) string {
	s := strconv.FormatUint(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func formatJST(t time.Time) string {
	return t.In(JST).Format("2006-01-02 15:04:05 JST")
}
