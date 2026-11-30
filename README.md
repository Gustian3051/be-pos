# POS Backend

Backend POS untuk toko sembako (satu toko, beberapa kasir). Nama aplikasi belum diputuskan; kode memakai nama netral `pos`.

Cakupan: F1 dan F2 dari [docs/PRD.md](docs/PRD.md). Retur, opname terstruktur, piutang, biaya, mode offline dan multi-toko belum ada.

## Kemampuan

- Sesi cookie + CSRF, Argon2id, role OWNER/ADMIN/CASHIER/PRICING, izin diperiksa di server.
- Katalog: satu produk banyak satuan, konversi exact, harga per satuan dengan histori, barcode, produk terbatas.
- Stok `POOL` (curah) dan `PACKAGED` (kemasan fisik), buka kemasan eksplisit, ledger tidak bisa diubah, HPP rata-rata tertimbang.
- Pembelian lunas, shift kasir, quote, checkout atomik dan idempoten, struk, laporan JSON/CSV, audit log.

## Menjalankan

Butuh Docker. Untuk menjalankan tanpa container butuh Go 1.26.0.

```bash
cp .env.example .env      # isi tiga sandi; ubah API_PORT bila 8090 terpakai
docker compose up -d --build --wait
```

Compose menjalankan `postgres`, `migrate` (sekali jalan) dan `api`. Port hanya terbuka di `127.0.0.1`.

Buat owner pertama (tidak ada password bawaan):

```bash
docker compose exec -e BOOTSTRAP_OWNER_PASSWORD='<minimal 10 karakter>' \
  -e DATABASE_URL='postgres://pos_app:<POS_APP_PASSWORD>@postgres:5432/pos?sslmode=disable' \
  api /app/bootstrap-owner -username pemilik -display-name "Pemilik"
```

Di Git Bash tambahkan `MSYS_NO_PATHCONV=1` di depan perintah.

API tersedia di port **8090** pada host (di dalam container tetap 8080). Cek: `curl http://127.0.0.1:8090/health/ready`.

Tanpa container: `docker compose up -d --wait postgres`, `go run ./cmd/migrate` (dengan `DATABASE_URL` role `pos_owner`), lalu `go run ./cmd/api` (role `pos_app`).

### Skema database

Seluruh skema ada di [migrations/main.sql](migrations/main.sql). Selama belum produksi, ubah file itu lalu buat ulang database: `docker compose down -v` (**menghapus seluruh data**) lalu `up` lagi. Setelah ada data sungguhan, cara ini tidak boleh dipakai; migrasi berversi harus dibuat lebih dulu.

## API

Base path `/api/v1`. Kontrak: [docs/api-specification.md](docs/api-specification.md). Swagger UI: `/swagger/index.html` (mati bila `APP_ENV=production`; untuk membukanya lewat Compose isi `COMPOSE_APP_ENV=development`).

Hal yang perlu diketahui klien:

- Setelah login simpan `csrf_token` dan kirim sebagai `X-CSRF-Token` pada semua method selain GET.
- Uang, kuantitas dan versi dikirim sebagai **string**.
- Posting pembelian, penjualan, stok dan shift wajib `Idempotency-Key`. Bila hasil tidak diketahui, ulangi dengan **key dan body yang sama**.
- Ubah data master wajib `If-Match: "<version>"`.
- Frontend harus satu origin dengan API (atau isi `APP_ORIGIN`).

Perbedaan dari spesifikasi API: dokumentasi Swagger 2.0 (bukan OpenAPI 3.1); `packaging_edges` pada respons memakai `parent_product_unit_id`/`child_product_unit_id`; kode error tambahan `DUPLICATE_USERNAME`, `DUPLICATE_NAME`, `DUPLICATE_SYMBOL`, `DUPLICATE_CODE`, `SKU_IMMUTABLE`, `OPENING_NOT_ALLOWED`, `LAST_OWNER`, `POLICY_CHANGED`.

## Pengembangan

