# Rancangan: impor produk dan stok awal dari Excel

Tanggal: 29 November 2026. Status: **disetujui** (tahap 3 dari 4). Menutup A6 pada [audit fitur](../../audit-fitur.md).

## Maksud

Toko yang belum punya data apa pun bisa memasukkan barang, satuan, harga, barcode dan stok awal dari satu file, tanpa mengetik satu per satu di layar.

## Tujuan

1. Mengunduh template Excel berisi contoh dan petunjuk.
2. Mengunggah file, melihat pratinjau dan semua kesalahan per baris, lalu menyimpan.
3. Hasil impor sama persis dengan bila barang dibuat lewat layar: aturan yang sama, riwayat harga, mutasi stok awal, audit.

## Bukan tujuan

Mengubah atau menimpa barang yang sudah ada, ekspor barang, CSV, barang terbatas (tembakau, cerutu, rokok elektronik), supplier dan pembelian, gambar.

## Anti-tujuan

Gagal bila: sebagian file tersimpan dan sebagian tidak; barcode berubah tanpa diberi tahu; stok awal tercatat dua kali; kesalahan baru ketahuan satu per satu setelah diunggah berulang kali.

## Batasan

Tanpa perubahan skema; tanpa commit; pola yang sudah ada (audit, urutan lock, uang bilangan bulat, desimal exact). Tanpa `Idempotency-Key`: pengiriman ulang ditolak karena SKU sudah ada, sehingga tidak mungkin tercatat dua kali. Teks Indonesia. Satu pustaka baru untuk Excel di backend (`excelize`).

## Pendekatan

1. **Excel `.xlsx`, satu baris per satuan (dipilih).** Barcode dan nol di depan tetap utuh; butuh satu pustaka.
2. CSV. Paling sederhana, tetapi Excel sering merusak barcode dan pemisahnya mengikuti pengaturan komputer. Ditolak.
3. Satu baris per barang dengan kolom satuan 1, 2, 3. Lembar sangat lebar dan terbatas tiga satuan. Ditolak.

Pemilik memilih 1.

## Format file

Lembar `Barang` (diisi pengguna), `Contoh` (tidak dibaca) dan `Petunjuk`. Baris pertama `Barang` adalah judul kolom; nama kolom tidak membedakan huruf besar, urutannya bebas. Kolom yang tidak dikenal ditolak agar salah ketik judul tidak diam-diam diabaikan. Kolom `sku` dan `barcode` pada template berformat teks.

| Kolom | Wajib | Isi |
|---|---|---|
| sku | ya, tiap baris | Baris ber-SKU sama adalah satu barang |
| nama | baris pertama barang | Maksimal sesuai aturan produk |
| kategori | baris pertama barang | Dicocokkan tanpa membedakan huruf besar; dibuat bila belum ada |
| merek | tidak | Sama seperti kategori |
| satuan | ya | Dicocokkan ke simbol atau nama satuan; dibuat bila belum ada |
| isi | selain baris pertama | Jumlah `dari satuan` di dalam satu satuan ini |
| dari satuan | selain baris pertama | Satuan lain milik barang yang sama |
| harga jual | tidak | Kosong berarti satuan itu tidak dijual |
| barcode | tidak | Lebih dari satu dipisah titik koma |
| stok awal | tidak | Jumlah fisik pada satuan baris itu |
| total modal | bila stok awal diisi | Harga beli seluruh stok pada baris itu; boleh 0 |
| stok minimum | tidak | Pada baris pertama, dalam satuan terkecil; kosong = 0 |
| curah | tidak | `ya` pada baris pertama untuk barang timbangan atau takaran |
| kelipatan | tidak | Langkah jumlah jual untuk barang curah |

