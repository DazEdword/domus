#!/bin/sh
# Pre-backup database dump script
# Runs consistent SQL dumps before restic snapshots to avoid corrupted backups.
#
# Databases dumped:
#   PostgreSQL: authelia, immich, lldap, affine, firefly, kitchenowl
#   MariaDB:    ccnet_db, seafile_db, seahub_db
#
# Output: /data/db_dumps/*.dump and /data/db_dumps/*.sql.gz
# Each run overwrites the previous dumps — restic snapshots provide versioning.
#
# Exit status: 0 only when every expected dump landed. A missing database is
# reported BY NAME on stderr and fails the run (loudly partial beats
# silently partial: this script used to downgrade every failure to a
# WARNING and exit 0). run-backup.sh continues the file snapshot and ends
# nonzero, so schedulers see the gap.
#
# Usage: Run from restic-scheduler container before restic backup command.

set -e

DUMP_DIR="/data/db_dumps"
mkdir -p "$DUMP_DIR"

FAILED=""

echo "[$(date)] Starting database dumps to $DUMP_DIR"

# --- PostgreSQL dumps ---
# The superuser is the manifest's POSTGRES_USER (injected by compose,
# same source as PGPASSWORD). The old try-fc_admin-else-postgres ladder
# was a demo-box guess that silently dumps nothing useful when the real
# user was neither.
PG_HOST="postgres"
PG_USER="${POSTGRES_USER:-postgres}"
export PGPASSWORD

dump_pg() {
  echo "[$(date)] Dumping $1 database (as $PG_USER)..."
  if ! pg_dump -h "$PG_HOST" -U "$PG_USER" -d "$1" -F c -f "$DUMP_DIR/$1.dump"; then
    rm -f "$DUMP_DIR/$1.dump"
    FAILED="$FAILED $1"
  fi
}

dump_pg authelia
dump_pg immich
dump_pg lldap
dump_pg affine
dump_pg firefly
dump_pg kitchenowl

unset PGPASSWORD

# --- MariaDB dumps (Seafile databases) ---
MYSQL_HOST="seafile-db"
MYSQL_USER="root"
# MYSQL_PWD instead of -p on the CLI: no "insecure" warning crowding the
# log, no password in the process list.
export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"

dump_mysql() {
  echo "[$(date)] Dumping $1 database..."
  # No `mysqldump | gzip` pipeline: busybox ash has no pipefail, so a
  # dead mysqldump would hide behind gzip's success. Dump plain, then
  # compress the artifact.
  if mysqldump -h "$MYSQL_HOST" -u "$MYSQL_USER" \
      --single-transaction --quick "$1" > "$DUMP_DIR/${1}.sql"; then
    gzip -f "$DUMP_DIR/${1}.sql"
  else
    rm -f "$DUMP_DIR/${1}.sql"
    FAILED="$FAILED $1"
  fi
}

dump_mysql ccnet_db
dump_mysql seafile_db
dump_mysql seahub_db

unset MYSQL_PWD

if [ -n "$FAILED" ]; then
  echo "[$(date)] Dumps FAILED for:$FAILED — the databases may not exist yet (finish bootstrap) or the credentials/user are wrong" >&2
  DUMP_COUNT=$(find "$DUMP_DIR" -type f | wc -l)
  echo "[$(date)] Database dumps incomplete: $DUMP_COUNT files in $DUMP_DIR"
  exit 1
fi

DUMP_COUNT=$(find "$DUMP_DIR" -type f | wc -l)
echo "[$(date)] Database dumps complete: $DUMP_COUNT files in $DUMP_DIR"
