package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// A site embedding cls.js with crossorigin="anonymous" needs the script
// response to allow any origin, or the browser refuses to run it.
func TestStaticAllowsAnyOrigin(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/static/cls.js", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec := httptest.NewRecorder()
	staticHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("Access-Control-Allow-Origin = %q, want *", got)
	}
}
