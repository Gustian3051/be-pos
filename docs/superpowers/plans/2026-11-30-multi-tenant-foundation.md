# Fondasi Banyak Toko (Multi-Tenant) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Banyak usaha berbagi satu aplikasi dan database tanpa bisa saling melihat, dengan migrasi bertahap.

**Architecture:** Penanda usaha diisi database sendiri (nilai bawaan kolom) dan disaring Row Level Security. Aplikasi hanya perlu menyetel usaha pada setiap koneksi yang dipinjam dari pool, lewat kait pool yang membaca `context`, sehingga sebagian besar query tidak berubah dan tidak ada query yang bisa "lupa menyaring".

**Tech Stack:** Go 1.26, Gin, pgx/v5 pool, PostgreSQL 17 RLS; Next.js 16.

**Spec:** [2026-11-30-multi-tenant-foundation-design.md](../specs/2026-11-30-multi-tenant-foundation-design.md)

## Global Constraints

- Commit hanya bila pemilik memintanya. Database `pos` tidak dibuang tanpa persetujuan; tes memakai database sekali pakai.
- RLS **tanpa** `FORCE`; runtime `pos_app` bukan pemilik tabel; server menolak start bila pemilik, superuser, atau `BYPASSRLS`.
- Setelan koneksi: `app.business_id`, `app.outlet_id`. Kosong = belum ditetapkan = tidak ada baris.
- Nama constraint unique yang sudah dipetakan ke pesan galat dipertahankan: `users_username_key`, `registers_code_key`, `categories_name_key`, `brands_name_key`, `units_symbol_key`, `products_sku_key`, `product_barcodes_barcode_key`, `one_open_register`, `one_open_cashier`.
- Kode toko: 6 karakter dari `ABCDEFGHJKLMNPQRSTUVWXYZ23456789`, tidak membedakan huruf besar.
- Penyesuaian tes lama hanya mengubah penyiapan (usaha, login), tidak mengubah harapan hasil.
- Tidak boleh ada pooler eksternal bermode transaksi di depan PostgreSQL (setelan melekat pada koneksi).
- Tes: `TEST_DATABASE_URL='postgres://pos_owner:pos_owner@127.0.0.1:5434/pos?sslmode=disable'`.

## Review Focus

1. Koneksi pool bekas usaha A dipakai request usaha B atau request tanpa usaha: tidak ada baris A (Task 2, 4).
2. Cookie sesi usaha lain di perangkat yang sama saat login: sesi lama tercabut, tidak ada campur (Task 3).
3. ID milik usaha lain di **badan** request (barang, supplier, shift, satuan, role): ditolak, tidak ada rujukan silang (Task 4).
4. Laporan, CSV, audit, dan pencarian tidak pernah memuat angka usaha lain (Task 4).
5. Migrasi kedua pada database berisi data dua usaha mengubah semua baris, bukan nol (Task 1, 4).

---

### Task 1: Migrasi bernomor

**Files:** Modify `internal/platform/db/migrate.go`, `migrations/embed.go`, `cmd/migrate/main.go`, `internal/testkit/db.go`, `internal/app/router.go`, `infra/db`, `.github/workflows/ci.yml`; Rename `migrations/main.sql` → `migrations/0001_init.sql` (isi belum berubah); Test `internal/platform/db/migrate_test.go`.

**Interfaces — Produces:** `migrations.Files embed.FS`; `db.Migrate(ctx, pool, fsys fs.FS) error`; `db.CheckSchema(ctx, pool, fsys fs.FS) error`; versi = awalan angka nama berkas; tabel `schema_migrations(version text, checksum text, applied_at)`.

- [ ] Tes dengan `fstest.MapFS`: dua berkas diterapkan berurutan; jalan ulang tanpa efek; berkas kedua ditambahkan pada database berisi data → hanya ia yang jalan; isi berkas lama berubah → galat; database punya versi yang tidak dikenal binary → `CheckSchema` galat; database lama berversi `main` → galat dengan pesan "buat database baru"; migrasi gagal di tengah → versinya tidak tercatat. Jalankan, gagal.
- [ ] Implementasi (satu transaksi per berkas, di bawah advisory lock yang sama). `go test ./...` ok.

### Task 2: Usaha melekat pada koneksi

**Files:** Create `internal/platform/db/scope.go`, `scope_test.go`; Modify `internal/platform/db/db.go`, `cmd/api/main.go`.

