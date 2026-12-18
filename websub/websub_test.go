package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func signSHA1(secret string, body []byte) string {
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write(body)
	return "sha1=" + hex.EncodeToString(mac.Sum(nil))
}

func signSHA256(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	secret := "top-secret"
	body := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"></feed>`)

	if !VerifySignature(secret, body, signSHA1(secret, body)) {
		t.Fatal("expected valid sha1 signature to pass")
	}
	if !VerifySignature(secret, body, signSHA256(secret, body)) {
		t.Fatal("expected valid sha256 signature to pass")
	}
	if VerifySignature(secret, body, signSHA1("wrong-secret", body)) {
		t.Fatal("expected wrong secret to fail")
	}
	if VerifySignature(secret, body, "md5=deadbeef") {
		t.Fatal("expected unsupported algorithm to fail")
	}
	if VerifySignature(secret, body, "") {
		t.Fatal("expected empty header to fail")
	}
}

func TestParseNotification(t *testing.T) {
	t.Run("entry notification", func(t *testing.T) {
		payload := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>yt:video:abc123</id>
    <yt:videoId>abc123</yt:videoId>
    <yt:channelId>UCtest1</yt:channelId>
    <title>New Stream</title>
  </entry>
</feed>`)
		n, err := ParseNotification(payload)
		if err != nil {
			t.Fatalf("ParseNotification failed: %v", err)
		}
		if len(n.VideoIDs) != 1 || n.VideoIDs[0] != "abc123" {
			t.Fatalf("VideoIDs = %v, want [abc123]", n.VideoIDs)
		}
		if len(n.Entries) != 1 || n.Entries[0].ChannelID != "UCtest1" {
			t.Fatalf("Entries = %+v", n.Entries)
		}
		if len(n.DeletedVideoIDs) != 0 {
			t.Fatalf("DeletedVideoIDs = %v, want empty", n.DeletedVideoIDs)
		}
	})

	t.Run("deleted entry notification", func(t *testing.T) {
		payload := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:at="http://purl.org/atompub/tombstones/1.0" xmlns="http://www.w3.org/2005/Atom">
  <at:deleted-entry ref="yt:video:del999" when="2026-05-10T12:00:00Z"/>
</feed>`)
		n, err := ParseNotification(payload)
		if err != nil {
			t.Fatalf("ParseNotification failed: %v", err)
		}
		if len(n.DeletedVideoIDs) != 1 || n.DeletedVideoIDs[0] != "del999" {
			t.Fatalf("DeletedVideoIDs = %v, want [del999]", n.DeletedVideoIDs)
		}
	})
}

func TestSubscribeChannels(t *testing.T) {
	var (
		mu       sync.Mutex
		received = make(map[string]map[string]string)
	)

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		topic := r.FormValue("hub.topic")
		mu.Lock()
		received[topic] = map[string]string{
			"callback": r.FormValue("hub.callback"),
			"mode":     r.FormValue("hub.mode"),
			"verify":   r.FormValue("hub.verify"),
			"secret":   r.FormValue("hub.secret"),
			"lease":    r.FormValue("hub.lease_seconds"),
		}
		mu.Unlock()
		if topic == ChannelTopicURL("UCfail") {
			http.Error(w, "hub rejected", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer hub.Close()

	channels := []Channel{
		{ID: "UCok1", Name: "OK1"},
		{ID: "UCok2", Name: "OK2"},
		{ID: "UCfail", Name: "Fail"},
	}

	report := SubscribeChannels(
		context.Background(),
		hub.Client(),
		hub.URL,
		"https://example.com/websub",
		"my-secret",
		864000,
		channels,
	)

	if report.Total != 3 || report.Succeeded != 2 || len(report.Failed) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if report.Failed[0].ChannelID != "UCfail" || report.Failed[0].StatusCode != http.StatusBadRequest {
		t.Fatalf("unexpected failure entry: %+v", report.Failed[0])
	}

	got := received[ChannelTopicURL("UCok1")]
	if got["callback"] != "https://example.com/websub" || got["mode"] != "subscribe" || got["verify"] != "async" || got["secret"] != "my-secret" || got["lease"] != "864000" {
		t.Fatalf("unexpected hub form values: %+v", got)
	}
}
