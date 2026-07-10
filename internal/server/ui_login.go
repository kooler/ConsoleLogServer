package server

import (
	"net/http"
)

var loginTpl = newPage("login", `
{{define "content"}}
<div class="min-h-[60vh] grid place-items-center">
  <div class="w-full max-w-md rounded-lg border border-border bg-surface p-8">
    <div class="font-mono text-xs uppercase tracking-widest text-faint mb-3">// authenticate</div>
    <h1 class="text-2xl font-semibold tracking-tight">Sign in</h1>
    <p class="mt-2 text-sm text-muted">Sign in with Google to access your logs and organization settings.</p>
    <form method="GET" action="/login/google" class="mt-6">
      {{if .InviteToken}}<input type="hidden" name="invite_token" value="{{.InviteToken}}"/>{{end}}
      <button type="submit" class="w-full inline-flex items-center justify-center gap-2 rounded-md border border-fg bg-fg px-4 py-2.5 text-sm font-medium text-accent-fg hover:opacity-90 transition-opacity">
        <svg class="h-4 w-4" viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M21.35 11.1H12v3.83h5.35c-.23 1.4-1.63 4.11-5.35 4.11-3.22 0-5.85-2.66-5.85-5.94S8.78 7.16 12 7.16c1.83 0 3.06.78 3.76 1.45l2.56-2.47C16.7 4.6 14.55 3.7 12 3.7 6.98 3.7 2.9 7.78 2.9 12.8s4.08 9.1 9.1 9.1c5.25 0 8.73-3.69 8.73-8.89 0-.6-.06-1.06-.15-1.51z"/></svg>
        Continue with Google
      </button>
    </form>
  </div>
</div>
{{end}}
`, nil)

type loginData struct {
	chrome
	InviteToken string
}

func loginPage(auth *Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// If invite_token is on URL, keep it in a short-lived cookie so callback can read it.
		if tok := r.URL.Query().Get("invite_token"); tok != "" {
			http.SetCookie(w, &http.Cookie{
				Name:     "invite_token",
				Value:    tok,
				Path:     "/",
				MaxAge:   600, // 10 minutes
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
		}
		_ = loginTpl.ExecuteTemplate(w, "base", loginData{
			chrome:      newChrome("Sign in · console.log(server)", "auth", "", false),
			InviteToken: r.URL.Query().Get("invite_token"),
		})
	}
}
