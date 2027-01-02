package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFailureReason(t *testing.T) {
	for want, err := range map[string]error{
		"dns":         &net.OpError{Op: "dial", Err: &net.DNSError{Err: "timeout", IsTimeout: true}},
		"refused":     &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED},
		"unreachable": &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH},
		"timeout":     fmt.Errorf("dial: %w", context.DeadlineExceeded),
		"closed":      io.ErrUnexpectedEOF,
		"invalid":     fmt.Errorf("invalid status packet ID"),
	} {
		if got := failureReason(err); got != want || failureText[got] == "" {
			t.Error(err, got)
		}
	}
	if failureReason(net.ErrClosed) != "timeout" {
		t.Error("closed by the deadline")
	}
}

func TestAlertConfiguration(t *testing.T) {
	if a, err := newAlerts(nil, "", ""); a != nil || err != nil {
		t.Fatal("alerts must be optional", err)
	}
	if a, err := newAlerts(nil, "https://discord.com/api/webhooks/1/x", "https://example.org/"); err != nil || a.publicURL != "https://example.org" {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"https://evil.example/api/webhooks/1/x", "https://example.org"}, {"https://discord.com/api/webhooks/1/x", ""}} {
		if _, err := newAlerts(nil, c[0], c[1]); err == nil {
			t.Error("accepted", c)
		}
	}
}

func TestOutageDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{10 * time.Second: "менше хвилини", 20 * time.Minute: "20 хв", 125 * time.Minute: "2 год 5 хв", 50 * time.Hour: "2 дн 2 год"} {
		if got := outageDuration(d); got != want {
			t.Error(d, got)
		}
	}
}

