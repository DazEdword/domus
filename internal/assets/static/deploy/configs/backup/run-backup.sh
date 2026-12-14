#!/bin/sh
# Full backup orchestration: mount contract, database dumps, restic snapshot.
# This is the single entry point for both scheduled and manual runs.
#
# Usage: Run from restic-scheduler container.
#   /usr/local/bin/run-backup.sh            # full backup
#   /usr/local/bin/run-backup.sh --check    # verify the compose mount
#                                             contract only, touch nothing
#
# Optional: Set LOCAL_BACKUP_PATH to also restore an unencrypted copy locally
#   (e.g., LOCAL_BACKUP_PATH=/local-backup for homelab NFS mount)

set -e

# The compose contract: every path the deploy templates mount into this
# container (see docker-compose.yml.tmpl restic-scheduler volumes). A
# missing directory means the RUNNING container predates the compose file
# that declares it — a config drift that silently shrinks every snapshot.
# It happened with Seafile: run-backup "succeeded" while /data/seafile and
# /data/seafile_db did not exist in the container at all. Missing is a
# hard failure with the recreation order spelled out; empty is a warning
# (a fresh install legitimately has unused data dirs).
EXPECTED_PATHS="/data/immich /data/radicale /data/seafile /data/affine /data/affine_config /data/postgres /data/seafile_db /data/firefly_upload /data/kitchenowl /data/db_dumps"

check_mounts() {
  # $1 = "fatal" to exit on drift (backup runs), "quiet-info" otherwise.
  missing=""
  for p in $EXPECTED_PATHS; do
    [ -d "$p" ] || missing="$missing $p"
  done
  if [ -n "$missing" ]; then
    echo "[$(date)] FATAL: the compose file mounts these into restic-scheduler but they are absent in the running container:$missing" >&2
    echo "[$(date)] FATAL: the container predates the current compose config — recreate it: domus deploy up -e <env> (or docker compose up -d restic-scheduler)" >&2
    [ "$1" = fatal ] && exit 1
    return 1
  fi
  return 0
}

if [ "$1" = "--check" ]; then
  check_mounts info
  echo "[$(date)] Backup mount contract intact: all data paths present"
  exit 0
fi

# Export secrets (also done in entrypoint, but needed for manual runs via docker exec)
export B2_ACCOUNT_ID
export B2_ACCOUNT_KEY
export RESTIC_PASSWORD

echo "[$(date)] === Backup started ==="

echo "[$(date)] Step 0: Mount contract"
check_mounts fatal
for p in $EXPECTED_PATHS; do
  if [ -z "$(ls -A "$p" 2>/dev/null)" ]; then
    echo "[$(date)] WARNING: $p is empty — normal on fresh installs, suspicious long after setup" >&2
  fi
done

echo "[$(date)] Step 1: Database dumps"
DUMPS_INCOMPLETE=""
if ! /usr/local/bin/pre-backup.sh; then
  # pre-backup names the databases it could not dump. The file snapshot
  # still runs — losing every file is worse than a loud partial — but the
  # run ends nonzero so schedulers and domus backup report the gap.
  DUMPS_INCOMPLETE=1
fi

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

if [ -n "$DUMPS_INCOMPLETE" ]; then
  echo "[$(date)] === Backup finished WITH GAPS: consistent database dumps are incomplete (see Step 1 above) ===" >&2
  exit 1
fi
echo "[$(date)] === Backup finished successfully ==="
