package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// juicyBody is an error payload the fake Loki returns. It stands in for the kind
// of internal detail (query text, tenant, storage errors) we must never proxy to
// a client.
const juicyBody = `parse error at line 3: internal tenant=org_secret storage backend s3://buckets/loki exploded`

// captureLog redirects the standard logger into a buffer for the duration of fn
// and returns everything written.
func captureLog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(orig) })
	fn()
	return buf.String()
}

const validStreamsBody = `{"streams":[{"stream":{"app":"x"},"values":[["1","hi"]]}]}`

// Ingest must translate a Loki non-2xx into a generic body carrying the same
// status code — never the upstream error text — and log the details server-side.
func TestIngestSanitizesLokiErrorBody(t *testing.T) {
	resetAPIKeyCaches()

	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, juicyBody)
	}))
	defer loki.Close()

	const token = "ak_live_deadbeef.secret"
	apiKeyCacheStore(token, "org_live", "deadbeef")

	env := Env{LokiURL: loki.URL, MaxBodyBytes: 524288, ForwardTimeout: 5 * time.Second}
	h := ingestHandler(env, &DB{})

	var rec *httptest.ResponseRecorder
	logs := captureLog(t, func() {
		r := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(validStreamsBody))
		r.Header.Set("Authorization", "Bearer "+token)
		rec = httptest.NewRecorder()
		h(rec, r)
	})

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d (Loki's code preserved)", rec.Code, http.StatusInternalServerError)
	}
	if strings.Contains(rec.Body.String(), "s3://") || strings.Contains(rec.Body.String(), "org_secret") {
		t.Fatalf("client body leaked upstream detail: %q", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "upstream error") {
		t.Fatalf("client body = %q, want generic 'upstream error'", rec.Body.String())
	}
	if !strings.Contains(logs, "s3://") {
		t.Fatalf("upstream detail missing from server log: %q", logs)
	}
}

// A transport-level failure (Loki unreachable) must yield a generic 502 with the
// error only in the server log.
func TestIngestSanitizesUpstreamTransportError(t *testing.T) {
	resetAPIKeyCaches()

	const token = "ak_live_deadbeef.secret"
	apiKeyCacheStore(token, "org_live", "deadbeef")

	// Port 1 is unassignable; client.Do fails to connect.
	env := Env{LokiURL: "http://127.0.0.1:1/loki/api/v1/push", MaxBodyBytes: 524288, ForwardTimeout: 2 * time.Second}
	h := ingestHandler(env, &DB{})

	var rec *httptest.ResponseRecorder
	logs := captureLog(t, func() {
		r := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(validStreamsBody))
		r.Header.Set("Authorization", "Bearer "+token)
		rec = httptest.NewRecorder()
		h(rec, r)
	})

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if strings.Contains(rec.Body.String(), "127.0.0.1:1") {
		t.Fatalf("client body leaked internal address: %q", rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != "upstream error" {
		t.Fatalf("client body = %q, want generic 'upstream error'", rec.Body.String())
	}
	if !strings.Contains(logs, "upstream error tenant=org_live") {
		t.Fatalf("transport error not logged server-side: %q", logs)
	}
}

// The happy path is unchanged: a 2xx from Loki is passed through.
func TestIngestSuccessPassesThrough(t *testing.T) {
	resetAPIKeyCaches()

	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer loki.Close()

	const token = "ak_live_deadbeef.secret"
	apiKeyCacheStore(token, "org_live", "deadbeef")

	env := Env{LokiURL: loki.URL, MaxBodyBytes: 524288, ForwardTimeout: 5 * time.Second}
	h := ingestHandler(env, &DB{})

	r := httptest.NewRequest(http.MethodPost, "/ingest", strings.NewReader(validStreamsBody))
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h(rec, r)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

// /api/logs must hand the client a generic message when the Loki query fails,
// keeping the raw upstream detail in the server log only.
func TestAPILogsSanitizesLokiError(t *testing.T) {
	resetAPIKeyCaches()

	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, juicyBody)
	}))
	defer loki.Close()

	const token = "ak_live_deadbeef.secret"
	apiKeyCacheStore(token, "org_live", "deadbeef")

	env := Env{LokiURL: loki.URL + "/loki/api/v1/push", QueryTimeout: 5 * time.Second}
	h := apiLogsHandler(env, &DB{})

	var rec *httptest.ResponseRecorder
	logs := captureLog(t, func() {
		r := httptest.NewRequest(http.MethodGet, "/api/logs?limit=10", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		rec = httptest.NewRecorder()
		h(rec, r)
	})

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	var resp apiError
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not valid JSON: %v (%q)", err, rec.Body.String())
	}
	if resp.Error != "log backend unavailable" {
		t.Fatalf("client error = %q, want generic 'log backend unavailable'", resp.Error)
	}
	if strings.Contains(rec.Body.String(), "s3://") || strings.Contains(rec.Body.String(), "org_secret") {
		t.Fatalf("client body leaked upstream detail: %q", rec.Body.String())
	}
	if !strings.Contains(logs, "s3://") {
		t.Fatalf("upstream detail missing from server log: %q", logs)
	}
}

// A successful Loki query still returns entries as before.
func TestAPILogsSuccessUnchanged(t *testing.T) {
	resetAPIKeyCaches()

	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"streams","result":[`+
			`{"stream":{"app":"x"},"values":[["1000","{\"level\":\"info\",\"msg\":\"hello\"}"]]}]}}`)
	}))
	defer loki.Close()

	const token = "ak_live_deadbeef.secret"
	apiKeyCacheStore(token, "org_live", "deadbeef")

	env := Env{LokiURL: loki.URL + "/loki/api/v1/push", QueryTimeout: 5 * time.Second}
	h := apiLogsHandler(env, &DB{})

	r := httptest.NewRequest(http.MethodGet, "/api/logs?limit=10", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h(rec, r)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var resp apiLogsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Count != 1 || len(resp.Entries) != 1 || resp.Entries[0].Msg != "hello" {
		t.Fatalf("unexpected entries: %+v", resp)
	}
}