- **Baris pertama** tiap SKU adalah satuan terkecil: `isi` dan `dari satuan` harus kosong. Baris satu barang tidak harus berurutan. `nama`, `kategori`, `merek`, `stok minimum`, `curah` pada baris berikutnya harus kosong atau sama.
- **Jenis stok:** tanpa `curah` = barang kemasan; `isi` bilangan bulat lebih dari 1 dan `dari satuan` menentukan susunan kemasan. `curah` = satu saldo; faktor tiap satuan dihitung berantai dari `isi` dan boleh desimal sesuai aturan produk.
- **Kelipatan:** kemasan selalu 1. Curah berdimensi berat/volume: bawaan 0,001 untuk semua satuan, agar stok seperti 2,5 karung diterima; curah berdimensi jumlah: 1. Stok awal harus kelipatan dari kelipatan satuannya.
- **Mencocokkan satuan:** menurut simbol dulu, baru nama; bila nama cocok ke lebih dari satu satuan, itu kesalahan baris. Satuan baru memakai teks sel sebagai simbol dan nama, maksimal 16 karakter.
- **Dimensi satuan baru:** satuan terkecil bernama mg, g, gr, gram, kg, kilogram, ons, kuintal, ton = berat; ml, cc, l, liter = volume; selain itu jumlah. Satuan baru lain pada barang yang sama mengikuti dimensi satuan terkecilnya. Satu satuan hanya boleh punya satu dimensi: bila satuan lama, atau satuan baru yang dipakai di baris lain pada file yang sama, menuntut dimensi berbeda, itu kesalahan pada semua baris terkait. Pratinjau menampilkan dimensi tiap satuan baru karena tidak bisa diubah setelah dipakai.
- Semua satuan dapat dibeli.
- **Angka:** sel berformat angka dibaca sebagai angka apa adanya (1,125 tetap satu koma sekian). Aturan titik ribuan hanya untuk sel berformat teks, sama seperti input di layar: uang `14000` atau `14.000`; jumlah `0,25`. Uang harus bulat; jumlah maksimal 6 desimal.
- **Ditolak per sel:** angka berformat tanggal, jam atau persen; galat rumus (#N/A dan sejenisnya); barcode atau SKU teks dalam notasi ilmiah.
- **Sel angka pada barcode atau SKU:** diterima dengan peringatan karena nol di depan mungkin hilang. Lebih dari 15 digit adalah kesalahan, karena Excel sudah mengubah angkanya.

## Aturan

- **Semua atau tidak sama sekali.** Satu kesalahan membatalkan seluruh file. Semua kesalahan dilaporkan sekaligus dengan nomor baris dan kolom.
- SKU atau barcode yang sudah ada di toko, atau kembar di dalam file, adalah kesalahan.
- Kategori yang berklasifikasi terbatas adalah kesalahan: barang itu dibuat manual. Kategori, merek atau satuan lama yang nonaktif juga kesalahan.
- Kategori baru berklasifikasi umum. Agar rokok tidak masuk sebagai barang umum, baris yang SKU, nama barang, kategori atau mereknya memuat rangkaian huruf (juga di dalam kata lain; vape hanya sebagai kata tersendiri) **rokok, tembakau, cerutu, kretek, sigaret, vape** atau **liquid vape** ditolak. Pratinjau juga menampilkan daftar nama kategori baru untuk dibaca sebelum disimpan. Penyaring kata ini tidak menjamin; barang yang lolos tetap tanggung jawab pengguna.
- **Peringatan** (tidak membatalkan): sel barcode atau SKU berupa angka; harga jual di bawah modal per satuan.
- Batas: 1 MB (batas permintaan yang sudah ada; cukup untuk ribuan baris) dan 2.000 baris isi. File yang bukan `.xlsx` atau mengembang tidak wajar saat dibuka ditolak.
- Stok awal seluruh file dicatat sebagai satu operasi stok awal dengan alasan yang menyebut nama file. Batas 100 baris pada layar stok awal tidak berlaku untuk impor.

## Hak akses

Perlu `catalog.write` dan `pricing.write`; ditambah `inventory.opening` bila file memuat stok awal. Bawaan: OWNER; ADMIN yang juga diberi role pengatur harga.

## Alur dan layar

Halaman Produk → **Impor dari Excel**: unduh template, pilih file, **Periksa**. Pratinjau menampilkan jumlah barang, satuan, kategori/merek/satuan baru, baris stok dan total modal, daftar kesalahan dan peringatan. Tombol **Impor** hanya aktif tanpa kesalahan. Memeriksa tidak menulis apa pun; menyimpan mengirim file yang sama lagi dan memeriksa ulang.

Bila jawaban penyimpanan tidak sampai, layar meminta pengguna memeriksa daftar produk. File tidak disimpan di perangkat; mengunggah ulang aman karena SKU yang sudah masuk akan ditolak.

## Diserahkan ke pelaksana

Nama endpoint dan bentuk respons, tata letak layar, teks pesan, isi contoh.
