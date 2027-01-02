package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestAccountsConfiguration(t *testing.T) {
	const site = "https://monitoring.gradient-mc.com"
	if a, e := newAccounts(nil, nil, "", "", "", ""); a != nil || e != nil {
		t.Fatal("sign-in must be optional")
	}
	for _, c := range [][4]string{{"12345", "", "67890", site}, {"", "secret", "67890", site}, {"12345", "secret", "", site}, {"12345", "secret", "owner", site}, {"12345", "secret", "67890", "http://example.org"}, {"12345", "secret", "67890", site + "/path"}} {
		if _, e := newAccounts(nil, nil, c[0], c[1], c[2], c[3]); e == nil {
			t.Error("accepted", c)
		}
	}
	a, e := newAccounts(nil, nil, "12345", "secret", "67890, 11111", site)
	if e != nil || !a.admins["67890"] || !a.admins["11111"] || len(a.admins) != 2 {
		t.Fatal(a, e)
	}
	w := httptest.NewRecorder()
	NewAPI(nil).Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/me", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestProfileNormalization(t *testing.T) {
	p := Profile{Name: " Сервер ", Discord: "https://discord.gg/abc123", Telegram: "@gradientmc", Link: "https://example.org"}
	if e := p.normalize(); e != nil || p.Name != "Сервер" || p.Discord != "abc123" || p.Telegram != "gradientmc" {
		t.Fatal(p, e)
	}
	for _, p := range []Profile{{Name: "x"}, {Name: "a\nb"}, {Name: "ok", Link: "javascript:alert(1)"}, {Name: "ok", Youtube: "http://example.org"}, {Name: "ok", Discord: "https://evil.example/abc"}, {Name: "ok", Telegram: "a/b"}, {Name: "ok", Description: "\x00"}, {Name: "ok", Description: strings.Repeat("ї", 5001)}} {
		if p.normalize() == nil {
			t.Error("accepted", p)
		}
	}
}

