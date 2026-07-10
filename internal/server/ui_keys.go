package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/go-sql-driver/mysql"
)

// mysqlErrDupEntry is MySQL's error code for a duplicate value on a UNIQUE key.
const mysqlErrDupEntry = 1062

// isDupPrefixErr reports whether err is a MySQL duplicate-key violation, i.e. the
// generated key_prefix collided with the uq_api_keys_prefix unique constraint.
func isDupPrefixErr(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == mysqlErrDupEntry
}

// createAPIKeyWithRetry generates a new API key and inserts it, retrying with a
// fresh random suffix if the public prefix collides with the uq_api_keys_prefix
// unique constraint. It returns the full one-time key string on success. A
// non-duplicate DB error is returned immediately; exhausting all attempts yields
// a clean error rather than looping forever.
func createAPIKeyWithRetry(ctx context.Context, db *DB, orgID, createdBy int64, note string) (string, error) {
	const maxAttempts = 3
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		suffix := randString(6)  // e.g. "9X2fQh"
		secret := randString(24) // long secret
		full := "ak_live_" + suffix + "." + secret

		hash, err := argon2id.CreateHash(secret, argon2id.DefaultParams)
		if err != nil {
			return "", fmt.Errorf("hash api key: %w", err)
		}
		_, err = db.ExecContext(ctx,
			`INSERT INTO api_keys (org_id, key_prefix, key_hash, created_by, note) VALUES (?, ?, ?, ?, ?)`,
			orgID, suffix, hash, createdBy, note)
		if err == nil {
			return full, nil
		}
		if !isDupPrefixErr(err) {
			return "", err
		}
		lastErr = err // prefix collided — try a fresh suffix
	}
	return "", fmt.Errorf("could not generate a unique api key prefix after %d attempts: %w", maxAttempts, lastErr)
}

type keyRow struct {
	ID        int64
	Prefix    string // stored suffix only, e.g. "9X2fQh"
	CreatedAt time.Time
	RevokedAt sql.NullTime
	Note      sql.NullString
}

