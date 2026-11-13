#!/bin/sh
# Pre-backup database dump script
# Runs consistent SQL dumps before restic snapshots to avoid corrupted backups.
#
# Databases dumped:
#   PostgreSQL: authelia, immich, affine, firefly, kitchenowl
#   MariaDB:    ccnet_db, seafile_db, seahub_db
#
# Output: /data/db_dumps/*.dump and /data/db_dumps/*.sql.gz
# Each run overwrites the previous dumps — restic snapshots provide versioning.
#
# Usage: Run from restic-scheduler container before restic backup command.

set -e

DUMP_DIR="/data/db_dumps"
mkdir -p "$DUMP_DIR"

echo "[$(date)] Starting database dumps to $DUMP_DIR"

# --- PostgreSQL dumps ---
PG_HOST="postgres"
export PGPASSWORD

# Determine superuser: prod uses "fc_admin", dev uses "postgres"
# Try fc_admin first (prod), fall back to postgres
if psql -h "$PG_HOST" -U fc_admin -d postgres -c "SELECT 1" >/dev/null 2>&1; then
  PG_USER="fc_admin"
else
  PG_USER="postgres"
fi

echo "[$(date)] Dumping authelia database (as $PG_USER)..."
pg_dump -h "$PG_HOST" -U "$PG_USER" -d authelia -F c -f "$DUMP_DIR/authelia.dump" 2>/dev/null || {
  echo "[$(date)] WARNING: authelia dump failed, database may not exist yet"
}

echo "[$(date)] Dumping immich database (as $PG_USER)..."
pg_dump -h "$PG_HOST" -U "$PG_USER" -d immich -F c -f "$DUMP_DIR/immich.dump" 2>/dev/null || {
  echo "[$(date)] WARNING: immich dump failed, database may not exist yet"
}

echo "[$(date)] Dumping affine database (as $PG_USER)..."
pg_dump -h "$PG_HOST" -U "$PG_USER" -d affine -F c -f "$DUMP_DIR/affine.dump" 2>/dev/null || {
  echo "[$(date)] WARNING: affine dump failed, database may not exist yet"
}

echo "[$(date)] Dumping firefly database (as $PG_USER)..."
pg_dump -h "$PG_HOST" -U "$PG_USER" -d firefly -F c -f "$DUMP_DIR/firefly.dump" 2>/dev/null || {
  echo "[$(date)] WARNING: firefly dump failed, database may not exist yet"
}

echo "[$(date)] Dumping kitchenowl database (as $PG_USER)..."
pg_dump -h "$PG_HOST" -U "$PG_USER" -d kitchenowl -F c -f "$DUMP_DIR/kitchenowl.dump" 2>/dev/null || {
  echo "[$(date)] WARNING: kitchenowl dump failed, database may not exist yet"
}

unset PGPASSWORD

# --- MariaDB dumps (Seafile databases) ---
MYSQL_HOST="seafile-db"
MYSQL_USER="root"
MYSQL_PASS="$MYSQL_ROOT_PASSWORD"

for DB in ccnet_db seafile_db seahub_db; do
  echo "[$(date)] Dumping $DB database..."
  mysqldump -h "$MYSQL_HOST" -u "$MYSQL_USER" -p"$MYSQL_PASS" \
    --single-transaction --quick "$DB" 2>/dev/null | gzip > "$DUMP_DIR/${DB}.sql.gz" || {
    echo "[$(date)] WARNING: $DB dump failed, database may not exist yet"
  }
done

unset MYSQL_PASS

DUMP_COUNT=$(find "$DUMP_DIR" -type f | wc -l)
echo "[$(date)] Database dumps complete: $DUMP_COUNT files in $DUMP_DIR"
