#!/bin/sh
# Dijalankan sekali oleh image postgres saat volume masih kosong.
set -eu
: "${POS_OWNER_PASSWORD:?}" "${POS_APP_PASSWORD:?}"
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres \
  -v owner_pw="$POS_OWNER_PASSWORD" -v app_pw="$POS_APP_PASSWORD" <<'SQL'
CREATE ROLE pos_owner LOGIN CREATEDB PASSWORD :'owner_pw';
CREATE ROLE pos_app LOGIN PASSWORD :'app_pw';
-- Owner boleh SET ROLE pos_app (dipakai tes untuk memeriksa hak runtime).
GRANT pos_app TO pos_owner;
CREATE DATABASE pos OWNER pos_owner;
SQL