```bash
docker compose up -d --wait postgres
export TEST_DATABASE_URL='postgres://pos_owner:<POS_OWNER_PASSWORD>@127.0.0.1:5434/pos?sslmode=disable'
gofmt -l . && go vet ./... && go test ./...
sh scripts/swagger.sh      # setelah mengubah anotasi atau route
```

Tes membuat database sementara per kasus pada PostgreSQL asli. `go test -race` butuh CGO; di Windows jalankan di container `golang:1.26` pada jaringan `pos_default`.

```text
cmd/            api, migrate, bootstrap-owner, reconcile, loadtest
internal/       auth, settings, catalog, compliance, inventory, purchasing,
                cashier, payments, sales, reporting, audit, platform, testkit
migrations/     main.sql
infra/db/       pembuatan role database
scripts/        swagger, backup, restore
docs/           perencanaan dan swagger/
```

Aturan stok dan HPP ada di `internal/inventory`; tidak ada jalur lain yang mengubah saldo. Urutan lock: idempotency, shift, kebijakan toko, produk, inventory, bucket.

## Operasional

### Backup dan restore

```bash
BACKUP_PASSPHRASE='<frasa panjang>' bash scripts/backup.sh /lokasi/backup
BACKUP_PASSPHRASE='<frasa>' CONFIRM_RESTORE=pos_pulih bash scripts/restore.sh /lokasi/backup/<file>.dump.enc
```

Restore selalu ke database baru, jadi toko **belum** memakai data pulihan sampai Anda mengalihkannya:

```bash
docker compose stop api
# setelah restore ke pos_pulih, isi di .env:  POS_DB=pos_pulih
docker compose up -d --build --wait
docker compose exec -e DATABASE_URL='postgres://pos_app:<sandi>@postgres:5432/pos_pulih?sslmode=disable' api /app/reconcile
```

Bila volume database hilang total, jalankan dulu `docker compose up -d --wait postgres` (membuat ulang role), lalu restore dan alihkan seperti di atas. Database lama tidak dihapus oleh langkah ini. `scripts/backup.sh` mengikuti `POS_DB` di `.env`.

Jadwalkan backup harian dan **salin ke luar mesin**; skrip tidak melakukannya. Simpan frasa terpisah dari backup. Target PRD: RPO 24 jam, RTO 4 jam.

### Pemeriksaan harian

```bash
docker compose exec -e DATABASE_URL='postgres://pos_app:<sandi>@postgres:5432/pos?sslmode=disable' api /app/reconcile
```

Kode keluar 0 bersih, 1 ada selisih, 2 gagal memeriksa. Rekonsiliasi tidak mengubah data. Jadwalkan dan beri peringatan bila kode bukan 0.

Log berupa JSON per request (`request_id`, `actor_id`, `route`, `status`, `latency_ms`) tanpa body atau header.

### Penanganan gangguan

| Gejala | Langkah |
|---|---|
| `/health/ready` 503 | Cek `docker compose ps` dan log `postgres`. Bila pesan skema berbeda, binary dan database tidak cocok. |
| Banyak 503 `TEMPORARILY_UNAVAILABLE` | Ada lock panjang; klien mengulang dengan key sama. Cek query berjalan di PostgreSQL. |
| Rekonsiliasi menemukan selisih | Jangan edit baris posted. Catat `request_id`/entitas, hentikan transaksi pada produk itu, pulihkan atau koreksi lewat penyesuaian berotorisasi setelah penyebabnya jelas. |
| Perangkat kasir hilang | Nonaktifkan atau reset password penggunanya (semua sesi dicabut). |
| Password diketahui orang lain | Pemiliknya memakai tombol **Ganti password** (sesi lain dicabut). Bila tidak bisa masuk, pemegang `users.write` me-reset. |

### SOP pembayaran non-tunai

QRIS dan transfer dicatat manual (`verification: MANUAL`); sistem tidak memeriksa bank.

1. Pastikan dana masuk di aplikasi penyedia sebelum checkout, lalu isi `external_reference`.
2. Bila pembayaran sudah terjadi tetapi checkout gagal, jangan menagih ulang. Cek riwayat penjualan; bila hasil tidak diketahui, ulangi dengan key yang sama. Bila memang tidak tercatat, selesaikan dengan quote baru atau kembalikan dana dan catat.
3. Setiap tutup hari, cocokkan rincian `GET /api/v1/reports/sales` per metode dengan mutasi penyedia.

