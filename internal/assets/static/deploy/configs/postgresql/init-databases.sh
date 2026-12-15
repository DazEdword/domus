#!/bin/bash
# PostgreSQL initialization script — idempotent
# Safe to run on every container startup, including partial upgrades.
#
# When run via postgres-init service: connects to $POSTGRES_HOST:$POSTGRES_PORT
# When run via /docker-entrypoint-initdb.d: connects locally (Unix socket)
set -e

# Secrets come from SOPS-decrypted environment variables
AUTHELIA_PASSWORD="$AUTHELIA_DB_PASSWORD"
IMMICH_PASSWORD="$IMMICH_DB_PASSWORD"
LLDAP_PASSWORD="$LLDAP_DB_PASSWORD"
AFFINE_PASSWORD="$AFFINE_DB_PASSWORD"
FIREFLY_PASSWORD="$FIREFLY_DB_PASSWORD"
KITCHENOWL_PASSWORD="$KITCHENOWL_DB_PASSWORD"

EXPECTED_DBS="authelia immich affine"

if [ -n "$POSTGRES_HOST" ] && [ "$POSTGRES_HOST" != "localhost" ]; then
    # Remote TCP connection (postgres-init service)
    export PGPASSWORD="$POSTGRES_PASSWORD"
    PG_OPTS="-h $POSTGRES_HOST -p ${POSTGRES_PORT:-5432} -v ON_ERROR_STOP=1 --username $POSTGRES_USER --dbname postgres"
    PG_OPTS_IMMICH="-h $POSTGRES_HOST -p ${POSTGRES_PORT:-5432} -v ON_ERROR_STOP=1 --username $POSTGRES_USER --dbname immich"
else
    # Local init via docker-entrypoint — Unix socket, no -h flag
    PG_OPTS="-v ON_ERROR_STOP=1 --username $POSTGRES_USER --dbname postgres"
    PG_OPTS_IMMICH="-v ON_ERROR_STOP=1 --username $POSTGRES_USER --dbname immich"
fi

echo "Initializing authelia database..."
psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'authelia') THEN
        CREATE ROLE authelia WITH LOGIN PASSWORD '${AUTHELIA_PASSWORD}';
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE authelia OWNER authelia'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'authelia')\gexec
GRANT ALL PRIVILEGES ON DATABASE authelia TO authelia;
EOSQL

echo "Initializing immich database..."
psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'immich') THEN
        CREATE ROLE immich WITH LOGIN PASSWORD '${IMMICH_PASSWORD}' SUPERUSER;
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE immich OWNER immich'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'immich')\gexec
GRANT ALL PRIVILEGES ON DATABASE immich TO immich;
EOSQL

echo "Enabling pgvector + VectorChord extensions in immich database..."
psql $PG_OPTS_IMMICH <<EOSQL
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS vchord CASCADE;
-- matches what immich does when it creates the extension itself
ALTER DATABASE immich SET vchordrq.probes = 1;
EOSQL

if [ -n "$LLDAP_PASSWORD" ]; then
    echo "Creating lldap database and user..."
    EXPECTED_DBS="$EXPECTED_DBS lldap"
    psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'lldap') THEN
        CREATE ROLE lldap WITH LOGIN PASSWORD '${LLDAP_PASSWORD}';
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE lldap OWNER lldap'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'lldap')\gexec
GRANT ALL PRIVILEGES ON DATABASE lldap TO lldap;
EOSQL
fi

echo "Initializing affine database..."
psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'affine') THEN
        CREATE ROLE affine WITH LOGIN PASSWORD '${AFFINE_PASSWORD}';
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE affine OWNER affine'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'affine')\gexec
GRANT ALL PRIVILEGES ON DATABASE affine TO affine;
EOSQL

if [ -n "$FIREFLY_PASSWORD" ]; then
    echo "Creating firefly database and user..."
    EXPECTED_DBS="$EXPECTED_DBS firefly"
    psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'firefly') THEN
        CREATE ROLE firefly WITH LOGIN PASSWORD '${FIREFLY_PASSWORD}';
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE firefly OWNER firefly'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'firefly')\gexec
GRANT ALL PRIVILEGES ON DATABASE firefly TO firefly;
EOSQL
fi

if [ -n "$KITCHENOWL_PASSWORD" ]; then
    echo "Creating kitchenowl database and user..."
    EXPECTED_DBS="$EXPECTED_DBS kitchenowl"
    psql $PG_OPTS <<EOSQL
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'kitchenowl') THEN
        CREATE ROLE kitchenowl WITH LOGIN PASSWORD '${KITCHENOWL_PASSWORD}';
    END IF;
END
\$\$;
SELECT 'CREATE DATABASE kitchenowl OWNER kitchenowl'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'kitchenowl')\gexec
GRANT ALL PRIVILEGES ON DATABASE kitchenowl TO kitchenowl;
EOSQL
fi

echo "Verifying PostgreSQL initialization..."
MISSING=""
for DB in $EXPECTED_DBS; do
    if ! psql $PG_OPTS -Atc "SELECT 1 FROM pg_database WHERE datname = '$DB'" | grep -qx 1; then
        MISSING="$MISSING $DB"
    fi
done
for EXT in vector vchord; do
    if ! psql $PG_OPTS_IMMICH -Atc "SELECT 1 FROM pg_extension WHERE extname = '$EXT'" | grep -qx 1; then
        MISSING="$MISSING immich-extension:$EXT"
    fi
done

if [ -n "$MISSING" ]; then
    echo "PostgreSQL initialization INCOMPLETE — missing:$MISSING" >&2
    exit 1
fi

echo "PostgreSQL initialization complete."