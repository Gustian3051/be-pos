# Rancangan: Rebuild Backend POS (F1 + F2)

Tanggal: 29 November 2026 | Status: draft menunggu persetujuan

## 1. Maksud dan alasan

Mengganti seluruh backend lama (WarungKasir: multi-toko, JWT, sync offline) dengan backend baru untuk toko sembako sesuai dokumen perencanaan. Kode lama tidak dipertahankan; ia tetap ada di riwayat git. Nama aplikasi belum diputuskan.

## 2. Sumber kebenaran

Kontrak lengkap ada di dokumen berikut. Dokumen rancangan ini hanya memuat keputusan tambahan dan penyimpangan.

- [PRD](../../PRD.md): FR-01 sampai FR-16, NFR-01 sampai NFR-08
- [Business Rules](../../business-rules.md): BR-01 sampai BR-12 dan BR-14
- [API](../../api-specification.md): bagian 1 sampai 8 dan 10
- [Database](../../database-design.md): bagian 1 sampai 9 dan 11
- [Architecture](../../architecture.md)
- [Checklist](../../task-checklist.md): T-1xx, T-2xx, AT-01 sampai AT-30 (bagian backend)

Bila berbeda: Business Rules mengalahkan dokumen lain, dan bagian 5 rancangan ini mengalahkan semuanya.

## 3. Tujuan dan batas

**Tujuan:** semua kebutuhan backend F1 dan F2 berjalan, dengan stok, HPP, kas dan pembayaran konsisten pada transaksi bersamaan, dibuktikan dengan tes pada PostgreSQL asli.

**Bukan tujuan:** frontend (T-113, T-126, UI pada T-135, T-203, T-206, T-214, T-215, T-221), Nginx, F3 ke atas, discovery F0, UAT, deployment staging, dan semua fitur lama di luar MVP (multi-toko, retur, piutang, karyawan, resep, sync, gambar, jenis usaha lain).

**Anti-tujuan:** angka stok atau uang memakai floating point; aturan bisnis hanya divalidasi klien; fitur "sekalian" di luar F1/F2.

## 4. Pendekatan

| Pendekatan | Untung | Rugi |
|---|---|---|
| **Tulis baru, bertahap (dipilih)** | Kesalahan mesin stok ketahuan sebelum penjualan dibangun di atasnya; ada titik cek | Perlu beberapa kali tanggapan |
| Tulis baru, sekali jalan | Satu kali cek | Hasil terlalu besar untuk diperiksa; salah paham terlambat ketahuan |
| Ubah kode lama bertahap | Selalu bisa di-build | Model data lama terlalu berbeda |

Dipilih oleh pemilik proyek. Mengubah kode lama ditolak karena skema, autentikasi dan satuan angkanya berbeda.

## 5. Keputusan

### 5.1 Ditentukan pemilik proyek

- Cakupan F1 + F2 sesuai dokumen.
- Go 1.26.0, dokumentasi API dengan swaggo.
- Tulis baru secara bertahap.
- Nama aplikasi belum fix.
- **Biaya untuk ADMIN.** ADMIN melihat biaya di dokumen pembelian (cukup `purchasing.read`). HPP, nilai stok, rata-rata modal, nilai mutasi dan laba tetap butuh `reports.cost` (OWNER). Ini memperjelas BR-14: "biaya di semua response" tidak mencakup dokumen pembelian.
- **Harga jual.** Secara default hanya OWNER yang punya `pricing.write`. Disediakan role tambahan `PRICING` (hanya `pricing.write`) yang bisa OWNER berikan ke ADMIN tertentu lewat `role_ids`; tanpa endpoint baru.

### 5.2 Penyimpangan dari dokumen

| Dokumen | Yang dikerjakan | Alasan |
|---|---|---|
| OpenAPI 3.1 | Swagger 2.0 dari swaggo, di `docs/swagger/` | Permintaan swaggo |
| Migrasi berversi dan uji upgrade (T-103, AT-29) | Satu `migrations/main.sql`; tetap dengan advisory lock, checksum dan re-run tanpa efek. Perubahan skema = buat ulang database | Belum produksi |
| Struktur monorepo `services/api` | Backend tetap di akar repo ini | Repo ini khusus backend |
| Nama "Sembako POS" | Netral: modul `github.com/pos/backend`, database `pos` | Nama belum fix |

### 5.3 Pilihan teknis

- Gin, pgx/pgxpool, SQL ditulis langsung (tanpa ORM dan sqlc).
- Uang `int64` rupiah; kuantitas dan faktor `shopspring/decimal` dan `numeric(20,6)`. Di JSON keduanya berupa string.
- Penulisan memakai READ COMMITTED dengan lock eksplisit sesuai urutan di Architecture bagian 7; quote memakai REPEATABLE READ read-only. Deadlock dan serialisasi diulang terbatas, lalu 503.
- Paket: `internal/{auth,catalog,compliance,inventory,purchasing,sales,payments,cashier,reporting,audit,settings}` dan `internal/platform/{db,http,config,clock,idempotency,decimal,observability}`. Penjualan dan pembelian memanggil layanan inventory dalam transaksi yang sama. Tidak ada jalur lain yang mengubah saldo.
- Kode platform lama (pool, middleware, audit, idempotency) boleh diadaptasi bila sesuai kontrak baru.
- Password Argon2id, minimal 10 karakter. Sesi opaque, hanya hash yang disimpan, cookie `pos_session`, idle 30 menit, absolut 12 jam. Token CSRF diturunkan dari token sesi (HMAC) sehingga `/auth/me` bisa mengembalikannya lagi.
- Rate limit login di memori proses (satu instance).
- Owner pertama dibuat lewat `cmd/bootstrap-owner`; tidak ada password bawaan. Owner aktif terakhir tidak bisa dinonaktifkan atau dicabut rolenya.
- Dua role database: pemilik skema untuk migrasi, dan role runtime tanpa UPDATE/DELETE pada ledger, audit dan dokumen posted. Dibuat oleh skrip init Compose.
- Nomor dokumen `SL-000001` dan `PU-000001` dari sequence; boleh ada celah.
- `cmd/reconcile` memeriksa ledger, bucket, dokumen dan kas tanpa mengubah data.
- `/health/ready` memeriksa database dan checksum skema.
- Pesan error API berbahasa Indonesia.
- Port Compose bisa diatur (`API_PORT`, `DB_PORT`) dan hanya diikat ke 127.0.0.1.

