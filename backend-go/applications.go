package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Application struct {
	Name          string `json:"name"`
	Host          string `json:"host"`
	Port          string `json:"port"`
	Versions      string `json:"versions"`
	Modes         string `json:"modes"`
	Description   string `json:"description"`
	Website       string `json:"website"`
	Community     string `json:"community"`
	Owner         string `json:"owner"`
	Role          string `json:"role"`
	Channel       string `json:"channel"`
	Contact       string `json:"contact"`
	Rules         string `json:"rules"`
	Language      string `json:"language"`
	Access        string `json:"access"`
	AccessDetails string `json:"accessDetails"`
	Note          string `json:"note"`
	Authorized    bool   `json:"authorized"`
	Accepted      bool   `json:"accepted"`
}

func (a *Application) validate() error {
	a.Name = strings.TrimSpace(a.Name)
	fields := []struct {
		value    string
		min, max int
	}{
		{a.Name, 2, 100}, {a.Host, 1, 253}, {a.Versions, 1, 100}, {a.Modes, 1, 200},
		{a.Description, 30, 1000}, {a.Owner, 2, 100}, {a.Contact, 3, 200}, {a.Language, 10, 500},
		{a.Note, 0, 1000}, {a.AccessDetails, 0, 1000},
	}
	for _, f := range fields {
		n := utf8.RuneCountInString(strings.TrimSpace(f.value))
		if n < f.min || n > f.max {
			return errors.New("Перевірте довжину обов’язкових полів.")
		}
	}
	for _, value := range []string{a.Name, a.Versions, a.Modes, a.Description, a.Owner, a.Contact, a.Language, a.Note, a.AccessDetails, a.Community, a.Rules, a.Website} {
		if strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\n\r\t", r) }) {
			return errors.New("Приберіть недопустимі символи.")
		}
	}
	var err error
	if a.Host, a.Port, err = publicTarget(a.Host, a.Port); err != nil {
		return err
	}
	for _, s := range []string{a.Community, a.Rules} {
		if !applicationURL(s) {
			return errors.New("Потрібні дійсні HTTPS-посилання на спільноту та правила.")
		}
	}
	if a.Website != "" && !applicationURL(a.Website) {
		return errors.New("Перевірте HTTPS-адресу сайту.")
	}
	if !oneOf(a.Role, "owner", "admin") || !oneOf(a.Channel, "telegram", "discord", "email") || !oneOf(a.Access, "open", "whitelist", "paid", "other") || !a.Authorized || !a.Accepted {
		return errors.New("Підтвердьте вимоги й право представляти сервер.")
	}
	if a.Access != "open" && utf8.RuneCountInString(strings.TrimSpace(a.AccessDetails)) < 10 {
		return errors.New("Опишіть умови входу.")
	}
	if a.Channel == "email" {
		address, e := mail.ParseAddress(a.Contact)
		if e != nil || address.Address != a.Contact {
			return errors.New("Перевірте email для відповіді.")
		}
	}
	return nil
}

// publicTarget normalizes an address that the monitor will poll.
func publicTarget(host, rawPort string) (string, string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return "", "", errors.New("Некоректний порт.")
	}
	rawPort = strconv.Itoa(port)
	if len(host) == 0 || len(host) > 253 {
		return "", "", errors.New("Вкажіть адресу сервера.")
	}
	if strings.ContainsAny(host, " /\\:@?#\r\n\t") {
		return "", "", errors.New("Вкажіть публічний домен або IPv4 без порту та шляху.")
	}
	if ip := net.ParseIP(host); ip != nil {
		address, _ := netip.AddrFromSlice(ip)
		if !publicAddress(address.Unmap()) {
			return "", "", errors.New("Потрібна публічна адреса сервера.")
		}
	} else {
		if !strings.Contains(host, ".") {
			return "", "", errors.New("Потрібен повний домен сервера.")
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return "", "", errors.New("Некоректний домен.")
			}
			for _, c := range label {
				if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
					return "", "", errors.New("Використайте ASCII / punycode домен.")
				}
			}
		}
	}
	return host, rawPort, nil
}
func oneOf(s string, values ...string) bool {
	for _, v := range values {
		if s == v {
			return true
		}
	}
	return false
}
func applicationURL(s string) bool {
	u, e := url.Parse(s)
	return e == nil && len(s) <= 500 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}
