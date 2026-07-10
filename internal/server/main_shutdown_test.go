package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestNewServerTimeouts verifies newServer sets every timeout we rely on to bound
// slow-client attacks and idle-connection buildup.
func TestNewServerTimeouts(t *testing.T) {
	env := Env{ListenAddr: ":9999", QueryTimeout: 30 * time.Second}
	srv := newServer(env, http.NewServeMux())

	if srv.Addr != ":9999" {
		t.Errorf("Addr = %q, want :9999", srv.Addr)
	}
	if srv.ReadTimeout <= 0 {
		t.Errorf("ReadTimeout not set: %v", srv.ReadTimeout)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Errorf("ReadHeaderTimeout not set: %v", srv.ReadHeaderTimeout)
	}
	if srv.WriteTimeout <= 0 {
		t.Errorf("WriteTimeout not set: %v", srv.WriteTimeout)
	}
	if srv.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout not set: %v", srv.IdleTimeout)
	}
	// WriteTimeout must exceed the query timeout so legitimate slow reads finish.
	if srv.WriteTimeout <= env.QueryTimeout {
		t.Errorf("WriteTimeout %v should exceed QueryTimeout %v", srv.WriteTimeout, env.QueryTimeout)
	}
}

// TestGracefulShutdownDrainsInFlight starts newServer on a real listener, fires a
// request that is mid-flight when Shutdown is called, and asserts the request
// still completes successfully (the connection is drained, not dropped).
func TestGracefulShutdownDrainsInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release // hold the request open until the test lets it go
		_, _ = w.Write([]byte("done"))
	})

	srv := newServer(Env{QueryTimeout: 30 * time.Second}, handler)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()

	type result struct {
		status int
		body   string
		err    error
	}
	resCh := make(chan result, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			resCh <- result{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		resCh <- result{status: resp.StatusCode, body: string(b)}
	}()

	<-started // request is now in-flight inside the handler

	shutdownDone := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		shutdownDone <- srv.Shutdown(ctx)
	}()

	// Let the in-flight handler finish; Shutdown must wait for it.
	close(release)

	res := <-resCh
	if res.err != nil {
		t.Fatalf("in-flight request failed during shutdown: %v", res.err)
	}
	if res.status != http.StatusOK || res.body != "done" {
		t.Fatalf("in-flight request got status=%d body=%q, want 200 \"done\"", res.status, res.body)
	}
	if err := <-shutdownDone; err != nil {
		t.Fatalf("Shutdown returned error: %v", err)
	}
}

// TestReferrerPolicyMiddleware verifies the wrapper stamps Referrer-Policy on
// responses so invite tokens in URLs are not leaked via the Referer header.
func TestReferrerPolicyMiddleware(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := withReferrerPolicy(inner)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ui/keys", nil))

	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", got)
	}
}
