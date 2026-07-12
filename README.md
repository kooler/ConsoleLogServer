# ConsoleLogServer

[![CI](https://github.com/kooler/ConsoleLogServer/actions/workflows/ci.yml/badge.svg)](https://github.com/kooler/ConsoleLogServer/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-O'Saasy-blue.svg)](LICENSE.md)

## Why
Every frontend app logs useful info into console.log and every developer would like to know when something drops into `console.error`. Despite there beeing lots of great SaaS services to track that, you wouldn't want to pay the subsciption for every pet project, MVP, or a small web app you are building. 

That's the reason why ConsoleLogServer was created. It's made to be lightweight, easy to start (minimal docker compose) and do just one job -- collect and let you query the logs. *And let your AI agent access those logs as well*.

It uses Loki as log storage and consist of:
- tiny browser client to batch console output and send it to the server
- the server to authenticate incoming requests and forward data to [Loki](https://grafana.com/oss/loki/) for storage, plus provide a simple UI to search logs, manage API keys, and invite teammates
- a CLI tool (`cls`) for querying logs from the terminal (or AI agent).

## Running it
### Docker compose

The simplest way to run it is via docker compose using image published in this repo.

You can use the installer script [`install_cls.sh`](install_cls.sh) that downloads everything needed (docker-compose template and config files):
```bash
curl -fsSL https://raw.githubusercontent.com/kooler/ConsoleLogServer/main/install_cls.sh | sh
# edit .env (set MYSQL_ROOT_PASSWORD and SESSION_SECRET; Google OIDC optional), then:
docker compose up -d   # cls on http://localhost:8088
```
or if you'd like to have more control, just check what the script does and do it your way.

### Build from source

```bash
go build -o cls-server ./cmd/cls-server   # the gateway
go build -o cls ./cmd/cls                 # the query CLI
go test ./...                             # run the test suite
```

You'd also need to run Loki and MySQL (or MariaDB) separately and provide connection strings via .env.

## Configuration

The server is configured entirely through environment variables:

| Variable | Default | Description |
|----------|---------|-------------|
| `LOKI_URL` | | Base URL of the Loki backend — defaulted to docker-compose host |
| `DB_DSN` | | MySQL DSN for the identity DB, e.g. `user:pass@tcp(mysql:3306)/logs?parseTime=true` — defaulted to docker-compose host |
| `SESSION_SECRET` | | Secret used to sign session cookies and CSRF tokens (required in prod) |
| `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` / `GOOGLE_REDIRECT_URL` | | Google OIDC credentials for UI login |
| `PUBLIC_BASE_URL` | | External base URL, e.g. `http://localhost:8088` |
| `LISTEN_ADDR` | `:8088` | Address the HTTP server binds to |
| `CORS_ORIGIN` | `*` | Allowed origin for `/ingest` and `/api/logs` (CORS applies only to those routes) |
| `TRUST_PROXY` | `0` | When `1`, honor the first hop of `X-Forwarded-For` for per-IP rate limiting. Set only when running behind a trusted reverse proxy |
| `MAX_BODY_BYTES` | | Max ingest body size |
| `FORWARD_TIMEOUT_MS` / `QUERY_TIMEOUT_MS` | | Upstream Loki forward/query timeouts |

### Security behavior

- **Sessions** are signed with HMAC-SHA256 and validated against the database on each request, so role/org changes and user deletion take effect within seconds. Switching an existing deployment to this build invalidates all old cookies — **every user must log in once after deploy.**
- **CSRF tokens** are required on all UI POST forms (key create/revoke, org name, invite create/revoke); requests without a valid token are rejected with 403.
- **Rate limiting**: repeated API-key auth failures on `/ingest` and `/api/logs` are throttled per IP (10 failures/min → 429) to blunt argon2 brute-force/DoS.

## Tracking code example
### Vanilla JS
```html
<script src="https://<host>/static/cls.js" defer></script>
<script>
    window.addEventListener('DOMContentLoaded', () => {
        CLS.init({
            endpoint: 'https://<host>/ingest',
            apiKey:   'ak_live_<PREFIX>.<SECRET>',
            defaultLabels: { app: 'my-vue-app', env: 'prod' },
            batchIntervalMs: 1000, // flush every 1 second
            maxBatch: 5            // ...or after 5 messages
        });

        CLS.identify({ userId: 'u123' });
        CLS.hookConsole();
    });
</script>
```
### Vue 3
Add the following env variables to your `.env` file:
```
VITE_LOGGER_KEY=<your key>
VITE_ENV_MODE=<prod|dev|test|local|any>
```

Run this once you obtained id of the current user:
```js
try {
  if (CLS && import.meta.env.VITE_LOGGER_KEY && import.meta.env.VITE_ENV_MODE) {
    if (!window.loggerInitialized) {
      window.loggerInitialized = true;
      CLS.init({
        endpoint: 'https://consolelog.tinyapp.click/ingest',
        apiKey: import.meta.env.VITE_LOGGER_KEY,
        defaultLabels: {app: 'my-vue-app', env: import.meta.env.VITE_ENV_MODE},
        batchIntervalMs: 1000, // flush every 1 second
        maxBatch: 5            // ...or after 5 messages
      });

      CLS.identify({userId: logged_in_user_id}); // replace with actual user id
      CLS.hookConsole();
      console.log("Logger initialized");
    }
  } else {
    console.log('Logger not initialized, missing configuration.');
  }
} catch (error) {
  console.error('Unable to init log reporting:', error);
}
```

## CLI

Command-line tool for querying logs. Useful for AI agents investigating issues in specific sessions.

### Install

The CLI ships on its own and can be installed from brew or by downloading .deb/.rpm from the [releases page](https://github.com/kooler/ConsoleLogServer/releases).

**Homebrew** (macOS/Linux):
```bash
brew install kooler/apps/cls
```

**From source** (requires the Go toolchain):
```bash
go install github.com/kooler/consolelogserver/cmd/cls@latest   # installs `cls` to $GOBIN
# or, from a checkout:
go build -o cls ./cmd/cls
```

Check the installed version with `cls -version`.

### Configure

Create `~/.config/cls` for global config:
```
server=https://consolelog.tinyapp.click
api_key=ak_live_PREFIX.SECRET
```

Or create `.cls.config` in a project directory for per-project config (takes priority over global).

Environment variables `CLS_SERVER` and `CLS_API_KEY` override config files.

### Usage

```
cls [flags]
```

| Flag | Default | Description |
|------|---------|-------------|
| `-q` | | Substring search in log messages |
| `-labels` | | Label filter CSV (e.g. `session=abc,app=myapp,env=prod`) |
| `-level` | | Level filter: `error`, `warn`, `info`, `debug` |
| `-start` | | Start time (`2006-01-02T15:04` or relative like `-1h`) |
| `-end` | | End time |
| `-limit` | `50` | Results per page (max 100) |
| `-after` | | Cursor for the next page — pass the `next_cursor` from the previous response |
| `-json` | `false` | Output raw JSON |
| `-server` | | Server URL (overrides config) |
| `-api-key` | | API key (overrides config) |

Pagination is cursor-based: when a response has `"has_more": true`, pass its
`next_cursor` value to `-after` to fetch the next page.

### Examples

```bash
# Recent errors
cls -level error -start -1h

# Logs for a specific session
cls -labels "session=abc123"

# JSON output for piping/scripting
cls -labels "session=abc123" -json | jq '.entries[]'

# Pagination (cursor-based): take next_cursor from one response, pass it to -after
cls -level error -limit 20
cls -level error -limit 20 -after "<next_cursor from previous response>"
```

### Using with AI agents / Claude Code

The CLI is built for AI coding agents (Claude Code, Codex, etc.) to pull a
specific user's session while investigating a bug. You get started with the agent skill 
in [`docs/agent-skill.md`](docs/agent-skill.md) — copy it into your project's
`.claude/skills/cls.md` and the agent can query logs on demand.


## Web UI & styling

All pages — the public landing page at `/`, the login/invite screens, and the
product UI (`/ui/logs`, `/ui/keys`, `/ui/org`) — share one design system built
with Tailwind CSS. The shared HTML shell (header, theme toggle, footer) lives in
`internal/server/ui_layout.go`; design tokens (warm-gray monochrome palette, dark-mode overrides,
component classes) live in `tailwind/input.css`. Dark mode follows the OS
preference automatically and can be toggled manually (persisted in `localStorage`).

The compiled stylesheet `web/app.css` is **committed and embedded** via
`go:embed`, so a plain `go build` works without any Node/CSS toolchain. Rebuild it
after editing templates or `tailwind/input.css`:

```bash
sh tailwind/build.sh    # downloads the standalone Tailwind CLI to .bin/ and writes web/app.css
```

The Docker image rebuilds `web/app.css` from source in a dedicated stage (no Node
required), so production always ships CSS that matches the current templates.

### Previewing the pages without a backend

Render every page with sample data to static HTML (no MySQL/Loki/OAuth needed):

```bash
PREVIEW_DIR=/tmp/cls-preview go test -run TestRenderPreviews ./internal/server
cd /tmp/cls-preview && python3 -m http.server 8901   # open http://localhost:8901/logs.html
```

## Deployment

Run the migrations in `docker/db_init/` in order on a fresh database. The init scripts run automatically only on a fresh MySQL volume; for an **existing** database, apply new migrations manually:

```bash
mysql -u <user> -p <db> < docker/db_init/migration2.sql
```

`migration2.sql` adds a unique constraint on `api_keys.key_prefix`.

## Security notes

- **Do not publish the Loki (`3100`) or MySQL (`3306`) ports to a public network.** The provided `docker-compose.yml` binds them to `127.0.0.1` only. Loki has no authentication and must never be internet-reachable — anyone who can reach it can read or write all tenants' logs.
- Only the `cls` service (`8088`) should be exposed, ideally behind a TLS-terminating reverse proxy.
- Keep `SESSION_SECRET` secret and rotate it if it may have leaked (rotation logs out all users).

## Releasing

The CLI and the server image are released independently, each with its own tag
namespace, so releasing one never triggers the other.

### CLI (`cls`)

Pushing a `vX.Y.Z` tag runs [GoReleaser](https://goreleaser.com)
(`.github/workflows/release-cls.yml`), which cross-compiles `cmd/cls`, attaches
the archives / `.deb` / `.rpm` / checksums to a GitHub release, and updates the
Homebrew formula in `kooler/homebrew-apps`.

```bash
git tag v1.2.0
git push origin v1.2.0
```

Use standard [semver](https://semver.org): bump patch for fixes, minor for new
flags, major for breaking changes. The version is baked into the binary
(`cls -version`). Requires a `HOMEBREW_TAP_TOKEN` repo secret with push access to
the tap. Preview a release locally without publishing:

```bash
goreleaser release --snapshot --clean --skip=publish
```

### Server image

The container image publishes automatically on every push to `main`
(tagged `latest` + short SHA). To also cut a semver-tagged image, push an
`img-vX.Y.Z` tag:

```bash
git tag img-v1.2.0
git push origin img-v1.2.0
```