**Interfaces — Produces:**
- `type Scope struct{ Business, Outlet uuid.UUID }`; `db.WithScope(ctx, Scope) context.Context`; `db.ScopeFrom(ctx) (Scope, bool)`.
- `db.Config` memasang `BeforeAcquire` yang **selalu** menyetel `app.business_id` dan `app.outlet_id` (string kosong bila tanpa scope) dan membuang koneksi bila gagal.
- `db.RequireRuntimeRole(ctx, pool) error`.

- [ ] Tes (pool `MaxConns=1`): acquire dengan scope A → `current_setting` = A; berikutnya tanpa scope → kosong; lalu B → B; di dalam `InTx` dan `QueryRow` pool langsung sama. `RequireRuntimeRole`: pemilik → galat; `pos_app` → nil. Jalankan, gagal.
- [ ] Implementasi; `cmd/api` memanggil penjaga setelah `Open`. `go test ./internal/platform/...` ok.

### Task 3: Skema bertanda usaha, masuk, dan seluruh modul

Satu tugas karena perubahan skema mematahkan semuanya sekaligus; selesai hanya bila seluruh tes hijau.

**Files:** Rewrite `migrations/0001_init.sql`; Modify `internal/auth/*`, `internal/settings/*`, `internal/testkit/*`, penomoran di `sales`, `purchasing`, `cashier`, upsert bucket di `inventory/repo.go`, `importer/{apply,run}.go`, `auth/users.go` (lock), `audit` bila perlu.

**Interfaces — Produces:**
- SQL: `app_business_id()`, `app_outlet_id()` (`NULLIF(current_setting(…, true), '')::uuid`); `businesses(id, code, name, status, created_at)`; `outlets(id, business_id, name, address, timezone, restricted_sales_eligible, policy_version, policy_reviewed_at, version)` menggantikan `store_settings`.
- Setiap tabel usaha: `business_id uuid NOT NULL DEFAULT app_business_id()`, `UNIQUE (business_id, id)`, kebijakan `USING/ WITH CHECK (business_id = app_business_id())`; setiap foreign key antar tabel usaha menjadi `(business_id, x_id)`. Tabel cabang juga `outlet_id uuid NOT NULL DEFAULT app_outlet_id()`; `inventories` PK `(outlet_id, product_id)`.
- Sistem tanpa RLS: `roles`, `permissions`, `role_permissions`, `schema_migrations`.
- `number_counters(business_id, kind, value)` dan `next_number(kind text) RETURNS bigint`, menggantikan enam sequence; dipanggil selambat mungkin.
- Fungsi `SECURITY DEFINER` dengan `SET search_path`, `EXECUTE` hanya `pos_app`: `auth_lookup_login(code, username)`, `auth_lookup_email(email)`, `auth_lookup_session(token_hash)`, `auth_revoke_token(token_hash, at)`.
- `users.email text` unik tanpa membedakan huruf (boleh kosong).
- `POST /auth/login` `{code, username, password}` **atau** `{email, password}`; `SessionResponse` + `business{code,name}`, `outlet{id,name}`.
- `auth.Authenticate` memasang `db.WithScope` pada `c.Request`.
- `auth.CreateBusiness(ctx, ownerPool, NewBusiness{Name, Email, Username, DisplayName, Password}) (code string, error)`.
- testkit: `app.Business` (usaha bawaan, dipakai helper lama), `app.NewBusiness() *Tenant` dengan `As`, `Login`, `CreateUser`.

- [ ] Tes baru lebih dulu: login kode+username, login email, kode salah / username salah / password salah / usaha `SUSPENDED` → jawaban 401 identik; sesi usaha yang ditangguhkan → 401; kode huruf kecil diterima; login di perangkat bercookie usaha lain mencabut sesi lama; dua usaha boleh username `kasir`; email tidak bisa diisi lewat `/users`. Jalankan, gagal.
- [ ] Skema, grant (tetap tanpa UPDATE/DELETE pada dokumen; `businesses` hanya SELECT dan UPDATE kolom `name`), auth, penomoran, lock baris usaha (`SELECT … FROM businesses … FOR UPDATE`) menggantikan dua advisory lock hash.
- [ ] Sesuaikan testkit dan tes lama (penyiapan saja). `go vet ./... && go test ./...` ok.

### Task 4: Bukti pemisahan

**Files:** Create `internal/app/isolation_test.go`, `internal/platform/db/schema_rules_test.go`.

