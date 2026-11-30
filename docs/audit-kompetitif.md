# Audit per Fitur dan Daya Saing POS

Tanggal: 30 November 2026.

**Cara audit.** Bagian "yang ada" dan "yang kurang" berasal dari pembacaan kode dan dokumen; tes dan aplikasi tidak dijalankan ulang untuk audit ini, dan sejumlah berkas layar sudah berubah sejak pengujian terakhir. Data pesaing berasal dari pencarian web (blog, agregator, sebagian halaman vendor), **bukan dari mencoba produknya**; harga dan fitur perlu dicek ulang di situs resmi.

## Kesimpulan

Sebagai **mesin transaksi** aplikasi ini sudah serius: stok multi-satuan dengan buka kemasan, HPP rata-rata, ledger yang tidak bisa diubah, retur dan koreksi berbasis dokumen, idempotensi, dan audit. Sebagai **produk yang bersaing** belum, karena tiga hal:

1. **Hanya bisa dibuka di komputer server** (`localhost`, tanpa HTTPS). HP kasir, tablet, dan komputer kedua tidak bisa dipakai.
2. **Berhenti total saat sistem mati**, dan memasangnya butuh Docker serta baris perintah.
3. **Kebutuhan harian toko sembako belum ada:** bon, harga grosir, ubah harga massal, cetak struk sekali tekan, tahan transaksi, stok opname.

## Audit per fitur

Prioritas: **P0** menghambat pemakaian atau penjualan produk; **P1** diharapkan pengguna POS; **P2** pembeda atau lanjutan.

### Kasir
Ada: cari dan scan, saring kategori, pilih satuan, buka kemasan, tombol uang cepat, bayar campuran, keranjang tersimpan, pemulihan transaksi belum pasti.

| Kurang | Prioritas |
|---|---|
| Tahan transaksi / beberapa keranjang | P0 |
| Diskon per barang dan per nota | P0 |
| Pintasan keyboard dan `jumlah × barcode` (misalnya `12*` lalu scan) | P1 |
| Scan memakai kamera HP | P1 |
| Barang tanpa barcode favorit / tombol cepat | P1 |
| Paket atau bundling, promo (beli 2 gratis 1) | P2 |
| Layar untuk pembeli | P2 |

### Struk dan perangkat
Ada: struk 58/80 mm dari browser, cetak ulang, bukti retur.

| Kurang | Prioritas |
|---|---|
| Cetak langsung setelah bayar. Sekarang harus pindah ke halaman struk lalu menekan cetak | P0 |
| Printer thermal langsung (ESC/POS, Bluetooth) dan buka laci uang | P1 |
| Telepon toko, pesan kaki, logo di struk | P1 |
| Kirim struk lewat WhatsApp | P1 |
| Timbangan digital untuk barang curah | P2 |
| Uji scanner dan printer fisik (belum pernah) | P0 |

### Pembayaran
Ada: tunai, QRIS dan transfer dicatat manual.

| Kurang | Prioritas |
|---|---|
| QRIS otomatis (dinamis, terkonfirmasi sendiri) | P1 |
| Bon / bayar sebagian | P0 (lihat Pelanggan) |
| Integrasi EDC, dompet digital | P2 |

### Produk dan harga
Ada: multi-satuan, barcode ganda, riwayat harga, curah, impor Excel, pembatasan rokok.

| Kurang | Prioritas |
|---|---|
| **Ubah harga massal.** Harga hanya bisa diubah satu satuan per kali; harga sembako sering naik bersamaan | P0 |
| Harga bertingkat menurut jumlah (grosir) | P0 |
| Ekspor produk, dan impor untuk memperbarui (impor hanya menambah) | P1 |
| Saran harga dari margin; daftar barang yang dijual di bawah modal | P1 |
| Cetak label harga, barcode, dan daftar harga (SOP saat sistem mati membutuhkannya) | P1 |
| Harga khusus per pelanggan | P2 |
| Gambar produk | P2 |