func randomKey() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// secretHash is what the database keeps instead of an access key.
func secretHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// secretMatches also accepts a stored plain token: it stays readable until Discord has the link.
func secretMatches(stored, given string) bool {
	if given == "" || stored == "" {
		return false
	}
	if !strings.HasPrefix(stored, "sha256:") {
		stored = secretHash(stored)
	}
	return subtle.ConstantTimeCompare([]byte(stored), []byte(secretHash(given))) == 1
}

var discordInvite = regexp.MustCompile(`^https://(?:www\.)?(?:discord\.gg|discord\.com/invite)/([A-Za-z0-9-]{2,64})/?$`)
var telegramName = regexp.MustCompile(`^https://(?:www\.)?t\.me/([A-Za-z0-9_]{4,32})/?$`)

// publicLinks maps the community URL to the profile field that can display it.
func (a *Application) publicLinks() (link, discord, telegram string) {
	link = a.Website
	if m := discordInvite.FindStringSubmatch(a.Community); m != nil {
		discord = m[1]
	} else if m := telegramName.FindStringSubmatch(a.Community); m != nil {
		telegram = m[1]
	} else if link == "" {
		link = a.Community
	}
	return
}

const applicationTTL = 30 * 24 * time.Hour

type Admission struct {
	store              *Store
	api                *API
	webhook, publicURL string
	client             *http.Client
	// Turnstile is optional; both keys are set or neither.
	turnstileSite, turnstileSecret string
	// Days after a decision when private contacts are erased; 0 keeps them.
	retentionDays int
	failing       atomic.Bool
}

func (a *Admission) configureTurnstile(site, secret string) error {
	if (site == "") != (secret == "") {
		return errors.New("set both UM_TURNSTILE_SITE_KEY and UM_TURNSTILE_SECRET, or neither")
	}
	a.turnstileSite, a.turnstileSecret = site, secret
	return nil
}

