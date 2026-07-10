package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// base is a fixed reference time so limiter tests are deterministic.
var rlBase = time.Unix(1700000000, 0)

func TestRateLimiterBlocksAfterBurstAndRecovers(t *testing.T) {
	rl := newRateLimiter(10, time.Minute)
	ip := "1.2.3.4"
	now := rlBase

	// First rlBurst failures are allowed through (not blocked before charging).
	for i := 0; i < 10; i++ {
		if rl.blocked(ip, now) {
			t.Fatalf("blocked at failure %d, want allowed within burst", i)
		}
		rl.fail(ip, now)
	}

	// The bucket is now empty: the next request from this IP is blocked.
	if !rl.blocked(ip, now) {
		t.Fatal("IP not blocked after exhausting the failure budget")
	}

	// A short time later a couple of tokens have refilled (10/min ≈ 1 token per
	// 6s), so the IP is allowed again.
	if rl.blocked(ip, now.Add(15*time.Second)) {
		t.Fatal("IP still blocked after partial refill")
	}

	// After a full window the bucket is back to full.
	if rl.blocked(ip, now.Add(time.Minute)) {
		t.Fatal("IP still blocked after a full window (should be fully refilled)")
	}
}

func TestRateLimiterSuccessNotCharged(t *testing.T) {
	rl := newRateLimiter(10, time.Minute)
	ip := "9.9.9.9"
	now := rlBase
	// Simulate many successful auths: the handler only calls blocked(), never
	// fail(), so the IP is never throttled no matter the volume.
	for i := 0; i < 1000; i++ {
		if rl.blocked(ip, now) {
			t.Fatalf("successful-auth IP was blocked at request %d", i)
		}
	}
}

func TestRateLimiterPerIPIsolation(t *testing.T) {
	rl := newRateLimiter(10, time.Minute)
	now := rlBase
	// Exhaust attacker's budget.
	for i := 0; i < 10; i++ {
		rl.fail("10.0.0.1", now)
	}
	if !rl.blocked("10.0.0.1", now) {
		t.Fatal("attacker IP should be blocked")
	}
	// A different IP is unaffected.
	if rl.blocked("10.0.0.2", now) {
		t.Fatal("innocent IP should not be blocked by another IP's failures")
	}
}

func TestRateLimiterSweepDropsIdleBuckets(t *testing.T) {
	rl := newRateLimiter(10, time.Minute)
	now := rlBase

	// An exhausted bucket (still refilling) must be kept; a fully-refilled
	// (idle) bucket must be swept.
	for i := 0; i < 10; i++ {
		rl.fail("busy", now)
	}
	rl.bucketFor("idle", now) // full bucket, never charged

	rl.mu.Lock()
	rl.sweep(now)
	_, busyKept := rl.buckets["busy"]
	_, idleKept := rl.buckets["idle"]
	rl.mu.Unlock()

	if !busyKept {
		t.Error("sweep dropped a still-throttled bucket")
	}
	if idleKept {
		t.Error("sweep kept a fully-refilled idle bucket")
	}

	// Once the busy bucket has fully refilled, a later sweep drops it too.
	rl.mu.Lock()
	rl.sweep(now.Add(2 * time.Minute))
	_, busyKeptLater := rl.buckets["busy"]
	rl.mu.Unlock()
	if busyKeptLater {
		t.Error("sweep kept a bucket that had fully refilled")
	}
}

func TestRateLimiterEvictsWhenAtCapacity(t *testing.T) {
	rl := newRateLimiter(10, time.Minute)
	now := rlBase

	// Fill to the cap with exhausted (non-idle) buckets so sweep can't reclaim,
	// forcing the hard map reset path in bucketFor.
	for i := 0; i < rlMaxIPs; i++ {
		ip := "10." + strconv.Itoa(i/65536%256) + "." + strconv.Itoa(i/256%256) + "." + strconv.Itoa(i%256)
		rl.fail(ip, now)
	}
	if len(rl.buckets) < rlMaxIPs {
		t.Fatalf("expected %d buckets, got %d", rlMaxIPs, len(rl.buckets))
	}
	// A new IP triggers eviction; the map is reset and the new IP gets a bucket.
	rl.fail("new.ip", now)
	if len(rl.buckets) > rlMaxIPs {
		t.Errorf("bucket map grew past cap: %d", len(rl.buckets))
	}
	if _, ok := rl.buckets["new.ip"]; !ok {
		t.Error("new IP was not tracked after eviction")
	}
}

func TestClientIP(t *testing.T) {
	t.Run("trusted proxy uses XFF first hop", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/logs", nil)
		r.RemoteAddr = "127.0.0.1:5555"
		r.Header.Set("X-Forwarded-For", "203.0.113.7, 10.0.0.1")
		if got := clientIP(r, true); got != "203.0.113.7" {
			t.Errorf("clientIP = %q, want first XFF hop", got)
		}
	})
	t.Run("untrusted proxy ignores XFF", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/logs", nil)
		r.RemoteAddr = "198.51.100.9:4444"
		r.Header.Set("X-Forwarded-For", "203.0.113.7")
		if got := clientIP(r, false); got != "198.51.100.9" {
			t.Errorf("clientIP = %q, want peer address (XFF must be ignored)", got)
		}
	})
	t.Run("no XFF falls back to peer", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/logs", nil)
		r.RemoteAddr = "192.0.2.44:1111"
		if got := clientIP(r, true); got != "192.0.2.44" {
			t.Errorf("clientIP = %q, want peer address", got)
		}
	})
}
