package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

// newTestAuth builds an Auth with an initialized session cache and a fixed
// signing key, suitable for exercising GetSession/loadSession in isolation.
func newTestAuth() *Auth {
	return &Auth{
		SessionKey: []byte("test-session-key-abcdef012345"),
		sessCache:  make(map[int64]cachedUser),
	}
}

// reqWithSession returns a request carrying a valid identity-only session cookie
// for the given user ID.
func reqWithSession(t *testing.T, a *Auth, uid, iat int64) *http.Request {
	t.Helper()
	raw, err := json.Marshal(sessionCookie{UserID: uid, IssuedAt: iat})
	if err != nil {
		t.Fatalf("marshal cookie: %v", err)
	}
	tok := signToken(a.SessionKey, raw)
	r := httptest.NewRequest(http.MethodGet, "/ui/logs", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	return r
}

const selectSessionRe = `SELECT u.id, u.org_id, o.org_key, u.email, u.name, u.role`

func sessionRows(uid, orgID int64, orgKey, email, name, role string) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "org_id", "org_key", "email", "name", "role"}).
		AddRow(uid, orgID, orgKey, email, name, role)
}

func TestGetSessionFreshLoad(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 9, "org_abc", "a@b.c", "Alice", "owner"))

	a := newTestAuth()
	iat := time.Now().Unix()
	sv, ok := a.GetSession(reqWithSession(t, a, 5, iat), db)
	if !ok {
		t.Fatalf("GetSession returned !ok for a valid session")
	}
	if sv.UserID != 5 || sv.OrgID != 9 || sv.OrgKey != "org_abc" || sv.Email != "a@b.c" || sv.Name != "Alice" || sv.Role != "owner" {
		t.Fatalf("unexpected session: %+v", sv)
	}
	if sv.IssuedAt != iat {
		t.Fatalf("IssuedAt = %d, want %d (should come from the cookie)", sv.IssuedAt, iat)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

func TestGetSessionCacheHitSkipsDB(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	// Exactly one query is allowed. A second DB hit would fail as "unexpected".
	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(7)).
		WillReturnRows(sessionRows(7, 1, "org_x", "x@y.z", "Xavier", "member"))

	a := newTestAuth()
	if _, ok := a.GetSession(reqWithSession(t, a, 7, time.Now().Unix()), db); !ok {
		t.Fatalf("first GetSession failed")
	}
	// Second call must be served from cache without touching the DB.
	sv, ok := a.GetSession(reqWithSession(t, a, 7, time.Now().Unix()), db)
	if !ok || sv.Role != "member" {
		t.Fatalf("cache-hit GetSession = %+v, ok=%v", sv, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (cache should have avoided a 2nd query): %v", err)
	}
}

func TestGetSessionDeletedUserRejected(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(404)).
		WillReturnError(sql.ErrNoRows)

	a := newTestAuth()
	if _, ok := a.GetSession(reqWithSession(t, a, 404, time.Now().Unix()), db); ok {
		t.Fatalf("GetSession accepted a deleted user")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

func TestGetSessionRoleChangeVisibleAfterExpiry(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	// First load: owner. Second load (after cache expiry): demoted to member.
	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(3)).
		WillReturnRows(sessionRows(3, 2, "org_q", "q@q.q", "Quinn", "owner"))
	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(3)).
		WillReturnRows(sessionRows(3, 2, "org_q", "q@q.q", "Quinn", "member"))

	a := newTestAuth()
	sv, ok := a.GetSession(reqWithSession(t, a, 3, time.Now().Unix()), db)
	if !ok || sv.Role != "owner" {
		t.Fatalf("first load role = %q, ok=%v", sv.Role, ok)
	}

	// Force the cached entry to look expired.
	a.sessMu.Lock()
	ce := a.sessCache[3]
	ce.expires = time.Now().Add(-time.Second)
	a.sessCache[3] = ce
	a.sessMu.Unlock()

	sv, ok = a.GetSession(reqWithSession(t, a, 3, time.Now().Unix()), db)
	if !ok || sv.Role != "member" {
		t.Fatalf("post-expiry role = %q, ok=%v (want member)", sv.Role, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

func TestInvalidateSessionForcesReload(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	// Two loads expected because the cache is explicitly invalidated between them
	// (mirrors an invite-accept org switch).
	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(8)).
		WillReturnRows(sessionRows(8, 100, "org_old", "u@u.u", "User", "member"))
	mock.ExpectQuery(selectSessionRe).
		WithArgs(int64(8)).
		WillReturnRows(sessionRows(8, 200, "org_new", "u@u.u", "User", "member"))

	a := newTestAuth()
	sv, ok := a.GetSession(reqWithSession(t, a, 8, time.Now().Unix()), db)
	if !ok || sv.OrgID != 100 {
		t.Fatalf("first load org = %d, ok=%v", sv.OrgID, ok)
	}

	a.InvalidateSession(8)

	sv, ok = a.GetSession(reqWithSession(t, a, 8, time.Now().Unix()), db)
	if !ok || sv.OrgID != 200 || sv.OrgKey != "org_new" {
		t.Fatalf("post-invalidate org = %d key=%q, ok=%v (want new org)", sv.OrgID, sv.OrgKey, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

func TestGetSessionMissingCookie(t *testing.T) {
	a := newTestAuth()
	r := httptest.NewRequest(http.MethodGet, "/ui/logs", nil)
	if _, ok := a.GetSession(r, &DB{}); ok {
		t.Fatalf("GetSession accepted a request with no cookie")
	}
}

func TestGetSessionZeroUserRejected(t *testing.T) {
	a := newTestAuth()
	// A signed but identity-less cookie (uid=0) must be rejected before any DB call.
	raw, _ := json.Marshal(sessionCookie{UserID: 0, IssuedAt: time.Now().Unix()})
	tok := signToken(a.SessionKey, raw)
	r := httptest.NewRequest(http.MethodGet, "/ui/logs", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
	if _, ok := a.GetSession(r, &DB{}); ok {
		t.Fatalf("GetSession accepted a uid=0 cookie")
	}
}