func (a *Admission) human(ctx context.Context, token string) (bool, error) {
	if a.turnstileSecret == "" {
		return true, nil
	}
	if token == "" || len(token) > 2048 {
		return false, nil
	}
	form := url.Values{"secret": {a.turnstileSecret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var result struct {
		Success bool `json:"success"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil {
		return false, err
	}
	return result.Success, nil
}

func newAdmission(store *Store, api *API, webhook, publicURL string) (*Admission, error) {
	a := &Admission{store: store, api: api, webhook: webhook, publicURL: strings.TrimRight(publicURL, "/"), client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
	if webhook == "" {
		return a, nil
	}
	u, e := url.Parse(webhook)
	if e != nil || u.Scheme != "https" || u.Host != "discord.com" || u.User != nil || !strings.HasPrefix(u.Path, "/api/webhooks/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("UM_DISCORD_WEBHOOK_URL must be a discord.com HTTPS webhook URL")
	}
	u, e = url.Parse(a.publicURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || len(a.publicURL) > 250 {
		return nil, errors.New("UM_PUBLIC_URL must be a public HTTPS origin without a path")
	}
	return a, nil
}

// Applications need somewhere to be reviewed: the Discord channel or the admin panel.
func (a *Admission) enabled() bool { return a.webhook != "" || a.api.Accounts != nil }

func (a *Admission) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/applications", a.submit)
	mux.HandleFunc("GET /api/applications/{id}", a.applicationStatus)
	mux.HandleFunc("GET /api/applications/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"enabled": a.enabled(), "turnstileSiteKey": a.turnstileSite})
	})
	mux.HandleFunc("GET /moderation/{id}", a.moderate)
	mux.HandleFunc("POST /moderation/{id}", a.moderate)
}

// The submission key grants read-only access; moderation uses a separate secret.
func (a *Admission) applicationStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	id := r.PathValue("id")
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || len(id) != 24 || len(key) != 64 {
		apiError(w, 404, "Посилання на заявку недійсне.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var stored, status, reason string
	var serverID *int
	var created time.Time
	e := a.store.pool.QueryRow(ctx, `SELECT request_key,status,reason,server_id,created_at FROM applications WHERE id=$1`, id).Scan(&stored, &status, &reason, &serverID, &created)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		apiError(w, 503, "Не вдалося отримати статус. Спробуйте пізніше.")
		return
	}
	if e != nil || !secretMatches(stored, key) {
		apiError(w, 404, "Посилання на заявку недійсне.")
		return
	}
	if status == "pending" && time.Since(created) > applicationTTL {
		status = "expired"
	}
	writeJSON(w, 200, map[string]any{"id": id, "status": status, "reason": reason, "serverID": serverID})
}
func (a *Admission) submit(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.enabled() {
		apiError(w, 503, "Приймання заявок ще не підключено. Спробуйте пізніше.")
		return
	}
	if r.Header.Get("Origin") != a.publicURL {
		apiError(w, 403, "Надсилайте заявку з офіційної сторінки.")
		return
	}
	// With sign-in configured every new server gets an owner from the start.
	var ownerID *string
	if a.api.Accounts != nil {
		user, e := a.api.Accounts.current(r)
		if e != nil {
			apiError(w, 503, "Сховище тимчасово недоступне.")
			return
		}
		if user == nil {
			apiError(w, 401, "Увійдіть через Discord, щоб надіслати заявку.")
			return
		}
		ownerID = &user.ID
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		apiError(w, 415, "Потрібен JSON.")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) != 64 {
		apiError(w, 400, "Оновіть сторінку й повторіть надсилання.")
		return
	}
	if _, e := hex.DecodeString(key); e != nil {
		apiError(w, 400, "Некоректний ключ запиту.")
		return
	}
	var app Application
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 20<<10))
	d.DisallowUnknownFields()
	if e := d.Decode(&app); e != nil {
		apiError(w, 400, "Некоректна заявка.")
		return
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		apiError(w, 400, "Некоректна заявка.")
		return
	}
	if e := app.validate(); e != nil {
		apiError(w, 400, e.Error())
		return
	}
	verifyCtx, verifyCancel := context.WithTimeout(r.Context(), 5*time.Second)
	human, e := a.human(verifyCtx, r.Header.Get("X-Turnstile-Token"))
	verifyCancel()
	if e != nil {
		slog.Warn("turnstile unavailable")
		apiError(w, 503, "Перевірка на робота тимчасово недоступна. Спробуйте пізніше.")
		return
	}
	if !human {
		apiError(w, 403, "Підтвердьте, що ви не робот, і повторіть надсилання.")
		return
	}
	body, _ := json.Marshal(app)
	port, _ := strconv.Atoi(app.Port)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, e := a.store.pool.Begin(ctx)
	if e != nil {
		apiError(w, 503, "Сховище тимчасово недоступне.")
		return
	}
	defer tx.Rollback(context.Background())
	// Serialize admission checks across instances, bounding queue spam and duplicate registrations.
	_, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(72621003)`)
	var id string
	var previous []byte
	if e == nil {
		e = tx.QueryRow(ctx, `SELECT id,payload FROM applications WHERE request_key=$1`, secretHash(key)).Scan(&id, &previous)
	}
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		apiError(w, 503, "Сховище недоступне.")
		return
	}
	if e == nil {
		var old Application
		json.Unmarshal(previous, &old)
		canonical, _ := json.Marshal(old)
		if !bytes.Equal(canonical, body) {
			apiError(w, 409, "Цей запит уже використано. Оновіть сторінку.")
			return
		}
		writeJSON(w, 200, map[string]string{"id": id, "status": "received"})
		return
	}
	var exists bool
	e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM servers WHERE lower(ip)=$1 AND port=$2)`, app.Host, port).Scan(&exists)
	if e != nil {
		apiError(w, 503, "Не вдалося перевірити заявку.")
		return
	}
	if exists {
		apiError(w, 409, "Цей сервер уже є в каталозі.")
		return
	}
	if _, e = tx.Exec(ctx, `UPDATE applications SET status='expired', decided_at=now() WHERE status='pending' AND lower(host)=$1 AND port=$2 AND created_at < now() - interval '30 days'`, app.Host, port); e != nil {
		apiError(w, 503, "Не вдалося перевірити заявку.")
		return
	}
	remote := r.RemoteAddr
	if a.api.TrustProxy && net.ParseIP(r.Header.Get("X-Real-IP")) != nil {
		remote = r.Header.Get("X-Real-IP")
	}
	iphash := sha256.Sum256([]byte(clientKey(remote)))
	var bucket int
	e = tx.QueryRow(ctx, `INSERT INTO application_limits(client,window_start,count) VALUES($1,now(),1) ON CONFLICT(client) DO UPDATE SET window_start=CASE WHEN application_limits.window_start<now()-interval '1 hour' THEN now() ELSE application_limits.window_start END,count=CASE WHEN application_limits.window_start<now()-interval '1 hour' THEN 1 ELSE application_limits.count+1 END RETURNING count`, hex.EncodeToString(iphash[:])).Scan(&bucket)
	if e != nil {
		apiError(w, 503, "Сховище недоступне.")
		return
	}
	if bucket > 3 {
		apiError(w, 429, "Не більше трьох заявок на годину. Спробуйте пізніше.")
		return
	}
	if _, e = tx.Exec(ctx, `DELETE FROM application_limits WHERE window_start<now()-interval '2 hours'`); e != nil {
		apiError(w, 503, "Сховище недоступне.")
		return
	}
	var recent int
	e = tx.QueryRow(ctx, `SELECT count(*) FROM applications WHERE created_at>now()-interval '1 hour'`).Scan(&recent)
	if e != nil {
		apiError(w, 503, "Сховище недоступне.")
		return
	}
	if recent >= 30 {
		apiError(w, 429, "Ліміт заявок досягнуто. Спробуйте пізніше.")
		return
	}
	id = randomKey()[:24]
	_, e = tx.Exec(ctx, `INSERT INTO applications(id,request_key,payload,host,port,token,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, secretHash(key), body, app.Host, port, randomKey(), ownerID)
	if e != nil {
		apiError(w, 503, "Не вдалося зберегти заявку.")
		return
	}
	if tx.Commit(ctx) != nil {
		apiError(w, 503, "Не вдалося підтвердити збереження. Повторіть надсилання.")
		return
	}
	writeJSON(w, 201, map[string]string{"id": id, "status": "received"})
}

