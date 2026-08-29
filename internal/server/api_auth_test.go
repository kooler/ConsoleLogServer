package server

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/alexedwards/argon2id"
)

// resetAPIKeyCaches clears the process-global caches so tests don't leak state
// into one another.
func resetAPIKeyCaches() {
	apiKeyCacheMu.Lock()
	apiKeyCache = make(map[string]apiKeyCacheEntry)
	apiKeyCacheMu.Unlock()
	apiKeyNegMu.Lock()
	apiKeyNegCache = make(map[string]time.Time)
	apiKeyNegMu.Unlock()
}

const selectAPIKeyRe = `SELECT o.org_key, k.key_hash, k.revoked_at`

// A single garbage key that reaches the DB (well-formed prefix) must only hit
// the DB + argon2 once; the negative cache serves the repeat.
func TestNegativeCacheAvoidsSecondDBCall(t *testing.T) {
	resetAPIKeyCaches()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	// Exactly ONE query is permitted. A second DB hit fails as "unexpected".
	mock.ExpectQuery(selectAPIKeyRe).
		WithArgs("deadbeef").
		WillReturnError(sql.ErrNoRows)

	const token = "ak_live_deadbeef.someBogusSecret"
	if _, ok := db.verifyAPIKey(context.Background(), token); ok {
		t.Fatal("verifyAPIKey accepted a non-existent key")
	}
	// Second call: served from the negative cache, no DB query.
	if _, ok := db.verifyAPIKey(context.Background(), token); ok {
		t.Fatal("verifyAPIKey accepted a non-existent key on retry")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (negative cache should avoid a 2nd query): %v", err)
	}
}

