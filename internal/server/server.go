package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// ======== Config & DB ========

type Env struct {
	LokiURL        string
	ListenAddr     string
	CORSOrigin     string
	MaxBodyBytes   int64
	ForwardTimeout time.Duration // ingest push forwarding; kept short
	QueryTimeout   time.Duration // read queries (api/ui); wider windows need headroom
	TrustProxy     bool          // trust X-Forwarded-For first hop for client IP (rate limiting)
}

func mustEnv() Env {
	maxBytes := int64(524288)
	if v := os.Getenv("MAX_BODY_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			maxBytes = n
		}
	}
	timeout := 5 * time.Second
	if v := os.Getenv("FORWARD_TIMEOUT_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			timeout = time.Duration(ms) * time.Millisecond
		}
	}
	queryTimeout := 30 * time.Second
	if v := os.Getenv("QUERY_TIMEOUT_MS"); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			queryTimeout = time.Duration(ms) * time.Millisecond
		}
	}
	loki := os.Getenv("LOKI_URL")
	if loki == "" {
		log.Fatal("LOKI_URL is required")
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8088"
	}
	cors := os.Getenv("CORS_ORIGIN")
	if cors == "" {
		cors = "*"
	}
	trustProxy := os.Getenv("TRUST_PROXY") == "1"
	return Env{
		LokiURL:        loki,
		ListenAddr:     addr,
		CORSOrigin:     cors,
		MaxBodyBytes:   maxBytes,
		ForwardTimeout: timeout,
		QueryTimeout:   queryTimeout,
		TrustProxy:     trustProxy,
	}
}

type DB struct{ *sql.DB }

type Org struct {
	ID     int64
	OrgKey string
	Name   string
}
type User struct {
	ID    int64
	OrgID int64
	Email string
	Name  string
	Sub   string
	Role  string
}

func (u User) IsOwner() bool { return strings.ToLower(u.Role) == "owner" }