// Called inside TestPostgresLifecycle's isolated schema with a fake Discord.
func testAccountsLifecycle(t *testing.T, store *Store) {
	const site = "https://monitoring.gradient-mc.com"
	ctx := context.Background()
	api := NewAPI(store)
	var err error
	if api.Admission, err = newAdmission(store, api, "", site); err != nil {
		t.Fatal(err)
	}
	if api.Accounts, err = newAccounts(store, api, "12345", "secret", "900001", site); err != nil {
		t.Fatal(err)
	}
	discordUser := ""
	api.Accounts.client = &http.Client{Transport: admissionTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"id":"` + discordUser + `","username":"user` + discordUser + `","global_name":null}`
		if strings.HasSuffix(r.URL.Path, "/token") {
			r.ParseForm()
			if id, secret, _ := r.BasicAuth(); id != "12345" || secret != "secret" || r.PostForm.Get("code") != "one-time" || r.PostForm.Get("redirect_uri") != site+"/api/auth/discord/callback" {
				t.Error("token request", r.PostForm)
			}
			body = `{"access_token":"access"}`
		} else if r.Header.Get("Authorization") != "Bearer access" {
			t.Error("profile request without the token")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	handler := api.Handler()
	call := func(method, path string, session *http.Cookie, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", site)
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	expect := func(w *httptest.ResponseRecorder, code int) *httptest.ResponseRecorder {
		t.Helper()
		if w.Code != code {
			t.Fatal("expected", code, "got", w.Code, w.Body.String())
		}
		return w
	}
	cookie := func(w *httptest.ResponseRecorder, name string) *http.Cookie {
		for _, c := range w.Result().Cookies() {
			if c.Name == name && c.Value != "" {
				return c
			}
		}
		return nil
	}
	signIn := func(id, next string) *http.Cookie {
		t.Helper()
		discordUser = id
		w := expect(call("GET", "/api/auth/discord?next="+next, nil, nil), 303)
		target, _ := url.Parse(w.Header().Get("Location"))
		if target.Host != "discord.com" || target.Query().Get("scope") != "identify" {
			t.Fatal(target)
		}
		state := cookie(w, "__Host-um_oauth")
		// A callback without the browser's own state is somebody else's sign-in.
		forged := expect(call("GET", "/api/auth/discord/callback?code=one-time&state="+randomKey(), state, nil), 303)
		if cookie(forged, "__Host-um_session") != nil || forged.Header().Get("Location") != "/account?login=expired" {
			t.Fatal("forged state accepted")
		}
		w = expect(call("GET", "/api/auth/discord/callback?code=one-time&state="+target.Query().Get("state"), state, nil), 303)
		session := cookie(w, "__Host-um_session")
		if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteLaxMode {
			t.Fatal("session cookie", session)
		}
		want := next
		if !strings.HasPrefix(next, "/a") {
			want = "/account"
		}
		if w.Header().Get("Location") != want {
			t.Fatal("redirect", w.Header().Get("Location"))
		}
		return &http.Cookie{Name: session.Name, Value: session.Value}
	}
	owner, stranger, admin := signIn("800001", "/account"), signIn("800002", "https://evil.example"), signIn("900001", "/admin")
	var leaked int
	store.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE token_hash=$1`, owner.Value).Scan(&leaked)
	if leaked != 0 {
		t.Fatal("session stored in clear text")
	}

	submit := func(app Application, session *http.Cookie) *httptest.ResponseRecorder {
		data, _ := json.Marshal(app)
		r := httptest.NewRequest("POST", "/api/applications", strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", site)
		r.Header.Set("Idempotency-Key", randomKey())
		if session != nil {
			r.AddCookie(session)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	app := applicationFixture()
	app.Host = "owned.example.net"
	expect(submit(app, nil), 401)
	var receipt struct{ ID string }
	json.Unmarshal(expect(submit(app, owner), 201).Body.Bytes(), &receipt)

	// Only administrators see applications and decide.
	for _, session := range []*http.Cookie{nil, owner} {
		code := 401
		if session != nil {
			code = 403
		}
		expect(call("GET", "/api/admin/applications", session, nil), code)
		expect(call("GET", "/api/admin/servers", session, nil), code)
		expect(call("POST", "/api/admin/applications/"+receipt.ID, session, map[string]string{"decision": "approve", "reason": ""}), code)
	}
	if w := expect(call("GET", "/api/admin/applications", admin, nil), 200); !strings.Contains(w.Body.String(), app.Contact) || !strings.Contains(w.Body.String(), "@user800001") {
		t.Fatal(w.Body.String())
	}
	crossSite := httptest.NewRequest("POST", "/api/admin/applications/"+receipt.ID, strings.NewReader(`{"decision":"approve","reason":""}`))
	crossSite.Header.Set("Content-Type", "application/json")
	crossSite.Header.Set("Origin", "https://evil.example")
	crossSite.AddCookie(admin)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, crossSite)
	expect(w, 403)
	expect(call("POST", "/api/admin/applications/"+receipt.ID, admin, map[string]string{"decision": "reject", "reason": ""}), 400)
	expect(call("POST", "/api/admin/applications/missing", admin, map[string]string{"decision": "approve", "reason": ""}), 404)
	expect(call("POST", "/api/admin/applications/"+receipt.ID, admin, map[string]string{"decision": "approve", "reason": ""}), 200)
	expect(call("POST", "/api/admin/applications/"+receipt.ID, admin, map[string]string{"decision": "reject", "reason": "Передумали"}), 409)
	var token, decidedBy string
	store.pool.QueryRow(ctx, `SELECT token,decided_by FROM applications WHERE id=$1`, receipt.ID).Scan(&token, &decidedBy)
	if !strings.HasPrefix(token, "sha256:") || decidedBy != "900001" {
		t.Fatal("decision record", token, decidedBy)
	}

	var mine struct {
		Servers      []managedServer
		Applications []map[string]any
	}
	json.Unmarshal(expect(call("GET", "/api/me/servers", owner, nil), 200).Body.Bytes(), &mine)
	if len(mine.Servers) != 1 || mine.Servers[0].IP != app.Host || len(mine.Applications) != 1 || mine.Applications[0]["status"] != "approved" {
		t.Fatal(mine)
	}
	server := mine.Servers[0]
	path := "/api/me/servers/" + strconv.Itoa(server.ID)
	profile := Profile{Name: "Нова назва", Description: "**Опис**", Telegram: "@gradientmc"}
	expect(call("PUT", path, stranger, profile), 404)
	expect(call("PUT", path, nil, profile), 401)
	expect(call("PUT", path, owner, map[string]string{"name": "Нова назва", "ip": "other.example.net"}), 400)
	expect(call("PUT", path, owner, profile), 200)
	if all, _ := store.Servers(ctx, server.ID); len(all) != 1 || all[0].Name != "Нова назва" || *all[0].Telegram != "gradientmc" || all[0].IP != app.Host {
		t.Fatal(all)
	}

	// The owner's channel is saved only after Discord accepts a message; the secret never returns.
	const hook = "https://discord.com/api/webhooks/123456789012345678/abcdefghijklmnopqrstuvwxyz"
	discordSignIn, answer, posted := api.Accounts.client, 404, 0
	api.Accounts.client = &http.Client{Transport: admissionTransport(func(r *http.Request) (*http.Response, error) {
		posted++
		if r.URL.Scheme+"://"+r.URL.Host+r.URL.Path != hook {
			t.Error("posted to", r.URL.Host)
		}
		return &http.Response{StatusCode: answer, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"id":"m"}`))}, nil
	})}
	alertsState := func(want string) {
		t.Helper()
		if body := expect(call("GET", "/api/me/servers", owner, nil), 200).Body.String(); !strings.Contains(body, want) || strings.Contains(body, "webhooks") {
			t.Fatal(body)
		}
	}
	expect(call("PUT", "/api/me/alerts", nil, map[string]string{"webhook": hook}), 401)
	expect(call("PUT", "/api/me/alerts", owner, map[string]string{"webhook": "https://evil.example/api/webhooks/123456789012345678/abcdefghijklmnopqrstuvwxyz"}), 400)
	if posted != 0 {
		t.Fatal("request sent for a refused webhook")
	}
	expect(call("PUT", "/api/me/alerts", owner, map[string]string{"webhook": hook}), 400)
	answer = 500
	expect(call("PUT", "/api/me/alerts", owner, map[string]string{"webhook": hook}), 503)
	alertsState(`"alerts":{"enabled":false,"rejected":false}`)
	answer = 200
	expect(call("PUT", "/api/me/alerts", owner, map[string]string{"webhook": strings.Replace(hook, "discord.com", "ptb.discord.com", 1)}), 200)
	alertsState(`"alerts":{"enabled":true,"rejected":false}`)
	expect(call("DELETE", "/api/me/alerts", owner, nil), 200)
	alertsState(`"alerts":{"enabled":false,"rejected":false}`)
	api.Accounts.client = discordSignIn

	// The administrator moves, hands over, hides and only then deletes the server.
	adminPath := "/api/admin/servers/" + strconv.Itoa(server.ID)
	edit := map[string]any{"name": "Назва", "description": "", "link": "", "telegram": "", "discord": "", "youtube": "", "ip": "127.0.0.1", "port": "25565", "hidden": false, "ownerID": "800002"}
	expect(call("PUT", adminPath, admin, edit), 400)
	edit["ip"] = "moved.example.net"
	expect(call("PUT", adminPath, owner, edit), 403)
	expect(call("PUT", adminPath, admin, edit), 200)
	expect(call("PUT", path, owner, profile), 404)
	expect(call("PUT", path, stranger, profile), 200)
	expect(call("DELETE", adminPath, admin, nil), 409)
	edit["hidden"] = true
	expect(call("PUT", adminPath, admin, edit), 200)
	expect(call("GET", "/api/servers/"+strconv.Itoa(server.ID), nil, nil), 404)
	expect(call("GET", "/api/graph/"+strconv.Itoa(server.ID), nil, nil), 404)
	expect(call("DELETE", adminPath, owner, nil), 403)
	expect(call("DELETE", adminPath, admin, nil), 200)

	// A main administrator adds another one, who cannot pass the rights on.
	const admins = "/api/admin/admins/"
	expect(call("PUT", admins+"800002", owner, nil), 403)
	expect(call("PUT", admins+"someone", admin, nil), 400)
	expect(call("PUT", admins+"800002", admin, nil), 200)
	expect(call("PUT", admins+"800002", admin, nil), 409)
	expect(call("PUT", admins+"900001", admin, nil), 409)
	if w := expect(call("GET", "/api/admin/admins", stranger, nil), 200); !strings.Contains(w.Body.String(), `"id":"900001","username":"user900001","name":"user900001","main":true`) || !strings.Contains(w.Body.String(), `"addedBy":"@user900001"`) {
		t.Fatal(w.Body.String())
	}
	expect(call("PUT", admins+"800001", stranger, nil), 403)
	expect(call("DELETE", admins+"800002", stranger, nil), 403)
	expect(call("DELETE", admins+"900001", admin, nil), 409)
	expect(call("DELETE", admins+"800002", admin, nil), 200)
	expect(call("GET", "/api/admin/servers", stranger, nil), 403)

	// Signing out ends the session on the server, and an expired one is refused.
	expect(call("POST", "/api/auth/logout", owner, nil), 200)
	expect(call("GET", "/api/me/servers", owner, nil), 401)
	store.pool.Exec(ctx, `UPDATE sessions SET expires_at=now()-interval '1 second'`)
	expect(call("GET", "/api/me/servers", stranger, nil), 401)
	store.pool.Exec(ctx, `DELETE FROM applications`)
	store.pool.Exec(ctx, `DELETE FROM application_limits`)
	store.pool.Exec(ctx, `DELETE FROM servers`)
}
