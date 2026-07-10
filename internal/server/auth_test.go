package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSignVerifyRoundtrip(t *testing.T) {
	secret := []byte("super-secret-session-key-0001")
	sv := sessionValue{UserID: 42, OrgID: 7, Email: "a@b.c", Role: "owner", IssuedAt: time.Now().Unix()}
	raw, _ := json.Marshal(sv)

	tok := signToken(secret, raw)
	got, ok := verifyToken(secret, tok, sessionMaxAge)
	if !ok {
		t.Fatalf("verifyToken rejected a freshly signed token")
	}
	if string(got) != string(raw) {
		t.Fatalf("payload mismatch: got %q want %q", got, raw)
	}
}

func TestVerifyTamperedPayload(t *testing.T) {
	secret := []byte("super-secret-session-key-0001")
	raw, _ := json.Marshal(sessionValue{UserID: 1, IssuedAt: time.Now().Unix()})
	tok := signToken(secret, raw)

	parts := strings.SplitN(tok, ".", 2)
	// Re-encode a different payload but keep the original signature.
	evil, _ := json.Marshal(sessionValue{UserID: 999, Role: "owner", IssuedAt: time.Now().Unix()})
	tampered := base64.RawURLEncoding.EncodeToString(evil) + "." + parts[1]

	if _, ok := verifyToken(secret, tampered, sessionMaxAge); ok {
		t.Fatalf("verifyToken accepted a tampered payload")
	}
}

func TestVerifyTamperedSig(t *testing.T) {
	secret := []byte("super-secret-session-key-0001")
	raw, _ := json.Marshal(sessionValue{UserID: 1, IssuedAt: time.Now().Unix()})
	tok := signToken(secret, raw)

	parts := strings.SplitN(tok, ".", 2)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[1])
	sig[0] ^= 0xFF // flip a bit
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(sig)

	if _, ok := verifyToken(secret, tampered, sessionMaxAge); ok {
		t.Fatalf("verifyToken accepted a tampered signature")
	}
}

func TestVerifyExpiredToken(t *testing.T) {
	secret := []byte("super-secret-session-key-0001")
	raw, _ := json.Marshal(sessionValue{UserID: 1, IssuedAt: time.Now().Add(-2 * time.Hour).Unix()})
	tok := signToken(secret, raw)

	if _, ok := verifyToken(secret, tok, time.Hour); ok {
		t.Fatalf("verifyToken accepted an expired token")
	}
	// Same token with a generous maxAge should verify.
	if _, ok := verifyToken(secret, tok, 24*time.Hour); !ok {
		t.Fatalf("verifyToken rejected a still-valid token")
	}
}

func TestVerifyWrongKey(t *testing.T) {
	raw, _ := json.Marshal(sessionValue{UserID: 1, IssuedAt: time.Now().Unix()})
	tok := signToken([]byte("key-one-aaaaaaaaaaaaaaaa"), raw)

	if _, ok := verifyToken([]byte("key-two-bbbbbbbbbbbbbbbb"), tok, sessionMaxAge); ok {
		t.Fatalf("verifyToken accepted a token signed with a different key")
	}
}

// TestLengthExtensionRejected is a regression test for the old
// sha256(secret||payload) construction. It confirms that a signature computed
// as a plain hash over secret||payload (the length-extension-prone form) is
// NOT accepted by the HMAC verifier.
func TestLengthExtensionRejected(t *testing.T) {
	secret := []byte("super-secret-session-key-0001")
	raw, _ := json.Marshal(sessionValue{UserID: 1, IssuedAt: time.Now().Unix()})

	// Forge a signature the old (broken) way.
	oldMac := sha256.Sum256(append(append([]byte{}, secret...), raw...))
	forged := base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(oldMac[:])

	if _, ok := verifyToken(secret, forged, sessionMaxAge); ok {
		t.Fatalf("verifyToken accepted a legacy sha256(secret||payload) signature")
	}

	// Also reject a token with extra bytes appended to a valid-prefix payload.
	valid := signToken(secret, raw)
	if _, ok := verifyToken(secret, valid+"AAAA", sessionMaxAge); ok {
		t.Fatalf("verifyToken accepted a token with appended bytes")
	}
}

func TestRandStringLengthAndCharset(t *testing.T) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	for _, n := range []int{0, 1, 10, 24, 64} {
		s := randString(n)
		if len(s) != n {
			t.Fatalf("randString(%d) length = %d", n, len(s))
		}
		for _, c := range s {
			if !strings.ContainsRune(alphabet, c) {
				t.Fatalf("randString produced out-of-charset rune %q", c)
			}
		}
	}
}

func TestRandStringUniqueness(t *testing.T) {
	seen := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		s := randString(24)
		if _, dup := seen[s]; dup {
			t.Fatalf("randString produced a duplicate within 1000 samples: %q", s)
		}
		seen[s] = struct{}{}
	}
}

func TestSetCookieSecurityFlags(t *testing.T) {
	rec := httptest.NewRecorder()
	setCookie(rec, "sess", "value123", time.Hour)
	res := rec.Result()
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != "sess" || c.Value != "value123" {
		t.Errorf("cookie name/value = %q/%q", c.Name, c.Value)
	}
	if !c.HttpOnly {
		t.Error("cookie must be HttpOnly")
	}
	if !c.Secure {
		t.Error("cookie must be Secure")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie SameSite = %v, want Lax", c.SameSite)
	}
	if c.Path != "/" {
		t.Errorf("cookie Path = %q, want /", c.Path)
	}
	if c.MaxAge != int(time.Hour.Seconds()) {
		t.Errorf("cookie MaxAge = %d, want %d", c.MaxAge, int(time.Hour.Seconds()))
	}
}

func TestDelCookieExpiresImmediately(t *testing.T) {
	rec := httptest.NewRecorder()
	delCookie(rec, "sess")
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Value != "" {
		t.Errorf("delCookie value = %q, want empty", c.Value)
	}
	if c.MaxAge >= 0 {
		t.Errorf("delCookie MaxAge = %d, want negative (immediate expiry)", c.MaxAge)
	}
	if !c.HttpOnly || !c.Secure {
		t.Error("delCookie must keep HttpOnly and Secure flags")
	}
}
