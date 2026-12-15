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

# --- State guard: database and files volume must agree -----------------
# Seafile's own init keys first-run setup off one fact only: does
# /shared/seafile/seafile-data exist? It never consults MySQL. An
# interrupted bootstrap (OOM-killed setup, a wiped volume) leaves the two
# halves of the install out of agreement, and every combination past
# "both fresh" or "both complete" makes the image start a server against
# state it does not have — a silent crash loop behind a 502.
#
# Decide the same question correctly, before starting, and refuse loudly
# with one line naming both sides. Unknown (no database answer) is never
# treated as inconsistent: the image's own wait_for_mysql handles a slow
# DB, and this guard must not accuse a healthy start.
seahub_db_tables() {
    # Prints the seahub_db table count, or nothing when there is no
    # verdict. The reason (database not reachable, bad config) stays on
    # stderr: a silent abstain is hard to debug from the logs, and a
    # slow-but-healthy database is exactly when an operator looks.
    python3 /etc/seafile/db_check.py || true
}

db_tables=""
for _ in 1 2 3 4 5 6; do
    candidate="$(seahub_db_tables | tr -d '[:space:]')"
    case "$candidate" in
        '' | *[!0-9]*) ;;                       # no verdict yet
        *) db_tables="$candidate"; break ;;
    esac
    # A healthy MariaDB answers instantly; the retries only run while it
    # is not up yet, at most ~30s before the guard abstains.
    sleep 5
done

if [ -n "$db_tables" ]; then
    # "complete" is what a finished setup leaves inside the data volume
    # (storage/ holds the fs: blocks, commits, fs) — stronger than the
    # bare directory autoinit checks, which an interrupted setup can
    # create and leave empty.
    if [ -d /shared/seafile/seafile-data/storage ]; then
        data_state=complete
    elif [ -d /shared/seafile/seafile-data ]; then
        data_state="directory present but unconfigured (interrupted setup)"
    else
        data_state=missing
    fi

    if [ "$db_tables" -gt 0 ] && [ "$data_state" != complete ]; then
        echo "seafile: refusing to start — seahub_db has $db_tables tables but the files volume is not initialized ($data_state): an interrupted bootstrap left the database ahead of the volume. Restore seafile_data from backup, or reset BOTH volumes together ('domus deploy destroy -e <env>' — restarting alone can never reconcile them)." >&2
        exit 1
    fi
    if [ "$db_tables" -eq 0 ] && [ "$data_state" = complete ]; then
        echo "seafile: refusing to start — the files volume is initialized but seahub_db has no tables: the database volume was wiped or lost while the files survived. Restore seafile_db from backup, or reset BOTH volumes together ('domus deploy destroy -e <env>' — restarting alone can never reconcile them)." >&2
        exit 1
    fi
    if [ "$db_tables" -eq 0 ] && [ "$data_state" != missing ]; then
        echo "seafile: refusing to start — seafile-data exists unconfigured and seahub_db has no tables: the first setup died mid-flight. Remove the seafile_data volume so autoinit can run cleanly from zero ('domus deploy destroy -e <env>'), or restore both volumes from backup — restarting reruns nothing: the image skips setup whenever the data directory exists." >&2
        exit 1
    fi
fi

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
