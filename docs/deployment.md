# Deployment

The CI in this repository **builds and publishes a container image** to GitHub
Container Registry (GHCR) — it does not deploy to any server. How you run that
image is up to you. This keeps the public repository free of any production
infrastructure details.

## The published image

Every push to `master` and every `v*` tag publishes an image via
`.github/workflows/publish-image.yml`:

```
ghcr.io/kooler/consolelogserver:latest    # newest master build
ghcr.io/kooler/consolelogserver:master
ghcr.io/kooler/consolelogserver:<git-sha>
ghcr.io/kooler/consolelogserver:1.2.3     # from a v1.2.3 tag
```

If you fork this repo, your own pushes publish to `ghcr.io/<you>/consolelogserver`
using your own token — nothing is shared with the upstream project.

## Self-hosting

1. Copy `.env.example` to `.env` and fill in values.
2. Either build locally (`docker compose up --build`) or pull the prebuilt image
   by setting the `cls` service to use `image:` instead of `build:` in
   `docker-compose.yml`:

   ```yaml
   cls:
     image: ghcr.io/kooler/consolelogserver:latest
     # build: .
   ```
3. Keep Loki (`3100`) and MySQL (`3306`) bound to loopback only — see
   [SECURITY.md](../SECURITY.md).

## Auto-updating a running deployment

Two decoupled ways to pull a new image when one is published, without putting any
deploy step in the public repo:

### Option A — GitHub webhook → receiver on your server

Configure a webhook in the repo's **Settings → Webhooks** (this configuration
lives in GitHub, not in the source, so it never leaks):

- Payload URL: your HTTPS receiver, e.g. `https://example.com/hooks/cls`
- Content type: `application/json`
- Secret: a strong random string
- Events: **Registry packages** (fires when a new image is pushed to GHCR), or
  **Releases** if you deploy on tagged releases instead.

Your receiver verifies the `X-Hub-Signature-256` HMAC against the secret and then
runs your update script. Minimal sketch:

```sh
# update_cls.sh — put on the server, e.g. /usr/local/bin/update_cls.sh
set -eu
cd /var/www/cls
docker compose pull cls
docker compose up -d cls
docker image prune -af --filter "until=24h"
```

### Option B — poll on the server (no inbound endpoint)

Run [Watchtower](https://containrrr.dev/watchtower/) or a cron that pulls the
image, compares the digest, and restarts only on change. Simplest option — there
is no public-facing listener to secure.