### Impor produk dan stok awal

Di layar: Produk → **Impor dari Excel** → unduh template → isi → **Periksa** → **Impor**. Satu baris per satuan; satu kesalahan membatalkan seluruh berkas; hanya menambah barang baru; maksimal 2.000 baris dan 1 MB. Butuh `catalog.write` dan `pricing.write`. Rokok, tembakau, cerutu dan vape tetap dimasukkan manual (penyaring kata pada nama, kategori dan merek tidak menjamin). Sekitar 13 detik untuk 2.000 barang di jaringan Compose.

### Data contoh (hanya untuk mencoba)

```bash
SEED_PASSWORD='<minimal 10 karakter>' DATABASE_URL='postgres://pos_app:<sandi>@127.0.0.1:5434/pos?sslmode=disable' go run ./cmd/seed
```

Menambah akun untuk tiap role (`pemilik`, `admin`, `kasir`, `harga`, `retur`, `kas`, `koreksi`), satu terminal, satu supplier dan 37 barang rekaan berikut stok awalnya. Aman dijalankan ulang: yang sudah ada tidak diubah, termasuk password. Menolak database yang sudah berisi penjualan. **Jangan dipakai untuk toko sungguhan**: semua akun berpassword sama, dan harga serta modalnya karangan.

### SOP kasir

Untuk dicetak dan dipakai di toko: [docs/sop/sop-kasir.html](docs/sop/sop-kasir.html) (buka di browser → Cetak, A4, 5 halaman). Bagian di bawah adalah ringkasan teknisnya.

### SOP salah transaksi

Transaksi posted tidak dihapus dan tidak diedit; koreksinya dokumen baru.

| Kejadian | Langkah (pemegang izin) |
|---|---|
| Salah jual atau pembeli mengembalikan barang | Rincian penjualan → **Retur** (`SR-`). Periksa fisik barang: layak jual atau rusak. |
| Barang salah/rusak dari supplier | Rincian pembelian → **Retur ke supplier** (`PR-`). |
| Salah ketik harga beli | Rincian pembelian → **Koreksi harga** (`PC-`). Lakukan **sebelum** retur supplier. |
| Uang keluar/masuk laci selain jual beli | Shift → **Catat kas** (`KS-`). Salah catat dibatalkan selama shift masih terbuka. |

Retur yang keliru tidak bisa dibatalkan: jual ulang barangnya. Izin bawaan hanya OWNER; berikan role `RETUR`, `KAS` atau `KOREKSI` seperlunya.

### Uji beban

Hanya pada database buangan berakhiran `_load`:

```bash
docker compose exec -T postgres psql -U postgres -d postgres -c "CREATE DATABASE pos_load OWNER pos_owner"
# jalankan API terpisah yang menunjuk ke pos_load (role pos_app) di 127.0.0.1:8091
go run ./cmd/loadtest -db 'postgres://pos_owner:<sandi>@127.0.0.1:5434/pos_load?sslmode=disable' -api http://127.0.0.1:8091
```

Hasil 29 November 2026 (Windows 11, PostgreSQL di Docker Desktop, 10.000 SKU, 5 kasir): pencarian p95 39 ms (target < 300 ms), checkout 30 baris p95 86 ms (target < 1 s), tanpa oversell dan tanpa selisih. Angka ini dari satu mesin pengembangan, bukan perangkat produksi; checkout dihitung hanya request posting (quote p95 24 ms terpisah).

## Sebelum dipakai di toko

- Daftar kode kemasan produk terbatas di [internal/compliance/rules.go](internal/compliance/rules.go) bukan nasihat hukum dan wajib ditinjau (PP 28/2024 dan aturan daerah). Penjualan terbatas default mati.
- Pasang HTTPS di depan API dan isi `TRUSTED_PROXIES` bila memakai reverse proxy.
- Pembatasan percobaan login disimpan di memori satu instance.
