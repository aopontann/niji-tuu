package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStreamsQueryRetention(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	query, args, err := streamsQuery(listInput{}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, clause := range []string{
		"WHERE ( s.status = 'live' OR",
		"s.status = 'upcoming' AND s.scheduled_start_time BETWEEN ? AND ?",
		"s.status = 'ended' AND COALESCE(s.actual_end_time, s.actual_start_time, s.published_at) >= ?",
		"s.status IN ('video', 'short') AND s.published_at >= ?",
		"ORDER BY COALESCE(s.actual_end_time, s.actual_start_time, s.scheduled_start_time, s.published_at) DESC",
	} {
		if !strings.Contains(strings.Join(strings.Fields(query), " "), clause) {
			t.Errorf("missing clause %q", clause)
		}
	}
	if strings.Contains(strings.ToUpper(query), "LIMIT") || strings.Contains(query, "s.channel_id = ?") {
		t.Errorf("unexpected restriction in query %q", query)
	}
	past := now.AddDate(0, 0, -1)
	future := now.AddDate(0, 0, 30)
	if want := []any{past, future, past, past}; !slices.Equal(args, want) {
		t.Errorf("args = %v, want %v", args, want)
	}
}

func TestStreamsQueryFilters(t *testing.T) {
	for _, status := range []string{"live", "upcoming", "ended", "video", "short"} {
		in := listInput{Status: status}
		query, args, err := streamsQuery(in, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(query, ") AND s.status = ?") ||
			!slices.Equal(args[4:], []any{status}) {
			t.Errorf("unexpected filtered query %q with args %v", query, args)
		}
	}
	if _, _, err := streamsQuery(listInput{Status: "unknown"}, time.Now()); err == nil {
		t.Error("accepted unknown status")
	}
}
