# Audit Kelengkapan Fitur POS

Tanggal: 29 November 2026. Cakupan: backend `be-pos` (branch `rebuild-backend`) dan frontend `fe-pos` (branch `rebuild-frontend`).

**Cara audit:** membandingkan [PRD](PRD.md), [business rules](business-rules.md), [API](api-specification.md) dan [checklist](task-checklist.md) dengan daftar route di Swagger, kode layar frontend, dan kode lama (commit `d401db6`). Ini pembacaan kode; aplikasi tidak dijalankan ulang untuk audit ini.

## Ringkasan

Fitur inti F1 + F2 (katalog multi-satuan, stok, pembelian lunas, kasir, shift, struk, laporan dasar) tersedia di API dan di layar. Kekurangan terbesar ada pada **hal yang terjadi ketika ada kesalahan atau pengecualian**: salah jual, salah input pembelian, uang keluar dari laci, pelanggan berutang. PRD sendiri menyatakan MVP baru layak untuk pilot, belum produksi penuh (PRD bagian 4 dan 12).

Ukuran kerja di tabel adalah perkiraan kasar: **K** kecil, **S** sedang, **B** besar.

## A. Menghambat pemakaian harian

| # | Kekurangan | Dampak di toko | Status di dokumen | Ukuran |
|---|---|---|---|---|
| A1 | ~~Tidak ada pembatalan atau retur penjualan~~ | **Selesai 29-11-2026:** retur per barang atau seluruh nota, dengan kondisi layak jual/rusak. | Selesai | B |
| A2 | ~~Tidak ada koreksi atau retur pembelian~~ | **Selesai 29-11-2026:** retur ke supplier dan koreksi harga beli. | Selesai | B |
| A3 | ~~Tidak ada kas masuk/keluar~~ | **Selesai 29-11-2026:** biaya toko, setor bank, ambil pemilik, tambah modal; bisa dibatalkan selama shift terbuka. | Selesai | S |
| A4 | ~~Pengguna tidak bisa mengganti password sendiri~~ | **Selesai 29-11-2026:** tombol "Ganti password" untuk semua pengguna; sesi lain dicabut. | Selesai | K |
| A5 | ~~Riwayat penjualan tidak bisa dicari menurut nomor struk atau tanggal~~ | **Selesai 29-11-2026:** cari menurut nomor dan tanggal; pembelian juga menurut nomor faktur. Kasir tetap hanya melihat penjualannya sendiri. | Selesai | K |
| A6 | ~~Tidak ada impor produk dan stok awal massal~~ | **Selesai 29-11-2026:** impor dari Excel dengan pratinjau; satuan, kategori dan merek dibuat otomatis. | Selesai | S |
| A7 | ~~SOP kasir dan SOP transaksi salah belum ada~~ | **Selesai 29-11-2026:** [SOP kasir](sop/sop-kasir.html), termasuk prosedur saat sistem mati. Perlu dicoba dan disetujui pemilik. | Selesai | K |

## B. Penting untuk toko sembako

| # | Kekurangan | Catatan | Status di dokumen | Ukuran |
|---|---|---|---|---|
| B1 | Pelanggan, bon dan piutang | Hanya penjualan lunas. | F3, FR-19 | B |
| B2 | Utang supplier dan pelunasan bertahap | Pembelian harus lunas saat dicatat. | F3, FR-19 | S |
| B3 | Stock opname terstruktur | Saat ini koreksi stok per produk tanpa lembar hitung atau persetujuan. | F3, FR-18 | S |
| B4 | Tahan transaksi | Hanya satu keranjang per kasir; pembeli yang kembali mengambil barang menahan antrean. | Tidak tertulis di dokumen | K |
| B5 | Diskon | Tidak ada potongan per baris atau per nota. | F3, FR-20 | S |
| B6 | Harga grosir bertingkat menurut jumlah | Harga hanya per satuan (misalnya harga dus). "Beli 10 lebih murah" tidak bisa. Versi lama punya aturan harga. | Tidak tertulis; F4 hanya harga per pelanggan | S |
| B7 | Laporan per barang, kategori dan kasir | Tidak bisa melihat barang terlaris atau laba per barang. Ekspor CSV penjualan hanya rekap harian. | Sebagian di F4 (T-406) | S |
| B8 | Laporan pembelian dan laba bersih | Tidak ada rekap pembelian per periode maupun biaya operasional. | BR-12 mendefinisikan angka pembelian, laporannya tidak ada; laba bersih F3 | S |
| B9 | Struk minim | Hanya nama dan alamat toko; tanpa telepon, pesan kaki atau logo. | Tidak tertulis di dokumen | K |
| B10 | Cetak label harga atau barcode | Barang tanpa barcode pabrik tidak bisa diberi label. | F4, T-406 (opsional) | S |

