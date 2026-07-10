// ui_org.go
package server

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
	"time"
)

type orgUserRow struct {
	ID    int64
	Email string
	Name  string
	Role  string
}

var orgTpl = newPage("org", `
{{define "content"}}
<div class="mb-5">
  <div class="eyebrow">// settings</div>
  <h1 class="mt-1 text-2xl font-semibold tracking-tight">Organization</h1>
</div>

<div class="grid gap-4 lg:grid-cols-2 lg:items-start">
  <div class="panel p-5">
    <div class="eyebrow mb-3">General</div>
    <form method="POST" action="/ui/org/name" class="flex flex-col sm:flex-row gap-2 sm:items-end">
      <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}"/>
      <div class="flex-1">
        <label class="lbl">Organization name</label>
        <input class="input" type="text" name="name" value="{{.OrgName}}"/>
      </div>
      <button class="btn btn-primary shrink-0" type="submit">Save</button>
    </form>
  </div>

  <div class="panel p-5">
    <div class="eyebrow mb-3">Invite user</div>
    <form method="POST" action="/ui/invites" class="grid gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
      <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}"/>
      <div>
        <label class="lbl">Email</label>
        <input class="input" type="text" name="email" placeholder="user@example.com"/>
      </div>
      <div>
        <label class="lbl">Note</label>
        <input class="input" type="text" name="note" placeholder="optional"/>
      </div>
      <button class="btn btn-primary shrink-0" type="submit">Invite</button>
    </form>
    {{if .CreatedInviteLink}}
    <div class="mt-3">
      <div class="eyebrow text-accent mb-1">Invite link — share with the user</div>
      <div class="flex items-stretch gap-2">
        <code id="invlink" class="flex-1 min-w-0 break-all rounded-md border border-border bg-bg px-3 py-2 font-mono text-xs text-fg">{{.CreatedInviteLink}}</code>
        <button type="button" class="btn btn-ghost shrink-0" onclick="__copy('invlink', this)">Copy</button>
      </div>
    </div>
    {{end}}
  </div>
</div>

<div class="eyebrow mt-6 mb-2">Members</div>
<div class="panel overflow-hidden">
  <div class="overflow-x-auto">
    <table class="w-full text-left text-sm border-collapse">
      <thead>
        <tr class="border-b border-border text-[11px] uppercase tracking-wider text-muted font-mono">
          <th class="px-3 py-2 font-medium">Email</th>
          <th class="px-3 py-2 font-medium">Name</th>
          <th class="px-3 py-2 font-medium w-[120px]">Role</th>
        </tr>
      </thead>
      <tbody>
        {{range .Users}}
          <tr class="border-b border-border/70">
            <td class="px-3 py-2 font-mono text-xs">{{.Email}}</td>
            <td class="px-3 py-2">{{.Name}}</td>
            <td class="px-3 py-2"><span class="badge">{{.Role}}</span></td>
          </tr>
        {{end}}
      </tbody>
    </table>
  </div>
</div>

<div class="eyebrow mt-6 mb-2">Pending invites</div>
<div class="panel overflow-hidden">
  <div class="overflow-x-auto">
    <table class="w-full text-left text-sm border-collapse">
      <thead>
        <tr class="border-b border-border text-[11px] uppercase tracking-wider text-muted font-mono">
          <th class="px-3 py-2 font-medium">Email</th>
          <th class="px-3 py-2 font-medium">Note</th>
          <th class="px-3 py-2 font-medium whitespace-nowrap">Created</th>
          <th class="px-3 py-2 font-medium w-[100px]">Action</th>
        </tr>
      </thead>
      <tbody>
        {{range .Invites}}
          <tr class="border-b border-border/70">
            <td class="px-3 py-2 font-mono text-xs">{{.Email}}</td>
            <td class="px-3 py-2">{{if .Note}}{{.Note}}{{else}}<span class="text-faint">&mdash;</span>{{end}}</td>
            <td class="px-3 py-2 whitespace-nowrap font-mono text-xs text-muted">{{.Created}}</td>
            <td class="px-3 py-2">
              <form method="POST" action="/ui/invites/revoke">
                <input type="hidden" name="csrf_token" value="{{$.CSRFToken}}"/>
                <input type="hidden" name="token" value="{{.Token}}"/>
                <button class="btn btn-danger px-2.5 py-1 text-xs" type="submit">Revoke</button>
              </form>
            </td>
          </tr>
        {{end}}
        {{if not .Invites}}
          <tr><td colspan="4" class="px-3 py-8 text-center text-sm text-muted">No pending invites.</td></tr>
        {{end}}
      </tbody>
    </table>
  </div>
</div>
<script>function __copy(id,btn){try{var t=document.getElementById(id).innerText;navigator.clipboard.writeText(t);var o=btn.innerText;btn.innerText='Copied';setTimeout(function(){btn.innerText=o;},1200);}catch(e){}}</script>
{{end}}
`, nil)

type orgPageData struct {
	chrome
	OrgName           string
	Users             []orgUserRow
	Invites           []struct{ Email, Note, Token, Created string }
	CreatedInviteLink string
	CSRFToken         string
}