var keysTpl = newPage("keys", `
{{define "content"}}
<div class="mb-5">
  <div class="eyebrow">// credentials</div>
  <h1 class="mt-1 text-2xl font-semibold tracking-tight">API keys</h1>
  <p class="mt-1 text-sm text-muted">Keys authenticate the <span class="font-mono text-fg">cls.js</span> snippet and the CLI when they send logs.</p>
</div>

{{if .CreatedKey}}
  <div class="panel mb-4 p-4 border-accent/50">
    <div class="eyebrow text-accent">New API key — copy it now</div>
    <div class="mt-2 flex items-stretch gap-2">
      <code id="newkey" class="flex-1 min-w-0 break-all rounded-md border border-border bg-bg px-3 py-2 font-mono text-sm text-fg">{{.CreatedKey}}</code>
      <button type="button" class="btn btn-ghost shrink-0" onclick="__copy('newkey', this)">Copy</button>
    </div>
    <p class="mt-2 text-xs text-muted">You won't be able to see the secret again.</p>
  </div>
{{end}}

{{if .ErrMsg}}
  <div class="panel mb-4 px-4 py-3 text-sm text-error border-error/40">{{.ErrMsg}}</div>
{{end}}

<form method="POST" action="/ui/keys/new" class="panel p-4 mb-6">
  <label class="lbl">Create a new key</label>
  <div class="flex flex-col sm:flex-row gap-2">
    <input class="input" type="text" name="note" placeholder="Optional note (e.g. where this key is used)"/>
    <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}"/>
    <button type="submit" class="btn btn-primary shrink-0">
      <svg class="h-4 w-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14M5 12h14"/></svg>
      Create key
    </button>
  </div>
</form>

<div class="eyebrow mb-2">Existing keys</div>
<div class="panel overflow-hidden">
  <div class="overflow-x-auto">
    <table class="w-full text-left text-sm border-collapse">
      <thead>
        <tr class="border-b border-border text-[11px] uppercase tracking-wider text-muted font-mono">
          <th class="px-3 py-2 font-medium">Prefix</th>
          <th class="px-3 py-2 font-medium">Status</th>
          <th class="px-3 py-2 font-medium whitespace-nowrap">Created</th>
          <th class="px-3 py-2 font-medium">Note</th>
          <th class="px-3 py-2 font-medium w-[120px]">Action</th>
        </tr>
      </thead>
      <tbody>
        {{range .Rows}}
          <tr class="border-b border-border/70 {{if .RevokedAt.Valid}}text-muted{{end}}">
            <td class="px-3 py-2"><span class="badge">{{fullPrefix .Prefix}}</span></td>
            <td class="px-3 py-2">
              {{if .RevokedAt.Valid}}
                <span class="inline-flex items-center gap-1.5 font-mono text-xs text-muted"><span class="h-1.5 w-1.5 rounded-full bg-faint"></span>revoked</span>
              {{else}}
                <span class="inline-flex items-center gap-1.5 font-mono text-xs text-fg"><span class="h-1.5 w-1.5 rounded-full bg-accent"></span>active</span>
              {{end}}
            </td>
            <td class="px-3 py-2 whitespace-nowrap font-mono text-xs text-muted">{{humanTime .CreatedAt}}</td>
            <td class="px-3 py-2">{{if .Note.Valid}}{{.Note.String}}{{else}}<span class="text-faint">&mdash;</span>{{end}}</td>
            <td class="px-3 py-2">
              {{if not .RevokedAt.Valid}}
                <form method="POST" action="/ui/keys/revoke">
                  <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}"/>
                  <input type="hidden" name="prefix" value="{{.Prefix}}"/>
                  <button type="submit" class="btn btn-danger px-2.5 py-1 text-xs" onclick="return confirm('Revoke this key?')">Revoke</button>
                </form>
              {{else}}
                <span class="text-faint">&mdash;</span>
              {{end}}
            </td>
          </tr>
        {{end}}
        {{if not .Rows}}
          <tr><td colspan="5" class="px-3 py-10 text-center text-sm text-muted">No API keys yet. Create one above.</td></tr>
        {{end}}
      </tbody>
    </table>
  </div>
</div>
<script>function __copy(id,btn){try{var t=document.getElementById(id).innerText;navigator.clipboard.writeText(t);var o=btn.innerText;btn.innerText='Copied';setTimeout(function(){btn.innerText=o;},1200);}catch(e){}}</script>
{{end}}
`, template.FuncMap{
	"fullPrefix": func(suffix string) string { return "ak_live_" + suffix },
	"humanTime":  func(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05 MST") },
})

type keysPageData struct {
	chrome
	CreatedKey string
	ErrMsg     string
	Rows       []keyRow
	CSRFToken  string
}

func keysChrome(sv sessionValue) chrome {
	return newChrome("API keys · console.log(server)", "app", "keys", strings.ToLower(sv.Role) == "owner")
}

// loadKeyRows lists all API keys for an org, newest first. Every DB error is
// surfaced (no silent nil rows), and rows.Err() is checked after iteration so a
// mid-stream failure isn't mistaken for a short-but-complete result.
func loadKeyRows(ctx context.Context, db *DB, orgID int64) ([]keyRow, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, key_prefix, created_at, revoked_at, note
		  FROM api_keys
		 WHERE org_id = ?
		 ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var list []keyRow
	for rows.Next() {
		var it keyRow
		if err := rows.Scan(&it.ID, &it.Prefix, &it.CreatedAt, &it.RevokedAt, &it.Note); err != nil {
			return nil, err
		}
		list = append(list, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// stable sort by newest id if timestamps collide
	sort.SliceStable(list, func(i, j int) bool { return list[i].ID > list[j].ID })
	return list, nil
}

func apiKeysPage(db *DB, auth *Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sv, ok := auth.GetSession(r, db)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		list, err := loadKeyRows(r.Context(), db, sv.OrgID)
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		// If we came from a creation POST that rendered directly, we might pass CreatedKey via context;
		// in this GET we don't show it again (secret is only shown once).
		data := keysPageData{chrome: keysChrome(sv), Rows: list, CSRFToken: auth.CSRFToken(sv)}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = keysTpl.ExecuteTemplate(w, "base", data)
	}
}

func createAPIKeyForm(db *DB, auth *Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/ui/keys", http.StatusFound)
			return
		}
		sv, ok := auth.GetSession(r, db)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if !auth.CheckCSRF(sv, r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		note := strings.TrimSpace(r.FormValue("note"))

		// Generate and insert the key, retrying on a prefix collision.
		full, err := createAPIKeyWithRetry(r.Context(), db, sv.OrgID, sv.UserID, note)
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}

		// Re-list with "CreatedKey" banner shown once
		// (We render directly instead of redirecting to avoid putting the key in the URL or logs)
		list, err := loadKeyRows(r.Context(), db, sv.OrgID)
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		data := keysPageData{chrome: keysChrome(sv), CreatedKey: full, Rows: list, CSRFToken: auth.CSRFToken(sv)}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = keysTpl.ExecuteTemplate(w, "base", data)
	}
}

func revokeAPIKeyForm(db *DB, auth *Auth) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/ui/keys", http.StatusFound)
			return
		}
		sv, ok := auth.GetSession(r, db)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if !auth.CheckCSRF(sv, r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		// We store only the suffix in DB
		suffix := strings.TrimSpace(r.FormValue("prefix"))
		if suffix == "" {
			http.Redirect(w, r, "/ui/keys", http.StatusFound)
			return
		}
		_, _ = db.Exec(`UPDATE api_keys SET revoked_at = NOW() WHERE org_id = ? AND key_prefix = ? AND revoked_at IS NULL`,
			sv.OrgID, suffix)
		// Drop any positive-cache entry so the revoked key stops working at once
		// rather than lingering for the cache TTL.
		apiKeyCacheInvalidatePrefix(suffix)
		http.Redirect(w, r, "/ui/keys", http.StatusFound)
	}
}