### Persediaan
Ada: saldo, kemasan fisik, stok minimum, kartu stok, stok awal, koreksi beralasan, buka kemasan.

| Kurang | Prioritas |
|---|---|
| Stok opname: lembar hitung, selisih, persetujuan | P0 |
| Kedaluwarsa dan nomor batch dengan peringatan | P1 |
| Saran belanja dari stok minimum dan kecepatan laku | P1 |
| Barang lambat laku / stok mati | P1 |
| Gudang atau lokasi, transfer antar toko | P2 |

### Pembelian dan supplier
Ada: pembelian lunas, retur supplier, koreksi harga beli, riwayat dan pencarian.

| Kurang | Prioritas |
|---|---|
| Utang supplier dan jatuh tempo (grosir jarang selalu tunai) | P0 |
| Pesanan pembelian (PO) dan penerimaan sebagian | P1 |
| Riwayat harga beli per supplier saat input | P1 |
| Diskon dan ongkos kirim yang dibagi ke harga perolehan secara otomatis | P1 |
| Foto atau lampiran faktur | P2 |

### Pelanggan
Ada: **tidak ada modul pelanggan.**

| Kurang | Prioritas |
|---|---|
| Data pelanggan, bon, pelunasan bertahap, batas bon | P0 |
| Pengingat tagihan lewat WhatsApp | P1 |
| Riwayat belanja, poin loyalitas | P2 |

### Shift, kas dan retur
Ada: buka/tutup, hitung buta, tutup darurat, kas masuk/keluar, retur sebagian.

| Kurang | Prioritas |
|---|---|
| Tukar barang dalam satu langkah | P1 |
| Cetak laporan tutup shift | P1 |
| Semua mutasi laci per shift (retur dan koreksi lewat laci belum terdaftar) | P1 |
| Pecahan uang saat menghitung laci | P2 |
| Biaya yang dibayar di luar laci | P1 |

### Laporan dan dashboard
Ada: omzet, retur, laba kotor, biaya dari laci, stok, shift, ekspor CSV.

| Kurang | Prioritas |
|---|---|
| **Per barang, kategori, kasir, jam**: terlaris dan paling untung | P0 |
| Grafik dan perbandingan dengan periode sebelumnya | P1 |
| Laba rugi dengan semua biaya, arus kas, utang-piutang | P1 |
| Ekspor Excel/PDF; ringkasan harian otomatis ke pemilik | P1 |
| Pemantauan dari luar toko | P1 |

### Akun, akses dan pengaturan
Ada: tujuh role, izin diperiksa server, ganti password, audit.

| Kurang | Prioritas |
|---|---|
| Pergantian kasir cepat dengan PIN | P1 |
| Mengatur izin sendiri (hanya role bawaan) | P2 |
| Lupa password pemilik tanpa bantuan teknis | P1 |
| Saringan audit dan rincian perubahan di layar | P2 |
| Login dua langkah untuk pemilik | P2 |

### Platform dan operasional

| Kurang | Prioritas |
|---|---|
| HTTPS dan akses lewat Wi-Fi toko | P0 |
| Pemasang sekali klik dan panduan awal (toko, terminal, barang) di layar | P0 |
| Cadangan terjadwal dan tersalin ke luar mesin, dengan status di layar | P0 |
| Mode offline di perangkat kasir | P1 |
| Pembaruan versi dan migrasi data. Skema masih satu berkas; tiap perubahan membuat ulang database | P0 sebelum ada data asli |
| Aplikasi terpasang (PWA) di HP/tablet | P1 |
| Multi-toko, berlangganan (SaaS) | P2 |
| Nama dan merek produk | P0 bila akan dijual |
| Pajak/PPN pada transaksi dan struk | P0 bila target pelanggan PKP |

## Perbandingan dengan pesaing

