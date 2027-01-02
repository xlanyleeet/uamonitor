package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const sessionTTL = 30 * 24 * time.Hour

var discordID = regexp.MustCompile(`^[0-9]{5,20}$`)

// Accounts is the Discord sign-in, the owner's cabinet and the admin panel.
type Accounts struct {
	store                  *Store
	api                    *API
	clientID, clientSecret string
	publicURL              string
	admins                 map[string]bool
	client                 *http.Client
}

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Admin    bool   `json:"admin"`
	// Listed in UM_ADMIN_DISCORD_IDS: may manage other administrators.
	MainAdmin bool `json:"mainAdmin"`
}

// newAccounts returns nil when sign-in is not configured.
func newAccounts(store *Store, api *API, clientID, clientSecret, admins, publicURL string) (*Accounts, error) {
	if clientID == "" && clientSecret == "" {
		return nil, nil
	}
	if !discordID.MatchString(clientID) || clientSecret == "" {
		return nil, errors.New("set both UM_DISCORD_CLIENT_ID and UM_DISCORD_CLIENT_SECRET, or neither")
	}
	a := &Accounts{store: store, api: api, clientID: clientID, clientSecret: clientSecret, publicURL: strings.TrimRight(publicURL, "/"), admins: map[string]bool{},
		client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, id := range strings.FieldsFunc(admins, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if !discordID.MatchString(id) {
			return nil, errors.New("UM_ADMIN_DISCORD_IDS must be a comma-separated list of numeric Discord user IDs")
		}
		a.admins[id] = true
	}
	if len(a.admins) == 0 {
		return nil, errors.New("UM_ADMIN_DISCORD_IDS is required with Discord sign-in")
	}
	u, err := url.Parse(a.publicURL)
	local := err == nil && u.Scheme == "http" && oneOf(u.Hostname(), "127.0.0.1", "localhost")
	if err != nil || u.Scheme != "https" && !local || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("UM_PUBLIC_URL must be a public HTTPS origin without a path")
	}
	return a, nil
}

func (a *Accounts) secure() bool { return strings.HasPrefix(a.publicURL, "https://") }

// The __Host- prefix stops a sibling subdomain from planting its own session cookie.
func (a *Accounts) cookieName(name string) string {
	if a.secure() {
		return "__Host-" + name
	}
	return name
}

func (a *Accounts) setCookie(w http.ResponseWriter, name, value string, age time.Duration) {
	seconds := int(age.Seconds())
	if value == "" {
		seconds = -1
	}
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(name), Value: value, Path: "/", MaxAge: seconds, HttpOnly: true, Secure: a.secure(), SameSite: http.SameSiteLaxMode})
}

func (a *Accounts) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/discord", a.login)
	mux.HandleFunc("GET /api/auth/discord/callback", a.callback)
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("GET /api/me/servers", a.signedIn(a.mine))
	mux.HandleFunc("PUT /api/me/servers/{id}", a.signedIn(a.updateMine))
	mux.HandleFunc("PUT /api/me/alerts", a.signedIn(a.setAlerts))
	mux.HandleFunc("DELETE /api/me/alerts", a.signedIn(a.removeAlerts))
	mux.HandleFunc("GET /api/admin/applications", a.adminOnly(a.applications))
	mux.HandleFunc("POST /api/admin/applications/{id}", a.adminOnly(a.decide))
	mux.HandleFunc("GET /api/admin/servers", a.adminOnly(a.servers))
	mux.HandleFunc("PUT /api/admin/servers/{id}", a.adminOnly(a.updateServer))
	mux.HandleFunc("DELETE /api/admin/servers/{id}", a.adminOnly(a.deleteServer))
	mux.HandleFunc("GET /api/admin/admins", a.adminOnly(a.listAdmins))
	mux.HandleFunc("PUT /api/admin/admins/{id}", a.mainAdminOnly(a.addAdmin))
	mux.HandleFunc("DELETE /api/admin/admins/{id}", a.mainAdminOnly(a.removeAdmin))
}

