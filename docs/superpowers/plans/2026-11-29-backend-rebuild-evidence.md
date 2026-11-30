# Bukti Pengujian — Rebuild Backend, 29 November 2026

Lingkungan: Windows 11, Go 1.26.0, PostgreSQL 17 (Docker Desktop 29.9.3). Belum ada commit; branch `rebuild-backend`.

| Pemeriksaan | Perintah | Hasil |
|---|---|---|
| Format, vet, build | `gofmt -l .`, `go vet ./...`, `go build ./...` | Bersih |
| Tes + race | `go test -race -count=1 ./...` di `golang:1.26` | Semua paket ok |
| Swagger mutakhir | `sh scripts/swagger.sh` dua kali | Tanpa perbedaan |
| Image | `docker compose up -d --build --wait` dari volume kosong | api healthy |
| Uji asap | bootstrap, login, produk, opening, shift, quote, checkout, struk, tutup shift, laporan, audit | Lulus; rekonsiliasi bersih; data ada setelah restart PostgreSQL |

## Uji beban (`cmd/loadtest`, database buangan, 10.000 SKU, 5 kasir)

| Ukuran | n | p50 | p95 | maks | Target p95 |
|---|---:|---:|---:|---:|---|
| Pencarian | 500 | 28 ms | 39 ms | 95 ms | < 300 ms: tercapai |
| Quote 30 baris | 135 | 19 ms | 24 ms | 36 ms | — |
| Checkout 30 baris | 135 | 59 ms | 86 ms | 133 ms | < 1 s: tercapai |

Konflik versi yang diulang: 53. Kegagalan: 0. Stok terbatas 10: terjual tepat 10. Rekonsiliasi: 0 selisih.

## Drill backup dan restore (AT-18)

Data hasil uji beban. Backup 2 s (4,2 MB terenkripsi), restore 3 s ke database baru `pos_restore`. Jumlah baris pengguna, produk, inventory, mutasi, penjualan, baris, pembayaran, kas, audit, total omzet, total nilai stok dan checksum skema identik; rekonsiliasi bersih. File yang diubah ditolak oleh checksum; database yang sudah ada tidak ditimpa.

## Tidak dilakukan

- CI belum pernah dijalankan di GitHub.
- Pemindaian dependency (`govulncheck`) tidak dijalankan: ditolak pemeriksa izin otomatis saat sesi pengerjaan.
- Uji upgrade migrasi (AT-29) ditunda sesuai spec 5.2.
- UI, printer dan UAT (AT-28) di luar cakupan.
- Tes verifikasi tambahan (matriks route, injection/log, audit katalog) lulus sejak pertama dan tidak pernah dilihat gagal.

## Review independen

0 Critical, 3 Important, 8 Minor. Ketiga Important diperbaiki (tes gagal dulu, lalu lulus), dan seluruh tes termasuk `-race` lulus lagi:

1. Nominal input dibatasi Rp10 triliun; modal absurd dulu membuat shift tidak bisa ditutup.
2. Laporan stok memuat barang nonaktif yang masih punya stok.
3. `POS_DB` untuk mengalihkan aplikasi ke database hasil pemulihan; sudah dilatih nyata.

Minor yang ditunda: NUL/UTF-8 rusak menghasilkan 500 pada beberapa masukan; rate limit login hanya per IP dan username; CI tidak berjalan pada push branch ini; tes deadlock dan pencabutan role lebih lemah dari namanya; CSV penjualan hanya baris harian; histori harga dibatasi 100; `GET /sales` tanpa filter tanggal; `pos_owner` punya CREATEDB juga di produksi.

## Semua keputusan di luar rencana (salinan ledger)

