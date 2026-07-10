package server

import (
	"context"
	cryptoRand "crypto/rand"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"database/sql"
	"github.com/coreos/go-oidc/v3/oidc"
)

// ======== Session (signed cookie) ========

const (
	sessionCookieName = "gw_sess"
	stateCookieName   = "gw_oidc_state"
	nonceCookieName   = "gw_oidc_nonce"

	// sessionMaxAge is the single source of truth for how long a session
	// cookie is valid — used for both the cookie MaxAge and the verifyToken
	// expiry check so the two can never drift apart.
	sessionMaxAge = 30 * 24 * time.Hour

	// sessionCacheTTL bounds how long a DB-derived session (role/org/email)
	// is cached in-process before it is reloaded. Keeping it short means
	// revocations, role changes, and org switches take effect quickly while
	// still sparing the DB a query on every request.
	sessionCacheTTL = 30 * time.Second
)

// sessionValue is the fully-resolved session as seen by handlers. Authorization
// fields (OrgID/OrgKey/Email/Name/Role) are loaded fresh from the DB per request
// (behind a short cache) rather than trusted from the cookie, so changes take
// effect within sessionCacheTTL instead of at the next login.
type sessionValue struct {
	UserID   int64  `json:"uid"`
	OrgID    int64  `json:"oid"`
	OrgKey   string `json:"org"`
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Role     string `json:"role"`
	IssuedAt int64  `json:"iat"`
}

// sessionCookie is the slimmed, signed cookie payload: identity only. Everything
// else about the session is derived from the DB, so a stale cookie can never grant
// a stale org or role.
type sessionCookie struct {
	UserID   int64 `json:"uid"`
	IssuedAt int64 `json:"iat"`
}

// cachedUser is a sessionValue plus its cache expiry.
type cachedUser struct {
	sv      sessionValue
	expires time.Time
}

// sign/verify HMAC-SHA256 token with base64url payload.
// Token shape: base64url(payload) "." base64url(hmac-sha256(secret, payload)).
// HMAC (not sha256(secret||payload)) closes the length-extension weakness.
func signToken(secret []byte, payload []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func verifyToken(secret []byte, token string, maxAge time.Duration) (payload []byte, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, false
	}
	pRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(sig) != 32 {
		return nil, false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(pRaw)
	expected := mac.Sum(nil)
	if subtle.ConstantTimeCompare(sig, expected) != 1 {
		return nil, false
	}
	// Optional: expire based on iat in payload
	var sv sessionValue
	if err := json.Unmarshal(pRaw, &sv); err != nil {
		return nil, false
	}
	if maxAge > 0 && time.Since(time.Unix(sv.IssuedAt, 0)) > maxAge {
		return nil, false
	}
	return pRaw, true
}

func setCookie(w http.ResponseWriter, name, val string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    val,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(maxAge.Seconds()),
	})
}

func delCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		MaxAge:   -1,
		SameSite: http.SameSiteLaxMode,
	})
}

// randString returns a cryptographically-random string of length n over a
// 62-char alphabet. It uses rejection sampling to avoid the modulo bias of the
// old implementation, and panics if crypto/rand fails (a failing CSPRNG is
// unrecoverable and must never silently produce weak tokens).
func randString(n int) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	// Largest multiple of len(alphabet) that fits in a byte; bytes at or above
	// this threshold are rejected so every alphabet index is equally likely.
	const maxByte = 256 - (256 % len(alphabet))
	out := make([]byte, n)
	buf := make([]byte, 0, n)
	for i := 0; i < n; {
		if len(buf) == 0 {
			buf = make([]byte, n)
			if _, err := cryptoRand.Read(buf); err != nil {
				panic("randString: crypto/rand failed: " + err.Error())
			}
		}
		b := buf[len(buf)-1]
		buf = buf[:len(buf)-1]
		if int(b) >= maxByte {
			continue // reject to remove modulo bias
		}
		out[i] = alphabet[int(b)%len(alphabet)]
		i++
	}
	return string(out)
}