// A durable outbox. Locking keeps multiple backend instances from sending simultaneously.
// Delivery is at least once: Discord may accept a message before a connection fails.
func (a *Admission) deliver(ctx context.Context) error {
	if a.webhook == "" {
		return nil
	}
	tx, e := a.store.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(context.Background())
	var id, token, status string
	var body []byte
	var attempts int
	e = tx.QueryRow(ctx, `SELECT id,token,payload,attempts,status FROM applications WHERE notified_at IS NULL AND status='pending' AND next_attempt<=now() ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &token, &body, &attempts, &status)
	if e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		return e
	}
	var app Application
	if e = json.Unmarshal(body, &app); e != nil {
		return e
	}
	// The fragment is never sent to a server, so the token stays out of proxy logs.
	link := a.publicURL + "/moderation/" + id + "#" + token
	buttons := []any{map[string]any{"type": 2, "style": 5, "label": "Схвалити / перевірити", "url": link}, map[string]any{"type": 2, "style": 5, "label": "Відхилити", "url": link}}
	if a.api.Accounts != nil {
		// Only administrators can decide there, so a forwarded message gives no rights.
		buttons = []any{map[string]any{"type": 2, "style": 5, "label": "Розглянути в адмінці", "url": a.publicURL + "/admin#" + id}}
	}
	payload := map[string]any{"content": "Нова заявка до каталогу Ґрадієнту · " + id, "allowed_mentions": map[string]any{"parse": []string{}}, "embeds": []any{map[string]any{"title": app.Name, "description": app.Description, "color": 7506394, "fields": []any{map[string]any{"name": "Адреса", "value": app.Host + ":" + app.Port}, map[string]any{"name": "Версії · режими", "value": app.Versions + " · " + app.Modes}, map[string]any{"name": "Представник", "value": app.Owner + " (" + app.Role + ") · " + app.Channel + ": " + app.Contact}, map[string]any{"name": "Усі відповіді", "value": "Відкрийте приватну сторінку перевірки. Рішення потребує підтвердження."}}}}, "components": []any{map[string]any{"type": 1, "components": buttons}}}
	data, _ := json.Marshal(payload)
	req, e := http.NewRequestWithContext(ctx, "POST", a.webhook+"?wait=true&with_components=true", bytes.NewReader(data))
	if e != nil {
		return errors.New("webhook request unavailable")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := a.client.Do(req)
	delivered := false
	code := 0
	var retryAfter time.Duration
	if e == nil {
		var confirmation struct {
			ID string `json:"id"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&confirmation)
		resp.Body.Close()
		code = resp.StatusCode
		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds > 0 {
			retryAfter = min(time.Duration(seconds)*time.Second, 24*time.Hour)
		}
		delivered = resp.StatusCode == http.StatusOK && decodeErr == nil && confirmation.ID != ""
	}
	if delivered {
		_, e = tx.Exec(ctx, `UPDATE applications SET notified_at=now(),attempts=attempts+1,token=$2 WHERE id=$1`, id, secretHash(token))
		a.failing.Store(false)
	} else {
		delay := max(time.Duration(1<<min(attempts, 9))*time.Minute, retryAfter)
		_, e = tx.Exec(ctx, `UPDATE applications SET attempts=attempts+1,next_attempt=now()+$2::interval WHERE id=$1`, id, fmt.Sprintf("%d seconds", int(delay.Seconds())))
		a.failing.Store(true)
		if oneOf(strconv.Itoa(code), "401", "403", "404") {
			slog.Error("Discord rejected the webhook; check UM_DISCORD_WEBHOOK_URL", "application", id, "status", code)
		} else {
			slog.Warn("application notification deferred", "application", id, "status", code, "attempts", attempts+1)
		}
	}
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (a *Admission) expirePending(ctx context.Context) error {
	_, err := a.store.pool.Exec(ctx, `UPDATE applications SET status='expired', decided_at=now() WHERE status='pending' AND created_at < now() - interval '30 days'`)
	return err
}