func openDB() (*DB, error) {
	dsn := os.Getenv("DB_DSN") // e.g. user:pass@tcp(mysql:3306)/logs?parseTime=true
	if dsn == "" {
		return nil, fmt.Errorf("DB_DSN is required")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	return &DB{db}, nil
}

// ======== HTTP helpers ========

// withCORS wraps an API handler with CORS headers scoped to the given origin
// (from CORS_ORIGIN, default "*"). It is applied only to the cross-origin API
// endpoints (/ingest, /api/logs); the browser-only UI routes are same-origin
// and deliberately get no CORS headers. Static assets are public and allow
// any origin on their own (see staticHandler), independent of CORS_ORIGIN.
func withCORS(origin string, h http.Handler) http.Handler {
	if origin == "" {
		origin = "*"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		// These endpoints authenticate on a header, never a cookie, so the API key
		// is the access control and any requested header may be allowed.
		allowHeaders := "Content-Type, Authorization, X-Log-Secret"
		if req := r.Header.Get("Access-Control-Request-Headers"); req != "" {
			allowHeaders = req
			w.Header().Add("Vary", "Access-Control-Request-Headers")
		}
		w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusOK)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// withReferrerPolicy sets `Referrer-Policy: no-referrer` on the wrapped handler.
// Applied to UI and invite pages so invite tokens carried in the URL are never
// leaked to third parties via the Referer header on outbound navigation.
func withReferrerPolicy(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
}

// newServer builds the HTTP server with hardened timeouts. The timeouts bound
// slow-client attacks and keep idle connections from piling up.
func newServer(env Env, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              env.ListenAddr,
		Handler:           handler,
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      env.QueryTimeout + 15*time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func readAndValidateJSON(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	defer func() { _ = r.Body.Close() }()

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return nil, false
	}
	var probe struct {
		Streams []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return nil, false
	}
	if len(probe.Streams) == 0 {
		http.Error(w, "missing streams", http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// ======== Ingest handler (multitenant) ========

func ingestHandler(e Env, db *DB) http.HandlerFunc {
	client := &http.Client{Timeout: e.ForwardTimeout}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		// API key via Authorization: Bearer ak_live_PREFIX.SECRET (or x-log-secret)
		var presented string
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			presented = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}
		if presented == "" {
			presented = r.Header.Get("x-log-secret")
		}
		// Throttle auth-failure floods before spending a DB lookup + argon2.
		ip := clientIP(r, e.TrustProxy)
		if authFailLimiter.blocked(ip, time.Now()) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		orgKey, ok := db.verifyAPIKey(r.Context(), presented)
		if !ok {
			authFailLimiter.fail(ip, time.Now())
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		body, valid := readAndValidateJSON(w, r, e.MaxBodyBytes)
		if !valid {
			return
		}

		req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, e.LokiURL, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Scope-OrgID", orgKey)

		resp, err := client.Do(req)
		if err != nil {
			// Never leak the transport error (which can embed the internal Loki
			// URL) to the client; log it server-side and return a generic 502.
			log.Printf("ingest: upstream error tenant=%s: %v", orgKey, err)
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode/100 != 2 {
			// Preserve Loki's status code but never proxy its error body — it can
			// disclose internal query/tenant details. Log the body server-side.
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			log.Printf("ingest: loki push %s tenant=%s body=%s", resp.Status, orgKey, string(body))
			http.Error(w, "upstream error", resp.StatusCode)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}
}

// ======== minimal /me endpoint (optional) ========

func meHandler(a *Auth, db *DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sv, ok := a.GetSession(r, db); ok {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(sv)
			return
		}
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
	}
}

// ======== Run ========

// Run starts the gateway: it loads configuration from the environment, opens the
// database, initializes auth, wires up the HTTP routes, and blocks until a
// shutdown signal drains in-flight requests. It is the single entrypoint used by
// cmd/cls-server.
func Run() {
	ctx := context.Background()
	env := mustEnv()

	db, err := openDB()
	if err != nil {
		log.Fatal(err)
	}

	auth, err := InitAuth(ctx)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", healthz)

	// Auth routes. /login and /login/google carry invite_token in the URL during
	// the cross-origin hand-off to Google, so they get Referrer-Policy: no-referrer
	// (defense-in-depth against the token leaking via the Referer header).
	mux.Handle("/login", withReferrerPolicy(loginPage(auth)))
	mux.Handle("/login/google", withReferrerPolicy(http.HandlerFunc(auth.HandleLogin)))
	mux.HandleFunc("/oidc/callback", func(w http.ResponseWriter, r *http.Request) {
		auth.HandleCallback(db, w, r)
	})
	mux.HandleFunc("/logout", auth.HandleLogout)
	mux.HandleFunc("/me", meHandler(auth, db))

	// Invite accept
	mux.Handle("/invite/accept", withReferrerPolicy(acceptInvitePage(db, auth)))

	// Org management (owner only)
	publicBase := os.Getenv("PUBLIC_BASE_URL") // e.g. http://localhost:8088
	if publicBase == "" {
		publicBase = "http://localhost:8088"
	}

	mux.Handle("/ui/org", withReferrerPolicy(orgPage(db, auth)))
	mux.Handle("/ui/org/name", withReferrerPolicy(orgUpdateName(db, auth)))
	mux.Handle("/ui/invites", withReferrerPolicy(orgCreateInvite(db, auth, publicBase)))
	mux.Handle("/ui/invites/revoke", withReferrerPolicy(orgRevokeInvite(db, auth)))

	// Ingest (cross-origin API → CORS-enabled)
	mux.Handle("/ingest", withCORS(env.CORSOrigin, ingestHandler(env, db)))

	// static
	mux.Handle("/static/", staticHandler())

	// API Keys UI
	mux.Handle("/ui/keys", withReferrerPolicy(apiKeysPage(db, auth)))
	mux.Handle("/ui/keys/new", withReferrerPolicy(createAPIKeyForm(db, auth)))
	mux.Handle("/ui/keys/revoke", withReferrerPolicy(revokeAPIKeyForm(db, auth)))

	// Logs UI
	mux.Handle("/ui/logs", withReferrerPolicy(logsUIHandler(env, auth, db)))
	// Logs API (API-key auth, cross-origin → CORS-enabled)
	mux.Handle("/api/logs", withCORS(env.CORSOrigin, apiLogsHandler(env, db)))
	// Public marketing landing page at "/" (authenticated users are redirected
	// to /ui/logs by the handler). Carries Referrer-Policy like the other pages.
	mux.Handle("/", withReferrerPolicy(homePage(auth, db)))

	srv := newServer(env, mux)

	// Graceful shutdown: on SIGINT/SIGTERM stop accepting new connections and
	// drain in-flight requests for up to 10s, then close the DB pool.
	shutdownCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("gateway listening on %s (→ Loki %s)", env.ListenAddr, env.LokiURL)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		log.Fatal(err)
	case <-shutdownCtx.Done():
		stop() // restore default signal handling so a second signal force-quits
		log.Printf("shutdown signal received, draining connections")
		drainCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(drainCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
		if err := db.Close(); err != nil {
			log.Printf("db close failed: %v", err)
		}
	}
}
