package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

var failureText = map[string]string{
	"dns":         "адресу не знайдено (DNS)",
	"timeout":     "немає відповіді (тайм-аут)",
	"refused":     "з’єднання відхилено, порт закритий",
	"unreachable": "немає маршруту до сервера",
	"closed":      "сервер розірвав з’єднання",
	"invalid":     "некоректна відповідь сервера",
	// Rebuilt from observations that did not store a reason.
	"unknown": "не зафіксовано",
}

// failureReason reduces a ping error to a code that is stored and shown to people.
func failureReason(err error) string {
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return "unreachable"
	// An expired context closes the connection, which may surface as net.ErrClosed.
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, net.ErrClosed), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.EPIPE):
		return "closed"
	}
	return "invalid"
}

func checkWebhook(name, webhook, publicURL string) error {
	u, e := url.Parse(webhook)
	if e != nil || u.Scheme != "https" || u.Host != "discord.com" || u.User != nil || !strings.HasPrefix(u.Path, "/api/webhooks/") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New(name + " must be a discord.com HTTPS webhook URL")
	}
	u, e = url.Parse(publicURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || len(publicURL) > 250 {
		return errors.New("UM_PUBLIC_URL must be a public HTTPS origin without a path")
	}
	return nil
}

func discordClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
}

// postWebhook reports success only when Discord confirms the created message.
func postWebhook(ctx context.Context, client *http.Client, webhook string, payload any) (delivered bool, code int, retryAfter time.Duration) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, "POST", webhook+"?wait=true&with_components=true", bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var confirmation struct {
		ID string `json:"id"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&confirmation)
	if seconds, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && seconds > 0 {
		retryAfter = min(time.Duration(seconds)*time.Second, 24*time.Hour)
	}
	return resp.StatusCode == http.StatusOK && decodeErr == nil && confirmation.ID != "", resp.StatusCode, retryAfter
}

// Alerts tells a Discord channel about confirmed outages and recoveries.
type Alerts struct {
	store              *Store
	webhook, publicURL string
	client             *http.Client
}

// newAlerts returns nil when no webhook is configured.
func newAlerts(store *Store, webhook, publicURL string) (*Alerts, error) {
	if webhook == "" {
		return nil, nil
	}
	publicURL = strings.TrimRight(publicURL, "/")
	if err := checkWebhook("UM_ALERT_WEBHOOK_URL", webhook, publicURL); err != nil {
		return nil, err
	}
	return &Alerts{store: store, webhook: webhook, publicURL: publicURL, client: discordClient()}, nil
}

func outageDuration(d time.Duration) string {
	minutes := int(d.Round(time.Minute) / time.Minute)
	switch {
	case minutes < 1:
		return "менше хвилини"
	case minutes < 60:
		return fmt.Sprintf("%d хв", minutes)
	case minutes < 24*60:
		return fmt.Sprintf("%d год %d хв", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%d дн %d год", minutes/(24*60), minutes/60%24)
}

// Discord accepts at most ten embeds in one message.
const alertBatch = 10

func alertMessage(embeds []any) map[string]any {
	return map[string]any{"allowed_mentions": map[string]any{"parse": []string{}}, "embeds": embeds}
}

func alertDelay(attempts int, retryAfter time.Duration) time.Duration {
	return max(time.Duration(1<<min(attempts, 4))*time.Minute, retryAfter)
}

// embeds turns rows of outages into message parts; down and up are their IDs by kind.
func (a *Alerts) embeds(rows pgx.Rows) (down, up []int64, embeds []any, attempts int, err error) {
	defer rows.Close()
	for rows.Next() {
		var id int64
		var serverID, port, tried int
		var name, host, reason string
		var started time.Time
		var ended *time.Time
		if err = rows.Scan(&id, &serverID, &name, &host, &port, &reason, &started, &ended, &tried); err != nil {
			return
		}
		attempts = max(attempts, tried)
		embed := map[string]any{"url": fmt.Sprintf("%s/server/%d", a.publicURL, serverID)}
		address := "`" + net.JoinHostPort(host, strconv.Itoa(port)) + "`\n"
		if ended == nil {
			down = append(down, id)
			embed["title"] = "🔴 " + name + " не відповідає"
			embed["description"] = address + "Причина: " + failureText[reason] + fmt.Sprintf("\nВиявлено: <t:%d:f>", started.Unix())
			embed["color"] = 0xE5484D
		} else {
			up = append(up, id)
			embed["title"] = "🟢 " + name + " знову працює"
			embed["description"] = address + "Не відповідав приблизно " + outageDuration(ended.Sub(started)) + "\nПричина збою: " + failureText[reason]
			embed["color"] = 0x30A46C
		}
		embeds = append(embeds, embed)
	}
	err = rows.Err()
	return
}

// deliver sends the waiting alerts as one message. An outage that ended before its
// "down" alert got through is reported once, as recovered. Delivery is at least once.
func (a *Alerts) deliver(ctx context.Context) error {
	if a.webhook == "" {
		return nil
	}
	tx, err := a.store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	// Not a row lock: polling must be able to close an outage while Discord is slow.
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(72621004)`).Scan(&locked); err != nil || !locked {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT o.id,o.server_id,s.name,s.ip,s.port,o.reason,o.started_at,o.ended_at,o.attempts
 FROM outages o JOIN servers s ON s.id=o.server_id
 WHERE NOT s.hidden AND o.up_notified_at IS NULL AND o.next_attempt<=now()
   AND ((o.ended_at IS NULL AND o.down_notified_at IS NULL) OR o.ended_at>now()-interval '24 hours')
 ORDER BY COALESCE(o.ended_at,o.started_at),o.id LIMIT $1`, alertBatch)
	if err != nil {
		return err
	}
	down, up, embeds, attempts, err := a.embeds(rows)
	if err != nil || len(embeds) == 0 {
		return err
	}
	delivered, code, retryAfter := postWebhook(ctx, a.client, a.webhook, alertMessage(embeds))
	if delivered {
		_, err = tx.Exec(ctx, `UPDATE outages SET attempts=0,
 down_notified_at=CASE WHEN id=ANY($1) THEN now() ELSE down_notified_at END,
 up_notified_at=CASE WHEN id=ANY($2) THEN now() ELSE up_notified_at END
 WHERE id=ANY($1) OR id=ANY($2)`, down, up)
	} else {
		delay := alertDelay(attempts, retryAfter)
		_, err = tx.Exec(ctx, `UPDATE outages SET attempts=attempts+1,next_attempt=now()+make_interval(secs => $3) WHERE id=ANY($1) OR id=ANY($2)`, down, up, delay.Seconds())
		if code == 401 || code == 403 || code == 404 {
			slog.Error("Discord rejected the alert webhook; check UM_ALERT_WEBHOOK_URL or UM_DISCORD_WEBHOOK_URL", "status", code)
		} else {
			slog.Warn("outage alerts deferred", "status", code, "alerts", len(embeds), "attempts", attempts+1)
		}
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// People copy webhooks from every Discord client, so the host is normalized.
var ownerWebhook = regexp.MustCompile(`^https://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/api(?:/v[0-9]{1,2})?/webhooks/([0-9]{15,22})/([A-Za-z0-9_-]{20,120})/?$`)

func normalizeWebhook(raw string) (string, bool) {
	m := ownerWebhook.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return "", false
	}
	return "https://discord.com/api/webhooks/" + m[1] + "/" + m[2], true
}