// The server with ID 1 answers on port; closedPort refuses connections.
func testOutageAlerts(t *testing.T, store *Store, port, closedPort string) {
	ctx, pool := t.Context(), store.pool
	code := 200
	var sent []string
	alerts := &Alerts{store: store, webhook: "https://discord.com/api/webhooks/1/x", publicURL: "https://example.org", client: &http.Client{Transport: admissionTransport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Embeds []struct{ Title, Description, URL string }
		}
		json.NewDecoder(r.Body).Decode(&body)
		for _, e := range body.Embeds {
			sent = append(sent, e.Title+"\n"+e.Description+"\n"+e.URL)
		}
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"m"}`))}, nil
	})}}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	poll := func() {
		t.Helper()
		if err := pollOnce(ctx, store, NewAPI(store), 2, 30, true); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(parts ...string) {
		t.Helper()
		sent = nil
		if err := alerts.deliver(ctx); err != nil {
			t.Fatal(err)
		}
		if (len(parts) == 0) != (len(sent) == 0) || len(sent) > 1 {
			t.Fatal("unexpected alerts", sent)
		}
		for _, p := range parts {
			if !strings.Contains(sent[0], p) {
				t.Fatalf("missing %q in %q", p, sent[0])
			}
		}
	}
	exec(`DELETE FROM outages`)
	defer exec(`DELETE FROM outages`)
	defer exec(`UPDATE servers SET port=$1::integer,hidden=false WHERE id=1`, port)

	// A server that answers the recheck was never down.
	exec(`UPDATE servers SET port=$1::integer WHERE id=1`, closedPort)
	before := outageRecheckDelay
	outageRecheckDelay = 300 * time.Millisecond
	go func() {
		time.Sleep(100 * time.Millisecond)
		l, err := net.Listen("tcp", "127.0.0.1:"+closedPort)
		if err != nil {
			return
		}
		conn, err := l.Accept()
		l.Close()
		if err == nil {
			serveFixture(conn)
		}
	}()
	poll()
	outageRecheckDelay = before
	expect()

	// A confirmed outage is announced once, and again on recovery.
	poll()
	expect("🔴", "не відповідає", failureText["refused"], "127.0.0.1:"+closedPort, "https://example.org/server/1")
	poll()
	expect()
	exec(`UPDATE outages SET started_at=now()-interval '30 minutes'`)
	exec(`UPDATE servers SET port=$1::integer WHERE id=1`, port)
	poll()
	expect("🟢", "знову працює", "30 хв")
	expect()

	// Discord refused the first alert: it waits, and a finished outage is told once.
	exec(`UPDATE servers SET port=$1::integer WHERE id=1`, closedPort)
	poll()
	code = 500
	expect("🔴")
	code = 200
	expect()
	exec(`UPDATE servers SET port=$1::integer WHERE id=1`, port)
	poll()
	expect("🟢")
	expect()

	// Hiding a server ends its outage silently.
	exec(`UPDATE servers SET port=$1::integer WHERE id=1`, closedPort)
	poll()
	expect("🔴")
	exec(`UPDATE servers SET hidden=true WHERE id=1`)
	poll()
	exec(`UPDATE servers SET hidden=false,port=$1::integer WHERE id=1`, port)
	poll()
	expect()
}

func TestNormalizeWebhook(t *testing.T) {
	const want = "https://discord.com/api/webhooks/123456789012345678/abcdefghijklmnopqrstuvwx_-"
	for _, raw := range []string{want, " " + want + "/ ", strings.Replace(want, "discord.com", "canary.discord.com", 1), strings.Replace(want, "discord.com/api", "discordapp.com/api/v10", 1)} {
		if got, ok := normalizeWebhook(raw); !ok || got != want {
			t.Error(raw, got)
		}
	}
	for _, raw := range []string{"", strings.Replace(want, "https", "http", 1), strings.Replace(want, "discord.com", "discord.com.evil.example", 1), strings.Replace(want, "discord.com", "discord.com@evil.example", 1), want + "?x=1", want + "/../../users", want + "\n" + want} {
		if _, ok := normalizeWebhook(raw); ok {
			t.Error("accepted", raw)
		}
	}
}

// Two owners: one broken channel must not hold back the other.
func testOwnerAlerts(t *testing.T, store *Store) {
	ctx, pool := t.Context(), store.pool
	const good, bad = "https://discord.com/api/webhooks/1/good", "https://discord.com/api/webhooks/2/bad"
	badCode := 500
	sent := map[string]int{}
	last := ""
	alerts := &Alerts{store: store, publicURL: "https://example.org", client: &http.Client{Transport: admissionTransport(func(r *http.Request) (*http.Response, error) {
		data, _ := io.ReadAll(r.Body)
		code := 200
		if strings.HasSuffix(r.URL.Path, "bad") {
			code = badCode
		} else {
			last = string(data)
		}
		sent[r.URL.Path[len(r.URL.Path)-3:]]++
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"m"}`))}, nil
	})}}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(goodCount, badCount int, text string) {
		t.Helper()
		clear(sent)
		last = ""
		if err := alerts.deliverOwners(ctx); err != nil {
			t.Fatal(err)
		}
		if sent["ood"] != goodCount || sent["bad"] != badCount || !strings.Contains(last, text) {
			t.Fatal(sent, last)
		}
	}
	defer exec(`DELETE FROM servers WHERE id>=900`)
	defer exec(`DELETE FROM users WHERE discord_id IN ('700001','700002')`)
	exec(`INSERT INTO users(discord_id,username,display_name,alert_webhook,alert_webhook_at) VALUES('700001','a','a',$1,now()-interval '1 hour'),('700002','b','b',$2,now()-interval '1 hour')`, good, bad)
	exec(`INSERT INTO servers(id,name,ip,port,owner_id) VALUES(900,'Bad','bad.example.net',1,'700002'),(901,'Good','good.example.net',1,'700001'),(902,'Nobody','nobody.example.net',1,NULL)`)
	// A recovery from before the channel was added is not sent.
	exec(`INSERT INTO outages(server_id,reason,started_at,ended_at) VALUES(901,'dns',now()-interval '3 hours',now()-interval '2 hours')`)
	exec(`INSERT INTO outages(server_id,reason) VALUES(900,'dns'),(901,'timeout'),(902,'dns')`)

	expect(1, 1, "🔴 Good")
	if strings.Contains(last, "Bad") || strings.Contains(last, "Nobody") {
		t.Fatal("somebody else's server", last)
	}
	// Delivered once, the other waits; administrators' delivery is separate.
	expect(0, 0, "")
	var adminPending int
	pool.QueryRow(ctx, `SELECT count(*) FROM outages WHERE server_id>=900 AND ended_at IS NULL AND down_notified_at IS NULL`).Scan(&adminPending)
	if adminPending != 3 {
		t.Fatal("administrators' alerts touched", adminPending)
	}
	if err := store.Record(ctx, Server{ID: 901}, PingResult{}, true); err != nil {
		t.Fatal(err)
	}
	// Discord forgot the webhook: it is removed and the owner is told in the cabinet.
	badCode = 404
	exec(`UPDATE outages SET owner_next_attempt=now() WHERE server_id=900`)
	expect(1, 1, "🟢 Good")
	expect(0, 0, "")
	var removed bool
	pool.QueryRow(ctx, `SELECT alert_webhook IS NULL AND alert_rejected FROM users WHERE discord_id='700002'`).Scan(&removed)
	if !removed {
		t.Fatal("dead webhook kept")
	}
}
