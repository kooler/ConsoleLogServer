package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/argon2id"
)

// Row loaded from api_keys join orgs
type apiKeyRow struct {
	OrgKey  string
	KeyHash string
	Revoked sql.NullTime
}

// argon2id verification is expensive (~64 MB + CPU per call) and was running on
// every ingest request. Cache successful verifications keyed by the SHA-256 of
// the presented token. A revoked or rotated key keeps working for up to TTL.
const (
	apiKeyCacheTTL = 5 * time.Minute
	apiKeyCacheMax = 10000

	// Negative cache: failed verifications are remembered briefly so a flood of
	// the *same* garbage token skips the DB lookup and the expensive argon2
	// comparison entirely. Kept short so a key that starts working (e.g. a race
	// with creation) is not locked out for long.
	apiKeyNegTTL = time.Minute
	apiKeyNegMax = 10000
)

type apiKeyCacheEntry struct {
	orgKey  string
	prefix  string // stored key_prefix (suffix), so revoke can target entries
	expires time.Time
}

var (
	apiKeyCacheMu sync.Mutex
	apiKeyCache   = make(map[string]apiKeyCacheEntry)

	apiKeyNegMu    sync.Mutex
	apiKeyNegCache = make(map[string]time.Time) // sha256(presented) → expiry
)

func apiKeyCacheKey(presented string) string {
	h := sha256.Sum256([]byte(presented))
	return hex.EncodeToString(h[:])
}

func apiKeyCacheLookup(presented string) (string, bool) {
	k := apiKeyCacheKey(presented)
	apiKeyCacheMu.Lock()
	defer apiKeyCacheMu.Unlock()
	e, ok := apiKeyCache[k]
	if !ok {
		return "", false
	}
	if time.Now().After(e.expires) {
		delete(apiKeyCache, k)
		return "", false
	}
	return e.orgKey, true
}

func apiKeyCacheStore(presented, orgKey, prefix string) {
	k := apiKeyCacheKey(presented)
	apiKeyCacheMu.Lock()
	defer apiKeyCacheMu.Unlock()
	if len(apiKeyCache) >= apiKeyCacheMax {
		now := time.Now()
		for kk, vv := range apiKeyCache {
			if now.After(vv.expires) {
				delete(apiKeyCache, kk)
			}
		}
		if len(apiKeyCache) >= apiKeyCacheMax {
			apiKeyCache = make(map[string]apiKeyCacheEntry)
		}
	}
	apiKeyCache[k] = apiKeyCacheEntry{orgKey: orgKey, prefix: prefix, expires: time.Now().Add(apiKeyCacheTTL)}
}

// apiKeyCacheInvalidatePrefix drops every positive-cache entry for the given
// key_prefix (suffix). Revocation only knows the prefix, not the secret (and so
// not the cache key), so we scan. Called on revoke to make revocation take
// effect in-process immediately rather than after the positive-cache TTL.
func apiKeyCacheInvalidatePrefix(prefix string) {
	apiKeyCacheMu.Lock()
	defer apiKeyCacheMu.Unlock()
	for k, e := range apiKeyCache {
		if e.prefix == prefix {
			delete(apiKeyCache, k)
		}
	}
}

func apiKeyNegLookup(presented string) bool {
	k := apiKeyCacheKey(presented)
	apiKeyNegMu.Lock()
	defer apiKeyNegMu.Unlock()
	exp, ok := apiKeyNegCache[k]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(apiKeyNegCache, k)
		return false
	}
	return true
}

func apiKeyNegStore(presented string) {
	k := apiKeyCacheKey(presented)
	apiKeyNegMu.Lock()
	defer apiKeyNegMu.Unlock()
	if len(apiKeyNegCache) >= apiKeyNegMax {
		now := time.Now()
		for kk, exp := range apiKeyNegCache {
			if now.After(exp) {
				delete(apiKeyNegCache, kk)
			}
		}
		if len(apiKeyNegCache) >= apiKeyNegMax {
			apiKeyNegCache = make(map[string]time.Time)
		}
	}
	apiKeyNegCache[k] = time.Now().Add(apiKeyNegTTL)
}

func (db *DB) verifyAPIKey(ctx context.Context, presented string) (string, bool) {
	presented = strings.TrimSpace(presented)
	if presented == "" {
		log.Println("no api key presented")
		return "", false
	}

	if orgKey, ok := apiKeyCacheLookup(presented); ok {
		return orgKey, true
	}
	// A recently-rejected token skips the DB lookup and argon2 comparison.
	if apiKeyNegLookup(presented) {
		return "", false
	}

	parts := strings.SplitN(presented, ".", 2)
	if len(parts) != 2 {
		log.Println("incorrect api key format")
		apiKeyNegStore(presented)
		return "", false
	}
	keyPrefix := parts[0] // e.g. "ak_live_9X2f"
	secret := parts[1]
	if !strings.HasPrefix(keyPrefix, "ak_") || secret == "" {
		log.Println("invalid api key format prefix")
		apiKeyNegStore(presented)
		return "", false
	}

	keyPrefixParts := strings.SplitN(keyPrefix, "_", 3)
	if len(keyPrefixParts) != 3 {
		log.Println("invalid api key prefix parts")
		apiKeyNegStore(presented)
		return "", false
	}

	key := keyPrefixParts[2]

	var row apiKeyRow
	err := db.QueryRowContext(ctx, `
		SELECT o.org_key, k.key_hash, k.revoked_at
		  FROM api_keys k
		  JOIN orgs o ON o.id = k.org_id
		 WHERE k.key_prefix = ?`,
		key,
	).Scan(&row.OrgKey, &row.KeyHash, &row.Revoked)
	if err != nil {
		// Only a definitive "no such key" is a real auth failure worth negative
		// caching. Transient errors (context cancellation on client disconnect,
		// query timeouts, connection blips) must NOT poison the cache — the
		// presented key may well be valid, and caching it as bad would reject a
		// valid key for apiKeyNegTTL even after the DB recovers.
		if errors.Is(err, sql.ErrNoRows) {
			log.Println("api key not found: ", key)
			apiKeyNegStore(presented)
		} else {
			log.Println("api key lookup error: ", key, err)
		}
		return "", false
	}
	if row.Revoked.Valid {
		log.Println("api key revoked: ", key)
		apiKeyNegStore(presented)
		return "", false
	}

	match, _ := argon2id.ComparePasswordAndHash(secret, row.KeyHash)
	if !match {
		log.Println("api key secret does not match")
		apiKeyNegStore(presented)
		return "", false
	}

	apiKeyCacheStore(presented, row.OrgKey, key)
	return row.OrgKey, true
}
