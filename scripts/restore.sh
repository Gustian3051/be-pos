#!/bin/sh
set -eu

: "${DATABASE_URL:?DATABASE_URL is required}"
: "${1:?usage: restore.sh backup.dump}"
BACKUP="$1"

test -f "$BACKUP"
test -f "$BACKUP.sha256"
(cd "$(dirname "$BACKUP")" && sha256sum -c "$(basename "$BACKUP").sha256")

# Restore menimpa data: minta nama database target secara eksplisit.
TARGET_DB="$(psql "$DATABASE_URL" -tAc 'SELECT current_database()')"
if [ "${CONFIRM_RESTORE:-}" != "$TARGET_DB" ]; then
  echo "restore dibatalkan: set CONFIRM_RESTORE=$TARGET_DB untuk menimpa database tersebut" >&2
  exit 1
fi

pg_restore --clean --if-exists --no-owner --no-acl --single-transaction --exit-on-error --dbname="$DATABASE_URL" "$BACKUP"
echo "restore completed"