// A recovery from before the webhook was added is old news; an ongoing outage is not.
const ownerAlertDue = ` FROM outages o JOIN servers s ON s.id=o.server_id JOIN users u ON u.discord_id=s.owner_id
 WHERE u.alert_webhook IS NOT NULL AND NOT s.hidden AND o.owner_up_at IS NULL AND o.owner_next_attempt<=now()
   AND ((o.ended_at IS NULL AND o.owner_down_at IS NULL) OR (o.ended_at>now()-interval '24 hours' AND o.ended_at>u.alert_webhook_at))`

// deliverOwner sends one owner the waiting alerts about their servers and reports whether
// there was anything to send. A failure delays that owner only.
func (a *Alerts) deliverOwner(ctx context.Context) (bool, error) {
	tx, err := a.store.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var locked bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(72621005)`).Scan(&locked); err != nil || !locked {
		return false, err
	}
	var owner, webhook string
	err = tx.QueryRow(ctx, `SELECT u.discord_id,u.alert_webhook`+ownerAlertDue+` ORDER BY COALESCE(o.ended_at,o.started_at),o.id LIMIT 1`).Scan(&owner, &webhook)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	rows, err := tx.Query(ctx, `SELECT o.id,o.server_id,s.name,s.ip,s.port,o.reason,o.started_at,o.ended_at,o.owner_attempts`+ownerAlertDue+` AND u.discord_id=$1 ORDER BY COALESCE(o.ended_at,o.started_at),o.id LIMIT $2`, owner, alertBatch)
	if err != nil {
		return false, err
	}
	down, up, embeds, attempts, err := a.embeds(rows)
	if err != nil || len(embeds) == 0 {
		return false, err
	}
	delivered, code, retryAfter := postWebhook(ctx, a.client, webhook, alertMessage(embeds))
	switch {
	case delivered:
		_, err = tx.Exec(ctx, `UPDATE outages SET owner_attempts=0,
 owner_down_at=CASE WHEN id=ANY($1) THEN now() ELSE owner_down_at END,
 owner_up_at=CASE WHEN id=ANY($2) THEN now() ELSE owner_up_at END
 WHERE id=ANY($1) OR id=ANY($2)`, down, up)
	case code == 401 || code == 404:
		slog.Info("owner alert webhook no longer exists; removed", "discordId", owner, "status", code)
		_, err = tx.Exec(ctx, `UPDATE users SET alert_webhook=NULL,alert_webhook_at=NULL,alert_rejected=true WHERE discord_id=$1 AND alert_webhook=$2`, owner, webhook)
	default:
		slog.Warn("owner alerts deferred", "discordId", owner, "status", code, "attempts", attempts+1)
		_, err = tx.Exec(ctx, `UPDATE outages o SET owner_attempts=owner_attempts+1,owner_next_attempt=now()+make_interval(secs => $2)
 FROM servers s WHERE s.id=o.server_id AND s.owner_id=$1 AND o.owner_up_at IS NULL AND (o.ended_at IS NULL OR o.ended_at>now()-interval '24 hours')`, owner, alertDelay(attempts, retryAfter).Seconds())
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (a *Alerts) deliverOwners(ctx context.Context) error {
	for {
		more, err := a.deliverOwner(ctx)
		if err != nil || !more {
			return err
		}
	}
}

func (a *Alerts) worker(ctx context.Context, deliver func(context.Context) error) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 14*time.Second)
		if err := deliver(c); err != nil && ctx.Err() == nil {
			slog.Warn("outage alert delivery unavailable", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
