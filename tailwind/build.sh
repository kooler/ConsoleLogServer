#!/usr/bin/env sh
# Build web/app.css from tailwind/input.css using the standalone Tailwind CLI
# (no Node required). Downloads a pinned CLI binary for the current OS/arch on
# first run and caches it under .bin/. Used locally and by the Dockerfile.
set -eu

VERSION="${TAILWIND_VERSION:-v4.3.2}"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
BIN_DIR="$ROOT/.bin"
BIN="$BIN_DIR/tailwindcss"

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$arch" in
  x86_64 | amd64) arch="x64" ;;
  aarch64 | arm64) arch="arm64" ;;
  *) echo "unsupported arch: $arch" >&2; exit 1 ;;
esac
case "$os" in
  darwin) asset="tailwindcss-macos-${arch}" ;;
  linux)
    # The default linux binary is glibc-linked; on musl systems (Alpine, used by
    # the Docker build) it fails to execute, so pick the -musl variant there.
    libc=""
    if ldd /bin/ls 2>&1 | grep -qi musl || [ -e /lib/ld-musl-"$(uname -m)".so.1 ]; then
      libc="-musl"
    fi
    asset="tailwindcss-linux-${arch}${libc}"
    ;;
  *) echo "unsupported os: $os" >&2; exit 1 ;;
esac

if [ ! -x "$BIN" ]; then
  mkdir -p "$BIN_DIR"
  url="https://github.com/tailwindlabs/tailwindcss/releases/download/${VERSION}/${asset}"
  echo "downloading $asset ($VERSION)..."
  curl -fsSL -o "$BIN" "$url"
  chmod +x "$BIN"
fi

"$BIN" -i "$ROOT/tailwind/input.css" -o "$ROOT/web/app.css" --minify
echo "built web/app.css"