### 5.4 Pengisian celah dokumen (mohon dicek)

- **Harga saat membuat produk.** BR-14: ADMIN tanpa role `PRICING` tidak punya `pricing.write`. Maka mengisi `selling_price_rp` butuh `pricing.write`; tanpa izin itu produk dibuat tanpa harga dan unitnya belum bisa dijual sampai harga diisi OWNER.
- **Kode kemasan produk terbatas.** Daftar yang diizinkan: TOBACCO = `PACK`, `CARTON`; CIGAR = `STICK`, `PACK`, `BOX`; E_CIGARETTE = `DEVICE`, `CARTRIDGE`, `BOTTLE`, `PACK`. Daftar ini bukan nasihat hukum dan wajib ditinjau sebelum dipakai (T-004).
- **Klasifikasi produk.** Setiap perubahan yang mengubah klasifikasi efektif produk, termasuk memindahkan produk ke kategori lain, butuh `compliance.write`. Bila menjadi terbatas, unit tanpa kode yang diizinkan menjadi tidak bisa dijual tetapi tetap aktif, sehingga stoknya aman walau bucket masih berisi.
- **Produk terbatas oleh ADMIN.** ADMIN boleh membuatnya tanpa kode kemasan; unitnya belum bisa dijual sampai OWNER mengisi kode lewat `unit-configuration`.
- **Mengaktifkan penjualan unit.** `is_sellable=true` tanpa harga atau tanpa kode yang sah diterima tetapi disimpan `false`. Setelah syarat terpenuhi, unit diaktifkan eksplisit; mengisi harga tidak mengaktifkannya otomatis.
- **Peringatan di bawah modal.** Respons ubah harga memuat penanda peringatan hanya untuk pengguna dengan `reports.cost`.
- **Backup.** Skrip membuat `pg_dump` custom, checksum dan enkripsi; menyalin ke luar mesin dan menjadwalkannya tugas operator.
- **Observability.** Log JSON dengan request_id, actor, route, status dan latency. Tanpa server metrics atau alert terpisah.

## 6. Tahapan

Setiap tahap selesai bila tesnya lulus, Swagger tahap itu lengkap, dan pemilik proyek diberi kesempatan mengecek.

| Tahap | Isi | Bukti lulus |
|---|---|---|
| 1. Fondasi dan auth | Hapus kode lama; Go 1.26; config, DB, migrasi, error envelope, idempotency, audit; Compose, CI; auth, RBAC, users, roles, store, compliance, registers | AT-01 (bagian auth), AT-22, AT-29 |
| 2. Katalog | Kategori, merek, unit, produk, konversi, graph kemasan, harga dan histori, barcode, kebijakan produk terbatas, If-Match | AT-02, AT-03 (harga), AT-04, AT-12 (konfigurasi), AT-27 |
| 3. Mesin stok | Saldo, bucket, ledger, unpack, opening, adjustment, HPP rata-rata, rekonsiliasi | Vektor BR-08 A/B/C, AT-06, AT-19, AT-24. **Gate F1** |
| 4. Pembelian dan shift | Supplier, posting pembelian, buka/tutup shift, kas | AT-13, AT-23 |
| 5. Penjualan | Quote, checkout, pembayaran, riwayat, struk | AT-05, AT-07 sampai AT-12, AT-14 sampai AT-16, AT-20, AT-21, AT-25, AT-26, AT-30 |
| 6. Laporan dan operasional | Laporan JSON/CSV, audit log, backup/restore, log, README, uji beban | AT-17, AT-18, target PRD pada 10.000 SKU dan 5 kasir |

Uji yang menyangkut UI (AT-28) dan perangkat tidak termasuk.

## 7. Syarat selesai

- `go vet`, `gofmt`, `go test -race` dan `docker build` bersih di Go 1.26.
- Tes integrasi dan konkurensi berjalan pada PostgreSQL asli.
- Semua endpoint di API bagian 2 ada, plus health, dan tercatat di Swagger. Swagger mati di production.
- Hasil uji beban dicatat apa adanya, termasuk bila target tidak tercapai.

## 8. Diserahkan ke pelaksana

Nama dan bentuk fungsi internal, struktur file dalam tiap paket, DDL rinci dan index, parameter Argon2id, pilihan versi dependency yang cocok dengan Go 1.26, serta alat uji beban.

## 9. Kendala

- Lingkungan: Windows, Docker Desktop. Container proyek lain di mesin yang sama tidak boleh disentuh.
- Tidak ada commit tanpa diminta.
