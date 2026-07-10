package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

const selectKeyRowsRe = `SELECT id, key_prefix, created_at, revoked_at, note`
const selectOrgNameRe = `SELECT name FROM orgs WHERE id=\?`
const selectOrgUsersRe = `SELECT id, email, name, role FROM users`
const selectOrgInvitesRe = `SELECT email, note, token, created_at`

func newMockDB(t *testing.T) (*DB, sqlmock.Sqlmock) {
	t.Helper()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	t.Cleanup(func() { _ = rawDB.Close() })
	return &DB{rawDB}, mock
}

// --- loadKeyRows ---

func TestLoadKeyRowsHappyPath(t *testing.T) {
	db, mock := newMockDB(t)
	now := time.Now()
	rows := sqlmock.NewRows([]string{"id", "key_prefix", "created_at", "revoked_at", "note"}).
		AddRow(int64(1), "aaaaaa", now, nil, "first").
		AddRow(int64(2), "bbbbbb", now, now, nil)
	mock.ExpectQuery(selectKeyRowsRe).WithArgs(int64(42)).WillReturnRows(rows)

	list, err := loadKeyRows(context.Background(), db, 42)
	if err != nil {
		t.Fatalf("loadKeyRows: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d rows, want 2", len(list))
	}
	// stable sort by newest id first
	if list[0].ID != 2 || list[1].ID != 1 {
		t.Fatalf("rows not sorted newest-first: %d, %d", list[0].ID, list[1].ID)
	}
	if !list[1].Note.Valid || list[1].Note.String != "first" {
		t.Fatalf("note not scanned: %+v", list[1].Note)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestLoadKeyRowsQueryError(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(selectKeyRowsRe).WithArgs(int64(42)).WillReturnError(errors.New("boom"))

	if _, err := loadKeyRows(context.Background(), db, 42); err == nil {
		t.Fatalf("expected error on query failure")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestLoadKeyRowsScanError(t *testing.T) {
	db, mock := newMockDB(t)
	// created_at is a string that cannot scan into time.Time → scan error.
	rows := sqlmock.NewRows([]string{"id", "key_prefix", "created_at", "revoked_at", "note"}).
		AddRow(int64(1), "aaaaaa", "not-a-time", nil, nil)
	mock.ExpectQuery(selectKeyRowsRe).WithArgs(int64(42)).WillReturnRows(rows)

	if _, err := loadKeyRows(context.Background(), db, 42); err == nil {
		t.Fatalf("expected scan error to be surfaced")
	}
}

func TestLoadKeyRowsRowErrSurfaced(t *testing.T) {
	db, mock := newMockDB(t)
	rows := sqlmock.NewRows([]string{"id", "key_prefix", "created_at", "revoked_at", "note"}).
		AddRow(int64(1), "aaaaaa", time.Now(), nil, nil).
		RowError(0, errors.New("mid-stream failure"))
	mock.ExpectQuery(selectKeyRowsRe).WithArgs(int64(42)).WillReturnRows(rows)

	if _, err := loadKeyRows(context.Background(), db, 42); err == nil {
		t.Fatalf("expected rows.Err() to be surfaced")
	}
}

// --- loadOrgPageData ---

func expectOrgHappy(mock sqlmock.Sqlmock, orgID int64) {
	mock.ExpectQuery(selectOrgNameRe).WithArgs(orgID).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Acme"))
	mock.ExpectQuery(selectOrgUsersRe).WithArgs(orgID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "name", "role"}).
			AddRow(int64(1), "a@b.c", "Alice", "owner"))
	mock.ExpectQuery(selectOrgInvitesRe).WithArgs(orgID).
		WillReturnRows(sqlmock.NewRows([]string{"email", "note", "token", "created_at"}).
			AddRow("new@b.c", "note", "tok123", time.Now()))
}

func TestLoadOrgPageDataHappyPath(t *testing.T) {
	db, mock := newMockDB(t)
	expectOrgHappy(mock, 7)

	data, err := loadOrgPageData(context.Background(), db, 7)
	if err != nil {
		t.Fatalf("loadOrgPageData: %v", err)
	}
	if data.OrgName != "Acme" {
		t.Fatalf("org name = %q", data.OrgName)
	}
	if len(data.Users) != 1 || data.Users[0].Email != "a@b.c" {
		t.Fatalf("users = %+v", data.Users)
	}
	if len(data.Invites) != 1 || data.Invites[0].Token != "tok123" {
		t.Fatalf("invites = %+v", data.Invites)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestLoadOrgPageDataMissingOrgIsNotError(t *testing.T) {
	db, mock := newMockDB(t)
	// No org row → ErrNoRows on QueryRow, must be tolerated (blank name).
	mock.ExpectQuery(selectOrgNameRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"name"}))
	mock.ExpectQuery(selectOrgUsersRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "name", "role"}))
	mock.ExpectQuery(selectOrgInvitesRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"email", "note", "token", "created_at"}))

	data, err := loadOrgPageData(context.Background(), db, 7)
	if err != nil {
		t.Fatalf("missing org should not error: %v", err)
	}
	if data.OrgName != "" {
		t.Fatalf("org name = %q, want blank", data.OrgName)
	}
}

