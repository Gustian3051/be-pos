#!/usr/bin/env bash
# Memulihkan backup ke database BARU. Database yang sudah ada tidak pernah
# ditimpa.
# Pemakaian: BACKUP_PASSPHRASE=... CONFIRM_RESTORE=<database_baru> bash scripts/restore.sh <file.dump.enc>
set -euo pipefail
: "${BACKUP_PASSPHRASE:?isi BACKUP_PASSPHRASE}"
: "${CONFIRM_RESTORE:?isi CONFIRM_RESTORE dengan nama database baru}"
file=${1:?file backup wajib}
target=$CONFIRM_RESTORE
[[ $target =~ ^[a-z_][a-z0-9_]*$ ]] || { echo "nama database tidak valid: $target" >&2; exit 1; }
[[ -f $file && -f $file.sha256 ]] || { echo "file atau checksum tidak ada: $file" >&2; exit 1; }
(cd "$(dirname "$file")" && sha256sum -c "$(basename "$file").sha256")
file=$(cd "$(dirname "$file")" && pwd)/$(basename "$file")
cd "$(dirname "$0")/.."

psql_admin() { docker compose exec -T postgres psql -U postgres -d postgres -v ON_ERROR_STOP=1 -Atc "$1"; }
if [[ $(psql_admin "SELECT count(*) FROM pg_database WHERE datname = '$target'") != 0 ]]; then
  echo "database $target sudah ada; pilih nama lain" >&2
  exit 1
fi
psql_admin "CREATE DATABASE $target OWNER pos_owner"
openssl enc -d -aes-256-cbc -pbkdf2 -iter 200000 -pass env:BACKUP_PASSPHRASE -in "$file" |
  docker compose exec -T postgres pg_restore -U postgres -d "$target" --exit-on-error
echo "pulih ke database $target; jalankan cmd/reconcile terhadapnya sebelum dipakai"
