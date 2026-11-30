# POS Backend

Backend POS untuk toko sembako: banyak usaha berlangganan pada satu server, tiap usaha satu toko dengan beberapa kasir. Nama aplikasi belum diputuskan; kode memakai nama netral `pos`.

Cakupan: F1 dan F2 dari [docs/PRD.md](docs/PRD.md). Retur, opname terstruktur, piutang, biaya, mode offline, banyak cabang dalam satu usaha dan pendaftaran mandiri belum ada.

## Kemampuan

- Banyak usaha pada satu database, dipisahkan Row Level Security PostgreSQL. Staf masuk dengan kode toko + username, pemilik utama juga bisa dengan email.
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

Daftarkan usaha pertama (tidak ada password bawaan). Perintah `business` memakai role **pemilik skema** (`pos_owner`):

```bash
docker compose exec -e NEW_PASSWORD='<minimal 10 karakter>' \
  -e DATABASE_URL='postgres://pos_owner:<POS_OWNER_PASSWORD>@postgres:5432/pos?sslmode=disable' \
  api /app/business create -name "Toko Maju" -email pemilik@contoh.id -username pemilik -display-name "Pemilik"
```

Perintah mencetak **kode toko** (6 karakter). Berikan kode itu ke pemilik; staf memakainya untuk masuk.

Di Git Bash tambahkan `MSYS_NO_PATHCONV=1` di depan perintah.

API tersedia di port **8090** pada host (di dalam container tetap 8080). Cek: `curl http://127.0.0.1:8090/health/ready`.

Tanpa container: `docker compose up -d --wait postgres`, `go run ./cmd/migrate` (dengan `DATABASE_URL` role `pos_owner`), lalu `go run ./cmd/api` (role `pos_app`; API menolak jalan dengan role pemilik skema).

### Skema database

Skema ada di [migrations/](migrations/), satu berkas bernomor per perubahan (`NNNN_nama.sql`). Berkas yang sudah dirilis **tidak diubah**; tambahkan nomor berikutnya. `migrate` menjalankan yang belum ada, masing-masing dalam satu transaksi. Database buatan versi sebelum banyak toko tidak bisa ditingkatkan: buat database baru.

Tabel baru wajib punya `business_id`, kebijakan `business_isolation` dan foreign key komposit; tes `internal/platform/db` menolak yang tidak memenuhi. Role `pos_app` disaring per usaha dan lingkupnya dipasang setiap koneksi dipinjam, jadi jangan menaruh pooler mode transaksi di antara API dan PostgreSQL.

## API

Base path `/api/v1`. Kontrak: [docs/api-specification.md](docs/api-specification.md). Swagger UI: `/swagger/index.html` (mati bila `APP_ENV=production`; untuk membukanya lewat Compose isi `COMPOSE_APP_ENV=development`).

Hal yang perlu diketahui klien:

- Setelah login simpan `csrf_token` dan kirim sebagai `X-CSRF-Token` pada semua method selain GET.
- Uang, kuantitas dan versi dikirim sebagai **string**.
- Posting pembelian, penjualan, stok dan shift wajib `Idempotency-Key`. Bila hasil tidak diketahui, ulangi dengan **key dan body yang sama**.
- Ubah data master wajib `If-Match: "<version>"`.
- Login: `{code, username, password}` untuk staf atau `{email, password}` untuk pemilik utama. Data yang terlihat hanya milik usaha pada sesi itu.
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
cmd/            api, migrate, business, seed, reconcile, loadtest
internal/       auth, operator, settings, catalog, compliance, inventory, purchasing,
                cashier, payments, sales, reporting, audit, platform, testkit
