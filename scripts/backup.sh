#!/usr/bin/env bash
# Backup terenkripsi database di service postgres Compose.
# Pemakaian: BACKUP_PASSPHRASE=... bash scripts/backup.sh [direktori]
# Database: POS_DB dari environment, lalu dari .env, lalu pos.
# Salin hasilnya ke luar mesin ini.
set -euo pipefail
: "${BACKUP_PASSPHRASE:?isi BACKUP_PASSPHRASE}"
dir=${1:-backups}
# Setelah pemulihan, POS_DB di .env menunjuk database yang sedang dipakai.
env_file="$(dirname "$0")/../.env"
from_env=""
if [[ -f $env_file ]]; then
  from_env=$(sed -n 's/^POS_DB=//p' "$env_file" | tail -1 | tr -d '\r')
fi
db=${POS_DB:-${from_env:-pos}}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
cd "$(dirname "$0")/.."
name="$db-$(date -u +%Y%m%dT%H%M%SZ).dump.enc"
trap 'rm -f "$dir/$name.partial"' EXIT
# Dump langsung dienkripsi; tidak ada salinan polos di disk.
docker compose exec -T postgres pg_dump -U postgres -Fc "$db" |
  openssl enc -aes-256-cbc -pbkdf2 -iter 200000 -salt -pass env:BACKUP_PASSPHRASE -out "$dir/$name.partial"
mv "$dir/$name.partial" "$dir/$name"
(cd "$dir" && sha256sum "$name" >"$name.sha256")
echo "$dir/$name"