// me works without configured sign-in too, so the page knows whether to offer it.
func (a *Accounts) me(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a == nil {
		writeJSON(w, 200, map[string]any{"enabled": false, "user": nil})
		return
	}
	user, err := a.current(r)
	if err != nil {
		apiError(w, 503, "Сховище тимчасово недоступне.")
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "user": user})
}

// current returns nil without an error for a visitor who is not signed in.
func (a *Accounts) current(r *http.Request) (*User, error) {
	cookie, err := r.Cookie(a.cookieName("um_session"))
	if err != nil || len(cookie.Value) != 64 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var user User
	err = a.store.pool.QueryRow(ctx, `SELECT u.discord_id,u.username,u.display_name,EXISTS(SELECT 1 FROM admins a WHERE a.discord_id=u.discord_id) FROM sessions s JOIN users u USING (discord_id) WHERE s.token_hash=$1 AND s.expires_at>now()`, secretHash(cookie.Value)).Scan(&user.ID, &user.Username, &user.Name, &user.Admin)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		slog.Error("session query", "error", err)
		return nil, err
	}
	user.MainAdmin = a.admins[user.ID]
	user.Admin = user.Admin || user.MainAdmin
	return &user, nil
}

func (a *Accounts) signedIn(next func(http.ResponseWriter, *http.Request, *User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Together with SameSite=Lax this keeps other sites from acting for the user.
		if r.Method != "GET" && r.Header.Get("Origin") != a.publicURL {
			apiError(w, 403, "Виконайте дію зі сторінки моніторингу.")
			return
		}
		user, err := a.current(r)
		if err != nil {
			apiError(w, 503, "Сховище тимчасово недоступне.")
			return
		}
		if user == nil {
			apiError(w, 401, "Увійдіть через Discord.")
			return
		}
		next(w, r, user)
	}
}

func (a *Accounts) adminOnly(next func(http.ResponseWriter, *http.Request, *User)) http.HandlerFunc {
	return a.signedIn(func(w http.ResponseWriter, r *http.Request, user *User) {
		if !user.Admin {
			apiError(w, 403, "Розділ доступний лише адміністраторам.")
			return
		}
		next(w, r, user)
	})
}

// Only main administrators change the list, so an added one cannot pass the rights on.
func (a *Accounts) mainAdminOnly(next func(http.ResponseWriter, *http.Request, *User)) http.HandlerFunc {
	return a.adminOnly(func(w http.ResponseWriter, r *http.Request, user *User) {
		if !user.MainAdmin {
			apiError(w, 403, "Змінювати список можуть лише головні адміністратори.")
			return
		}
		next(w, r, user)
	})
}

func (a *Accounts) redirectURI() string { return a.publicURL + "/api/auth/discord/callback" }

func (a *Accounts) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	next := r.URL.Query().Get("next")
	if !oneOf(next, "/account", "/add-server", "/admin") {
		next = "/account"
	}
	state := randomKey()
	a.setCookie(w, "um_oauth", state+"."+next, 10*time.Minute)
	query := url.Values{"client_id": {a.clientID}, "response_type": {"code"}, "scope": {"identify"}, "redirect_uri": {a.redirectURI()}, "state": {state}}
	http.Redirect(w, r, "https://discord.com/oauth2/authorize?"+query.Encode(), http.StatusSeeOther)
}

