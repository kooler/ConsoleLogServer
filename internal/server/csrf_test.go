package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

// postWithSession builds a form POST carrying a valid identity-only session
// cookie for uid/iat, plus the supplied form values.
func postWithSession(t *testing.T, a *Auth, uid, iat int64, path string, form url.Values) *http.Request {
	t.Helper()
	raw, err := json.Marshal(sessionCookie{UserID: uid, IssuedAt: iat})
	if err != nil {
		t.Fatalf("marshal cookie: %v", err)
	}
	tok := signToken(a.SessionKey, raw)
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	return r
}

func TestCSRFTokenRoundtrip(t *testing.T) {
	key := []byte("csrf-test-key-0123456789")
	tok := csrfToken(key, 42, 1000)
	if tok == "" {
		t.Fatalf("empty token")
	}
	if !verifyCSRF(key, 42, 1000, tok) {
		t.Fatalf("valid token failed verification")
	}
	// Deterministic for the same session.
	if csrfToken(key, 42, 1000) != tok {
		t.Fatalf("token not deterministic")
	}
}

func TestVerifyCSRFRejectsForeignAndTampered(t *testing.T) {
	key := []byte("csrf-test-key-0123456789")
	tok := csrfToken(key, 42, 1000)

	// Token minted for a different user must not validate.
	if verifyCSRF(key, 43, 1000, tok) {
		t.Fatalf("token accepted for wrong uid")
	}
	// Different issued-at (a re-login) must not validate.
	if verifyCSRF(key, 42, 2000, tok) {
		t.Fatalf("token accepted for wrong iat")
	}
	// Different signing key must not validate.
	if verifyCSRF([]byte("another-key-9876543210xx"), 42, 1000, tok) {
		t.Fatalf("token accepted under wrong key")
	}
	// Empty / tampered tokens rejected.
	if verifyCSRF(key, 42, 1000, "") || verifyCSRF(key, 42, 1000, tok+"x") {
		t.Fatalf("empty or tampered token accepted")
	}
}

// TestOrgUpdateNameValidCSRF: a POST carrying the correct token proceeds to the
// DB update and redirects.
func TestOrgUpdateNameValidCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(3)).
		WillReturnRows(sessionRows(3, 2, "org_q", "q@q.q", "Quinn", "owner"))
	mock.ExpectExec(`UPDATE orgs SET name`).
		WithArgs("New Name", int64(2)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	form := url.Values{"name": {"New Name"}, csrfFormField: {csrfToken(a.SessionKey, 3, iat)}}
	r := postWithSession(t, a, 3, iat, "/ui/org/name", form)
	w := httptest.NewRecorder()

	orgUpdateName(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body=%q", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

// TestOrgUpdateNameMissingCSRF: no token → 403, and the DB update never runs.
func TestOrgUpdateNameMissingCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(3)).
		WillReturnRows(sessionRows(3, 2, "org_q", "q@q.q", "Quinn", "owner"))

	form := url.Values{"name": {"New Name"}} // no csrf_token
	r := postWithSession(t, a, 3, iat, "/ui/org/name", form)
	w := httptest.NewRecorder()

	orgUpdateName(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (update must not run): %v", err)
	}
}

// TestOrgUpdateNameForeignCSRF: a token from a different session → 403.
func TestOrgUpdateNameForeignCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(3)).
		WillReturnRows(sessionRows(3, 2, "org_q", "q@q.q", "Quinn", "owner"))

	// Token minted for a *different* user (uid 999).
	form := url.Values{"name": {"New Name"}, csrfFormField: {csrfToken(a.SessionKey, 999, iat)}}
	r := postWithSession(t, a, 3, iat, "/ui/org/name", form)
	w := httptest.NewRecorder()

	orgUpdateName(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (update must not run): %v", err)
	}
}

// TestRevokeKeyValidCSRF exercises the keys revoke handler happy path with a
// valid token.
func TestRevokeKeyValidCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 9, "org_abc", "a@b.c", "Alice", "member"))
	mock.ExpectExec(`UPDATE api_keys SET revoked_at`).
		WithArgs(int64(9), "9X2fQh").
		WillReturnResult(sqlmock.NewResult(0, 1))

	form := url.Values{"prefix": {"9X2fQh"}, csrfFormField: {csrfToken(a.SessionKey, 5, iat)}}
	r := postWithSession(t, a, 5, iat, "/ui/keys/revoke", form)
	w := httptest.NewRecorder()

	revokeAPIKeyForm(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302; body=%q", w.Code, w.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

// TestRevokeKeyMissingCSRF: no token → 403, and no DB write happens.
func TestRevokeKeyMissingCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 9, "org_abc", "a@b.c", "Alice", "member"))

	form := url.Values{"prefix": {"9X2fQh"}} // no csrf_token
	r := postWithSession(t, a, 5, iat, "/ui/keys/revoke", form)
	w := httptest.NewRecorder()

	revokeAPIKeyForm(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (revoke must not run): %v", err)
	}
}

// TestKeysPageGETEmbedsCSRF: GET pages are unaffected by CSRF and embed a token
// for their forms.
func TestKeysPageGETEmbedsCSRF(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 9, "org_abc", "a@b.c", "Alice", "member"))
	mock.ExpectQuery(`SELECT id, key_prefix, created_at, revoked_at, note`).
		WithArgs(int64(9)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "key_prefix", "created_at", "revoked_at", "note"}))

	raw, _ := json.Marshal(sessionCookie{UserID: 5, IssuedAt: iat})
	tok := signToken(a.SessionKey, raw)
	r := httptest.NewRequest(http.MethodGet, "/ui/keys", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	w := httptest.NewRecorder()

	apiKeysPage(db, a).ServeHTTP(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	body := w.Body.String()
	want := csrfToken(a.SessionKey, 5, iat)
	if !strings.Contains(body, `name="csrf_token"`) || !strings.Contains(body, want) {
		t.Fatalf("page did not embed the CSRF token")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}
