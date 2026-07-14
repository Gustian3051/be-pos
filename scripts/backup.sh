#!/bin/sh
set -eu

: "${DATABASE_URL:?DATABASE_URL is required}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
mkdir -p "$BACKUP_DIR"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
TARGET="$BACKUP_DIR/warungkasir-$STAMP.dump"

pg_dump --format=custom --no-owner --no-acl --file="$TARGET" "$DATABASE_URL"
sha256sum "$TARGET" > "$TARGET.sha256"
find "$BACKUP_DIR" -type f -mtime "+$RETENTION_DAYS" -delete
echo "$TARGET"