func (a *Accounts) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	a.setCookie(w, "um_oauth", "", 0)
	fail := func(reason string) { http.Redirect(w, r, "/account?login="+reason, http.StatusSeeOther) }
	state, next := "", ""
	if cookie, err := r.Cookie(a.cookieName("um_oauth")); err == nil {
		state, next, _ = strings.Cut(cookie.Value, ".")
	}
	if len(state) != 64 || !secretMatches(secretHash(state), r.URL.Query().Get("state")) || !oneOf(next, "/account", "/add-server", "/admin") {
		fail("expired")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || len(code) > 512 {
		fail("cancelled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	user, err := a.identify(ctx, code)
	if err != nil {
		slog.Warn("Discord sign-in failed", "error", err)
		fail("failed")
		return
	}
	token := randomKey()
	if err = a.startSession(ctx, user, token); err != nil {
		slog.Error("session persistence failed", "error", err)
		fail("failed")
		return
	}
	a.setCookie(w, "um_session", token, sessionTTL)
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// identify exchanges the one-time code. The Discord access token is used once and never stored.
func (a *Accounts) identify(ctx context.Context, code string) (*User, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {a.redirectURI()}}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://discord.com/api/v10/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(a.clientID, a.clientSecret)
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err = a.discord(req, &token); err != nil {
		return nil, err
	}
	if token.AccessToken == "" {
		return nil, errors.New("Discord returned no access token")
	}
	if req, err = http.NewRequestWithContext(ctx, "GET", "https://discord.com/api/v10/users/@me", nil); err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var profile struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		GlobalName string `json:"global_name"`
	}
	if err = a.discord(req, &profile); err != nil {
		return nil, err
	}
	if !discordID.MatchString(profile.ID) || profile.Username == "" {
		return nil, errors.New("Discord returned an invalid profile")
	}
	user := &User{ID: profile.ID, Username: cleanText(profile.Username), Name: cleanText(profile.GlobalName)}
	if user.Name == "" {
		user.Name = user.Username
	}
	return user, nil
}

func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

func (a *Accounts) discord(req *http.Request, out any) error {
	resp, err := a.client.Do(req)
	if err != nil {
		return errors.New("Discord is unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("Discord answered " + strconv.Itoa(resp.StatusCode))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out)
}

func (a *Accounts) startSession(ctx context.Context, user *User, token string) error {
	tx, err := a.store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `INSERT INTO users(discord_id,username,display_name) VALUES($1,$2,$3) ON CONFLICT(discord_id) DO UPDATE SET username=EXCLUDED.username,display_name=EXCLUDED.display_name,last_login=now()`, user.ID, user.Username, user.Name); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at<now()`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO sessions(token_hash,discord_id,expires_at) VALUES($1,$2,now()+make_interval(secs => $3))`, secretHash(token), user.ID, sessionTTL.Seconds()); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (a *Accounts) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Origin") != a.publicURL {
		apiError(w, 403, "Виконайте дію зі сторінки моніторингу.")
		return
	}
	if cookie, err := r.Cookie(a.cookieName("um_session")); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if _, err = a.store.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, secretHash(cookie.Value)); err != nil {
			apiError(w, 503, "Не вдалося вийти. Повторіть спробу.")
			return
		}
	}
	a.setCookie(w, "um_session", "", 0)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// Profile is what an owner may change. The address stays with administrators:
// otherwise an approved server could be swapped for another one.
type Profile struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Link        string `json:"link"`
	Telegram    string `json:"telegram"`
	Discord     string `json:"discord"`
	Youtube     string `json:"youtube"`
}

var inviteCode = regexp.MustCompile(`^[A-Za-z0-9-]{2,64}$`)
var telegramUser = regexp.MustCompile(`^[A-Za-z0-9_]{4,32}$`)