// safeRedirectPath validates a post-login redirect target taken from the
// untrusted state_redirect query parameter. To prevent open redirects it only
// permits same-origin absolute paths: the value must start with a single "/"
// and must not begin with "//" or "/\" (which browsers treat as protocol- or
// host-relative and can point at an attacker-controlled origin). Anything else
// falls back to "/".
func safeRedirectPath(dest string) string {
	if len(dest) == 0 || dest[0] != '/' {
		return "/"
	}
	if len(dest) > 1 && (dest[1] == '/' || dest[1] == '\\') {
		return "/"
	}
	return dest
}

// ======== OIDC (Google) ========

type Auth struct {
	OAuthConfig *oauth2ConfigShim
	Verifier    *oidc.IDTokenVerifier
	SessionKey  []byte

	// sessCache caches DB-derived sessions keyed by user ID with a short TTL
	// (sessionCacheTTL). Guarded by sessMu.
	sessMu    sync.Mutex
	sessCache map[int64]cachedUser
}

// We avoid importing a full oauth2 lib to keep deps minimal.
// This shim only builds auth URLs and exchanges code for tokens via POST.
type oauth2ConfigShim struct {
	ClientID     string
	ClientSecret string
	RedirectURL  string
	AuthURL      string
	TokenURL     string
	Scopes       []string
}

func (c *oauth2ConfigShim) AuthCodeURL(state, nonce string) string {
	v := url.Values{}
	v.Set("client_id", c.ClientID)
	v.Set("redirect_uri", c.RedirectURL)
	v.Set("response_type", "code")
	v.Set("scope", strings.Join(c.Scopes, " "))
	v.Set("state", state)
	v.Set("nonce", nonce)
	return c.AuthURL + "?" + v.Encode()
}

type tokenResp struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

func (c *oauth2ConfigShim) Exchange(ctx context.Context, code string) (*tokenResp, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.ClientSecret)
	form.Set("redirect_uri", c.RedirectURL)

	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("token exchange failed: %s", resp.Status)
	}
	var tr tokenResp
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, err
	}
	return &tr, nil
}

func InitAuth(ctx context.Context) (*Auth, error) {
	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_CLIENT_SECRET")
	redirectURL := os.Getenv("GOOGLE_REDIRECT_URL") // e.g. https://gateway.yourdomain.com/oidc/callback
	if clientID == "" || clientSecret == "" || redirectURL == "" {
		return nil, fmt.Errorf("missing GOOGLE_* env vars")
	}
	issuer := "https://accounts.google.com"

	// OIDC verifier
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: clientID})

	// Session key
	key := os.Getenv("SESSION_SECRET")
	if len(key) < 16 {
		return nil, fmt.Errorf("SESSION_SECRET must be set (>=16 bytes recommended)")
	}

	auth := &Auth{
		OAuthConfig: &oauth2ConfigShim{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
		},
		Verifier:   verifier,
		SessionKey: []byte(key),
		sessCache:  make(map[int64]cachedUser),
	}
	return auth, nil
}

// ======== HTTP Handlers for auth ========

func (a *Auth) HandleLogin(w http.ResponseWriter, r *http.Request) {
	state := randString(24)
	nonce := randString(24)
	setCookie(w, stateCookieName, state, 10*time.Minute)
	setCookie(w, nonceCookieName, nonce, 10*time.Minute)
	http.Redirect(w, r, a.OAuthConfig.AuthCodeURL(state, nonce), http.StatusFound)
}

