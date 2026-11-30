# Rancangan: retur, koreksi pembelian, kas masuk/keluar

Tanggal: 29 November 2026. Status: **disetujui** (tahap 2 dari 4). Menutup A1, A2 dan A3 pada [audit fitur](../../audit-fitur.md).

Acuan: [business rules](../../business-rules.md) (BR-05 s.d. BR-14), [architecture](../../architecture.md), [database](../../database-design.md), [API](../../api-specification.md). Bila dokumen ini berbeda dari acuan, dokumen ini yang berlaku dan acuan diperbarui.

## Maksud

Kesalahan jual, kesalahan pembelian dan uang yang keluar dari laci bisa dicatat di dalam sistem, sehingga stok, uang, HPP dan laba tetap benar. Menurut PRD, ini syarat sebelum produksi penuh.

## Tujuan

1. Retur sebagian barang dari satu nota penjualan, termasuk seluruh nota.
2. Retur sebagian barang pembelian ke supplier.
3. Koreksi harga beli tanpa memindahkan barang.
4. Mencatat kas masuk dan keluar pada shift yang terbuka.
5. Laporan dan tutup shift memperhitungkan semuanya.

## Bukan tujuan

Tukar barang sebagai satu dokumen (retur lalu jual baru), retur tanpa nota, membatalkan sebuah retur atau koreksi, saldo kredit pelanggan, utang atau nota kredit supplier, biaya yang tidak lewat laci, pajak, diskon.

## Anti-tujuan

Gagal bila: dokumen lama berubah atau terhapus; laporan hari yang sudah lewat berubah; uang atau barang bisa dikembalikan dua kali; orang tanpa izin bisa mengeluarkan uang.

## Batasan

- Belum produksi: skema diubah di `migrations/main.sql` dan database dibuat ulang. Menghapus data database `pos` butuh persetujuan pemilik saat pelaksanaan.
- Tanpa commit kecuali diminta. Backend `be-pos`, frontend `fe-pos`, pola yang sudah ada (idempotency, audit, urutan lock, uang bilangan bulat, desimal exact, tanggal zona toko).
- Teks layar berbahasa Indonesia; dipakai di laptop dan HP.

## Pendekatan

1. **Dokumen pembalik tersendiri (dipilih).** Tiap koreksi adalah catatan baru bernomor yang merujuk dokumen asal. Dokumen asal tidak disentuh. Biayanya: tabel dan layar lebih banyak, laporan digabung.
2. Baris minus di tabel penjualan dan pembelian. Laporan lebih otomatis, tetapi pengaman nilai positif harus dilonggarkan dan setiap daftar harus membedakan; satu yang terlewat membuat angka salah tanpa kelihatan. Ditolak.
3. Mengubah atau menandai batal nota asli. Melanggar BR-06 dan mengubah laporan lama. Ditolak.

## Hak akses

Diputuskan pemilik: retur penjualan dan kas masuk/keluar hanya untuk pemegang izin; bawaan hanya OWNER.

| Izin | OWNER | Role tambahan yang bisa diberikan OWNER |
|---|---|---|
| `sales.return` | ya | `RETUR` (berisi juga `sales.read.all` agar bisa mencari nota kasir lain) |
| `cash.record` | ya | `KAS` |
| `purchasing.correct` (retur supplier dan koreksi harga) | ya | `KOREKSI` (dipakai bersama `ADMIN`) |

Pemegang izin boleh mencatat pada shift terbuka **milik siapa pun**, karena uangnya ada di laci kasir. Ini pengecualian terhadap aturan "shift sendiri" (BR-11) dan hanya berlaku untuk tiga izin di atas. Mereka perlu daftar shift yang sedang terbuka (terminal, nama kasir, waktu buka), tanpa angka kas.

Setiap dokumen mencatat pelaku, alasan wajib, waktu, dan masuk audit.

## Retur penjualan (`SR-`)

- Per baris nota: jumlah dalam **satuan yang dijual**, ditambah kondisi **layak jual** atau **rusak**. Satu barang boleh dibagi dua baris (sebagian layak, sebagian rusak).
- Jumlah kumulatif tidak melebihi jumlah asli. Kemasan memakai bilangan bulat; barang curah mengikuti step satuan.
- Tidak ada batas waktu. Produk nonaktif dan produk terbatas tetap boleh diretur.
- **Nilai uang:** per baris, `bulat(line_total × jumlah_kumulatif / jumlah_asli)` dikurangi yang sudah dikembalikan sebelumnya, sehingga retur penuh tepat sama dengan nilai baris. HPP dibalik dengan rumus yang sama atas `cogs` baris. Retur bernilai Rp0 ditolak.
- **Layak jual:** masuk lagi ke stok pada satuan fisik yang dijual, dengan nilai sebesar HPP yang dibalik. Kasir memeriksa barangnya.
- **Rusak:** tidak masuk stok. HPP yang dibalik dicatat sebagai kerugian.
- **Pengembalian uang:** pemroses memilih tunai dari laci shift terbuka, dan/atau QRIS/transfer manual dengan referensi. Jumlahnya harus sama dengan nilai retur. Tunai tidak boleh melebihi kas seharusnya di laci itu.
- Bisa dicetak bukti retur. Struk asli tidak berubah.

Contoh: nota berisi 2 renceng @Rp18.000 (HPP baris Rp30.000). Retur 1 renceng layak jual: uang kembali Rp18.000, 1 renceng dan nilai Rp15.000 masuk stok, laba kotor hari retur turun Rp3.000.

## Retur ke supplier (`PR-`)

