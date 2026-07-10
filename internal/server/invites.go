package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

var inviteAcceptedTpl = newPage("invite-accepted", `
{{define "content"}}
<div class="min-h-[60vh] grid place-items-center">
  <div class="w-full max-w-md rounded-lg border border-border bg-surface p-8 text-center">
    <div class="mx-auto grid place-items-center h-11 w-11 rounded-full border border-accent text-accent font-mono">
      <svg class="h-5 w-5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6L9 17l-5-5"/></svg>
    </div>
    <h1 class="mt-4 text-2xl font-semibold tracking-tight">You're in</h1>
    <p class="mt-2 text-sm text-muted">You've joined the organization.</p>
    <a href="/ui/logs" class="mt-6 inline-flex items-center gap-1.5 rounded-md border border-fg bg-fg px-4 py-2 text-sm font-medium text-accent-fg hover:opacity-90 transition-opacity">
      Go to logs
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg>
    </a>
  </div>
</div>
{{end}}`, nil)

func acceptInvitePage(db *DB, auth *Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok == "" {
			http.Error(w, "missing token", http.StatusBadRequest)
			return
		}

		// If not logged in, stash token and show login page.
		if _, ok := auth.GetSession(r, db); !ok {
			http.SetCookie(w, &http.Cookie{
				Name:     "invite_token",
				Value:    tok,
				Path:     "/",
				MaxAge:   600,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			http.Redirect(w, r, "/login?invite_token="+tok, http.StatusFound)
			return
		}

		// Already logged in → accept immediately
		sv, _ := auth.GetSession(r, db)
		if err := acceptInviteTx(r.Context(), db, sv, tok, sv.Email); err != nil {
			http.Error(w, "invite error: "+err.Error(), http.StatusBadRequest)
			return
		}
		// The user's org just changed. Drop the cached session so the next
		// request (and the redirect to /ui/logs) resolves the new org instead
		// of the stale one. The signed cookie is identity-only, so no cookie
		// re-issue is needed — the org is always derived fresh from the DB.
		auth.InvalidateSession(sv.UserID)
		_ = inviteAcceptedTpl.ExecuteTemplate(w, "base", struct{ chrome }{
			chrome: newChrome("Joined · console.log(server)", "auth", "", false),
		})
	}
}

// Accept invite for the *already authenticated* user sv.
func acceptInviteTx(ctx context.Context, db *DB, sv sessionValue, token string, enforceEmail string) error {
	// Load invite
	var inv struct {
		ID       int64
		OrgID    int64
		Email    string
		Accepted sql.NullTime
		Revoked  sql.NullTime
	}
	err := db.QueryRowContext(ctx, `
        SELECT id, org_id, email, accepted_at, revoked_at
          FROM org_invites
         WHERE token = ?`, token).
		Scan(&inv.ID, &inv.OrgID, &inv.Email, &inv.Accepted, &inv.Revoked)
	if err != nil {
		return errors.New("invalid invite")
	}
	if inv.Accepted.Valid || inv.Revoked.Valid {
		return errors.New("invite already used or revoked")
	}
	if enforceEmail != "" && !strings.EqualFold(inv.Email, enforceEmail) {
		return errors.New("invite email does not match logged-in user")
	}

	// Move this user into the invited org as member (or set if new)
	if sv.UserID == 0 {
		return errors.New("no user in session")
	}
	_, err = db.ExecContext(ctx, `UPDATE users SET org_id=?, role='member' WHERE id=?`, inv.OrgID, sv.UserID)
	if err != nil {
		return err
	}

	// Mark invite accepted
	_, err = db.ExecContext(ctx, `UPDATE org_invites SET accepted_at = NOW() WHERE id=?`, inv.ID)
	return err
}