func (a *Auth) HandleCallback(db *DB, w http.ResponseWriter, r *http.Request) {
	// --- Validate state ---
	stateCookie, err := r.Cookie(stateCookieName)
	if err != nil || stateCookie.Value == "" || r.URL.Query().Get("state") != stateCookie.Value {
		http.Error(w, "invalid state", http.StatusBadRequest)
		return
	}
	delCookie(w, stateCookieName)

	// --- Exchange code ---
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}
	tr, err := a.OAuthConfig.Exchange(r.Context(), code)
	if err != nil {
		http.Error(w, "exchange failed", http.StatusBadRequest)
		return
	}

	// --- Verify ID token ---
	idt, err := a.Verifier.Verify(r.Context(), tr.IDToken)
	if err != nil {
		http.Error(w, "id token invalid", http.StatusUnauthorized)
		return
	}
	var claims struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
		Name  string `json:"name"`
		Nonce string `json:"nonce"`
		Hd    string `json:"hd"`
	}
	if err := idt.Claims(&claims); err != nil {
		http.Error(w, "claims decode", http.StatusBadRequest)
		return
	}

	// --- Validate nonce ---
	nonceCookie, err := r.Cookie(nonceCookieName)
	if err != nil || nonceCookie.Value == "" || claims.Nonce != nonceCookie.Value {
		http.Error(w, "invalid nonce", http.StatusBadRequest)
		return
	}
	delCookie(w, nonceCookieName)

	// --- Local helper for issuing session + redirect ---
	issueSessionAndRedirect := func(userID, orgID int64, orgKey, email, name, role string) {
		// The user's org/role may have just changed (new user, invite accept);
		// drop any cached copy so the next request loads the fresh values.
		a.InvalidateSession(userID)
		sc := sessionCookie{
			UserID:   userID,
			IssuedAt: time.Now().Unix(),
		}
		raw, _ := json.Marshal(sc)
		token := signToken(a.SessionKey, raw)
		setCookie(w, sessionCookieName, token, sessionMaxAge)

		http.Redirect(w, r, safeRedirectPath(r.URL.Query().Get("state_redirect")), http.StatusFound)
	}

	// --- Check for invite cookie ---
	var inviteTok string
	if c, err := r.Cookie("invite_token"); err == nil && c.Value != "" {
		inviteTok = c.Value
		// clear it
		http.SetCookie(w, &http.Cookie{
			Name:     "invite_token",
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}

	// --- Try invite flow ---
	if inviteTok != "" {
		var inv struct {
			ID       int64
			OrgID    int64
			Email    string
			Accepted sql.NullTime
			Revoked  sql.NullTime
		}
		err := db.QueryRowContext(r.Context(), `
			SELECT id, org_id, email, accepted_at, revoked_at
			  FROM org_invites WHERE token = ?`, inviteTok).
			Scan(&inv.ID, &inv.OrgID, &inv.Email, &inv.Accepted, &inv.Revoked)
		if err == nil && !inv.Accepted.Valid && !inv.Revoked.Valid && strings.EqualFold(inv.Email, claims.Email) {
			// Ensure user exists or create
			var userID int64
			var role string
			errU := db.QueryRowContext(r.Context(), `
				SELECT id, role FROM users WHERE google_sub = ?`, claims.Sub).
				Scan(&userID, &role)
			if errU == sql.ErrNoRows {
				res, err := db.ExecContext(r.Context(), `
					INSERT INTO users (org_id, email, google_sub, name, role)
					VALUES (?, ?, ?, ?, 'member')`,
					inv.OrgID, claims.Email, claims.Sub, claims.Name)
				if err != nil {
					http.Error(w, "db create user", http.StatusInternalServerError)
					return
				}
				userID, _ = res.LastInsertId()
				role = "member"
			} else if errU != nil {
				http.Error(w, "db read user", http.StatusInternalServerError)
				return
			} else {
				// Update org if different
				_, err := db.ExecContext(r.Context(), `UPDATE users SET org_id=?, role='member' WHERE id=?`, inv.OrgID, userID)
				if err != nil {
					http.Error(w, "db update user org", http.StatusInternalServerError)
					return
				}
				role = "member"
			}
			// Mark invite accepted
			_, _ = db.ExecContext(r.Context(), `UPDATE org_invites SET accepted_at = NOW() WHERE id=?`, inv.ID)

			var orgKey string
			if err := db.QueryRowContext(r.Context(), `SELECT org_key FROM orgs WHERE id=?`, inv.OrgID).Scan(&orgKey); err != nil {
				http.Error(w, "db read org", http.StatusInternalServerError)
				return
			}
			issueSessionAndRedirect(userID, inv.OrgID, orgKey, claims.Email, claims.Name, role)
			return
		}
	}

	// --- No invite: existing user? ---
	var userID, orgID int64
	var orgKey, role string
	err = db.QueryRowContext(r.Context(), `
		SELECT u.id, u.org_id, o.org_key, u.role
		  FROM users u
		  JOIN orgs o ON o.id = u.org_id
		 WHERE u.google_sub = ?`,
		claims.Sub).Scan(&userID, &orgID, &orgKey, &role)
	if err == nil {
		issueSessionAndRedirect(userID, orgID, orgKey, claims.Email, claims.Name, role)
		return
	}
	if err != sql.ErrNoRows {
		http.Error(w, "db error: "+err.Error(), http.StatusInternalServerError)
		return
	}

	// --- Brand new user: create org and owner ---
	orgKey = "org_" + randString(10)
	res, err := db.ExecContext(r.Context(), `INSERT INTO orgs (org_key, name) VALUES (?, ?)`,
		orgKey, claims.Name+"'s org")
	if err != nil {
		http.Error(w, "db create org", http.StatusInternalServerError)
		return
	}
	orgID, _ = res.LastInsertId()
	res, err = db.ExecContext(r.Context(), `
		INSERT INTO users (org_id, email, google_sub, name, role)
		VALUES (?, ?, ?, ?, 'owner')`,
		orgID, claims.Email, claims.Sub, claims.Name)
	if err != nil {
		http.Error(w, "db create user", http.StatusInternalServerError)
		return
	}
	userID, _ = res.LastInsertId()
	role = "owner"

	issueSessionAndRedirect(userID, orgID, orgKey, claims.Email, claims.Name, role)
}

func (a *Auth) HandleLogout(w http.ResponseWriter, r *http.Request) {
	delCookie(w, sessionCookieName)
	http.Redirect(w, r, "/", http.StatusFound)
}

// GetSession returns the fully-resolved session or a zero value if the cookie is
// missing/invalid or the user no longer exists. The signed cookie only carries
// the user ID; role/org/email are loaded fresh from the DB (behind a short cache)
// so revocations, role changes, and org switches take effect within
// sessionCacheTTL rather than lingering for the life of the cookie.
func (a *Auth) GetSession(r *http.Request, db *DB) (sessionValue, bool) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return sessionValue{}, false
	}
	payload, ok := verifyToken(a.SessionKey, c.Value, sessionMaxAge)
	if !ok {
		return sessionValue{}, false
	}
	var sc sessionCookie
	if err := json.Unmarshal(payload, &sc); err != nil || sc.UserID == 0 {
		return sessionValue{}, false
	}
	return a.loadSession(r.Context(), db, sc.UserID, sc.IssuedAt)
}

