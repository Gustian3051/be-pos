# WarungKasir Backend

Backend POS offline-first untuk toko sembako, kafe/restoran, apotek, toko bangunan, toko mebel, serta bengkel dan sparepart. Versi 2.0 menambahkan profil usaha, atribut produk adaptif, relasi akun–karyawan, penggajian, penghapusan aman khusus pemilik, resep menu, konsumsi bahan, serta harga pokok otomatis.

Backend modular yang mengacu pada SRS WarungKasir v2.0. API dibangun menggunakan Go, Gin, PostgreSQL, pgx, JWT, dan transaksi database serializable untuk operasi stok, resep, perhitungan harga pokok, serta penjualan.

## Kemampuan

- JWT access token, refresh token rotation, RBAC, login rate limiting, dan offline grant.
- Produk, kategori, barcode, satuan dasar, multi-satuan, harga eceran/grosir, dan histori versi.
- Hapus permanen produk baru khusus pemilik, dengan proteksi jika sudah memiliki riwayat transaksi atau stok.
- Manajemen karyawan dengan kode otomatis per toko serta penggajian bulanan, harian, dan per jam yang mencatat gaji pokok, bonus, potongan, nilai bersih, dan riwayat pembayaran.
- Mutasi stok append-only, saldo, stok minimum, batch opsional, kartu stok, penyesuaian, serta stok opname.
- Transaksi kasir atomik, pembayaran campuran, UUID idempoten, retur tanpa menghapus transaksi asal.
- Pelanggan, piutang, pembayaran sebagian/penuh, jatuh tempo, blokir, dan pesan pengingat manual.
- Pemasok, pembelian, penerimaan stok, HPP rata-rata, utang pemasok, pembayaran, saran belanja, dan retur.
- Buka/tutup sif, rekonsiliasi kas, pengeluaran, modal, pengambilan pemilik, dan koreksi.
- Dashboard laporan, ekspor CSV inventori, produk cepat/lambat, piutang, dan utang pemasok.
- Sinkronisasi offline-first dengan device sequence, payload hash, retry idempoten, pull cursor, dan monitoring perangkat.
- Audit log, request ID, CORS allow-list, security headers, body limit, graceful shutdown, Docker, dan CI.

## Alur akun dan kode karyawan

1. Pemilik membuat akun non-pemilik melalui menu **Administrasi**. Backend selalu menggunakan `store_id` dari sesi pemilik, sehingga akun baru otomatis berada pada toko yang sama dan pengguna tidak memasukkan ID toko.
2. Pemilik membuka **Karyawan & Gaji**, memilih akun yang masih aktif dan belum terhubung, lalu mengisi jabatan, tanggal mulai bekerja, dan sistem gaji.
3. Backend membuat kode berurutan per toko (`KK0001`, `KK0002`, dan seterusnya). Kode tidak diterima dari payload klien dan tidak berubah saat data karyawan diedit.
4. Satu akun hanya dapat terhubung ke satu karyawan. Akun berperan `owner` tidak dapat digunakan sebagai akun karyawan.

## Struktur produk dan bahan

- `stock`: produk siap jual tanpa bahan, misalnya air mineral. Penjualan mengurangi stok produk tersebut.
- `menu`: produk racikan yang wajib memiliki satu atau banyak bahan, misalnya Red Velvet. Penjualan mengurangi stok setiap bahan sesuai resep.
- `ingredient`: bahan baku yang dapat dipakai oleh banyak produk racikan, misalnya susu, bubuk Red Velvet, gula, dan es.
- `service`: jasa tanpa stok dan tanpa bahan.
- `medicine`: produk obat dengan data izin edar, dosis, dan kebutuhan resep.
- `material`: produk dengan spesifikasi/ukuran untuk toko bangunan dan toko mebel.

Pembuatan produk, satuan/harga awal, dan seluruh bahan resep diproses dalam satu transaksi. Jika salah satu bahan tidak valid, tidak ada produk setengah jadi yang tersimpan.

## Menjalankan

```bash
cp .env.example .env
# Wajib diisi di .env: JWT_SECRET (acak, minimal 32 karakter), POSTGRES_PASSWORD
# (sama dengan pada DATABASE_URL), STORAGE_ACCESS_KEY, dan STORAGE_SECRET_KEY.
docker compose up -d postgres rustfs
go run ./cmd/migrate
go run ./cmd/api
```

