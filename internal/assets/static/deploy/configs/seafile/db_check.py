#!/usr/bin/env python3
"""Report the seahub_db table count for the Seafile entrypoint's state guard.

Contract with the entrypoint: one integer on stdout when the database
answered; no stdout output when it could not be reached or read. That
"unknown" case is never a verdict — the guard abstains rather than
accuse a start it cannot judge, and the image's own wait_for_mysql keeps
handling the slow database. Reasons for abstaining go to stderr, where
`domus deploy logs seafile` can show them.

Why a direct query instead of a client binary: the seafile-mc image
ships no mysql client, but it does ship python3 with MySQLdb — the same
driver Seafile's own autoinit uses to create and migrate these databases.

Reads from the environment (injected by Docker Compose):
  SEAFILE_MYSQL_DB_HOST           database host (default: seafile-db)
  SEAFILE_MYSQL_DB_PORT           database port (default: 3306)
  SEAFILE_MYSQL_DB_SEAHUB_DB_NAME seahub database name (default: seahub_db)
  DB_ROOT_PASSWORD                root password to connect with
"""

import os
import sys

import MySQLdb

DEFAULT_HOST = "seafile-db"
DEFAULT_PORT = 3306
DEFAULT_SEAHUB_DB = "seahub_db"
CONNECT_TIMEOUT_SECONDS = 5


def env_or(name: str, default: str) -> str:
    """Value of an environment variable, with empty treated as unset."""
    return os.environ.get(name) or default


def fail(reason: str) -> int:
    """Say why there is no verdict; stdout stays empty."""
    print(f"db_check: {reason}", file=sys.stderr)
    return 1


def main() -> int:
    try:
        port = int(env_or("SEAFILE_MYSQL_DB_PORT", str(DEFAULT_PORT)))
    except ValueError:
        return fail(f"SEAFILE_MYSQL_DB_PORT is not a number: "
                    f"{os.environ.get('SEAFILE_MYSQL_DB_PORT')!r}")

    try:
        connection = MySQLdb.connect(
            host=env_or("SEAFILE_MYSQL_DB_HOST", DEFAULT_HOST),
            port=port,
            user="root",
            passwd=os.environ.get("DB_ROOT_PASSWORD", ""),
            db="information_schema",
            connect_timeout=CONNECT_TIMEOUT_SECONDS,
        )
    except MySQLdb.Error as exc:
        return fail(f"cannot reach the database: {exc}")

    try:
        cursor = connection.cursor()
        try:
            cursor.execute(
                "SELECT COUNT(*) FROM information_schema.tables "
                "WHERE table_schema = %s",
                (env_or("SEAFILE_MYSQL_DB_SEAHUB_DB_NAME", DEFAULT_SEAHUB_DB),),
            )
            row = cursor.fetchone()
        finally:
            cursor.close()
    except MySQLdb.Error as exc:
        return fail(f"cannot read table metadata: {exc}")
    finally:
        connection.close()

    if row is None or row[0] is None:
        return fail("the count query answered without a number")

    print(row[0])
    return 0


if __name__ == "__main__":
    sys.exit(main())