func (p *Profile) normalize() error {
	for _, field := range []*string{&p.Name, &p.Description, &p.Link, &p.Telegram, &p.Discord, &p.Youtube} {
		*field = strings.TrimSpace(*field)
		if !utf8.ValidString(*field) || strings.ContainsFunc(*field, func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\n\r\t", r) }) {
			return errors.New("Приберіть недопустимі символи.")
		}
	}
	if n := utf8.RuneCountInString(p.Name); n < 2 || n > 100 || strings.ContainsAny(p.Name, "\n\r\t") {
		return errors.New("Назва має містити від 2 до 100 символів.")
	}
	if utf8.RuneCountInString(p.Description) > 5000 {
		return errors.New("Опис має містити не більше 5000 символів.")
	}
	for _, value := range []string{p.Link, p.Youtube} {
		if value != "" && !applicationURL(value) {
			return errors.New("Посилання на сайт і YouTube мають починатися з https://.")
		}
	}
	// Stored as a code or a username; people paste whole links.
	if m := discordInvite.FindStringSubmatch(p.Discord); m != nil {
		p.Discord = m[1]
	}
	if p.Discord != "" && !inviteCode.MatchString(p.Discord) {
		return errors.New("Вкажіть запрошення Discord, наприклад https://discord.gg/abc123.")
	}
	if m := telegramName.FindStringSubmatch(p.Telegram); m != nil {
		p.Telegram = m[1]
	}
	p.Telegram = strings.TrimPrefix(p.Telegram, "@")
	if p.Telegram != "" && !telegramUser.MatchString(p.Telegram) {
		return errors.New("Вкажіть Telegram як @назва або https://t.me/назва.")
	}
	return nil
}

type managedServer struct {
	ID int `json:"id"`
	Profile
	IP        string  `json:"ip"`
	Port      string  `json:"port"`
	Hidden    bool    `json:"hidden"`
	HasIcon   bool    `json:"hasIcon"`
	OwnerID   string  `json:"ownerID"`
	OwnerName string  `json:"ownerName"`
	Status    *Status `json:"status"`
}

