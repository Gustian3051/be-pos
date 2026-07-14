# WarungKasir Backend

Backend POS offline-first untuk toko sembako, kafe/restoran, apotek, dan toko bangunan. Versi 2.0 menambahkan profil usaha, atribut produk adaptif, relasi akun–karyawan, penggajian, penghapusan aman khusus pemilik, resep menu, konsumsi bahan, serta HPP otomatis.

Backend modular yang mengacu pada SRS WarungKasir v2.0. API dibangun menggunakan Go, Gin, PostgreSQL, pgx, JWT, dan transaksi database serializable untuk operasi stok, resep, HPP, serta penjualan.

## Kemampuan

- JWT access token, refresh token rotation, RBAC, login rate limiting, dan offline grant.
- Produk, kategori, barcode, satuan dasar, multi-satuan, harga eceran/grosir, dan histori versi.
- Hapus permanen produk baru khusus pemilik, dengan proteksi jika sudah memiliki riwayat transaksi atau stok.
- Manajemen karyawan dan penggajian bulanan yang mencatat gaji pokok, bonus, potongan, nilai bersih, dan riwayat pembayaran.
- Mutasi stok append-only, saldo, stok minimum, batch opsional, kartu stok, penyesuaian, serta stok opname.
- Transaksi kasir atomik, pembayaran campuran, UUID idempoten, retur tanpa menghapus transaksi asal.
- Pelanggan, piutang, pembayaran sebagian/penuh, jatuh tempo, blokir, dan pesan pengingat manual.
- Pemasok, pembelian, penerimaan stok, HPP rata-rata, utang pemasok, pembayaran, saran belanja, dan retur.
- Buka/tutup sif, rekonsiliasi kas, pengeluaran, modal, pengambilan pemilik, dan koreksi.
- Dashboard laporan, ekspor CSV inventori, produk cepat/lambat, piutang, dan utang pemasok.
- Sinkronisasi offline-first dengan device sequence, payload hash, retry idempoten, pull cursor, dan monitoring perangkat.
- Audit log, request ID, CORS allow-list, security headers, body limit, graceful shutdown, Docker, dan CI.

## Menjalankan

```bash
cp .env.example .env
# Ganti JWT_SECRET di .env dengan nilai acak minimal 32 karakter.
docker compose up -d postgres
go run ./cmd/migrate
go run ./cmd/api
```

Jika PostgreSQL lokal tidak memakai TLS, pastikan `DATABASE_URL` diakhiri dengan `?sslmode=disable` seperti pada `.env.example`. Setelah memperbarui proyek lama, jalankan migrasi kembali agar migrasi `003` sampai `006` diterapkan. Migrasi `006` menambahkan jenis usaha, tipe/atribut produk, resep, dan HPP menu otomatis.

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

## Bootstrap pemilik

Seeder membuat satu toko contoh dan role, tetapi sengaja tidak membuat password default. Buat akun pemilik pertama melalui endpoint berikut satu kali:

```bash
curl -X POST http://localhost:8080/api/v1/auth/bootstrap \
  -H 'Content-Type: application/json' \
  -d '{"username":"owner","full_name":"Pemilik Toko","password":"GantiPasswordKuat123!"}'
```

Setelah pengguna pertama dibuat, endpoint bootstrap otomatis menolak permintaan berikutnya.

Login cukup menggunakan `username` dan `password`. Informasi perangkat bersifat opsional; aplikasi web mengisinya otomatis dan backend menyediakan nilai aman sebagai cadangan. Pengguna tidak perlu memasukkan ID toko.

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