func TestLoadOrgPageDataUsersQueryError(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(selectOrgNameRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Acme"))
	mock.ExpectQuery(selectOrgUsersRe).WithArgs(int64(7)).
		WillReturnError(errors.New("users boom"))

	if _, err := loadOrgPageData(context.Background(), db, 7); err == nil {
		t.Fatalf("expected users query error to be surfaced")
	}
}

func TestLoadOrgPageDataInvitesQueryError(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(selectOrgNameRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Acme"))
	mock.ExpectQuery(selectOrgUsersRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "name", "role"}).
			AddRow(int64(1), "a@b.c", "Alice", "owner"))
	mock.ExpectQuery(selectOrgInvitesRe).WithArgs(int64(7)).
		WillReturnError(errors.New("invites boom"))

	if _, err := loadOrgPageData(context.Background(), db, 7); err == nil {
		t.Fatalf("expected invites query error to be surfaced")
	}
}

func TestLoadOrgPageDataInvitesScanError(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(selectOrgNameRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"name"}).AddRow("Acme"))
	mock.ExpectQuery(selectOrgUsersRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "name", "role"}).
			AddRow(int64(1), "a@b.c", "Alice", "owner"))
	// created_at unparsable → scan error inside the invites loop.
	mock.ExpectQuery(selectOrgInvitesRe).WithArgs(int64(7)).
		WillReturnRows(sqlmock.NewRows([]string{"email", "note", "token", "created_at"}).
			AddRow("new@b.c", "note", "tok123", "not-a-time"))

	if _, err := loadOrgPageData(context.Background(), db, 7); err == nil {
		t.Fatalf("expected invites scan error to be surfaced")
	}
}

// --- handler-level: query error yields a clean 500, no panic ---

func TestApiKeysPageQueryErrorReturns500(t *testing.T) {
	db, mock := newMockDB(t)
	a := newTestAuth()
	iat := time.Now().Unix()

	// GetSession loads the session first...
	mock.ExpectQuery(selectSessionRe).WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 42, "org_abc", "a@b.c", "Alice", "owner"))
	// ...then loadKeyRows fails.
	mock.ExpectQuery(selectKeyRowsRe).WithArgs(int64(42)).
		WillReturnError(errors.New("db down"))

	r := reqWithSession(t, a, 5, iat)
	r.URL.Path = "/ui/keys"
	w := httptest.NewRecorder()

	apiKeysPage(db, a).ServeHTTP(w, r) // must not panic

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestOrgPageQueryErrorReturns500(t *testing.T) {
	db, mock := newMockDB(t)
	a := newTestAuth()
	iat := time.Now().Unix()

	mock.ExpectQuery(selectSessionRe).WithArgs(int64(5)).
		WillReturnRows(sessionRows(5, 42, "org_abc", "a@b.c", "Alice", "owner"))
	mock.ExpectQuery(selectOrgNameRe).WithArgs(int64(42)).
		WillReturnError(errors.New("db down"))

	r := reqWithSession(t, a, 5, iat)
	r.URL.Path = "/ui/org"
	w := httptest.NewRecorder()

	orgPage(db, a).ServeHTTP(w, r) // must not panic

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}
