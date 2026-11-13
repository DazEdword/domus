#!/bin/sh
set -e

# Affine Config Entrypoint
# =========================
# Affine requires a config.json with OIDC client secret and SMTP password.
# These cannot be passed as plain env vars to the application.
#
# This wrapper:
#   1. Copies the read-only config template to the config directory
#   2. Uses node to safely inject secrets into JSON (avoids sed escaping issues)
#   3. Constructs DATABASE_URL and REDIS_SERVER_PASSWORD from env vars
#   4. exec's the real command

CONFIG_TEMPLATE="/etc/affine/config.template.json"
CONFIG_DST="/root/.affine/config/config.json"

mkdir -p "$(dirname "$CONFIG_DST")"
cp "$CONFIG_TEMPLATE" "$CONFIG_DST"

node -e "
const fs = require('fs');
const config = JSON.parse(fs.readFileSync('$CONFIG_DST', 'utf8'));

if (process.env.AFFINE_OIDC_SECRET) {
  if (config.oauth && config.oauth['providers.oidc']) {
    config.oauth['providers.oidc'].clientSecret = process.env.AFFINE_OIDC_SECRET;
  }
}

if (process.env.SMTP_PASSWORD) {
  if (config.mailer) {
    config.mailer['SMTP.password'] = process.env.SMTP_PASSWORD;
  }
}

fs.writeFileSync('$CONFIG_DST', JSON.stringify(config, null, 2) + '\n');
"

# Construct DATABASE_URL from env var (URL-encode the password)
if [ -n "$AFFINE_DB_PASSWORD" ]; then
  AFFINE_DB_PASSWORD_ENCODED=$(node -e "console.log(encodeURIComponent(process.env.AFFINE_DB_PASSWORD))")
  export DATABASE_URL="postgresql://affine:${AFFINE_DB_PASSWORD_ENCODED}@postgres:5432/affine"
fi

# Set REDIS_SERVER_PASSWORD from env var
if [ -n "$REDIS_PASSWORD" ]; then
  export REDIS_SERVER_PASSWORD="$REDIS_PASSWORD"
fi

exec "$@"