// eraseContacts removes private fields from old decided applications; the decision itself stays.
func (a *Admission) eraseContacts(ctx context.Context) error {
	if a.retentionDays <= 0 {
		return nil
	}
	_, err := a.store.pool.Exec(ctx, `UPDATE applications SET payload=payload - ARRAY['owner','contact','note','accessDetails'] WHERE status<>'pending' AND decided_at < now()-make_interval(days => $1) AND payload ? 'contact'`, a.retentionDays)
	return err
}
func (a *Admission) worker(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 13*time.Second)
		if e := a.expirePending(c); e != nil && ctx.Err() == nil {
			slog.Warn("application expiration unavailable")
		}
		if e := a.eraseContacts(c); e != nil && ctx.Err() == nil {
			slog.Warn("application contact erasure unavailable")
		}
		if e := a.deliver(c); e != nil && ctx.Err() == nil {
			slog.Warn("application delivery unavailable")
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

const invalidDecision = "Для відмови вкажіть причину (5–1000 символів)."

var errDecisionConflict = errors.New("server address is already in the catalog")

func validDecision(action, reason string) bool {
	n := utf8.RuneCountInString(reason)
	return oneOf(action, "approve", "reject") && n <= 1000 && (action != "reject" || n >= 5) && !strings.ContainsRune(reason, 0)
}

// decide closes a pending application once; already reports that someone else did it earlier.
func (a *Admission) decide(ctx context.Context, id, action, reason, by string) (status string, already bool, err error) {
	tx, err := a.store.pool.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(context.Background())
	// Serializes decisions on competing applications for one address.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(72621003)`); err != nil {
		return "", false, err
	}
	var payload []byte
	var owner *string
	if err = tx.QueryRow(ctx, `SELECT status,payload,owner_id FROM applications WHERE id=$1 FOR UPDATE`, id).Scan(&status, &payload, &owner); err != nil {
		return "", false, err
	}
	if status != "pending" {
		return status, true, nil
	}
	var app Application
	if err = json.Unmarshal(payload, &app); err != nil {
		return "", false, err
	}
	// A decision can now precede Discord delivery, so the plain token must not outlive it.
	const hashToken = `token=CASE WHEN token LIKE 'sha256:%' THEN token ELSE 'sha256:'||encode(sha256(convert_to(token,'UTF8')),'hex') END`
	var serverID *int
	status = "rejected"
	if action == "approve" {
		status = "approved"
		port, _ := strconv.Atoi(app.Port)
		var n int
		link, discord, telegram := app.publicLinks()
		err = tx.QueryRow(ctx, `INSERT INTO servers(name,ip,port,description,link,discord,telegram,owner_id) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),$8) RETURNING id`, app.Name, app.Host, port, app.Description, link, discord, telegram, owner).Scan(&n)
		var conflict *pgconn.PgError
		if errors.As(err, &conflict) && conflict.Code == "23505" {
			return "", false, errDecisionConflict
		}
		if err != nil {
			return "", false, err
		}
		serverID = &n
		if _, err = tx.Exec(ctx, `UPDATE applications SET status='rejected',reason='Сервер із цією адресою вже додано за іншою заявкою.',decided_at=now(),decided_by=NULLIF($4,''),`+hashToken+` WHERE status='pending' AND lower(host)=$1 AND port=$2 AND id<>$3`, app.Host, port, id, by); err != nil {
			return "", false, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE applications SET status=$2,reason=$3,server_id=$4,decided_at=now(),decided_by=NULLIF($5,''),`+hashToken+` WHERE id=$1`, id, status, reason, serverID, by); err != nil {
		return "", false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", false, err
	}
	a.api.Invalidate()
	return status, false, nil
}

func (a *Admission) moderate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	const csp = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	w.Header().Set("Content-Security-Policy", csp)
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		http.Error(w, "Некоректний запит", 400)
		return
	}
	token := r.FormValue("token")
	id := r.PathValue("id")
	if r.Method != "POST" && token == "" && len(id) == 24 {
		// The token is in the fragment. This page moves it to a POST body and out of the address bar.
		scriptNonce := randomKey()
		w.Header().Set("Content-Security-Policy", csp+"; script-src 'nonce-"+scriptNonce+"'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		moderationOpenTemplate.Execute(w, scriptNonce)
		return
	}
	var stored, status, reason string
	var payload []byte
	var created time.Time
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	e := a.store.pool.QueryRow(ctx, `SELECT token,payload,status,reason,created_at FROM applications WHERE id=$1`, id).Scan(&stored, &payload, &status, &reason, &created)
	if e != nil || !secretMatches(stored, token) {
		http.Error(w, "Посилання недійсне", 404)
		return
	}
	if time.Since(created) > applicationTTL {
		if status == "pending" {
			_, _ = a.store.pool.Exec(ctx, `UPDATE applications SET status='expired', decided_at=now() WHERE id=$1 AND status='pending'`, id)
		}
		http.Error(w, "Посилання прострочене. Якщо рішення не ухвалено, заявку закрито автоматично — власник може подати її повторно.", 410)
		return
	}
	var app Application
	json.Unmarshal(payload, &app)
	message := ""
	nonce := ""
	// A POST without a decision only opens the page.
	if r.Method == "POST" && r.PostForm.Has("decision") {
		cookie, err := r.Cookie("um_moderation")
		if r.Header.Get("Origin") != a.publicURL || err != nil || len(r.PostForm.Get("csrf")) != 64 || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.PostForm.Get("csrf"))) != 1 {
			http.Error(w, "Оновіть сторінку перед підтвердженням", 403)
			return
		}
		action := r.PostForm.Get("decision")
		reason = strings.TrimSpace(r.PostForm.Get("reason"))
		if !validDecision(action, reason) {
			message = invalidDecision
		} else {
			result, already, err := a.decide(ctx, id, action, reason, "")
			if errors.Is(err, errDecisionConflict) {
				http.Error(w, "Не вдалося зберегти рішення. Можливо, сервер уже є в каталозі.", 409)
				return
			}
			if err != nil {
				slog.Error("moderation decision", "error", err)
				http.Error(w, "Сховище недоступне. Повторіть перевірку стану заявки.", 503)
				return
			}
			status = result
			message = "Рішення збережено."
			if already {
				message = "Рішення вже збережене."
			}
		}
	}
	competing := 0
	if status == "pending" {
		if e := a.store.pool.QueryRow(ctx, `SELECT count(*) FROM applications o JOIN applications a ON lower(o.host)=lower(a.host) AND o.port=a.port WHERE a.id=$1 AND o.id<>a.id AND o.status='pending'`, id).Scan(&competing); e != nil {
			http.Error(w, "Сховище недоступне", 503)
			return
		}
	}
	nonce = randomKey()
	http.SetCookie(w, &http.Cookie{Name: "um_moderation", Value: nonce, Path: "/moderation/" + id, Secure: strings.HasPrefix(a.publicURL, "https://"), HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 1800})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	moderationTemplate.Execute(w, map[string]any{"ID": id, "Token": token, "Nonce": nonce, "App": app, "Status": status, "Reason": reason, "Message": message, "Pending": status == "pending", "Competing": competing})
}

var moderationOpenTemplate = template.Must(template.New("open").Parse(`<!doctype html><html lang="uk"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Перевірка заявки · Ґрадієнт</title><style>body{font:16px system-ui;background:#101012;color:#eee;margin:0;padding:32px}</style><p id="message" role="status">Відкриваємо заявку…</p><noscript><p>Для відкриття заявки потрібен JavaScript.</p></noscript><form method="post"><input type="hidden" name="token"></form><script nonce="{{.}}">const token=location.hash.slice(1);if(/^[a-f0-9]{64}$/.test(token)){history.replaceState(null,'',location.pathname);const form=document.forms[0];form.elements.token.value=token;form.submit()}else{document.getElementById('message').textContent='Посилання неповне. Відкрийте його з повідомлення в Discord ще раз.'}</script></html>`))

var moderationTemplate = template.Must(template.New("moderation").Parse(`<!doctype html><html lang="uk"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Перевірка заявки · Ґрадієнт</title><style>body{font:16px system-ui;background:#101012;color:#eee;margin:0;padding:32px}main{max-width:780px;margin:auto}article,form{background:#19191d;border:1px solid #333;border-radius:16px;padding:24px;margin:20px 0}dt{color:#aaa;margin-top:18px}dd{margin:5px 0;white-space:pre-wrap;overflow-wrap:anywhere}button{padding:14px 22px;border:0;border-radius:8px;font:inherit;cursor:pointer}textarea{display:block;box-sizing:border-box;width:100%;padding:12px;background:#101012;color:#fff;border:1px solid #555;margin:12px 0}small{color:#aaa}</style><main><small>ҐРАДІЄНТ · ПРИВАТНА МОДЕРАЦІЯ</small><h1>{{.App.Name}}</h1><p>Заявка {{.ID}} · {{.Status}}</p><p role="status">{{.Message}}</p><article><dl><dt>Адреса</dt><dd>{{.App.Host}}:{{.App.Port}}</dd><dt>Опис</dt><dd>{{.App.Description}}</dd><dt>Версії та режими</dt><dd>{{.App.Versions}} · {{.App.Modes}}</dd><dt>Сайт</dt><dd>{{.App.Website}}</dd><dt>Спільнота</dt><dd>{{.App.Community}}</dd><dt>Правила</dt><dd>{{.App.Rules}}</dd><dt>Мова</dt><dd>{{.App.Language}}</dd><dt>Доступ</dt><dd>{{.App.Access}} · {{.App.AccessDetails}}</dd><dt>Представник</dt><dd>{{.App.Owner}} · {{.App.Role}} · {{.App.Channel}}: {{.App.Contact}}</dd><dt>Коментар</dt><dd>{{.App.Note}}</dd></dl></article>{{if .Pending}}{{if .Competing}}<p><strong>Увага: на цю адресу подано ще заявок: {{.Competing}}.</strong> Переконайтеся, що заявник справді представляє сервер. Після схвалення інші заявки буде відхилено автоматично.</p>{{end}}<p>Перевірте всі вимоги та адресу перед рішенням. Доступ до цього посилання дає право модерації — не пересилайте його. Схвалення додає адресу до моніторингу; доступність перевіряється окремим опитуванням.</p><form method="post"><input type="hidden" name="token" value="{{.Token}}"><input type="hidden" name="csrf" value="{{.Nonce}}"><label>Причина відмови або примітка<textarea name="reason" maxlength="1000" rows="4"></textarea></label><button name="decision" value="approve">Підтвердити додавання</button> <button name="decision" value="reject">Відхилити заявку</button></form>{{else}}<article><h2>Рішення вже ухвалено</h2><p>{{.Reason}}</p><a href="/">До каталогу</a></article>{{end}}</main></html>`))
