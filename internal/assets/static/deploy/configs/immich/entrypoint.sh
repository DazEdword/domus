#!/bin/sh
set -e

# Immich OAuth Config Entrypoint
# ================================
# Immich supports OAuth configuration via a JSON config file (IMMICH_CONFIG_FILE),
# but the only way to pass the OIDC client secret is through that JSON file.
# There is no OAUTH_CLIENT_SECRET env var supported.
#
# This wrapper:
#   1. Copies the read-only config template to /tmp
#   2. Replaces "__OIDC_SECRET__" with the real secret from immich_oidc_secret env var
#   3. Points IMMICH_CONFIG_FILE to the modified copy
#   4. exec's the real server start script

CONFIG_SRC="${IMMICH_CONFIG_FILE:-/config/immich.json}"
CONFIG_DST="/tmp/immich-config.json"

cp "$CONFIG_SRC" "$CONFIG_DST"
export IMMICH_CONFIG_FILE="$CONFIG_DST"

if [ -n "$immich_oidc_secret" ]; then
  sed -i "s|\"__OIDC_SECRET__\"|\"${immich_oidc_secret}\"|" "$CONFIG_DST"
fi

exec "$@"