migrations/     0001_init.sql, ...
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
docker compose exec -e DATABASE_URL='postgres://pos_owner:<sandi_owner>@postgres:5432/pos_pulih?sslmode=disable' api /app/reconcile
```

Bila volume database hilang total, jalankan dulu `docker compose up -d --wait postgres` (membuat ulang role), lalu restore dan alihkan seperti di atas. Database lama tidak dihapus oleh langkah ini. `scripts/backup.sh` mengikuti `POS_DB` di `.env`.

Jadwalkan backup harian dan **salin ke luar mesin**; skrip tidak melakukannya. Simpan frasa terpisah dari backup. Target PRD: RPO 24 jam, RTO 4 jam.

### Pemeriksaan harian

```bash
docker compose exec -e DATABASE_URL='postgres://pos_owner:<sandi_owner>@postgres:5432/pos?sslmode=disable' api /app/reconcile
```

Semua usaha diperiksa satu per satu dan selisih disebut bersama kode tokonya. Kode keluar 0 bersih, 1 ada selisih, 2 gagal memeriksa. Rekonsiliasi tidak mengubah data. Jadwalkan dan beri peringatan bila kode bukan 0.

Log berupa JSON per request (`request_id`, `actor_id`, `route`, `status`, `latency_ms`) tanpa body atau header.

### Penanganan gangguan

| Gejala | Langkah |
|---|---|
| `/health/ready` 503 | Cek `docker compose ps` dan log `postgres`. Bila pesan skema berbeda, binary dan database tidak cocok. |
| Banyak 503 `TEMPORARILY_UNAVAILABLE` | Ada lock panjang; klien mengulang dengan key sama. Cek query berjalan di PostgreSQL. |
| Rekonsiliasi menemukan selisih | Jangan edit baris posted. Catat `request_id`/entitas, hentikan transaksi pada produk itu, pulihkan atau koreksi lewat penyesuaian berotorisasi setelah penyebabnya jelas. |
| Perangkat kasir hilang | Nonaktifkan atau reset password penggunanya (semua sesi dicabut). |
| Password diketahui orang lain | Pemiliknya memakai tombol **Ganti password** (sesi lain dicabut). Bila tidak bisa masuk, pemegang `users.write` me-reset. |

### Tindakan operator atas usaha

Pakai `DATABASE_URL` role `pos_owner` seperti pada pendaftaran usaha.

| Kebutuhan | Perintah |
|---|---|
| Pemilik utama terkunci | `NEW_PASSWORD=... /app/business reset-owner -code ABC234` (akun diaktifkan, role OWNER dikembalikan, semua sesinya dicabut) |
| Menangguhkan usaha | `/app/business status -code ABC234 -set SUSPENDED` (semua sesinya langsung ditolak) |
| Mengaktifkan lagi | `/app/business status -code ABC234 -set ACTIVE` |

Pastikan dulu peminta memang pemilik usaha sebelum mereset.

### SOP pembayaran non-tunai

QRIS dan transfer dicatat manual (`verification: MANUAL`); sistem tidak memeriksa bank.

1. Pastikan dana masuk di aplikasi penyedia sebelum checkout, lalu isi `external_reference`.
2. Bila pembayaran sudah terjadi tetapi checkout gagal, jangan menagih ulang. Cek riwayat penjualan; bila hasil tidak diketahui, ulangi dengan key yang sama. Bila memang tidak tercatat, selesaikan dengan quote baru atau kembalikan dana dan catat.
3. Setiap tutup hari, cocokkan rincian `GET /api/v1/reports/sales` per metode dengan mutasi penyedia.

### Impor produk dan stok awal

Di layar: Produk → **Impor dari Excel** → unduh template → isi → **Periksa** → **Impor**. Satu baris per satuan; satu kesalahan membatalkan seluruh berkas; hanya menambah barang baru; maksimal 2.000 baris dan 1 MB. Butuh `catalog.write` dan `pricing.write`. Rokok, tembakau, cerutu dan vape tetap dimasukkan manual (penyaring kata pada nama, kategori dan merek tidak menjamin). Sekitar 13 detik untuk 2.000 barang di jaringan Compose.

### Data contoh (hanya untuk mencoba)

```bash
SEED_PASSWORD='<minimal 10 karakter>' DATABASE_URL='postgres://pos_owner:<sandi_owner>@127.0.0.1:5434/pos?sslmode=disable' go run ./cmd/seed
```

Membuat dua usaha contoh (agar pemisahan data terlihat; kode toko dan email pemilik dicetak). Masing-masing mendapat akun untuk tiap role (`pemilik`, `admin`, `kasir`, `harga`, `retur`, `kas`, `koreksi`), satu terminal, satu supplier dan 37 barang rekaan berikut stok awalnya. Aman dijalankan ulang: yang sudah ada tidak diubah, termasuk password. Menolak database yang sudah berisi penjualan. **Jangan dipakai untuk toko sungguhan**: semua akun berpassword sama, dan harga serta modalnya karangan.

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
go run ./cmd/loadtest -others 200 -db 'postgres://pos_owner:<sandi>@127.0.0.1:5434/pos_load?sslmode=disable' -api http://127.0.0.1:8091
```

Hasil 30 November 2026 (Windows 11, PostgreSQL di Docker Desktop, satu usaha 10.000 SKU dan 5 kasir di antara 200 usaha lain): pencarian p95 45 ms (target < 300 ms), checkout 30 baris p95 166 ms (target < 1 s), tanpa oversell dan tanpa selisih. Angka ini dari satu mesin pengembangan, bukan perangkat produksi; checkout dihitung hanya request posting (quote p95 45 ms terpisah).

## Sebelum dipakai di toko

- Daftar kode kemasan produk terbatas di [internal/compliance/rules.go](internal/compliance/rules.go) bukan nasihat hukum dan wajib ditinjau (PP 28/2024 dan aturan daerah). Penjualan terbatas default mati.
- Pasang HTTPS di depan API. `TRUSTED_PROXIES` wajib diisi bila `APP_ENV=production`: alamat server web atau reverse proxy, sesempit mungkin.
- Percobaan masuk dibatasi 10 per menit per alamat dan akun, ditambah 300 per menit per alamat (`LOGIN_RATE_LIMIT`, `LOGIN_ADDRESS_LIMIT`).
- Pembatasan percobaan login disimpan di memori satu instance.
