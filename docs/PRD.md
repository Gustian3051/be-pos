# Product Requirements Document — Sembako POS

| Atribut | Nilai |
|---|---|
| Versi | 0.1 — draft untuk review |
| Tanggal | 29 November 2026 |
| Produk | Sembako POS (nama kerja) |
| Target | Toko sembako, kelontong, retail dan grosir kecil |
| Platform | Responsive web, mobile-first |
| Cakupan awal | Banyak usaha berlangganan; tiap usaha satu toko dengan beberapa pengguna dan terminal kasir |

Dokumen pendamping: [Architecture](architecture.md) · [Database Design](database-design.md) · [Business Rules](business-rules.md) · [API Specification](api-specification.md) · [Task Checklist](task-checklist.md).

## 1. Latar belakang

Toko sembako membeli barang dalam kemasan besar, menjualnya dalam satuan kecil atau besar, dan sering menetapkan harga berbeda untuk tiap satuan. Sistem yang memperlakukan setiap satuan sebagai produk independen menyebabkan stok terduplikasi, harga modal tidak konsisten dan rekonsiliasi sulit.

Sembako POS menggunakan satu identitas produk dengan beberapa unit penjualan/pembelian, konversi ke unit dasar, harga independen, dan persediaan terintegrasi. Sistem membedakan stok yang dapat dikonversi secara matematis dengan stok kemasan utuh yang benar-benar tersedia.

## 2. Tujuan dan ukuran keberhasilan

- Mempercepat transaksi eceran dan grosir dari satu layar kasir.
- Menghilangkan pengurangan stok manual karena perbedaan satuan.
- Memastikan saldo stok, pembayaran dan HPP konsisten pada transaksi konkuren.
- Menyediakan informasi omzet, laba kotor, selisih kas dan kebutuhan restock.
- Memungkinkan pemilik mengelola harga tiap satuan tanpa mengubah transaksi lama.

Target penerimaan awal (target uji, bukan hasil pengukuran):

| Metrik | Target |
|---|---|
| Integritas stok | 100% skenario penerimaan kritis lulus; stok negatif ditolak |
| Duplikasi transaksi | 0 transaksi ganda pada retry dengan idempotency key sama |
| Pencarian produk | p95 < 300 ms pada 10.000 SKU, 5 kasir aktif di lingkungan uji |
| Checkout | p95 < 1 detik pada transaksi hingga 30 baris, 5 kasir aktif; tidak termasuk perangkat cetak/jaringan eksternal |
| Usability | Kasir dapat menjual barang dengan satuan berbeda, menerima pembayaran dan mencetak struk tanpa bantuan operator teknis |
| Pemulihan | Target RPO 24 jam, RTO 4 jam, dibuktikan melalui restore drill |

## 3. Persona dan hak akses

| Persona | Kebutuhan | Hak utama |
|---|---|---|
| OWNER | Mengawasi toko dan laba | Konfigurasi, pengguna, harga, laporan, persetujuan |
| ADMIN | Mengurus barang dan supplier | Master data, pembelian, stok, opname, laporan stok |
| CASHIER | Melayani pembeli | Cari/scan barang, pilih unit, checkout, buka/tutup shift sendiri, cetak ulang struk sesuai akses |

OWNER dapat menjalankan pekerjaan ADMIN/CASHIER jika memiliki permission terkait. Role hanya bundel permission, bukan pengganti otorisasi server. Kasir tidak melihat harga modal/laba secara default. Akun individual wajib; tidak ada akun kasir bersama.

## 4. Cakupan rilis

| Fase | Cakupan | Status |
|---|---|---|
| F1 | Infrastruktur, auth/RBAC, katalog, konversi, pricing, inventory & audit engine | Wajib sebelum MVP |
| F2 | Pembelian langsung diterima, pembayaran lunas, kasir, shift, struk, laporan dasar, backup/restore | MVP |
| F3 | Retur, opname terstruktur, diskon, biaya operasional, bon/piutang, utang supplier, pelanggan dan laporan keuangan lanjutan | Pasca-MVP |
| F4 | Batch/expiry, harga khusus pelanggan, offline sync, integrasi pembayaran/printer, rekomendasi restock | Lanjutan |
| F5 | Multi-store, multi-tenant SaaS, subscription | Opsional; perlu desain ulang isolasi tenant |

