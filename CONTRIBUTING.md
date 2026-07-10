# Contributing

Thanks for your interest in improving ConsoleLogServer.

## Development setup

Requires Go 1.24+ and Docker (for a local MySQL + Loki).

```bash
cp .env.example .env      # fill in values
docker compose up --build # mysql, loki, and cls on :8088
```

Run the server and CLI directly during development:

```bash
go run ./cmd/cls-server   # the gateway
go run ./cmd/cls -help    # the query CLI
```

## Before opening a pull request

Please make sure the following pass locally — CI runs the same checks:

```bash
go build ./...
go vet ./...
go test -race ./...
gofmt -l .          # should print nothing
```

If you edit page templates or `tailwind/input.css`, rebuild the stylesheet:

```bash
sh tailwind/build.sh
```

You can preview every page with sample data (no MySQL/Loki/OAuth needed):

```bash
PREVIEW_DIR=/tmp/cls-preview go test -run TestRenderPreviews ./internal/server
cd /tmp/cls-preview && python3 -m http.server 8901
```

## Guidelines

- Keep changes focused; one logical change per pull request.
- Match the surrounding code style. Comments should explain *why*, not narrate *what*.
- Add or update tests for behavior changes.
- Never commit secrets. `.env` is gitignored; use `.env.example` for documenting new
  configuration variables.

## Reporting security issues

Please do not open public issues for security vulnerabilities. See
[SECURITY.md](SECURITY.md).
