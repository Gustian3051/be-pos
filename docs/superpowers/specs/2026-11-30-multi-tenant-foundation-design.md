# Rancangan: fondasi banyak toko (multi-tenant)

Tanggal: 30 November 2026. Status: **disetujui**. Proyek 1 dari 4 (fondasi → dashboard superadmin → siap online → fitur penyaing).

## Maksud

POS akan dijual berlangganan di cloud ke banyak toko. Sistem sekarang dibuat untuk satu toko: tidak ada penanda pemilik data. Fondasi ini membuat banyak usaha berbagi satu aplikasi dan satu database tanpa bisa saling melihat, dan memungkinkan struktur database diperbarui tanpa menghapus data.

## Tujuan

1. Setiap data milik tepat satu usaha; usaha lain tidak bisa membaca, mengubah, atau merujuknya.
2. Karyawan masuk dengan kode toko + username; pemilik dengan email.
3. Data sudah menandai cabang; diluncurkan dengan tepat satu cabang per usaha.
4. Migrasi bertahap bernomor menggantikan pembuatan ulang database.
5. Semua fitur yang ada tetap berfungsi seperti sekarang.

## Bukan tujuan

Pendaftaran mandiri, paket dan penagihan, layar superadmin, kirim email (verifikasi dan lupa password), layar banyak cabang dan transfer stok, mode offline, ekspor/pulih per usaha, deployment cloud, fitur toko baru. Semuanya proyek berikutnya.

## Anti-tujuan

Gagal bila: satu usaha bisa melihat atau memengaruhi data usaha lain dengan cara apa pun, termasuk lewat ID yang ditebak, angka berurutan, pesan galat, atau antrean lock; query yang lupa menyaring membocorkan data alih-alih mengembalikan kosong; pembaruan versi menghapus atau merusak data pelanggan.

## Batasan

Go, PostgreSQL 17, Next.js seperti sekarang. Tanpa commit kecuali diminta. Role runtime tetap tanpa hak ubah atas dokumen yang sudah dicatat. Belum ada data pelanggan; data contoh di database pengembangan boleh dibuang sekali dengan persetujuan pemilik.

## Pendekatan

1. **Satu database, tiap baris bertanda usaha, ditegakkan PostgreSQL Row Level Security (dipilih pemilik).** Termurah dijalankan, satu migrasi untuk semua. Biayanya hampir semua query disentuh, dan memulihkan satu usaha lebih rumit.
2. Satu schema per usaha. Query hampir tetap, tetapi migrasi sebanyak jumlah usaha. Ditolak.
3. Satu database per usaha. Pemisahan terkuat, biaya dan perawatan per usaha terlalu tinggi untuk harga pasar. Ditolak.

## Model data

- **Usaha** (`businesses`): nama, kode toko unik, status `ACTIVE` atau `SUSPENDED`. Usaha `SUSPENDED` tidak bisa masuk dan sesinya langsung tidak berlaku. Siapa yang mengubah status dan kapan adalah urusan proyek superadmin.
- **Cabang** (`outlets`): nama, alamat, zona waktu, kelayakan barang terbatas dan versinya. Menggantikan `store_settings`. Kelayakan melekat pada cabang karena aturannya menurut lokasi.
- **Milik usaha:** pengguna dan role-nya, sesi, kategori, merek, satuan, barang, harga, barcode, supplier, audit, kunci idempotensi, penghitung nomor.
- **Milik cabang (juga bertanda usaha):** terminal, shift, kas, stok dan ledger, operasi stok, pembelian, penjualan, retur, koreksi.
- Katalog role dan izin tetap milik sistem, sama untuk semua usaha.
- Setiap pengguna sekarang bekerja di satu-satunya cabang. Penugasan pengguna ke cabang ditambahkan bersama layar cabang.
- Username, kode terminal, nama kategori dan merek, simbol satuan, SKU, barcode, dan nomor dokumen **unik per usaha**.
- Nomor dokumen (`SL-`, `PU-`, `KS-`, `SR-`, `PR-`, `PC-`) mulai dari 1 untuk tiap usaha, tanpa celah akibat usaha lain.

## Pemisahan data

- Setiap tabel bertanda usaha memakai Row Level Security dengan syarat usaha pada transaksi berjalan. Tanpa usaha yang ditetapkan, hasilnya kosong dan penulisan ditolak, **juga pada koneksi pool yang baru saja dipakai usaha lain** (nilai kosong diperlakukan sama dengan belum ditetapkan).
- RLS **tidak** dipaksakan atas pemilik tabel. Aplikasi memakai role runtime yang bukan pemilik, jadi selalu tersaring. Pemilik skema dipakai hanya oleh migrasi, perintah operator, pemeriksaan, tes dan cadangan, yang memang harus melihat semua usaha; tidak perlu role `BYPASSRLS`, sehingga berjalan di PostgreSQL terkelola mana pun. Dengan `FORCE`, migrasi data akan mengubah nol baris dan tampak berhasil.
- Server **menolak start** bila tersambung sebagai pemilik tabel, superuser, atau role yang melewati RLS.
- Usaha ditetapkan dari sesi di server, tidak pernah dari kiriman klien, pada **setiap koneksi yang dipinjam** dari pool (diubah saat menyusun rencana; semula per transaksi). Koneksi tanpa usaha selalu disetel kosong, sehingga tidak ada jalur akses yang bisa lupa menetapkannya. Konsekuensinya: tidak boleh memakai pooler eksternal bermode transaksi (misalnya PgBouncer transaction mode) di depan database.
- **RLS tidak berlaku pada pemeriksaan foreign key**, jadi setiap rujukan antar tabel menyertakan penanda usaha (kunci gabungan), sehingga sebuah baris tidak mungkin merujuk baris usaha lain.
- Sebelum usaha diketahui (masuk, membaca sesi, dan mencabut sesi lama di perangkat yang sama, termasuk milik usaha lain), akses hanya lewat fungsi database yang sempit dan teruji, yang mengembalikan seperlunya.
- Rujukan yang tidak bisa memakai foreign key (sumber mutasi stok dan kas, objek audit dan idempotensi) dilindungi RLS saja; ID selalu dibuat server, tidak pernah diterima dari klien sebagai ID baru.
- Penghitung nomor dokumen diambil selambat mungkin dalam transaksi, karena mengunci semua penulisan dokumen sejenis milik usaha itu sampai selesai.
- Lock yang sekarang berlaku global (penjaga OWNER terakhir, impor) menjadi per usaha dengan mengunci baris usahanya, bukan lewat hash yang bisa bertabrakan antar usaha.
- ID milik usaha lain dijawab sama seperti ID yang tidak ada.

