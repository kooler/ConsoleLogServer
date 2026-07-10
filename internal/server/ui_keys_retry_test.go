package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/go-sql-driver/mysql"
)

const insertAPIKeyRe = `INSERT INTO api_keys`

// A successful insert on the first try returns a well-formed one-time key.
func TestCreateAPIKeyWithRetrySuccessFirstTry(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectExec(insertAPIKeyRe).
		WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg(), int64(5), "note").
		WillReturnResult(sqlmock.NewResult(1, 1))

	full, err := createAPIKeyWithRetry(context.Background(), db, 42, 5, "note")
	if err != nil {
		t.Fatalf("createAPIKeyWithRetry: %v", err)
	}
	if !strings.HasPrefix(full, "ak_live_") || !strings.Contains(full, ".") {
		t.Fatalf("malformed key: %q", full)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

// A duplicate-prefix collision on the first insert must be retried with a fresh
// suffix, and succeed on the second attempt.
func TestCreateAPIKeyWithRetryRetriesOnDuplicate(t *testing.T) {
	db, mock := newMockDB(t)
	dup := &mysql.MySQLError{Number: mysqlErrDupEntry, Message: "Duplicate entry"}
	mock.ExpectExec(insertAPIKeyRe).
		WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg(), int64(5), "note").
		WillReturnError(dup)
	mock.ExpectExec(insertAPIKeyRe).
		WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg(), int64(5), "note").
		WillReturnResult(sqlmock.NewResult(1, 1))

	full, err := createAPIKeyWithRetry(context.Background(), db, 42, 5, "note")
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if !strings.HasPrefix(full, "ak_live_") {
		t.Fatalf("malformed key: %q", full)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

// Persistent collisions must give up after the max attempts with a clean error,
// not loop forever.
func TestCreateAPIKeyWithRetryGivesUp(t *testing.T) {
	db, mock := newMockDB(t)
	dup := &mysql.MySQLError{Number: mysqlErrDupEntry, Message: "Duplicate entry"}
	for i := 0; i < 3; i++ {
		mock.ExpectExec(insertAPIKeyRe).
			WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg(), int64(5), "note").
			WillReturnError(dup)
	}

	_, err := createAPIKeyWithRetry(context.Background(), db, 42, 5, "note")
	if err == nil {
		t.Fatalf("expected error after exhausting retries")
	}
	if !strings.Contains(err.Error(), "unique api key prefix") {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

// A non-duplicate DB error is returned immediately without retrying.
func TestCreateAPIKeyWithRetryNonDupErrorNoRetry(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectExec(insertAPIKeyRe).
		WithArgs(int64(42), sqlmock.AnyArg(), sqlmock.AnyArg(), int64(5), "note").
		WillReturnError(errors.New("connection refused"))

	if _, err := createAPIKeyWithRetry(context.Background(), db, 42, 5, "note"); err == nil {
		t.Fatalf("expected error to be surfaced")
	}
	// Only one insert should have been attempted (no retry on non-dup errors).
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("expectations: %v", err)
	}
}

func TestIsDupPrefixErr(t *testing.T) {
	if !isDupPrefixErr(&mysql.MySQLError{Number: mysqlErrDupEntry}) {
		t.Fatalf("1062 should be detected as duplicate")
	}
	if isDupPrefixErr(&mysql.MySQLError{Number: 1045}) {
		t.Fatalf("1045 should not be a duplicate")
	}
	if isDupPrefixErr(errors.New("plain")) {
		t.Fatalf("plain error should not be a duplicate")
	}
	if isDupPrefixErr(nil) {
		t.Fatalf("nil should not be a duplicate")
	}
}
