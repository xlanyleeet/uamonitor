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
