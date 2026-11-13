#!/bin/bash
set -e

# Read secrets from environment variables (passed directly by Docker Compose)
export INIT_SEAFILE_MYSQL_ROOT_PASSWORD="$DB_ROOT_PASSWORD"
export SEAFILE_MYSQL_DB_PASSWORD="$DB_PASSWORD"
export INIT_SEAFILE_ADMIN_PASSWORD="$ADMIN_PASSWORD"
export JWT_PRIVATE_KEY="$JWT_PRIVATE_KEY"
export REDIS_PASSWORD="$CACHE_PASSWORD"
export OAUTH_CLIENT_SECRET="$OIDC_CLIENT_SECRET"
export SMTP_PASSWORD="$SMTP_PASSWORD"

# Write .env for seahub.sh (Seafile 13 sources this file — needs actual values, not file paths)
mkdir -p /shared/seafile/conf
cat > /shared/seafile/conf/.env << ENVEOF
DB_HOST=seafile-db
DB_ROOT_PASSWD=$INIT_SEAFILE_MYSQL_ROOT_PASSWORD
DB_USER_PASSWD=$SEAFILE_MYSQL_DB_PASSWORD
JWT_PRIVATE_KEY=$JWT_PRIVATE_KEY
REDIS_PASSWORD=$REDIS_PASSWORD
ENVEOF

# Seafile bootstrap may overwrite this on the first start of a fresh volume.
# Subsequent restarts skip bootstrap and retain the project-managed settings.
cat /etc/seafile/seahub_oauth.py > /shared/seafile/conf/seahub_settings.py

exec /sbin/my_init -- /scripts/enterpoint.sh