| Aplikasi | Harga yang ditemukan | Yang disebut sumber sebagai kekuatan |
|---|---|---|
| Majoo | Rp249rb–999rb per outlet per bulan, belum PPN | Serba ada: CRM, keuangan, karyawan, online dan offline |
| Moka | Rp299rb–799rb per outlet per bulan | Kuat di kuliner, integrasi EDC |
| Olsera | PRO sekitar Rp2,7 juta per tahun | Harga grosir, stok opname dan transfer, cetak barcode, pesan ulang supplier |
| Qasir | Gratis (riwayat 30 hari); Pro mulai ±Rp67rb per bulan | QRIS bawaan, murah |
| Kasir Pintar | Gratis (1.000 barang, 1 pengguna); Pro ±Rp55rb per bulan | Murah, versi offline, layar pembeli |
| iReap | Gratis 1 perangkat; Pro ±Rp500rb per tahun | Offline, poin loyalitas, paket produk |
| Loyverse | Inti gratis | Offline, loyalitas, simpan tiket |

Belum terverifikasi: dukungan bon, kedaluwarsa, timbangan, dan harga bertingkat di masing-masing aplikasi.

## Posisi yang disarankan

Jangan menyaingi keluasan Majoo. Menangkan **satu jenis toko: sembako dan grosir kecil**, dengan janji yang bisa dibuktikan:

- stok sachet, renceng, dan dus yang selalu cocok (sudah ada, ini pembeda terkuat);
- bon dan harga grosir semudah di buku (belum);
- tetap jalan tanpa internet, data milik toko, tanpa biaya bulanan per perangkat (sebagian: berjalan lokal, tetapi belum bisa dipakai lebih dari satu perangkat);
- pasang dan belajar dalam satu hari (belum).

## Urutan kerja yang disarankan

Ukuran perkiraan kasar: K kecil, S sedang, B besar.

| Tahap | Isi | Ukuran |
|---|---|---|
| 1. Layak dipakai | HTTPS/LAN, cetak sekali tekan, tahan transaksi, ubah harga massal, migrasi bernomor, cadangan terjadwal, uji perangkat | S |
| 2. Layak untuk sembako | Pelanggan dan bon, utang supplier, harga bertingkat, diskon, stok opname | B |
| 3. Layak dibandingkan | Laporan per barang dan grafik, label dan daftar harga, struk WhatsApp, saran belanja, kedaluwarsa, pintasan kasir | S |
| 4. Layak dijual | Nama produk, pemasang, panduan awal, PWA/offline, QRIS otomatis, dukungan dan lisensi | B |

## Yang perlu diputuskan lebih dulu

1. **Untuk toko sendiri, atau dijual ke banyak toko?** Ini menentukan apakah tahap 4 dan SaaS diperlukan, dan apakah server lokal masih tepat.
2. Apakah calon pengguna melayani bon dan grosir?
3. Perangkat kasirnya komputer, tablet Android, atau HP?

## Sumber

- [Founderplus: aplikasi kasir UKM 2026](https://founderplus.id/blog/aplikasi-kasir-pos-ukm-terbaik/)
- [Kaspoint: 10 aplikasi kasir 2026](https://www.kaspoint.id/blog/10-rekomendasi-aplikasi-kasir-terbaik)
- [Kasair: perbandingan harga aplikasi kasir 2026](https://kasair.id/artikel/perbandingan-harga-aplikasi-kasir-online-di-indonesia-2026)
- [HashMicro: aplikasi Majoo](https://www.hashmicro.com/id/blog/aplikasi-majoo/)
- [Olsera: toko kelontong](https://www.olsera.com/en/pos/toko-kelontong) dan [toko elektronik](https://olsera.com/en/pos/toko-elektronik)
- [Olsera PRO](https://olsera.com/en/olsera-pro)
- [Accurate: aplikasi kasir toko sembako](https://accurate.id/aplikasi-kasir/aplikasi-kasir-toko-sembako/)
- [iReap: warung dan ritel](https://www.ireappos.com/en/aplikasi-kasir-pos-untuk-warung-kelontong-ritel.php)
- [Kasir Pintar di App Store](https://apps.apple.com/app/id1594336570)
- [Loyverse: fitur](https://loyverse.com/features)
