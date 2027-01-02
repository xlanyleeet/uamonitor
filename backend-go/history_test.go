package main

import (
	"math"
	"testing"
	"time"
)

func TestHistoryBuckets(t *testing.T) {
	// 00:05 in Kyiv, two days after the clocks went back there.
	now := time.Date(2026, 10, 26, 22, 5, 0, 0, time.UTC)
	b := newHistoryBuilder(1, now, 10*time.Minute)
	at := func(ago time.Duration, online bool, count int) { b.add(Point{online, count, now.Add(-ago)}) }
	at(8*24*time.Hour, false, 0)
	at(20*time.Minute, true, 4)
	at(10*time.Minute, true, 9) // Crosses midnight: five minutes belong to each day.
	h := b.finish()
	if len(h.Days) != 30 || len(h.Hours) != 168 || h.Days[29].Date != "2026-10-27" || h.Days[0].Date != "2026-09-28" {
		t.Fatal(len(h.Days), len(h.Hours), h.Days[29].Date, h.Days[0].Date)
	}
	if long := h.Days[27]; long.Date != "2026-10-25" || long.end.Sub(long.start) != 25*time.Hour {
		t.Fatal("the day of the clock change has 25 hours", long)
	}
	yesterday, today := h.Days[28], h.Days[29]
	if yesterday.known != 900 || *yesterday.Peak != 9 || *yesterday.Average != 6.5 || today.known != 300 || today.Peak != nil || *today.Percent != 100 {
		t.Fatal(yesterday, today)
	}
	if h.Days[10].Percent != nil || h.Days[10].Peak != nil {
		t.Fatal("a day without checks must stay unknown")
	}
	if *h.Week.Percent != 100 || math.Abs(*h.Month.Percent-200.0/3) > 1e-9 || h.Month.Days != 30 || h.Week.Days != 7 {
		t.Fatal(h.Week, h.Month)
	}
	if last := h.Hours[166]; !last.Checked || *last.Peak != 9 || h.Hours[167].Checked || h.Hours[0].Checked {
		t.Fatal(last)
	}
}

func testHistory(t *testing.T, store *Store) {
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	defer exec(`DELETE FROM outages`)
	exec(`DELETE FROM outages; DELETE FROM statuses;
 INSERT INTO statuses(server_id,is_online,online_count,date)
 SELECT 1,up,CASE WHEN up THEN 5 END,now()-ago FROM (VALUES
 (true,interval '12 days'),(false,interval '11 days 2 hours'),(false,interval '11 days 1 hour'),(true,interval '11 days'),
 (false,interval '3 days 30 minutes'),(true,interval '3 days'),(false,interval '20 minutes'),(false,interval '10 minutes')) v(up,ago)`)

	// The migration rebuilds finished outages silently and leaves the current one to be announced.
	backfill, err := migrations.ReadFile("migrations/008_outage_history.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(backfill))
	exec(string(backfill))
	var total, silent int
	if err = store.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE down_notified_at IS NOT NULL AND up_notified_at IS NOT NULL) FROM outages`).Scan(&total, &silent); err != nil || total != 3 || silent != 2 {
		t.Fatal(total, silent, err)
	}
	h, err := store.History(ctx, 1)
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	near := func(got, want float64) bool { return math.Abs(got-want) < 2 }
	if h.Month.Outages != 3 || h.Week.Outages != 2 || !near(h.Month.DownSeconds, 2*3600+1800+1200) || !near(h.Week.DownSeconds, 1800+1200) {
		t.Fatal(h.Month, h.Week)
	}
	if len(h.Outages) != 3 || h.Outages[0].EndedAt != nil || h.Outages[2].EndedAt == nil || failureText[h.Outages[0].Reason] == "" {
		t.Fatal(h.Outages)
	}
	// The month must agree with the figure in the server list.
	servers, err := store.Servers(ctx, 1)
	if err != nil || math.Abs(*servers[0].Uptime.Percent-*h.Month.Percent) > 0.1 {
		t.Fatal(servers, h.Month, err)
	}
	exec(`UPDATE servers SET hidden=true WHERE id=1`)
	defer exec(`UPDATE servers SET hidden=false WHERE id=1`)
	if h, err = store.History(ctx, 1); h != nil || err != nil {
		t.Fatal("hidden server exposed", h, err)
	}
}
