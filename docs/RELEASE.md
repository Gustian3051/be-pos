# Rilis Backend Lengkap

Rilis ini merupakan satu source tree utuh; tidak ada pembagian part atau ketergantungan pada arsip lain.

## Cakupan

- Autentikasi JWT, refresh rotation, RBAC, offline grant, dan audit.
- Katalog, multi-satuan, barcode, harga eceran/grosir, dan versi harga.
- Persediaan, kartu stok, penyesuaian, batch, stok minimum, dan opname.
- Penjualan idempoten, pembayaran campuran, struk, retur, dan void.
- Pelanggan, piutang, pemasok, pembelian, utang, dan pembayaran.
- Sif, rekonsiliasi kas, pergerakan kas, laporan, ekspor CSV, dan sinkronisasi.
- Administrasi pengguna, toko, perangkat, audit log, health check, backup, Docker, dan CI.
- Alur akun karyawan dua tahap: akun dibuat pada toko aktif melalui Administrasi, kemudian dihubungkan pada Karyawan & Gaji dengan kode otomatis per toko.
- Dokumentasi Swaggo untuk 63 path dan 81 operasi API.

## URL penting

| Kegunaan | URL |
|---|---|
| Readiness | `http://localhost:8080/health/ready` |
| Liveness | `http://localhost:8080/health/live` |
| Swagger UI | `http://localhost:8080/swagger/index.html` |
| API | `http://localhost:8080/api/v1` |

## Gerbang rilis

Jalankan `make verify` pada mesin yang memiliki Go 1.25 sebelum deployment. Jalankan UAT yang dipetakan dalam `docs/SRS_TRACEABILITY.md` terhadap PostgreSQL native dan perangkat klien yang digunakan di toko.
