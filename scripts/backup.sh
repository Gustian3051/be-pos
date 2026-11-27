#!/bin/sh
set -eu

: "${DATABASE_URL:?DATABASE_URL is required}"
BACKUP_DIR="${BACKUP_DIR:-./backups}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
# Dump berisi data pelanggan: hanya pemilik berkas yang boleh membaca.
umask 077
mkdir -p "$BACKUP_DIR"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
NAME="warungkasir-$STAMP.dump"
TARGET="$BACKUP_DIR/$NAME"

# Dump setengah jadi tidak boleh tertinggal.
trap 'rm -f "$TARGET.part"' EXIT
pg_dump --format=custom --no-owner --no-acl --file="$TARGET.part" "$DATABASE_URL"
mv "$TARGET.part" "$TARGET"
# Checksum memuat nama berkas saja agar tetap cocok bila folder dipindah.
(cd "$BACKUP_DIR" && sha256sum "$NAME" > "$NAME.sha256")
find "$BACKUP_DIR" -maxdepth 1 -type f -name 'warungkasir-*.dump*' -mtime "+$RETENTION_DAYS" -delete
echo "$TARGET"