// Owner-only wrapper using your sessionValue type
func requireOwner(auth *Auth, db *DB, next func(sv sessionValue, w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sv, ok := auth.GetSession(r, db)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		if strings.ToLower(sv.Role) != "owner" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(sv, w, r)
	}
}

// loadOrgPageData gathers the org name, members, and pending invites for the
// org settings page. Every query error is surfaced (no silent nil rows), and
// rows.Err() is checked after each iteration. A missing org row is not an error
// (name is left blank). Shared by orgPage and orgCreateInvite.
func loadOrgPageData(ctx context.Context, db *DB, orgID int64) (orgPageData, error) {
	var data orgPageData

	if err := db.QueryRowContext(ctx, `SELECT name FROM orgs WHERE id=?`, orgID).Scan(&data.OrgName); err != nil && err != sql.ErrNoRows {
		return orgPageData{}, err
	}

	userRows, err := db.QueryContext(ctx, `SELECT id, email, name, role FROM users WHERE org_id=? ORDER BY id`, orgID)
	if err != nil {
		return orgPageData{}, err
	}
	defer func() { _ = userRows.Close() }()
	for userRows.Next() {
		var u orgUserRow
		if err := userRows.Scan(&u.ID, &u.Email, &u.Name, &u.Role); err != nil {
			return orgPageData{}, err
		}
		data.Users = append(data.Users, u)
	}
	if err := userRows.Err(); err != nil {
		return orgPageData{}, err
	}

	invRows, err := db.QueryContext(ctx, `SELECT email, note, token, created_at
		FROM org_invites
		WHERE org_id=? AND revoked_at IS NULL AND accepted_at IS NULL
		ORDER BY created_at DESC`, orgID)
	if err != nil {
		return orgPageData{}, err
	}
	defer func() { _ = invRows.Close() }()
	for invRows.Next() {
		var email, token string
		var note sql.NullString
		var ct time.Time
		if err := invRows.Scan(&email, &note, &token, &ct); err != nil {
			return orgPageData{}, err
		}
		data.Invites = append(data.Invites, struct{ Email, Note, Token, Created string }{
			Email:   email,
			Note:    note.String,
			Token:   token,
			Created: ct.Local().Format("2006-01-02 15:04"),
		})
	}
	if err := invRows.Err(); err != nil {
		return orgPageData{}, err
	}

	return data, nil
}

func orgPage(db *DB, auth *Auth) http.HandlerFunc {
	return requireOwner(auth, db, func(sv sessionValue, w http.ResponseWriter, r *http.Request) {
		data, err := loadOrgPageData(r.Context(), db, sv.OrgID)
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		data.chrome = newChrome("Organization · console.log(server)", "app", "org", true)
		data.CSRFToken = auth.CSRFToken(sv)
		_ = orgTpl.ExecuteTemplate(w, "base", data)
	})
}

func orgUpdateName(db *DB, auth *Auth) http.HandlerFunc {
	return requireOwner(auth, db, func(sv sessionValue, w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/ui/org", http.StatusFound)
			return
		}
		if !auth.CheckCSRF(sv, r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		name := strings.TrimSpace(r.FormValue("name"))
		if name != "" {
			_, _ = db.Exec(`UPDATE orgs SET name=? WHERE id=?`, name, sv.OrgID)
		}
		http.Redirect(w, r, "/ui/org", http.StatusFound)
	})
}

func orgCreateInvite(db *DB, auth *Auth, publicBaseURL string) http.HandlerFunc {
	return requireOwner(auth, db, func(sv sessionValue, w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/ui/org", http.StatusFound)
			return
		}
		if !auth.CheckCSRF(sv, r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		email := strings.TrimSpace(r.FormValue("email"))
		note := strings.TrimSpace(r.FormValue("note"))
		if email == "" {
			http.Redirect(w, r, "/ui/org", http.StatusFound)
			return
		}
		token := randString(32)
		_, _ = db.Exec(`INSERT INTO org_invites (org_id, email, token, invited_by, note) VALUES (?, ?, ?, ?, ?)`,
			sv.OrgID, email, token, sv.UserID, note)

		// Re-list current state and show copyable link
		data, err := loadOrgPageData(r.Context(), db, sv.OrgID)
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		data.CreatedInviteLink = strings.TrimRight(publicBaseURL, "/") + "/invite/accept?token=" + token
		data.chrome = newChrome("Organization · console.log(server)", "app", "org", true)
		data.CSRFToken = auth.CSRFToken(sv)
		_ = orgTpl.ExecuteTemplate(w, "base", data)
	})
}

func orgRevokeInvite(db *DB, auth *Auth) http.HandlerFunc {
	return requireOwner(auth, db, func(sv sessionValue, w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/ui/org", http.StatusFound)
			return
		}
		if !auth.CheckCSRF(sv, r) {
			http.Error(w, "invalid CSRF token", http.StatusForbidden)
			return
		}
		tok := strings.TrimSpace(r.FormValue("token"))
		if tok != "" {
			_, _ = db.Exec(`UPDATE org_invites SET revoked_at=NOW()
				WHERE org_id=? AND token=? AND accepted_at IS NULL AND revoked_at IS NULL`, sv.OrgID, tok)
		}
		http.Redirect(w, r, "/ui/org", http.StatusFound)
	})
}
