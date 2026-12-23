package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientKeyAndVisitorEviction(t *testing.T) {
	if clientKey("[2001:db8:1:2::1]:5") != clientKey("2001:db8:1:2:ffff::9") {
		t.Fatal("one /64 counted as several clients")
	}
	if clientKey("[::ffff:8.8.8.8]:5") != "8.8.8.8" || clientKey("8.8.8.8:1") == clientKey("8.8.4.4:1") {
		t.Fatal("IPv4 clients")
	}
	a := NewAPI(nil)
	for i := 0; i < maxVisitors+50; i++ {
		if !a.allowed(fmt.Sprintf("10.%d.%d.%d:1", i>>16, i>>8&255, i&255)) {
			t.Fatal("new client refused because the table is full", i)
		}
	}
	if len(a.visitors) > maxVisitors {
		t.Fatal("unbounded visitors", len(a.visitors))
	}
}

func TestVersionControlCharactersRemoved(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	go func() {
		defer server.Close()
		// Handshake and status request arrive as one packet.
		server.Read(make([]byte, 512))
		reply := `{"version":{"name":"Paper\u0000 1.21"},"players":{"online":1,"max":2}}`
		body := append(appendVarInt([]byte{0}, len(reply)), reply...)
		server.Write(append(appendVarInt(nil, len(body)), body...))
	}()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	result, err := queryStatus(client, "example.org", 25565)
	if err != nil || result.Version != "Paper 1.21" {
		t.Fatalf("%q %v", result.Version, err)
	}
	a := applicationFixture()
	a.Description += "\x00"
	if a.validate() == nil {
		t.Fatal("NUL accepted in an application")
	}
}

func TestIconEndpoint(t *testing.T) {
	handler := NewAPI(&fakeRepo{}).Handler()
	for path, code := range map[string]int{"/icons/1?v=abc": 200, "/icons/2": 404, "/icons/x": 400} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code {
			t.Fatal(path, w.Code)
		}
		if code == 200 && (w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Body.Len() != 8) {
			t.Fatal(w.Header(), w.Body.Len())
		}
	}
}

func TestPublicLinks(t *testing.T) {
	for _, tc := range []struct{ website, community, link, discord, telegram string }{
		{"https://a.example", "https://discord.gg/abc", "https://a.example", "abc", ""},
		{"", "https://discord.com/invite/abc", "", "abc", ""},
		{"", "https://t.me/gradientmc", "", "", "gradientmc"},
		{"", "https://t.me/+private", "https://t.me/+private", "", ""},
		{"", "https://forum.example", "https://forum.example", "", ""},
	} {
		link, discord, telegram := (&Application{Website: tc.website, Community: tc.community}).publicLinks()
		if link != tc.link || discord != tc.discord || telegram != tc.telegram {
			t.Error(tc, link, discord, telegram)
		}
	}
}

func TestSecrets(t *testing.T) {
	key := randomKey()
	if !secretMatches(secretHash(key), key) || !secretMatches(key, key) {
		t.Fatal("valid key refused")
	}
	if secretMatches(secretHash(key), secretHash(key)) || secretMatches(key, "") || secretMatches("", "") || secretMatches(key, randomKey()) {
		t.Fatal("invalid key accepted")
	}
}

func TestTurnstile(t *testing.T) {
	a := &Admission{}
	if a.configureTurnstile("site", "") == nil {
		t.Fatal("half of the configuration accepted")
	}
	if ok, err := a.human(t.Context(), ""); !ok || err != nil {
		t.Fatal("disabled check must pass")
	}
	a.configureTurnstile("site", "secret")
	reply, failure := `{"success":true}`, error(nil)
	a.client = &http.Client{Transport: admissionTransport(func(r *http.Request) (*http.Response, error) {
		r.ParseForm()
		if r.PostForm.Get("secret") != "secret" || r.PostForm.Get("response") != "token" {
			t.Error(r.PostForm)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply))}, failure
	})}
	if ok, err := a.human(t.Context(), "token"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := a.human(t.Context(), ""); ok {
		t.Fatal("missing token accepted")
	}
	reply = `{"success":false}`
	if ok, _ := a.human(t.Context(), "token"); ok {
		t.Fatal("rejected token accepted")
	}
	failure = errors.New("offline")
	if ok, err := a.human(t.Context(), "token"); ok || err == nil {
		t.Fatal("must fail closed")
	}
}

func TestStaleAfterFollowsPollInterval(t *testing.T) {
	for interval, want := range map[time.Duration]int{0: 1200, time.Minute: 660, time.Hour: 7200} {
		if got := (&Store{pollInterval: interval}).staleAfterSeconds(); got != want {
			t.Error(interval, got)
		}
	}
}
