//go:build integration

package main

import (
	"database/sql"
	"strings"
	"testing"
)

func TestLocalTiDB(t *testing.T) {
	db, err := sql.Open("mysql", "root@tcp(127.0.0.1:4400)/test")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"create temporary table videos(id varchar(11),created_at datetime)",
		"insert into videos values ('before','2026-12-22 11:59:59'),('start','2026-12-22 12:00:00'),('last','2026-12-22 12:04:59'),('end','2026-12-22 12:05:00')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for clock, want := range map[string]string{"12:05:00": "start,last", "12:09:59": "start,last", "12:10:00": "end"} {
		if _, err := db.Exec("set timestamp=unix_timestamp('2026-12-22 " + clock + "')"); err != nil {
			t.Fatal(err)
		}
		got, err := videoIDs(t.Context(), db)
		if err != nil || strings.Join(got, ",") != want {
			t.Fatalf("%s: %v %v", clock, got, err)
		}
	}
}