// loadSession resolves a user ID to a full sessionValue, using the in-process
// cache when a fresh entry is present. A missing user row (deleted user) is
// treated as unauthenticated.
func (a *Auth) loadSession(ctx context.Context, db *DB, uid, iat int64) (sessionValue, bool) {
	a.sessMu.Lock()
	if ce, ok := a.sessCache[uid]; ok && time.Now().Before(ce.expires) {
		sv := ce.sv
		a.sessMu.Unlock()
		sv.IssuedAt = iat
		return sv, true
	}
	a.sessMu.Unlock()

	var sv sessionValue
	err := db.QueryRowContext(ctx, `
		SELECT u.id, u.org_id, o.org_key, u.email, u.name, u.role
		  FROM users u
		  JOIN orgs o ON o.id = u.org_id
		 WHERE u.id = ?`, uid).
		Scan(&sv.UserID, &sv.OrgID, &sv.OrgKey, &sv.Email, &sv.Name, &sv.Role)
	if err != nil {
		// Missing user (deleted), missing org, or a transient DB error: fail
		// closed. A deleted user loses access within the cache TTL.
		return sessionValue{}, false
	}

	a.sessMu.Lock()
	a.sessCache[uid] = cachedUser{sv: sv, expires: time.Now().Add(sessionCacheTTL)}
	a.sessMu.Unlock()

	sv.IssuedAt = iat
	return sv, true
}

// InvalidateSession drops the cached session for a user so the next request
// reloads role/org/email from the DB. Called whenever a user's org or role
// changes in-process (invite accept, org switch).
func (a *Auth) InvalidateSession(uid int64) {
	a.sessMu.Lock()
	delete(a.sessCache, uid)
	a.sessMu.Unlock()
}