- Per baris pembelian: jumlah dalam satuan beli, kumulatif tidak melebihi asli.
- Barang harus tersedia secara fisik pada satuan itu (kemasan yang sudah dibuka tidak bisa diretur sebagai kemasan utuh).
- Stok keluar memakai HPP rata-rata saat ini.
- Uang yang diterima kembali = bagian sebanding dari harga beli baris yang berlaku (setelah koreksi), dengan pembulatan kumulatif yang sama.
- Selisih = uang diterima − nilai stok keluar. Dicatat sebagai selisih koreksi pembelian di laporan.
- Baris bonus (harga beli Rp0) atau retur kecil yang membulat ke Rp0 tetap boleh: tanpa catatan uang, dan seluruh nilai stok keluar menjadi selisih.
- Uang diterima lewat: tunai ke laci shift terbuka, tunai di luar laci, atau transfer/QRIS dengan referensi.

## Koreksi harga beli (`PC-`)

- Per baris pembelian: masukkan **total harga baris yang benar** (bukan selisihnya). Selisih = harga benar − harga berlaku. Selisih nol ditolak. Bisa dikoreksi lebih dari sekali.
- Baris yang sudah pernah diretur tidak bisa dikoreksi. Karena itu koreksi harga dilakukan **sebelum** retur.
- **Pembagian selisih.** Dengan HPP rata-rata, sistem tidak tahu barang dari pembelian mana yang sudah laku. Aturannya, dengan `Q` = total jumlah dasar **produk itu di seluruh baris pembelian tersebut**: porsi tersisa = `min(stok dasar sekarang, Q) / Q`. Porsi itu dikalikan selisih baris masuk nilai persediaan; sisanya menjadi selisih koreksi di laporan. Jadi dua baris produk yang sama tidak mengklaim stok yang sama dua kali. Koreksi pada **pembelian berbeda** atas produk yang sama dihitung sendiri-sendiri dan bisa mengklaim stok yang sama; ini diterima sebagai batas metode rata-rata. Nilai persediaan tidak boleh turun di bawah nol; kelebihannya juga menjadi selisih. Stok nol berarti seluruhnya menjadi selisih. HPP penjualan lama tidak diubah.
- **Uang selisih:** lewat laci shift terbuka (keluar bila harga naik, masuk bila turun), atau **di luar laci**. "Di luar laci" juga dipakai bila uangnya sudah benar sejak awal atau shiftnya sudah ditutup; wajib diberi catatan.

Contoh: beli 500 sachet seharga Rp750.000 terketik Rp75.000, lalu 100 sachet laku. Stok 400, jadi porsi tersisa 80%. Selisih Rp675.000: Rp540.000 menambah nilai persediaan, Rp135.000 menjadi selisih koreksi.

## Kas masuk/keluar (`KS-`)

| Jenis | Arah | Mengurangi laba |
|---|---|---|
| Biaya toko | keluar | ya |
| Setor ke bank | keluar | tidak |
| Diambil pemilik | keluar | tidak |
| Tambahan modal / uang receh | masuk | tidak |

- Nilai positif dan keterangan wajib. Keluar tidak boleh melebihi kas seharusnya.
- Salah catat dibatalkan dengan catatan pembalik, sekali saja, dan **hanya selama shiftnya masih terbuka**. Sesudah ditutup, catatan menjadi riwayat.

## Laporan dan layar

- **Penjualan:** penjualan, retur, bersih; rincian pembayaran bersih per cara bayar.
- **Laba** (hanya `reports.cost`): pendapatan bersih − HPP bersih = laba kotor; lalu kerugian barang rusak, selisih koreksi pembelian (bisa untung atau rugi) dan biaya dari laci; hasilnya "laba setelah biaya". Label menyebut bahwa biaya di luar laci tidak termasuk.
- Setiap angka dihitung pada tanggal dokumen koreksinya. CSV dan dashboard mengikuti.
- **Rincian nota:** daftar retur, sisa yang bisa diretur, tombol **Retur** untuk pemegang izin.
- **Rincian pembelian:** daftar retur dan koreksi, tombol untuk pemegang izin.
- **Shift:** daftar kas masuk/keluar, tombol catat untuk pemegang izin; kas seharusnya memperhitungkan retur, retur supplier, koreksi dan kas manual. Aturan hitung buta kasir tetap.
- **Kartu stok** menampilkan retur dan koreksi (koreksi harga hanya mengubah nilai, tidak jumlah).
- Hasil yang tidak diketahui (jaringan putus) ditangani seperti penjualan: disimpan di perangkat dan diperiksa lagi tanpa tercatat dua kali.

## Konsistensi

- Semua dalam satu transaksi database, dengan `Idempotency-Key`.
- Retur atau koreksi bersamaan atas dokumen yang sama tidak boleh melampaui batas. Caranya: kunci baris produk terkait lebih dulu (urutan lock yang ada), **termasuk** untuk retur barang rusak dan koreksi saat stok nol, baru membaca jumlah kumulatif. Dokumen asal tidak dikunci, karena role runtime `pos_app` sengaja tidak punya hak UPDATE atasnya. Perilaku ini diuji dengan role `pos_app`.
- Rekonsiliasi (`cmd/reconcile`) diperluas: batas retur, jumlah uang, mutasi kas dan stok tiap dokumen baru.

## Urutan pengerjaan

Tiga bagian yang masing-masing bisa dicoba: (1) kas masuk/keluar, (2) retur penjualan, (3) retur supplier dan koreksi harga. Skema untuk ketiganya ditambahkan sekaligus di bagian 1, agar database hanya sekali dibuat ulang.

## Diserahkan ke pelaksana

Nama tabel dan endpoint, bentuk payload, tata letak layar, teks tombol dan pesan.
