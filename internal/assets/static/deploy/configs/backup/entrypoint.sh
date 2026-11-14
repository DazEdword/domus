#!/bin/sh
# Entrypoint script for restic-scheduler container.
# Installs dependencies, exports secrets, downloads supercronic, then execs the command.

set -e

# Install dependencies
apk add --no-cache postgresql-client mariadb-client wget rsync >/dev/null 2>&1

# Export secrets (passed directly by Docker Compose)
export B2_ACCOUNT_ID
export B2_ACCOUNT_KEY
export RESTIC_PASSWORD

# Download supercronic if not present
if [ ! -f /usr/local/bin/supercronic ]; then
  ARCH=$(uname -m)
  case "$ARCH" in
    x86_64)  SUPERCRONIC_ARCH="amd64" ;;
    aarch64) SUPERCRONIC_ARCH="arm64" ;;
    *)       SUPERCRONIC_ARCH="$ARCH" ;;
  esac
  wget -q "https://github.com/aptible/supercronic/releases/download/v0.2.29/supercronic-linux-${SUPERCRONIC_ARCH}" \
    -O /usr/local/bin/supercronic
  chmod +x /usr/local/bin/supercronic
fi

exec "$@"
