package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSafeRedirectPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"/ok", "/ok"},
		{"/ui/logs?after=123", "/ui/logs?after=123"},
		{"/", "/"},
		{"", "/"},
		{"//evil.com", "/"},
		{"/\\evil.com", "/"},
		{"https://evil.com", "/"},
		{"http://evil.com", "/"},
		{"evil.com", "/"},
		{"javascript:alert(1)", "/"},
		{" /ok", "/"}, // leading space → not a local path
	}
	for _, c := range cases {
		if got := safeRedirectPath(c.in); got != c.want {
			t.Errorf("safeRedirectPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWithCORSHeadersPresent(t *testing.T) {
	called := false
	h := withCORS("*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/ingest", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if !called {
		t.Fatal("inner handler was not called on non-OPTIONS request")
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
	if rec.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Error("Access-Control-Allow-Methods missing")
	}
	if rec.Header().Get("Access-Control-Allow-Headers") == "" {
		t.Error("Access-Control-Allow-Headers missing")
	}
}

func TestWithCORSCustomOrigin(t *testing.T) {
	h := withCORS("https://app.example.com", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/logs", nil))
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Errorf("Access-Control-Allow-Origin = %q, want configured origin", got)
	}
}

func TestWithCORSEmptyOriginDefaultsToWildcard(t *testing.T) {
	h := withCORS("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/logs", nil))
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want default %q", got, "*")
	}
}

func TestWithCORSPreflight(t *testing.T) {
	called := false
	h := withCORS("*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodOptions, "/ingest", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Error("inner handler should not be called for OPTIONS preflight")
	}
	if rec.Code != http.StatusOK {
		t.Errorf("preflight status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "600" {
		t.Errorf("Access-Control-Max-Age = %q, want %q", got, "600")
	}
}

// Preflight echoes the headers the client asks for, and falls back to the
// static default when none are requested.
func TestCORSPreflightEchoesRequestedHeaders(t *testing.T) {
	h := withCORS("*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("preflight must not reach the wrapped handler")
	}))

	req := httptest.NewRequest(http.MethodOptions, "/ingest", nil)
	req.Header.Set("Origin", "https://some-client.example")
	req.Header.Set("Access-Control-Request-Headers", "authorization, x-trace-id")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "*")
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "authorization, x-trace-id" {
		t.Errorf("Access-Control-Allow-Headers = %q, want the requested headers", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Access-Control-Request-Headers") {
		t.Errorf("Vary = %q, want it to include Access-Control-Request-Headers", got)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/ingest", nil))
	if got := rec.Header().Get("Access-Control-Allow-Headers"); got != "Content-Type, Authorization, X-Log-Secret" {
		t.Errorf("Access-Control-Allow-Headers = %q, want the static default", got)
	}
	if got := rec.Header().Get("Vary"); strings.Contains(got, "Access-Control-Request-Headers") {
		t.Errorf("Vary = %q, want no Access-Control-Request-Headers when none was requested", got)
	}
}
