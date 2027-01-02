package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Repository interface {
	Servers(context.Context, int) ([]Server, error)
	Graphs(context.Context, int) ([]Graph, error)
	History(context.Context, int) (*History, error)
	Ready(context.Context) error
	Icon(context.Context, int) (string, error)
}

type cacheEntry struct {
	data    []byte
	expires time.Time
}
type visitor struct {
	start    time.Time
	requests int
}
type API struct {
	store     Repository
	Admission *Admission
	// nil when Discord sign-in is not configured.
	Accounts *Accounts
	// Enabled only behind the private Compose proxy; never trust public client headers.
	TrustProxy bool
	mu         sync.Mutex
	cache      map[string]cacheEntry
	visitors   map[string]visitor
	swept      time.Time
	loading    [2]sync.Mutex
}

func NewAPI(store Repository) *API {
	return &API{store: store, cache: map[string]cacheEntry{}, visitors: map[string]visitor{}}
}
func (a *API) Invalidate() { a.mu.Lock(); a.cache = map[string]cacheEntry{}; a.mu.Unlock() }

const maxVisitors = 10000

// clientKey identifies one client for rate limits. An IPv6 subscriber controls
// a whole /64, so individual addresses inside it are not separate clients.
func clientKey(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		prefix, _ := ip.Prefix(64)
		return prefix.String()
	}
	return ip.String()
}

func (a *API) allowed(addr string) bool {
	host := clientKey(addr)
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.visitors[host]
	if !ok || now.Sub(v.start) >= time.Minute {
		if !ok && len(a.visitors) >= maxVisitors {
			if now.Sub(a.swept) >= time.Second {
				a.swept = now
				for k, old := range a.visitors {
					if now.Sub(old.start) >= time.Minute {
						delete(a.visitors, k)
					}
				}
			}
			// Forget an arbitrary client instead of refusing every new one.
			for k := range a.visitors {
				if len(a.visitors) < maxVisitors {
					break
				}
				delete(a.visitors, k)
			}
		}
		v = visitor{start: now}
	}
	v.requests++
	a.visitors[host] = v
	return v.requests <= 120
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"message": message})
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	if a.Admission != nil {
		a.Admission.routes(mux)
	}
	mux.HandleFunc("GET /api/me", a.Accounts.me)
	if a.Accounts != nil {
		a.Accounts.routes(mux)
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if a.store.Ready(ctx) != nil {
			apiError(w, 503, "Database is not ready")
			return
		}
		result := map[string]string{"status": "ready"}
		if a.Admission != nil && a.Admission.failing.Load() {
			result["notifications"] = "failing"
		}
		writeJSON(w, 200, result)
	})
	mux.HandleFunc("GET /icons/{id}", a.icon)
	mux.HandleFunc("GET /api/history/{id}", a.history)
	mux.HandleFunc("GET /api/{resource}", a.serve)
	mux.HandleFunc("GET /api/{resource}/{id}", a.serve)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { apiError(w, 404, "Not found") })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				slog.Error("HTTP panic", "error", v)
				apiError(w, 500, "Internal server error")
			}
		}()
		remote := r.RemoteAddr
		if a.TrustProxy && net.ParseIP(r.Header.Get("X-Real-IP")) != nil {
			remote = net.JoinHostPort(r.Header.Get("X-Real-IP"), "0")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !a.allowed(remote) {
			w.Header().Set("Retry-After", "60")
			apiError(w, 429, "Too many requests")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func parseID(raw string) (int, bool) {
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseInt(raw, 10, 32)
	return int(value), err == nil && value > 0
}

// icon serves the PNG on its own cacheable URL, so list pages need not embed it.
func (a *API) icon(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		apiError(w, 400, "ID must be a positive integer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	value, err := a.store.Icon(ctx, id)
	if err != nil {
		slog.Error("icon query", "error", err)
		apiError(w, 503, "Database temporarily unavailable")
		return
	}
	if !validIcon(value) {
		apiError(w, 404, "Icon not found")
		return
	}
	data, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, iconPrefix))
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	// The page adds a content hash as ?v=, so a changed icon gets a new URL.
	if r.URL.Query().Get("v") != "" {
		w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.Write(data)
}

func (a *API) history(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		apiError(w, 400, "ID must be a positive integer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	value, err := a.store.History(ctx, id)
	if err != nil {
		slog.Error("history query", "error", err)
		apiError(w, 503, "Database temporarily unavailable")
		return
	}
	if value == nil {
		apiError(w, 404, "Server not found")
		return
	}
	data, err := json.Marshal(value)
	if err != nil {
		apiError(w, 500, "Response encoding failed")
		return
	}
	a.send(w, data)
}

func (a *API) serve(w http.ResponseWriter, r *http.Request) {
	resource := r.PathValue("resource")
	if resource != "servers" && resource != "graph" {
		apiError(w, 404, "Not found")
		return
	}
	id := 0
	if raw := r.PathValue("id"); raw != "" {
		value, ok := parseID(raw)
		if !ok {
			apiError(w, 400, "ID must be a positive integer")
			return
		}
		id = value
	}
	// Released before writing: a slow reader must not hold up other clients.
	unlock := func() {}
	// Cache only the two bounded bulk resources, never arbitrary IDs.
	if id == 0 {
		key := 0
		if resource == "graph" {
			key = 1
		}
		a.loading[key].Lock()
		unlock = sync.OnceFunc(a.loading[key].Unlock)
		defer unlock()
		a.mu.Lock()
		entry, ok := a.cache[resource]
		a.mu.Unlock()
		if ok && time.Now().Before(entry.expires) {
			unlock()
			a.send(w, entry.data)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var value any
	if resource == "servers" {
		rows, err := a.store.Servers(ctx, id)
		if err != nil {
			slog.Error("servers query", "error", err)
			apiError(w, 503, "Database temporarily unavailable")
			return
		}
		if id > 0 {
			if len(rows) == 0 {
				apiError(w, 404, "Server not found")
				return
			}
			value = rows[0]
		} else {
			value = rows
		}
	} else {
		rows, err := a.store.Graphs(ctx, id)
		if err != nil {
			slog.Error("graph query", "error", err)
			apiError(w, 503, "Database temporarily unavailable")
			return
		}
		if id > 0 {
			if len(rows) == 0 {
				apiError(w, 404, "Server not found")
				return
			}
			value = rows[0]
		} else {
			value = rows
		}
	}
	data, err := json.Marshal(value)
	if err != nil {
		apiError(w, 500, "Response encoding failed")
		return
	}
	if id == 0 {
		a.mu.Lock()
		a.cache[resource] = cacheEntry{data, time.Now().Add(30 * time.Second)}
		a.mu.Unlock()
	}
	unlock()
	a.send(w, data)
}

func (a *API) send(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Write(data)
}