## C. Pengelolaan dan operasional

| # | Kekurangan | Status di dokumen | Ukuran |
|---|---|---|---|
| C1 | Layar status backup tidak ada; backup hanya skrip, belum terjadwal dan belum ada salinan di luar mesin | PRD bagian 8, T-222 sebagian, FR-16 meminta backup harian | S |
| C2 | Rekonsiliasi data hanya perintah manual (`cmd/reconcile`), tanpa jadwal atau peringatan; metrik belum ada | Architecture bagian 9 dan 10, T-223 sebagian | S |
| C3 | Layar audit tanpa saringan dan tidak menampilkan objek yang diubah, padahal API mendukung saringan jenis, ID dan tanggal | PRD bagian 8 | K |
| C4 | Hak akses hanya lewat role bawaan; tidak bisa membuat role sendiri | BR-14 menyebut matriks sebagai default | S |
| C5 | Akses dari HP atau komputer lain lewat jaringan toko belum bisa (butuh HTTPS) | PRD menargetkan mobile-first; ditunda atas keputusan Anda | S |
| C6 | Perangkat fisik (scanner, printer 58/80 mm, tablet) belum diuji; UAT dan deployment belum | AT-28 sebagian, T-226, T-227 | Pengujian |
| C7 | CI belum pernah jalan di GitHub dan pemindaian kerentanan Go belum dijalankan | T-104, T-224 | K |

## D. Fase lanjutan (belum waktunya)

Batch dan kedaluwarsa (FEFO), harga khusus pelanggan, mode offline, payment gateway QRIS, integrasi printer native, saran belanja (F4), serta multi-toko dan SaaS (F5). Batch/kedaluwarsa layak dinaikkan bila toko menjual banyak barang yang cepat rusak (PRD bagian 11).

## E. Ada di versi lama, tidak dibawa ke versi baru

Rebuild mengikuti dokumen F1 + F2, sehingga fitur berikut hilang dibanding commit `d401db6`:

| Fitur lama | Rencana di dokumen baru |
|---|---|
| Retur dan void penjualan, retur pembelian | F3 (A1, A2) |
| Pelanggan, piutang, pengingat; utang supplier | F3 (B1, B2) |
| Stock opname; kas masuk/keluar | F3 (B3, A3) |
| Purchase order, penerimaan bertahap, saran belanja | Purchase order di luar MVP; saran belanja F4 |
| Sinkronisasi offline dan persetujuan perangkat | F4 |
| Aturan harga | Tidak ada (B6) |
| Gambar produk dan logo toko | Tidak ada |
| Karyawan dan penggajian | Tidak ada |
| Resep/menu dan profil usaha selain sembako | Tidak ada |

Gambar produk, penggajian dan resep tidak perlu dikembalikan kecuali Anda memang membutuhkannya; PRD berfokus pada toko sembako.

## Usulan urutan

1. **Paket 1, cepat:** A4 ganti password, A5 pencarian riwayat, B4 tahan transaksi, A7 SOP.
2. **Paket 2, koreksi:** A1 retur/void penjualan, A2 koreksi pembelian, A3 kas masuk/keluar. Syarat produksi penuh.
3. **Paket 3, data awal:** A6 impor produk dan stok awal. Kerjakan lebih dulu bila toko akan segera diisi.
4. **Paket 4, sesuai kebiasaan toko:** B1/B2 bon dan utang, B3 opname, B5/B6 diskon dan harga grosir, B7/B8 laporan.
5. **Paralel:** C1, C6 dan C7 sebelum dipakai sungguhan.

Paket 2 perlu desain dulu (T-301): batas retur, pengembalian uang, nasib barang rusak, dan siapa yang boleh menyetujui.

## Yang perlu diputuskan pemilik toko

- Apakah toko melayani bon? Jika ya, B1 naik ke Paket 2.
- Berapa jumlah barang yang akan dimasukkan?
- Siapa yang boleh membatalkan penjualan, dan sampai kapan?
- Apakah ada harga grosir menurut jumlah, atau cukup harga per satuan?
- Apakah ada barang yang perlu dipantau kedaluwarsanya?