// A transient DB error (client disconnect / timeout / connection blip — anything
// other than sql.ErrNoRows) must NOT be negative-cached: the presented key may be
// valid, so a retry once the DB recovers must still consult the DB and succeed.
func TestTransientDBErrorDoesNotPoisonNegativeCache(t *testing.T) {
	resetAPIKeyCaches()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	const secret = "topsecret-value"
	hash := hashAPIKeySecret(secret)
	const token = "ak_live_9X2fQh." + secret

	// First lookup fails with a transient error; second must still reach the DB
	// (proving the token was not negative-cached) and then succeed.
	mock.ExpectQuery(selectAPIKeyRe).WithArgs("9X2fQh").WillReturnError(context.Canceled)
	mock.ExpectQuery(selectAPIKeyRe).WithArgs("9X2fQh").
		WillReturnRows(sqlmock.NewRows([]string{"org_key", "key_hash", "revoked_at"}).
			AddRow("org_live", hash, nil))

	if _, ok := db.verifyAPIKey(context.Background(), token); ok {
		t.Fatal("verifyAPIKey should fail on a transient DB error")
	}
	if apiKeyNegLookup(token) {
		t.Fatal("transient DB error must not populate the negative cache")
	}
	if org, ok := db.verifyAPIKey(context.Background(), token); !ok || org != "org_live" {
		t.Fatalf("retry after transient error = (%q, %v), want (org_live, true)", org, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (retry must re-query, not serve from neg cache): %v", err)
	}
}

// Malformed keys never reach the DB at all, and the negative cache short-circuits
// repeats of the same garbage.
func TestVerifyMalformedKeyNoDBCall(t *testing.T) {
	resetAPIKeyCaches()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	// No ExpectQuery: any DB call is unexpected and fails the test.
	for i := 0; i < 3; i++ {
		if _, ok := db.verifyAPIKey(context.Background(), "not-a-valid-key"); ok {
			t.Fatal("verifyAPIKey accepted a malformed key")
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations: %v", err)
	}
}

// A valid key is served from the positive cache on repeat, and revoke clears the
// cache so the next verification re-consults the DB.
func TestPositiveCacheAndRevokeInvalidation(t *testing.T) {
	resetAPIKeyCaches()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	const secret = "topsecret-value"
	hash := hashAPIKeySecret(secret)
	const token = "ak_live_9X2fQh." + secret

	rows := func() *sqlmock.Rows {
		return sqlmock.NewRows([]string{"org_key", "key_hash", "revoked_at"}).
			AddRow("org_live", hash, nil)
	}
	// Two queries expected: the first load and the reload after invalidation.
	mock.ExpectQuery(selectAPIKeyRe).WithArgs("9X2fQh").WillReturnRows(rows())
	mock.ExpectQuery(selectAPIKeyRe).WithArgs("9X2fQh").WillReturnRows(rows())

	if org, ok := db.verifyAPIKey(context.Background(), token); !ok || org != "org_live" {
		t.Fatalf("first verify = (%q, %v), want (org_live, true)", org, ok)
	}
	// Second verify: positive-cache hit, no DB query.
	if org, ok := db.verifyAPIKey(context.Background(), token); !ok || org != "org_live" {
		t.Fatalf("cached verify = (%q, %v), want (org_live, true)", org, ok)
	}

	// Revoke clears the cache entry by prefix; the next verify must re-query.
	apiKeyCacheInvalidatePrefix("9X2fQh")
	if org, ok := db.verifyAPIKey(context.Background(), token); !ok || org != "org_live" {
		t.Fatalf("post-invalidate verify = (%q, %v), want (org_live, true)", org, ok)
	}

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (expected exactly two queries): %v", err)
	}
}

// The positive cache is bounded: at capacity it first reclaims expired entries,
// and if that doesn't help it resets entirely. Either way a fresh store succeeds
// and the map never grows past the cap.
func TestPositiveCacheEviction(t *testing.T) {
	resetAPIKeyCaches()

	// Fill to capacity with already-expired entries, then store one more: the
	// expired-reclaim branch should make room without a full reset.
	apiKeyCacheMu.Lock()
	past := time.Now().Add(-time.Hour)
	for i := 0; i < apiKeyCacheMax; i++ {
		apiKeyCache["expired-"+strconv.Itoa(i)] = apiKeyCacheEntry{expires: past}
	}
	apiKeyCacheMu.Unlock()

	apiKeyCacheStore("fresh-token", "org_fresh", "PfX")
	if org, ok := apiKeyCacheLookup("fresh-token"); !ok || org != "org_fresh" {
		t.Fatalf("after reclaim store, lookup = (%q, %v), want (org_fresh, true)", org, ok)
	}
	apiKeyCacheMu.Lock()
	n := len(apiKeyCache)
	apiKeyCacheMu.Unlock()
	if n > apiKeyCacheMax {
		t.Fatalf("cache grew past cap after reclaim: %d", n)
	}

	// Now fill to capacity with live (non-expired) entries: reclaim can't help,
	// so store triggers a full reset and still records the new key.
	apiKeyCacheMu.Lock()
	future := time.Now().Add(time.Hour)
	for i := 0; i < apiKeyCacheMax; i++ {
		apiKeyCache["live-"+strconv.Itoa(i)] = apiKeyCacheEntry{expires: future}
	}
	apiKeyCacheMu.Unlock()

	apiKeyCacheStore("fresh2", "org_fresh2", "PfY")
	if org, ok := apiKeyCacheLookup("fresh2"); !ok || org != "org_fresh2" {
		t.Fatalf("after reset store, lookup = (%q, %v), want (org_fresh2, true)", org, ok)
	}
	apiKeyCacheMu.Lock()
	n = len(apiKeyCache)
	apiKeyCacheMu.Unlock()
	if n > apiKeyCacheMax {
		t.Fatalf("cache grew past cap after reset: %d", n)
	}
}

// The negative cache is bounded the same way as the positive cache.
func TestNegativeCacheEviction(t *testing.T) {
	resetAPIKeyCaches()

	apiKeyNegMu.Lock()
	past := time.Now().Add(-time.Hour)
	for i := 0; i < apiKeyNegMax; i++ {
		apiKeyNegCache["expired-"+strconv.Itoa(i)] = past
	}
	apiKeyNegMu.Unlock()

	apiKeyNegStore("bad-token")
	if !apiKeyNegLookup("bad-token") {
		t.Fatal("after reclaim store, negative lookup should hit")
	}
	apiKeyNegMu.Lock()
	n := len(apiKeyNegCache)
	apiKeyNegMu.Unlock()
	if n > apiKeyNegMax {
		t.Fatalf("negative cache grew past cap after reclaim: %d", n)
	}

	apiKeyNegMu.Lock()
	future := time.Now().Add(time.Hour)
	for i := 0; i < apiKeyNegMax; i++ {
		apiKeyNegCache["live-"+strconv.Itoa(i)] = future
	}
	apiKeyNegMu.Unlock()

	apiKeyNegStore("bad2")
	if !apiKeyNegLookup("bad2") {
		t.Fatal("after reset store, negative lookup should hit")
	}
	apiKeyNegMu.Lock()
	n = len(apiKeyNegCache)
	apiKeyNegMu.Unlock()
	if n > apiKeyNegMax {
		t.Fatalf("negative cache grew past cap after reset: %d", n)
	}
}

// Secrets hashed in the current format verify, and a wrong secret does not.
func TestHashAPIKeySecretRoundTrip(t *testing.T) {
	const secret = "topsecret-value"
	stored := hashAPIKeySecret(secret)

	if !strings.HasPrefix(stored, apiKeySHA256Prefix) {
		t.Fatalf("stored hash = %q, want %q prefix", stored, apiKeySHA256Prefix)
	}
	ok, legacy := verifyAPIKeySecret(secret, stored)
	if !ok || legacy {
		t.Errorf("verify(correct) = (%v, %v), want (true, false)", ok, legacy)
	}
	if ok, _ := verifyAPIKeySecret("wrong-value", stored); ok {
		t.Error("verify(wrong) = true, want false")
	}
	// A truncated/corrupt stored hash must fail closed, not panic.
	if ok, _ := verifyAPIKeySecret(secret, apiKeySHA256Prefix+"zzzz"); ok {
		t.Error("verify(corrupt hash) = true, want false")
	}
}

// argon2id hashes verify, report legacy, and are rewritten in the current
// format on the next successful verification.
func TestLegacyArgon2HashVerifiesAndUpgrades(t *testing.T) {
	resetAPIKeyCaches()
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	db := &DB{rawDB}

	const secret = "topsecret-value"
	legacyHash, err := argon2id.CreateHash(secret, argon2id.DefaultParams)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if ok, legacy := verifyAPIKeySecret(secret, legacyHash); !ok || !legacy {
		t.Fatalf("verify(legacy) = (%v, %v), want (true, true)", ok, legacy)
	}
	if ok, _ := verifyAPIKeySecret("wrong-value", legacyHash); ok {
		t.Error("verify(wrong, legacy) = true, want false")
	}

	mock.ExpectQuery(selectAPIKeyRe).WithArgs("9X2fQh").
		WillReturnRows(sqlmock.NewRows([]string{"org_key", "key_hash", "revoked_at"}).
			AddRow("org_live", legacyHash, nil))
	mock.ExpectExec(`UPDATE api_keys SET key_hash`).
		WithArgs(hashAPIKeySecret(secret), "9X2fQh").
		WillReturnResult(sqlmock.NewResult(0, 1))

	if org, ok := db.verifyAPIKey(context.Background(), "ak_live_9X2fQh."+secret); !ok || org != "org_live" {
		t.Fatalf("verify = (%q, %v), want (org_live, true)", org, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("db expectations (query then in-place hash upgrade): %v", err)
	}
}
