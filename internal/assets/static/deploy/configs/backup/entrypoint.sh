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
    x86_64)  SUPERCRONIC_ARCH="amd64"
             SUPERCRONIC_SHA256="87625cd179eff21226f0be6f2f47dd357037064598e6c1f9ffcbd0335d402bbd" ;;
    aarch64) SUPERCRONIC_ARCH="arm64"
             SUPERCRONIC_SHA256="063799a43c1eac082d83ac59a43a6896b50d69aa1f533c2cc6a5376cb2bfff89" ;;
    *) echo "supercronic: unsupported architecture $ARCH — pin its digest here" >&2
       exit 1 ;;
  esac
  TMP=$(mktemp)
  trap 'rm -f "$TMP"' EXIT
  wget -q "https://github.com/aptible/supercronic/releases/download/v0.2.29/supercronic-linux-${SUPERCRONIC_ARCH}" -O "$TMP"
  echo "${SUPERCRONIC_SHA256}  $TMP" | sha256sum -c -
  mv "$TMP" /usr/local/bin/supercronic
  chmod +x /usr/local/bin/supercronic
  trap - EXIT
fi

exec "$@"
