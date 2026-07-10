package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
)

// csrfFormField is the hidden-input / form-value name carrying the CSRF token
// on every state-changing UI POST.
const csrfFormField = "csrf_token"

// csrfToken derives a stateless CSRF token bound to a session's identity
// (user ID + issued-at). It is deterministic for a given session, so no
// server-side storage is needed: an attacker cannot forge it without the
// SessionKey, and a token minted for one session cannot be replayed against
// another because uid/iat differ. Shape mirrors the session token —
// base64url(HMAC-SHA256(key, "csrf|uid|iat")).
func csrfToken(key []byte, uid, iat int64) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("csrf|" + strconv.FormatInt(uid, 10) + "|" + strconv.FormatInt(iat, 10)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyCSRF constant-time compares a presented token against the one expected
// for the (uid, iat) session identity.
func verifyCSRF(key []byte, uid, iat int64, presented string) bool {
	want := csrfToken(key, uid, iat)
	return hmac.Equal([]byte(presented), []byte(want))
}

// CSRFToken returns the CSRF token for a resolved session, for embedding as a
// hidden form input.
func (a *Auth) CSRFToken(sv sessionValue) string {
	return csrfToken(a.SessionKey, sv.UserID, sv.IssuedAt)
}

// CheckCSRF validates the csrf_token form field on a UI POST against the token
// derived from the caller's session. Returns true only on an exact match.
func (a *Auth) CheckCSRF(sv sessionValue, r *http.Request) bool {
	return verifyCSRF(a.SessionKey, sv.UserID, sv.IssuedAt, r.FormValue(csrfFormField))
}