- [ ] Tes katalog database: setiap tabel di `public` ada di daftar sistem **atau** punya `business_id NOT NULL`, RLS aktif dan sebuah kebijakan; setiap foreign key antar tabel usaha memuat `business_id`; setiap index unique tabel usaha diawali `business_id` (kecuali yang terdaftar beralasan: PK uuid, `users.email`, `businesses.code`, `auth_sessions.token_hash`).
- [ ] Tes rute: usaha B diisi lengkap (barang, stok, supplier, pembelian, shift, penjualan, retur, koreksi, kas, impor). Pemilik A memanggil **setiap** route ber-parameter dengan ID B → 404; setiap route daftar/laporan/CSV tidak memuat ID, nomor, SKU, atau angka B; setiap POST/PATCH yang menerima ID di badan, diberi ID B → 4xx. Hitungan semua tabel B tidak berubah. Daftar route diambil dari router; route baru tanpa kasus membuat tes gagal.
- [ ] Tes bersamaan: dua usaha menjual, membeli, dan meretur dengan SKU dan barcode sama → nomor masing-masing mulai `…000001` tanpa celah; rekonsiliasi per usaha bersih.
- [ ] Tes role runtime: `SELECT * FROM sales` tanpa scope → 0 baris; `INSERT` tanpa scope → ditolak; `INSERT` dengan `business_id` usaha lain → ditolak.
- [ ] Tes migrasi pada data: database berisi dua usaha + migrasi uji `UPDATE products SET …` → baris kedua usaha berubah.
- [ ] Tiap kegagalan diperbaiki di skema atau kode, bukan di tes. Ok.

### Task 5: Perintah operator

**Files:** Create `cmd/business` (menggantikan `cmd/bootstrap-owner`); Modify `cmd/{reconcile,seed,loadtest}`, `internal/seed`, `README.md`, `scripts/`, `Dockerfile` bila perlu.

**Interfaces — Produces:** `business create -name -email -username -display-name` (password dari env; mencetak kode toko); `business reset-owner -code`; `business status -code -set ACTIVE|SUSPENDED`; `reconcile` memakai URL pemilik, per usaha dalam transaksi `SET LOCAL ROLE pos_app` + scope, keluar 1 bila salah satu selisih dan menyebut kodenya; `seed` membuat dua usaha contoh dengan username dan SKU sama.

- [ ] Tes seed (dua usaha, semua role, jalan ulang tidak menggandakan), create/reset/status, reconcile mendeteksi selisih yang disuntikkan pada satu usaha saja. Gagal → implementasi → ok.

### Task 6: Pembatas masuk dan proxy

**Files:** Modify `internal/auth/{handler,limiter}.go`, `internal/platform/config/config.go`, `docker-compose.yml`, `.env.example`.

- [ ] Tes: batas identitas `ip|kode|username` (atau `ip|email`) tetap 10/menit; batas per alamat 300/menit lintas identitas; produksi tanpa `TRUSTED_PROXIES` → `config.Load` galat. Gagal → implementasi → ok.

### Task 7: Layar

**Files:** Modify `fe-pos/src/app/login/page.tsx`, `features/auth/session.tsx`, `components/layout/AppShell.tsx`, `features/settings/Settings.tsx`, `lib/api/types.ts`, `scripts/e2e.mjs`, `tests/e2e/*`.

- [ ] Tes unit: dua cara masuk; kode toko diingat di perangkat dan bisa diganti; nama usaha tampil; pengaturan menyebut cabang. Gagal → implementasi → `npm run gen:api && npm run check` ok.
- [ ] E2E disesuaikan (membuat usaha lewat `cmd/business`, mengisi kode toko) + satu skenario dua usaha: pemilik B tidak melihat produk dan penjualan A, termasuk lewat alamat rincian langsung. `npm run test:e2e` ok.

### Task 8: Beban, dokumen, peralihan, review

- [ ] `loadtest` dengan 200 usaha kecil + 1 usaha 10.000 SKU, 5 kasir: pencarian p95 < 300 ms, checkout 30 baris p95 < 1 s, tanpa oversell. Catat angka; bila indeks kurang, tambah indeks diawali `business_id`.
- [ ] `go test -race ./...` di Docker. PRD, architecture, database-design, API spec, README, SOP (kode toko), checklist diperbarui.
- [ ] Review independen (model paling mampu) dengan fokus kebocoran antar usaha; satu putaran perbaikan.
- [ ] Minta persetujuan membuang database `pos`; cadangkan; migrasi; `seed`; bangun ulang `api`.