Jika PostgreSQL lokal tidak memakai TLS, pastikan `DATABASE_URL` diakhiri dengan `?sslmode=disable` seperti pada `.env.example`. Seluruh skema ada di `migrations/main.sql`. Selama belum produksi, perubahan skema dilakukan di file itu dan database dibuat ulang (`docker compose down -v`, lalu `up -d postgres` dan `go run ./cmd/migrate`); ini menghapus seluruh data.

Container API berjalan sebagai `production` (Swagger mati). Untuk membuka Swagger lewat compose, isi `COMPOSE_APP_ENV=development` di `.env`.

Skrip shell dijalankan dengan `sh scripts/backup.sh` (bit executable tidak disimpan dari Windows).

Volume PostgreSQL yang sudah ada tetap memakai password lama; ubah lewat `ALTER USER warungkasir PASSWORD '...'` bila perlu. Di belakang reverse proxy, isi `TRUSTED_PROXIES` agar pembatasan login dihitung per klien.

Setelah sebuah toko mencabut perangkat, perangkat baru selain milik owner harus disetujui lewat `POST /api/v1/admin/devices/{id}/approve` (daftar perangkat: `GET /api/v1/sync/devices`). Data sinkronisasi mengikuti izin pengguna, jadi klien harus mengulang Pull tanpa kursor saat pengguna di perangkat berganti. Batasan: identitas perangkat dikirim klien, sehingga kode perangkat aktif milik orang lain tetap bisa dipakai ulang; untuk memutus akses seseorang, nonaktifkan akunnya.

Backup dan restore: `scripts/backup.sh`, lalu `CONFIRM_RESTORE=<nama_database> scripts/restore.sh <file.dump>`.

Test integrasi memakai database khusus uji yang sudah dimigrasi:

```bash
DATABASE_URL="$TEST_DATABASE_URL" go run ./cmd/migrate
TEST_DATABASE_URL="$TEST_DATABASE_URL" go test ./internal/integration/
```

### Pembersihan otomatis

Setiap jam API menghapus kunci idempotensi berumur lebih dari 35 hari, refresh token kedaluwarsa, dan riwayat penghapusan sync berumur lebih dari 180 hari. Perangkat yang tidak sinkron lebih dari 180 hari menerima `invalid_cursor`: klien harus mengosongkan cache lalu Pull tanpa kursor.

### Gambar produk dan logo toko

Disimpan di RustFS dalam bucket privat (dibuat otomatis saat unggahan pertama); konsol: `http://localhost:9001`.

| Endpoint | Izin |
|---|---|
| `PUT /api/v1/products/{id}/image` | `product.manage` |
| `GET /api/v1/products/{id}/image` | semua pengguna toko |
| `DELETE /api/v1/products/{id}/image` | `product.manage` |
| `PUT`, `DELETE /api/v1/admin/store/logo` | `store.manage` |
| `GET /api/v1/admin/store/logo` | semua pengguna toko |

Unggah dengan `multipart/form-data` field `file` (JPEG, PNG, atau WebP, maksimal `MAX_IMAGE_BYTES`). Respons produk, Sync Pull, pengaturan toko, dan struk memuat `image_url`/`logo_url` yang berubah setiap gambar diganti, sehingga aman di-cache. URL tersebut tetap membutuhkan header `Authorization`, jadi frontend mengambilnya dengan `fetch`, bukan langsung `<img src>`.

`scripts/backup.sh` hanya mencadangkan database; cadangkan volume `rustfs_data` secara terpisah. Foto milik produk yang dihapus permanen tidak ikut terhapus dari storage.

Health check:

```bash
curl http://localhost:8080/health/ready
```

Dokumentasi API interaktif tersedia setelah server berjalan:

```text
http://localhost:8080/swagger/index.html
```

Klik **Authorize** lalu isi `Bearer <access_token>` untuk mencoba endpoint yang terlindungi. Spesifikasi tersedia dalam format Swaggo/Swagger 2.0 di `docs/swagger.yaml` dan `docs/swagger.json`; kontrak OpenAPI 3.1 tetap tersedia di `docs/openapi.yaml`.