MVP tidak memiliki checkout offline, payment gateway, delivery, e-commerce, akuntansi double-entry, purchase order, perpajakan otomatis, atau penyimpanan kartu pembayaran. Pencatatan QRIS/transfer adalah konfirmasi manual, bukan integrasi bank. MVP hanya penjualan/pembelian lunas. Retur komersial dan koreksi transaksi posted dijadwalkan sebagai syarat sebelum rollout produksi penuh; pilot MVP memerlukan SOP penanganan kesalahan di luar sistem dengan rekonsiliasi yang terdokumentasi, bukan penghapusan data.

## 5. Kebutuhan fungsional

Prioritas: MUST = wajib fase terkait; SHOULD = peningkatan sesudah core stabil.

| ID | Fase | Prioritas | Kebutuhan / hasil yang dapat diterima |
|---|---|---|---|
| FR-01 | F1 | MUST | Login/logout, session revocation, role dan permission; akses tak sah ditolak server. |
| FR-02 | F1 | MUST | Kelola kategori, merek, produk, unit global, SKU unik, aktif/nonaktif. |
| FR-03 | F1 | MUST | Satu produk punya unit dasar dan unit turunan, faktor konversi spesifik produk, precision dan step per unit. |
| FR-04 | F1 | MUST | Set harga independen tiap unit, histori harga, flags jual/beli; harga tidak dihitung otomatis dari unit dasar. |
| FR-05 | F1 | MUST | Satu atau beberapa barcode per unit; scan barcode memilih produk dan unit yang tepat. |
| FR-06 | F1 | MUST | Stok dasar + ledger immutable; saldo negatif dilarang; histori sumber mutasi dapat ditelusuri. |
| FR-07 | F1 | MUST | Mode POOL untuk barang curah/fungible; PACKAGED untuk kemasan fisik, dengan pembukaan kemasan eksplisit dan tanpa repack virtual. |
| FR-08 | F1 | MUST | Opening stock dengan kuantitas dan nilai modal; koreksi stok manual beralasan oleh petugas berwenang; audit. |
| FR-09 | F1 | MUST | Policy kategori terkontrol: unit jual terlarang tidak dapat diaktifkan; validasi ulang saat checkout. |
| FR-10 | F2 | MUST | Supplier, pembelian lunas, biaya perolehan per line, stok masuk, HPP rata-rata tertimbang. |
| FR-11 | F2 | MUST | Cari nama/SKU/barcode; pemilihan unit, kuantitas, keranjang multi-unit, quote dan validasi harga/stock. |
| FR-12 | F2 | MUST | Checkout atomik, idempotent, cash/manual QRIS/transfer, satu atau kombinasi metode; pembayaran lunas. |
| FR-13 | F2 | MUST | Nomor transaksi unik, struk HTML 58/80 mm dan print browser; cetak ulang tidak mengulang checkout. |
| FR-14 | F2 | MUST | Shift kasir, modal awal, penutupan kasir, kas aktual vs ekspektasi dan selisih. |
| FR-15 | F2 | MUST | Riwayat transaksi, dashboard omzet, HPP, laba kotor, stok minimum dan ekspor CSV. |
| FR-16 | F2 | MUST | Backup harian, pengujian restore, log dan health check. |
| FR-17 | F3 | MUST | Retur penjualan/pembelian, koreksi berbasis dokumen reversal, batas kuantitas dan refund. |
| FR-18 | F3 | MUST | Stock opname dengan snapshot/version check dan approval. |
| FR-19 | F3 | SHOULD | Pelanggan, bon, piutang, utang supplier, pelunasan parsial dan histori. |
| FR-20 | F3 | SHOULD | Diskon berotorisasi, pengeluaran, kas masuk/keluar, laporan laba rugi operasional. |
| FR-21 | F4 | SHOULD | Lot, expiry, FEFO, harga khusus, offline sync dan integrasi perangkat. |

### Banyak usaha (ditambahkan 30-11-2026)

Aplikasi dijual ke banyak toko. Rancangan: [multi-tenant foundation](superpowers/specs/2026-11-30-multi-tenant-foundation-design.md).

