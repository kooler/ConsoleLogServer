#!/bin/sh
# install_cls.sh — fetch everything needed to run ConsoleLogServer from the
# prebuilt GHCR image with docker compose. No source checkout or build required.
#
# It downloads into the current directory:
#   docker-compose.yml          (from docker-compose.sample.yml)
#   .env                        (from .env.example — edit before starting)
#   docker/loki/config.yaml     Loki config
#   docker/db_init/*.sql        MySQL schema + migrations
#
# Existing files are kept, not overwritten, so re-running is safe.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/kooler/ConsoleLogServer/main/install_cls.sh | sh
set -eu

BASE="${CLS_BASE_URL:-https://raw.githubusercontent.com/kooler/ConsoleLogServer/main}"
DB_INIT="db_schema.sql migration1.sql migration2.sql"

# fetch <url-path> <dest>  — download unless dest already exists
fetch() {
  if [ -e "$2" ]; then
    echo "  keep    $2 (already exists)"
    return
  fi
  echo "  fetch   $2"
  curl -fsSL "$BASE/$1" -o "$2"
}

echo "Installing ConsoleLogServer templates into $(pwd)"
mkdir -p docker/loki docker/db_init

fetch docker-compose.sample.yml docker-compose.yml
fetch .env.example .env
fetch docker/loki/config.yaml docker/loki/config.yaml
for f in $DB_INIT; do
  fetch "docker/db_init/$f" "docker/db_init/$f"
done

cat <<'EOF'

Done. Next:
  1. Edit .env — set MYSQL_ROOT_PASSWORD and SESSION_SECRET (Google OIDC optional).
  2. Start it:  docker compose up -d
  3. Open http://localhost:8088
EOF