## Masuk dan akun

- **Karyawan:** kode toko + username + password. Kode toko 6 karakter huruf besar dan angka tanpa karakter yang mudah tertukar, tidak membedakan huruf besar; diingat di perangkat.
- **Pemilik utama:** email + password. Hanya satu akun per usaha yang punya email, yaitu akun yang dibuat bersama usaha. Email hanya diisi dan diubah oleh operator, tidak lewat layar toko, sehingga pesan "email sudah dipakai" tidak pernah terlihat oleh usaha lain. Akun ini juga bisa masuk dengan kode toko + username. Akun lain yang diberi role OWNER masuk dengan kode toko + username.
- Pesan gagal masuk sama untuk kode toko salah, username salah, password salah, dan usaha ditangguhkan.
- Pembatas percobaan masuk dihitung per alamat dan identitas lengkap seperti sekarang, ditambah batas longgar per alamat (bawaan 300 per menit) untuk menahan tebakan massal tanpa mengunci toko ramai. Di produksi server menolak start bila proxy tepercaya belum diatur, karena tanpa itu semua pengguna terlihat dari satu alamat.
- Lupa password lewat email baru ada di proyek superadmin. Sampai itu ada, pemegang `users.write` me-reset seperti sekarang, dan pemilik dipulihkan dengan perintah operator.

## Membuat usaha

Sampai dashboard superadmin ada, usaha dibuat dengan perintah operator yang menggantikan `bootstrap-owner`: membuat usaha, cabang pertama, dan akun pemilik, lalu menampilkan kode toko. `seed` mengisi **dua** usaha contoh dengan SKU dan username yang sama, agar pemisahan terlihat.

## Migrasi

Berkas SQL bernomor, diterapkan berurutan, dicatat berikut checksum, tidak diubah lagi setelah dirilis. Berkas pertama adalah struktur lengkap yang baru. Database lama (versi `main`) ditolak dengan pesan jelas. Aplikasi menolak jalan bila versi database lebih lama atau lebih baru dari yang dikenalnya, jadi setiap pembaruan struktur berarti aplikasi mati sebentar; ini diterima sampai proyek "Siap online". Setiap migrasi berikutnya diuji dari database yang sudah berisi data.

## Pemeriksaan, cadangan, kinerja

- `reconcile` berjalan per usaha dan melaporkan usaha mana yang selisih.
- Cadangan tetap seluruh database.
- Indeks diawali penanda usaha. Uji beban diulang dengan 200 usaha kecil dan satu usaha 10.000 SKU, 5 kasir; target PRD tetap.

## Bukti pemisahan

- Setiap endpoint dicoba dengan ID milik usaha lain: tidak ada yang terbaca atau berubah.
- Setiap tabel diperiksa otomatis: punya penanda usaha dan RLS dipaksakan, atau terdaftar sebagai tabel sistem.
- Query tanpa penyaring yang dijalankan sebagai role runtime mengembalikan hanya data usaha aktif.
- Dua usaha dengan SKU, barcode, username, dan nomor dokumen yang sama berjalan bersamaan.
- Seluruh perilaku yang diuji sekarang tetap lulus. Tes yang ada harus disesuaikan lebih dulu (cara masuk dan penyiapan data berubah), sehingga penyesuaian itu hanya boleh mengubah penyiapan, bukan harapan hasilnya.

## Layar

Halaman masuk mendapat dua cara (karyawan dan pemilik). Nama usaha tampil di aplikasi. Struk memakai nama dan alamat **cabang**; saat usaha dibuat, nama cabang pertama sama dengan nama usaha. Pengaturan toko menjadi pengaturan usaha dan cabang. Selebihnya tidak berubah.

## Perkiraan

Pekerjaan besar: seluruh skema ditulis ulang. Penanda usaha diisi dan disaring oleh database, sehingga sebagian besar query tidak berubah (perkiraan awal 120 titik akses terlalu tinggi). Dikerjakan bertahap dengan tes yang ada sebagai jaring.

## Diserahkan ke pelaksana

Nama kolom dan fungsi, cara menetapkan usaha di kode, urutan pengerjaan, bentuk payload, tata letak.