Untuk menghasilkan ulang dokumentasi dari anotasi kode:

```bash
go install github.com/swaggo/swag/cmd/swag@v1.16.6
swag init -g cmd/api/main.go -o docs --parseInternal --outputTypes go,json,yaml
```

## Registrasi toko dan pemilik

Setiap registrasi membuat satu toko baru, role bawaan, kategori awal, satuan awal, dan akun pemilik secara atomik. Kategori serta satuan mengikuti jenis usaha yang dipilih; produk dan transaksi tetap kosong:

```bash
curl -X POST http://localhost:8080/api/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"store_name":"Toko Sumber Rezeki","business_type":"grocery","username":"owner","full_name":"Pemilik Toko","password":"GantiPasswordKuat123!"}'
```

`store_name` dan `business_type` wajib diisi. Pilihan yang tersedia: `grocery`, `cafe_restaurant`, `pharmacy`, `building_materials`, `furniture`, dan `workshop_spareparts`. Produk, pemasok, pelanggan, transaksi, dan stok tidak dibuat sebagai data contoh. Login tetap cukup menggunakan `username` dan `password`; pengguna tidak perlu memasukkan ID toko.

## Seed 500 produk toko sembako

Paket menyertakan `seeds/grocery_products_500.csv` berisi tepat 500 produk pengujian yang mencakup seluruh kategori awal toko sembako: sembako, bumbu dan bahan masak, makanan instan, minuman, makanan ringan, rokok, perawatan diri, perawatan rumah, produk bayi, dan produk rumah tangga. Seed ini **opsional**, tidak dijalankan saat registrasi, dan tidak membuat stok atau transaksi palsu.

Jalankan menggunakan nama pengguna akun pemilik:

```bash
go run ./cmd/seed-grocery-products -username owner
```

Bila nama pengguna pemilik dipakai pada lebih dari satu toko, gunakan ID toko:

```bash
go run ./cmd/seed-grocery-products -store-id <uuid-toko>
```

Perintah aman dijalankan ulang: SKU seed `GRC-0001` sampai `GRC-0500` tidak digandakan; harga, HPP, status, dan satuan yang sudah diubah toko dipertahankan. Seeder menolak toko selain jenis `grocery` dan menolak menimpa SKU `GRC-*` yang bukan berasal dari seed ini.

## Konvensi data

- Nilai uang adalah integer Rupiah (`int64`).
- Kuantitas menggunakan skala per seribu. `1000` berarti `1` satuan; `1500` berarti `1,5` satuan.
- `conversion_factor_milli=40000` berarti satu satuan jual berisi `40` satuan dasar.
- UUID transaksi dibuat di perangkat dan dikirim sebagai `Idempotency-Key`.
- Transaksi selesai tidak dihapus; void/retur dibuat sebagai koreksi append-only.

## Pengujian

```bash
go test ./... -race
go vet ./...
```

GitHub Actions menjalankan pemeriksaan dokumentasi dan format, vet, migrasi dua kali, test (termasuk integrasi database) dengan race detector, build, dan `docker build` pada setiap push/PR.

## Struktur

```text
cmd/api                 entrypoint HTTP API
cmd/migrate             migration runner
cmd/seed-grocery-products seed opsional 500 produk sembako
internal/app            composition root
internal/auth           authentication dan RBAC
internal/catalog        produk, satuan, dan harga
internal/inventory      stok dan opname
internal/sales          POS, pembayaran, dan retur
internal/customer       pelanggan dan piutang
internal/employee       karyawan dan penggajian
internal/purchase       pemasok dan pembelian
internal/cash           sif dan kas
internal/report         laporan operasional/keuangan
internal/sync           sinkronisasi offline-first
internal/admin          pengguna, toko, perangkat, audit
internal/business       profil jenis usaha dan data awal
internal/seed           seeder produk pengujian yang idempoten
internal/platform       infrastruktur lintas modul
migrations              skema PostgreSQL
docs                    OpenAPI/Swagger dan laporan audit
```

## Batas backend

Pencetakan Bluetooth, pemindaian kamera, SQLite lokal, dan antarmuka dashboard dijalankan oleh aplikasi Flutter/web. Backend menyediakan data, otorisasi, idempotensi, dan kontrak API untuk kebutuhan tersebut.