- Setup: Ruling: branch rebuild-backend di working tree yang sama (bukan worktree), tanpa commit — user memilih "tanpa commit", docs belum ter-track — bila salah: pindahkan branch
- Setup: Ruling: berhenti di tiap akhir tahap (plan/spec) walau skill meminta jalan terus — pemilik meminta titik cek
- Setup: Ruling: tanpa gcc di host, go test -race dijalankan di container golang:1.26 — bila salah: race tidak terperiksa lokal
- Pre-flight: T7 db.Querier dipakai T4..T10 -> Ruling: definisikan di T2 — menghindari urutan terbalik — biaya nihil
- Pre-flight: T8 State -> T9 Lock/Save, T13 quote: quote read-only tidak bisa FOR UPDATE -> Ruling: T9 juga menyediakan inventory.Load (tanpa lock) — biaya nihil
- Task 2: Ruling: Migrate/CheckSchema menerima isi SQL tertanam (migrations.SQL), bukan path — binary tidak bergantung file — biaya nihil
- Task 2: Ruling: tes Task 2 tidak sempat terlihat gagal (perintah heredoc gagal diurai) — dicatat jujur; tes drift/DecodeStrict tetap berjalan di atas kode nyata
- Task 2: Ruling: .env lokal dibuat (di-ignore) dengan sandi dev dan API_PORT=8090 karena 8080 dipakai proyek lain
- Task 3: Ruling: auth_sessions tanpa kolom csrf (token diturunkan HMAC) — sesuai spec 5.3
- Task 3: Ruling: Origin sama dengan host API juga diterima (agar Swagger UI bisa dipakai) — bila salah: perlonggaran same-origin saja
- Task 3: Ruling: PATCH /users wajib If-Match mengikuti konvensi master mutation API bagian 1 — klien harus mengirim versi
- Task 3: Ruling: last_seen_at diperbarui paling sering sekali per menit — idle timeout efektif 29-30 menit
- Task 4: Ruling: respons idempotency disimpan sebagai text (bukan jsonb) agar replay byte-identik
- Task 4: Ruling: settings/store dan settings/compliance berbagi satu kolom version — ubah salah satu membuat ETag yang lain usang
- Task 4: Ruling: nama toko awal 'Toko', diubah owner lewat PATCH /settings/store
- Task 4: Ruling: Swagger UI di /swagger/index.html (tanpa redirect /swagger)
- Task 5: Ruling: unit immutability (dimensi) dituntaskan di task 6 karena butuh tabel product_units
- Task 6: Ruling: kode error baru SKU_IMMUTABLE (tabel API tidak punya kodenya)
- Task 6: Ruling: sebelum ada mutasi, unit yang dibuang dihapus beserta barcode dan histori harganya (audit menyimpan keadaan lama) — bila salah: histori harga pra-transaksi hilang
- Task 6: Ruling: PUT unit-configuration menolak barcodes untuk unit lama; kode kemasan tanpa compliance.write diabaikan
- Task 6: Ruling: response packaging_edges memakai parent_product_unit_id/child_product_unit_id
- Task 7: Ruling: PATCH /barcodes tanpa If-Match (tabel barcode tidak punya version di database-design)
- Task 7: Ruling: lookup mengembalikan {product_unit_id, product}; unit tak-bisa-dijual tetap ditemukan, ditolak saat quote
- Task 7: Ruling: histori harga dibatasi 100 entri terbaru, tanpa cursor
- Task 9: Ruling: kode error baru OPENING_NOT_ALLOWED untuk opening kedua
- Task 9: Ruling: Save tanpa parameter waktu; created_at ledger memakai now() database (laporan memakai posted_at)
- Task 9: Ruling: pembukaan kemasan produk terbatas ditolak bila satuan hasil tidak sah (RESTRICTED_SALE) — BR-04/09
- Task 11: Ruling: menonaktifkan terminal dengan shift terbuka ditolak dengan kode SHIFT_ALREADY_OPEN
- Task 11: Ruling: shift orang lain tanpa izin darurat dijawab 404, bukan 403
- Task 12: Ruling: pembelian boleh punya satu entri tunai per sumber (REGISTER dan EXTERNAL)
- Task 12: Ruling: baris dengan biaya 0 (bonus) diterima selama total > 0
- Task 12: Ruling: kas laci tanpa izin cashier.open -> 403; cashier_session_id tanpa pembayaran laci -> 422
- Task 12: Ruling: daftar transaksi memakai db.ListNewest (posted_at,id) baru di platform/db
- Task 13: Ruling: produk terbatas diperiksa sebelum kelayakan jual, sehingga satuan terlarang dilaporkan RESTRICTED_SALE
- Task 14: Ruling: tanpa hook beforeCommit; kegagalan AT-09 disuntik lewat trigger database di tes — tidak ada kode khusus tes di produksi
- Task 14: Ruling: kode error baru POLICY_CHANGED untuk versi kebijakan usang (berlaku juga untuk barang biasa)
- Task 14: Ruling: eligibility_confirmed pada penjualan biasa diabaikan (disimpan null)
- Task 14: Ruling: langkah unpack di checkout tidak punya baris dokumen; ledger memakai source SALE dengan source_item_id acak
- Task 15: Ruling: /sales tanpa filter tanggal (kontrak tidak menyebutnya); filter shift ditambahkan
- Task 16: Ruling: handler audit-logs ditaruh di internal/reporting (internal/audit tidak bisa impor auth: siklus)
- Task 16: Ruling: laporan stok hanya produk aktif; laporan shift menerima from/to opsional; CSV tanpa paging
- Task 16: Ruling: tambahan tes verifikasi (matriks route, injection/log, audit katalog) untuk T-112, T-114, AT-22 — lulus sejak awal, TIDAK pernah dilihat gagal
- Task 17: Ruling: restore hanya ke database baru; tidak pernah menimpa
- Task 17: Ruling: skrip backup memakai docker compose exec, openssl dan sha256sum di host
- Final: Ruling: batas input uang Rp10 triliun per nilai — di atas itu ditolak 422
- Final: Ruling: butir "Declined to judge" peninjau tetap seperti adanya (kontrak/spec/di luar cakupan); produk terbatas tetap tampil saat toko belum layak, ditolak saat quote
