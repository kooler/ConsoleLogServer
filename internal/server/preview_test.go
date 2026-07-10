package server

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRenderPreviews renders every page template with representative sample data
// to $PREVIEW_DIR so the UI can be reviewed in a browser without standing up
// MySQL/Loki/OAuth. It is skipped during normal `go test` (no PREVIEW_DIR set).
//
//	PREVIEW_DIR=/tmp/preview go test -run TestRenderPreviews
func TestRenderPreviews(t *testing.T) {
	dir := os.Getenv("PREVIEW_DIR")
	if dir == "" {
		t.Skip("set PREVIEW_DIR to render preview HTML")
	}
	if err := os.MkdirAll(filepath.Join(dir, "static"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Copy the compiled stylesheet so the absolute /static/app.css link resolves
	// when the dir is served over HTTP.
	css, err := os.ReadFile("web/app.css")
	if err != nil {
		t.Fatalf("read app.css (run the tailwind build first): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "static", "app.css"), css, 0o644); err != nil {
		t.Fatal(err)
	}

	write := func(file string, fn func(f *os.File) error) {
		f, err := os.Create(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := fn(f); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}

	// Home
	write("home.html", func(f *os.File) error {
		return homeTpl.ExecuteTemplate(f, "base", homeData{
			chrome:   newChrome("ConsoleLogServer", "marketing", "", false),
			Features: homeFeatures,
		})
	})

	// Login
	write("login.html", func(f *os.File) error {
		return loginTpl.ExecuteTemplate(f, "base", loginData{
			chrome: newChrome("Sign in", "auth", "", false),
		})
	})

	// Invite accepted
	write("invite.html", func(f *os.File) error {
		return inviteAcceptedTpl.ExecuteTemplate(f, "base", struct{ chrome }{
			chrome: newChrome("Joined", "auth", "", false),
		})
	})

	// Logs — one row per level plus meta labels
	now := time.Now()
	rows := []uiRow{
		{Time: human(now.Add(-3 * time.Minute)), Level: "ERROR", LevelClass: "error", RowClass: "row-error", Msg: "Uncaught TypeError: Cannot read properties of undefined (reading 'id')", UserID: "u123", SessionID: "s_92fa", App: "checkout", Env: "prod"},
		{Time: human(now.Add(-4 * time.Minute)), Level: "WARN", LevelClass: "warn", RowClass: "row-warn", Msg: "Deprecated API `getUser()` will be removed in v3", App: "checkout", Env: "prod"},
		{Time: human(now.Add(-5 * time.Minute)), Level: "INFO", LevelClass: "info", Msg: "User navigated to /cart", UserID: "u123", SessionID: "s_92fa", App: "checkout"},
		{Time: human(now.Add(-6 * time.Minute)), Level: "DEBUG", LevelClass: "debug", Msg: "cache hit: product:8841 (ttl 42s)", App: "checkout", Env: "prod"},
	}
	write("logs.html", func(f *os.File) error {
		return logsTpl.ExecuteTemplate(f, "base", uiParams{
			chrome:     newChrome("Logs", "app", "logs", true),
			Q:          "",
			Labels:     "app=checkout",
			Level:      "",
			StartLocal: now.Add(-24 * time.Hour).Format("2006-01-02T15:04"),
			EndLocal:   now.Format("2006-01-02T15:04"),
			Limit:      500,
			OrgKey:     "org_7f3a2c",
			StartHuman: human(now.Add(-24 * time.Hour)),
			EndHuman:   human(now),
			Rows:       rows,
		})
	})

	// Keys — active + revoked, with a freshly created key banner
	keyRows := []keyRow{
		{ID: 2, Prefix: "9X2fQh", CreatedAt: now.Add(-2 * time.Hour), Note: sql.NullString{String: "vue app - prod", Valid: true}},
		{ID: 1, Prefix: "kL7mBz", CreatedAt: now.Add(-72 * time.Hour), RevokedAt: sql.NullTime{Time: now.Add(-1 * time.Hour), Valid: true}, Note: sql.NullString{String: "old laptop", Valid: true}},
	}
	write("keys.html", func(f *os.File) error {
		return keysTpl.ExecuteTemplate(f, "base", keysPageData{
			chrome:     newChrome("API keys", "app", "keys", true),
			CreatedKey: "ak_live_EXAMPLE.exampleSecretValueForPreview",
			Rows:       keyRows,
			CSRFToken:  "sample-csrf",
		})
	})

	// Org — members, pending invites, created invite link
	write("org.html", func(f *os.File) error {
		return orgTpl.ExecuteTemplate(f, "base", orgPageData{
			chrome:  newChrome("Organization", "app", "org", true),
			OrgName: "Acme Inc",
			Users: []orgUserRow{
				{ID: 1, Email: "owner@acme.com", Name: "Ada Owner", Role: "owner"},
				{ID: 2, Email: "dev@acme.com", Name: "Dev Member", Role: "member"},
			},
			Invites: []struct{ Email, Note, Token, Created string }{
				{Email: "new@acme.com", Note: "frontend team", Token: "tok_abc", Created: now.Add(-30 * time.Minute).Format("2006-01-02 15:04")},
			},
			CreatedInviteLink: "http://localhost:8088/invite/accept?token=tok_abc",
			CSRFToken:         "sample-csrf",
		})
	})
}
