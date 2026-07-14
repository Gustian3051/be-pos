#!/bin/sh
set -eu

: "${DATABASE_URL:?DATABASE_URL is required}"
: "${1:?usage: restore.sh backup.dump}"
BACKUP="$1"

test -f "$BACKUP"
test -f "$BACKUP.sha256"
sha256sum -c "$BACKUP.sha256"
pg_restore --clean --if-exists --no-owner --no-acl --dbname="$DATABASE_URL" "$BACKUP"
echo "restore completed"

