# WarungKasir Backend

Backend POS offline-first untuk toko sembako, kafe/restoran, apotek, dan toko bangunan. Versi 2.0 menambahkan profil usaha, atribut produk adaptif, relasi akun–karyawan, penggajian, penghapusan aman khusus pemilik, resep menu, konsumsi bahan, serta harga pokok otomatis.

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
- `medicine` dan `material`: produk stok khusus apotek dan toko bangunan.

Pembuatan produk, satuan/harga awal, dan seluruh bahan resep diproses dalam satu transaksi. Jika salah satu bahan tidak valid, tidak ada produk setengah jadi yang tersimpan.

## Menjalankan

```bash
cp .env.example .env
# Ganti JWT_SECRET di .env dengan nilai acak minimal 32 karakter.
docker compose up -d postgres
go run ./cmd/migrate
go run ./cmd/api
```

Jika PostgreSQL lokal tidak memakai TLS, pastikan `DATABASE_URL` diakhiri dengan `?sslmode=disable` seperti pada `.env.example`. Setelah memperbarui proyek lama, jalankan migrasi kembali. Migrasi `002_production_indexes.sql` menambahkan indeks pencarian dan indeks transaksi untuk menjaga kinerja saat jumlah produk dan riwayat transaksi bertambah.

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
go install github.com/swaggo/swag/cmd/swag@v1.16.4
make swagger
```

## Registrasi toko dan pemilik

Database tidak lagi membuat toko atau data contoh. Setiap registrasi membuat satu toko baru, role bawaan, satuan dasar, dan akun pemilik secara atomik:

```bash
curl -X POST http://localhost:8080/api/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"store_name":"Toko Sumber Rezeki","username":"owner","full_name":"Pemilik Toko","password":"GantiPasswordKuat123!"}'
```

`store_name` wajib diisi. Produk, kategori, pemasok, pelanggan, transaksi, dan data usaha lain tidak dibuat sebagai data contoh. Login tetap cukup menggunakan `username` dan `password`; pengguna tidak perlu memasukkan ID toko.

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

GitHub Actions menjalankan format check, vet, test dengan race detector, coverage, dan build pada setiap push/PR.

## Struktur

```text
cmd/api                 entrypoint HTTP API
cmd/migrate             migration runner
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
internal/platform       infrastruktur lintas modul
migrations              skema PostgreSQL
docs                    OpenAPI dan matriks SRS
```

## Batas backend

Pencetakan Bluetooth, pemindaian kamera, SQLite lokal, dan antarmuka dashboard dijalankan oleh aplikasi Flutter/web. Backend menyediakan data, otorisasi, idempotensi, dan kontrak API untuk kebutuhan tersebut.
