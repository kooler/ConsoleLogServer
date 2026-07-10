package server

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// authFailLimiter throttles authentication *failures* per client IP on the API
// endpoints (/ingest, /api/logs). Its purpose is to blunt an argon2 DoS: an
// attacker spraying garbage API keys (each unique, so the negative cache does
// not help) is capped at rlBurst failures per rlWindow, after which further
// requests from that IP are rejected with 429 *before* any DB lookup or argon2
// comparison runs. A client presenting a valid key is never charged, so
// legitimate high-volume ingest is unaffected.
const (
	rlBurst  = 10          // max burst of auth failures per IP
	rlWindow = time.Minute // rlBurst failures are allowed per this window
	rlMaxIPs = 100000      // hard cap on tracked IPs; oldest idle entries are swept
)

// tokenBucket is a classic leaky/token bucket: tokens refill continuously at
// refill/sec up to burst, and each auth failure consumes one token.
type tokenBucket struct {
	tokens float64
	last   time.Time
}

type rateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*tokenBucket
	burst   float64
	refill  float64 // tokens per second
}

func newRateLimiter(burst int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		buckets: make(map[string]*tokenBucket),
		burst:   float64(burst),
		refill:  float64(burst) / window.Seconds(),
	}
}

// authFailLimiter is the process-wide limiter for API auth failures.
var authFailLimiter = newRateLimiter(rlBurst, rlWindow)

// bucketFor returns the bucket for ip, creating a full one on first use. Callers
// must hold rl.mu. It also refills the bucket based on elapsed time.
func (rl *rateLimiter) bucketFor(ip string, now time.Time) *tokenBucket {
	b, ok := rl.buckets[ip]
	if !ok {
		if len(rl.buckets) >= rlMaxIPs {
			rl.sweep(now)
			if len(rl.buckets) >= rlMaxIPs {
				rl.buckets = make(map[string]*tokenBucket)
			}
		}
		b = &tokenBucket{tokens: rl.burst, last: now}
		rl.buckets[ip] = b
		return b
	}
	// Refill proportional to elapsed time, capped at burst.
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * rl.refill
		if b.tokens > rl.burst {
			b.tokens = rl.burst
		}
		b.last = now
	}
	return b
}

// sweep drops fully-refilled (idle) buckets. Callers must hold rl.mu.
func (rl *rateLimiter) sweep(now time.Time) {
	for ip, b := range rl.buckets {
		refilled := b.tokens + now.Sub(b.last).Seconds()*rl.refill
		if refilled >= rl.burst {
			delete(rl.buckets, ip)
		}
	}
}

// blocked reports whether ip has exhausted its failure budget. It does not
// consume a token — call it before doing expensive verification work so a
// throttled IP is rejected without touching the DB or argon2.
func (rl *rateLimiter) blocked(ip string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return rl.bucketFor(ip, now).tokens < 1
}

// fail records one auth failure for ip, consuming a token.
func (rl *rateLimiter) fail(ip string, now time.Time) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	b := rl.bucketFor(ip, now)
	b.tokens--
	if b.tokens < 0 {
		b.tokens = 0
	}
}

// clientIP extracts the client IP for rate-limiting. The X-Forwarded-For first
// hop is trusted only when TRUST_PROXY=1 (env), because otherwise a client can
// forge the header to evade or poison the limiter. Without a trusted proxy the
// TCP peer address is used.
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.SplitN(xff, ",", 2)[0])
			if first != "" {
				return first
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