// managed lists servers of one owner, or every server for an empty owner.
func (a *Accounts) managed(ctx context.Context, owner string) ([]managedServer, error) {
	rows, err := a.store.pool.Query(ctx, `SELECT s.id,s.name,COALESCE(s.description,''),COALESCE(s.link,''),COALESCE(s.telegram,''),COALESCE(s.discord,''),COALESCE(s.youtube,''),
 s.ip,s.port::text,s.hidden,COALESCE(s.icon,'')<>'',COALESCE(s.owner_id,''),COALESCE(u.display_name,''),t.date,t.is_online,t.online_count,t.max_online,t.version
 FROM servers s LEFT JOIN users u ON u.discord_id=s.owner_id LEFT JOIN LATERAL (
  SELECT date,is_online,online_count,max_online,version FROM statuses WHERE server_id=s.id ORDER BY date DESC,id DESC LIMIT 1
 ) t ON true WHERE $1='' OR s.owner_id=$1 ORDER BY s.name,s.id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []managedServer{}
	for rows.Next() {
		var s managedServer
		var date *time.Time
		var online *bool
		var count, limit *int
		var version *string
		if err = rows.Scan(&s.ID, &s.Name, &s.Description, &s.Link, &s.Telegram, &s.Discord, &s.Youtube, &s.IP, &s.Port, &s.Hidden, &s.HasIcon, &s.OwnerID, &s.OwnerName, &date, &online, &count, &limit, &version); err != nil {
			return nil, err
		}
		if date != nil {
			s.Status = &Status{*date, *online, count, limit, version, a.store.staleAfterSeconds()}
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func storageError(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "error", err)
	apiError(w, 503, "Сховище тимчасово недоступне.")
}

func (a *Accounts) mine(w http.ResponseWriter, r *http.Request, user *User) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	servers, err := a.managed(ctx, user.ID)
	if err != nil {
		storageError(w, "own servers query", err)
		return
	}
	type application struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		Host      string    `json:"host"`
		Port      int       `json:"port"`
		Status    string    `json:"status"`
		Reason    string    `json:"reason"`
		ServerID  *int      `json:"serverID"`
		CreatedAt time.Time `json:"createdAt"`
	}
	rows, err := a.store.pool.Query(ctx, `SELECT id,COALESCE(payload->>'name',''),host,port,status,reason,server_id,created_at FROM applications WHERE owner_id=$1 ORDER BY created_at DESC LIMIT 50`, user.ID)
	if err != nil {
		storageError(w, "own applications query", err)
		return
	}
	applications, err := pgx.CollectRows(rows, pgx.RowToStructByPos[application])
	if err != nil {
		storageError(w, "own applications query", err)
		return
	}
	// The webhook itself is a secret, so the page learns only whether there is one.
	var alerts struct {
		Enabled  bool `json:"enabled"`
		Rejected bool `json:"rejected"`
	}
	if err = a.store.pool.QueryRow(ctx, `SELECT alert_webhook IS NOT NULL,alert_rejected FROM users WHERE discord_id=$1`, user.ID).Scan(&alerts.Enabled, &alerts.Rejected); err != nil {
		storageError(w, "own alerts query", err)
		return
	}
	writeJSON(w, 200, map[string]any{"servers": servers, "applications": applications, "alerts": alerts})
}

// setAlerts saves the owner's webhook only after Discord accepts a test message.
func (a *Accounts) setAlerts(w http.ResponseWriter, r *http.Request, user *User) {
	var body struct {
		Webhook string `json:"webhook"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	webhook, ok := normalizeWebhook(body.Webhook)
	if !ok {
		apiError(w, 400, "Вставте повне посилання на webhook: https://discord.com/api/webhooks/…")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	delivered, code, _ := postWebhook(ctx, a.client, webhook, alertMessage([]any{map[string]any{
		"title": "✅ Сповіщення підключено", "url": a.publicURL + "/account", "color": 0x30A46C,
		"description": "Сюди надходитимуть повідомлення, коли ваші сервери з каталогу перестають відповідати й коли відновлюються."}}))
	if code == 401 || code == 404 {
		apiError(w, 400, "Discord не знає такого webhook. Скопіюйте посилання ще раз.")
		return
	}
	if !delivered {
		slog.Warn("owner alert test failed", "discordId", user.ID, "status", code)
		apiError(w, 503, "Discord не прийняв тестове повідомлення. Спробуйте за хвилину.")
		return
	}
	if _, err := a.store.pool.Exec(ctx, `UPDATE users SET alert_webhook=$2,alert_webhook_at=now(),alert_rejected=false WHERE discord_id=$1`, user.ID, webhook); err != nil {
		storageError(w, "owner alerts update", err)
		return
	}
	slog.Info("owner alerts enabled", "discordId", user.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (a *Accounts) removeAlerts(w http.ResponseWriter, r *http.Request, user *User) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if _, err := a.store.pool.Exec(ctx, `UPDATE users SET alert_webhook=NULL,alert_webhook_at=NULL,alert_rejected=false WHERE discord_id=$1`, user.ID); err != nil {
		storageError(w, "owner alerts removal", err)
		return
	}
	slog.Info("owner alerts disabled", "discordId", user.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func readJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		apiError(w, 415, "Потрібен JSON.")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	var extra any
	if d.Decode(out) != nil || d.Decode(&extra) != io.EOF {
		apiError(w, 400, "Некоректний запит.")
		return false
	}
	return true
}

func (a *Accounts) updateMine(w http.ResponseWriter, r *http.Request, user *User) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		apiError(w, 400, "Некоректний номер сервера.")
		return
	}
	var p Profile
	if !readJSON(w, r, &p) {
		return
	}
	if err := p.normalize(); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tag, err := a.store.pool.Exec(ctx, `UPDATE servers SET name=$3,description=NULLIF($4,''),link=NULLIF($5,''),telegram=NULLIF($6,''),discord=NULLIF($7,''),youtube=NULLIF($8,'') WHERE id=$1 AND owner_id=$2`, id, user.ID, p.Name, p.Description, p.Link, p.Telegram, p.Discord, p.Youtube)
	a.finish(w, tag, err, "owner updated a server", id, user)
}

// finish reports one changed server and drops the cached catalog.
func (a *Accounts) finish(w http.ResponseWriter, tag pgconn.CommandTag, err error, action string, id int, user *User) {
	var conflict *pgconn.PgError
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		apiError(w, 409, "Сервер із цією адресою вже є в каталозі.")
		return
	}
	if err != nil {
		storageError(w, action, err)
		return
	}
	if tag.RowsAffected() == 0 {
		apiError(w, 404, "Сервер не знайдено.")
		return
	}
	slog.Info(action, "serverId", id, "discordId", user.ID)
	a.api.Invalidate()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (a *Accounts) servers(w http.ResponseWriter, r *http.Request, _ *User) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	servers, err := a.managed(ctx, "")
	if err != nil {
		storageError(w, "admin servers query", err)
		return
	}
	writeJSON(w, 200, map[string]any{"servers": servers})
}

func (a *Accounts) updateServer(w http.ResponseWriter, r *http.Request, user *User) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		apiError(w, 400, "Некоректний номер сервера.")
		return
	}
	var s struct {
		Profile
		IP      string `json:"ip"`
		Port    string `json:"port"`
		Hidden  bool   `json:"hidden"`
		OwnerID string `json:"ownerID"`
	}
	if !readJSON(w, r, &s) {
		return
	}
	err := s.normalize()
	if err == nil {
		s.IP, s.Port, err = publicTarget(s.IP, s.Port)
	}
	if err == nil && s.OwnerID != "" && !discordID.MatchString(s.OwnerID) {
		err = errors.New("Discord ID власника складається лише з цифр.")
	}
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	port, _ := strconv.Atoi(s.Port)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tag, err := a.store.pool.Exec(ctx, `UPDATE servers SET name=$2,description=NULLIF($3,''),link=NULLIF($4,''),telegram=NULLIF($5,''),discord=NULLIF($6,''),youtube=NULLIF($7,''),ip=$8,port=$9,hidden=$10,owner_id=NULLIF($11,'') WHERE id=$1`, id, s.Name, s.Description, s.Link, s.Telegram, s.Discord, s.Youtube, s.IP, port, s.Hidden, s.OwnerID)
	a.finish(w, tag, err, "admin updated a server", id, user)
}