- Data tiap usaha terpisah; ID milik usaha lain diperlakukan seperti tidak ada.
- Karyawan masuk dengan kode toko + username; pemilik utama juga bisa dengan email.
- Usaha dibuat, ditangguhkan dan dipulihkan oleh operator (perintah `business`).
- Data sudah menandai cabang, tetapi tiap usaha baru punya satu.

Belum ada: pendaftaran mandiri, paket dan penagihan, dashboard superadmin, banyak cabang, email lupa password.

## 6. Contoh domain

| Produk (ilustrasi) | Base unit | Satuan jual | Harga contoh | Mode |
|---|---|---|---|---|
| Kopi sachet | sachet | sachet / renceng 10 / dus 100 | 2.000 / 18.000 / 165.000 | PACKAGED |
| Mi instan | pcs | pcs / dus 40 | 3.500 / 125.000 | PACKAGED |
| Beras curah | gram | gram / kg / karung 25 kg | 15 / 15.000 / 350.000 | POOL; karung = takaran, bukan jaminan segel |
| Air mineral | botol | botol / dus 24 | 3.000 / 60.000 | PACKAGED |
| Produk tembakau biasa | bungkus | bungkus / slop sesuai isi aktual | Ditentukan pemilik sesuai aturan | PACKAGED; unit batang tidak dapat dijual |

Harga, jumlah isi dan nama produk di atas adalah data simulasi, bukan harga pasar. Produk berbeda varian/isi fisik memiliki SKU berbeda bila barang tidak fungible. Sistem tidak menyatukan merek/varian yang berbeda.

## 7. User journeys

### 7.1 Setup toko

OWNER mengatur profil, zona waktu, terminal dan pengguna; mengaktifkan policy kepatuhan. ADMIN memasukkan kategori, produk dan unit; menentukan konversi, harga, barcode, mode persediaan dan stok awal. Produk hanya siap dijual setelah unit, harga, policy dan stok valid.

### 7.2 Pembelian

ADMIN memilih supplier, memilih unit beli, mengisi kuantitas dan total biaya perolehan aktual per baris; memilih metode pembayaran dan mem-posting. Sistem menambah saldo dasar dan bucket fisik (jika PACKAGED), menghitung nilai persediaan baru, mencatat kas/pembayaran pembelian dan audit. MVP menganggap barang diterima penuh pada saat posting.

### 7.3 Penjualan

1. CASHIER membuka shift dengan modal awal tunai.
2. Cari atau scan produk; pilih unit dan jumlah. Barang POOL dapat memakai kuantitas desimal sesuai step.
3. Untuk PACKAGED, sistem menampilkan kemasan tersedia. Jika perlu dibuka, tampilkan rencana pembukaan; kasir mengonfirmasi. Kemasan utuh tidak boleh dibuat dari barang lepas.
4. Server menghasilkan quote (tanpa reservasi); kasir memilih pembayaran dan mengonfirmasi total.
5. Server mengunci stok, memeriksa harga/policy/pembayaran/shift, menulis penjualan, HPP, pembayaran, ledger dan audit secara atomik.
6. Setelah commit berhasil, cetak struk. Jika printer gagal, transaksi tetap sah; cetak ulang dari detail transaksi.

### 7.4 Penutupan shift

Kasir memasukkan uang tunai aktual. Sistem menampilkan kas ekspektasi dan selisih; catatan wajib untuk selisih. Transaksi baru ditolak setelah shift ditutup. OWNER dapat meninjau, bukan mengedit nilai historis.

## 8. UX dan navigasi

- Dashboard: omzet bersih MVP, laba kotor, jumlah transaksi, stok minimum, ringkasan shift.
- Kasir: search/scan, unit selector, keranjang, payment dialog, receipt, riwayat.
- Produk: kategori, merek, unit, konversi, harga, barcode, policy; preview ekuivalen stok.
- Persediaan: saldo, bucket fisik, mutasi, pembukaan kemasan, koreksi beralasan.
- Pembelian: supplier, input pembelian, riwayat dan detail.
- Laporan: filter tanggal, ekspor, akses berdasarkan permission.
- Pengaturan: toko, pengguna, terminal, role, backup dan audit log.

