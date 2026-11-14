#!/bin/sh
# Full backup orchestration: database dumps + restic snapshot.
# This is the single entry point for both scheduled and manual runs.
#
# Usage: Run from restic-scheduler container.
#   /usr/local/bin/run-backup.sh
#
# Optional: Set LOCAL_BACKUP_PATH to also restore an unencrypted copy locally
#   (e.g., LOCAL_BACKUP_PATH=/local-backup for homelab NFS mount)

set -e

# Export secrets (also done in entrypoint, but needed for manual runs via docker exec)
export B2_ACCOUNT_ID
export B2_ACCOUNT_KEY
export RESTIC_PASSWORD

echo "[$(date)] === Backup started ==="

echo "[$(date)] Step 1: Database dumps"
/usr/local/bin/pre-backup.sh

echo "[$(date)] Step 2: Restic snapshot (encrypted)"
restic backup \
  /data/immich \
  /data/radicale \
  /data/seafile \
  /data/affine \
  /data/affine_config \
  /data/postgres \
  /data/seafile_db \
  /data/firefly_upload \
  /data/kitchenowl \
  /data/db_dumps

if [ -n "$LOCAL_BACKUP_PATH" ]; then
  echo "[$(date)] Step 3: Restoring unencrypted copy to $LOCAL_BACKUP_PATH"
  TMP_DIR=$(mktemp -d /tmp/restic-restore-XXXXXX)
  restic restore latest --target "$TMP_DIR"
  rsync -rltD --no-perms --no-owner --no-group "$TMP_DIR/" "$LOCAL_BACKUP_PATH/"
  rm -rf "$TMP_DIR"
  echo "[$(date)] Unencrypted backup complete"
fi

echo "[$(date)] === Backup finished successfully ==="