// Deleting erases the history too, so only an already hidden server can be deleted.
func (a *Accounts) deleteServer(w http.ResponseWriter, r *http.Request, user *User) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		apiError(w, 400, "Некоректний номер сервера.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tag, err := a.store.pool.Exec(ctx, `DELETE FROM servers WHERE id=$1 AND hidden`, id)
	if err == nil && tag.RowsAffected() == 0 {
		apiError(w, 409, "Спершу приховайте сервер.")
		return
	}
	a.finish(w, tag, err, "admin deleted a server", id, user)
}

func (a *Accounts) applications(w http.ResponseWriter, r *http.Request, _ *User) {
	type application struct {
		ID        string          `json:"id"`
		Payload   json.RawMessage `json:"payload"`
		Status    string          `json:"status"`
		Reason    string          `json:"reason"`
		ServerID  *int            `json:"serverID"`
		CreatedAt time.Time       `json:"createdAt"`
		DecidedAt *time.Time      `json:"decidedAt"`
		Applicant string          `json:"applicant"`
		DecidedBy string          `json:"decidedBy"`
		Competing int             `json:"competing"`
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	// Everything that waits, then the latest decisions.
	rows, err := a.store.pool.Query(ctx, `SELECT a.id,a.payload,a.status,a.reason,a.server_id,a.created_at,a.decided_at,
 COALESCE('@'||o.username,a.owner_id,''),COALESCE('@'||d.username,a.decided_by,''),
 CASE WHEN a.status='pending' THEN (SELECT count(*) FROM applications c WHERE c.status='pending' AND lower(c.host)=lower(a.host) AND c.port=a.port AND c.id<>a.id) ELSE 0 END
 FROM applications a LEFT JOIN users o ON o.discord_id=a.owner_id LEFT JOIN users d ON d.discord_id=a.decided_by
 WHERE a.status='pending' OR a.id IN (SELECT id FROM applications WHERE status<>'pending' ORDER BY decided_at DESC NULLS LAST LIMIT 30)
 ORDER BY a.status<>'pending', CASE WHEN a.status='pending' THEN a.created_at END, a.decided_at DESC`)
	if err != nil {
		storageError(w, "admin applications query", err)
		return
	}
	applications, err := pgx.CollectRows(rows, pgx.RowToStructByPos[application])
	if err != nil {
		storageError(w, "admin applications query", err)
		return
	}
	writeJSON(w, 200, map[string]any{"applications": applications})
}

func (a *Accounts) decide(w http.ResponseWriter, r *http.Request, user *User) {
	var body struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Reason = strings.TrimSpace(body.Reason)
	if !validDecision(body.Decision, body.Reason) {
		apiError(w, 400, invalidDecision)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	status, already, err := a.api.Admission.decide(ctx, r.PathValue("id"), body.Decision, body.Reason, user.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		apiError(w, 404, "Заявку не знайдено.")
	case errors.Is(err, errDecisionConflict):
		apiError(w, 409, "Сервер із цією адресою вже є в каталозі.")
	case err != nil:
		storageError(w, "admin decision", err)
	case already:
		apiError(w, 409, "Рішення за цією заявкою вже ухвалено.")
	default:
		slog.Info("application decided", "application", r.PathValue("id"), "status", status, "discordId", user.ID)
		writeJSON(w, 200, map[string]string{"status": status})
	}
}

func (a *Accounts) listAdmins(w http.ResponseWriter, r *http.Request, _ *User) {
	type admin struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Name     string `json:"name"`
		Main     bool   `json:"main"`
		AddedBy  string `json:"addedBy"`
	}
	main := make([]string, 0, len(a.admins))
	for id := range a.admins {
		main = append(main, id)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := a.store.pool.Query(ctx, `SELECT i.id,COALESCE(u.username,''),COALESCE(u.display_name,''),i.id=ANY($1),COALESCE('@'||b.username,s.added_by,'')
 FROM (SELECT unnest($1::text[]) AS id UNION SELECT discord_id FROM admins) i
 LEFT JOIN admins s ON s.discord_id=i.id LEFT JOIN users u ON u.discord_id=i.id LEFT JOIN users b ON b.discord_id=s.added_by
 ORDER BY 4 DESC,s.added_at,i.id`, main)
	if err != nil {
		storageError(w, "admins query", err)
		return
	}
	admins, err := pgx.CollectRows(rows, pgx.RowToStructByPos[admin])
	if err != nil {
		storageError(w, "admins query", err)
		return
	}
	writeJSON(w, 200, map[string]any{"admins": admins})
}

func (a *Accounts) addAdmin(w http.ResponseWriter, r *http.Request, user *User) {
	id := r.PathValue("id")
	if !discordID.MatchString(id) {
		apiError(w, 400, "Discord ID складається лише з цифр.")
		return
	}
	if a.admins[id] {
		apiError(w, 409, "Ця людина вже є головним адміністратором.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tag, err := a.store.pool.Exec(ctx, `INSERT INTO admins(discord_id,added_by) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, user.ID)
	if err != nil {
		storageError(w, "admin insert", err)
		return
	}
	if tag.RowsAffected() == 0 {
		apiError(w, 409, "Ця людина вже є адміністратором.")
		return
	}
	slog.Info("admin added", "adminId", id, "discordId", user.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (a *Accounts) removeAdmin(w http.ResponseWriter, r *http.Request, user *User) {
	id := r.PathValue("id")
	if a.admins[id] {
		apiError(w, 409, "Головного адміністратора можна прибрати лише в налаштуваннях сервера.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tag, err := a.store.pool.Exec(ctx, `DELETE FROM admins WHERE discord_id=$1`, id)
	if err != nil {
		storageError(w, "admin delete", err)
		return
	}
	if tag.RowsAffected() == 0 {
		apiError(w, 404, "Адміністратора не знайдено.")
		return
	}
	slog.Info("admin removed", "adminId", id, "discordId", user.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