Desktop/tablet: katalog dan keranjang berdampingan. HP: katalog satu kolom/grid, tombol keranjang tetap terlihat, unit selector dan checkout dengan sheet/dialog. Target touch minimal 44 CSS px, input angka dengan keyboard sesuai, focus management, kontras yang memadai, label dan error yang dapat dibaca screen reader. Tidak ada ketergantungan pada gambar produk untuk mengoperasikan kasir. Scanner keyboard-wedge harus tetap memungkinkan input manual.

## 9. Non-functional requirements

| ID | Persyaratan |
|---|---|
| NFR-01 | Semua mutation kritis tervalidasi server; backend merupakan sumber kebenaran. |
| NFR-02 | Transaksi ACID, row locking, idempotency dan audit; semua write path mematuhi lock order. |
| NFR-03 | Password Argon2id, session opaque, HTTPS produksi, CSRF, rate limit, RBAC deny-by-default. |
| NFR-04 | Tidak menggunakan floating point untuk uang atau kuantitas eksak; timestamp UTC dan laporan menurut timezone toko. |
| NFR-05 | Migration versioned, backup terenkripsi, restore teruji; secret tidak masuk Git/log. |
| NFR-06 | Log terstruktur dengan request ID, health/readiness, pemantauan error, latency, backup age. |
| NFR-07 | Usability responsive mobile-first, navigasi keyboard, struk dapat dicetak ulang. |
| NFR-08 | Data pribadi minimal; tidak menyimpan nomor kartu atau salinan identitas untuk konfirmasi penjualan terbatas. |

## 10. Kepatuhan penjualan

Acuan PP 28/2024 Pasal 434: penjualan rokok biasa satuan batang dilarang; terdapat pengecualian cerutu dan rokok elektronik terhadap ketentuan satuan tersebut, bukan terhadap pembatasan lain. Ketentuan juga membatasi penjualan kepada orang di bawah 21 tahun dan perempuan hamil, lokasi, penempatan dan kanal. MVP hanya POS petugas toko fisik, bukan mesin layan diri atau kanal pemesanan publik. Produk terkontrol default tidak dapat dijual sampai policy dan kelayakan lokasi diverifikasi. Tidak ada override oleh kasir/owner untuk larangan hukum. Sistem mencatat konfirmasi kelayakan minimal tanpa menyimpan identitas sensitif; tidak mengklaim dapat memverifikasi kondisi fisik/lokasi secara otomatis.

Sumber: [JDIH BPK — PP 28/2024](https://peraturan.bpk.go.id/details/294077/pp-no-28-tahun-2024), [Kementerian Kesehatan — penjelasan Pasal 434](https://kemkes.go.id/id/tekan-konsumsi-perokok-anak-dan-remaja). Verifikasi kembali peraturan nasional/daerah sebelum go-live. Rincian implementasi: BR-09.

## 11. Keputusan dan pertanyaan terbuka

Baseline yang dipilih tanpa konfirmasi eksplisit (sejak 30-11-2026 "satu toko" diganti banyak usaha, lihat bagian 5): satu toko per usaha, beberapa kasir, Next.js + Go + PostgreSQL, Docker Compose, IDR, timezone Asia/Jakarta, model online-first, pembayaran manual, weighted average, dan dua mode persediaan. Tidak mengikat versi dependency tertentu sebelum engineering spike.

Perlu keputusan pemilik: perangkat dan OS kasir, tipe scanner/printer, kebutuhan offline saat internet mati (LAN lokal tetap opsi), jumlah SKU dan volume, format struk, kebijakan retur, pajak/PKP, batas otorisasi harga, kebutuhan batch/expiry, kebijakan penyimpanan data dan lokasi deployment. Jika kebutuhan retur, perpajakan, expiry atau utang penting bagi operasional, naikkan prioritas sebelum rollout.

## 12. Definition of Done rilis

Seluruh MUST F1/F2 lulus acceptance test, migration diuji dari DB kosong dan DB lama, ledger dan saldo cocok, checkout konkuren tidak oversell, retry aman, role dan policy teruji, backup dipulihkan di lingkungan terisolasi, SOP kasir tersedia, dan owner menyetujui UAT. Produksi penuh menunggu kesiapan koreksi/retur, review kepatuhan dan kebutuhan wajib lokal. Rincian: [task-checklist.md](task-checklist.md).
