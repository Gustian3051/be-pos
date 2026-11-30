# Rancangan: ganti password dan pencarian riwayat

Tanggal: 29 November 2026. Status: **disetujui** (tahap 1 dari 4).

## Maksud

Menutup dua celah dari [audit fitur](../../audit-fitur.md) (A4 dan A5) sebelum toko dipakai sungguhan. Urutan keseluruhan: (1) dokumen ini, (2) batal/retur penjualan, koreksi pembelian, kas masuk/keluar, (3) impor produk dan stok awal, (4) SOP kasir.

## Tujuan

1. Setiap pengguna yang sudah masuk bisa mengganti password sendiri.
2. Penjualan bisa dicari menurut nomor struk dan rentang tanggal.
3. Pembelian bisa dicari menurut nomor, nomor faktur supplier, rentang tanggal dan supplier.

## Bukan tujuan

Lupa password (tetap reset oleh pemegang `users.write`), aturan kerumitan password baru, perubahan hak lihat (kasir tetap hanya melihat penjualannya sendiri), saringan menurut barang atau jumlah uang.

## Batasan

Tanpa perubahan skema database. Tanpa commit. Tanggal mengikuti zona waktu toko.

## Pendekatan

Satu pendekatan masuk akal: menambah satu endpoint dan beberapa parameter pada daftar yang sudah ada, lalu kolom isian di layar yang sudah ada. Menyaring di browser ditolak karena hanya menyaring halaman yang sudah dimuat. Mesin pencari terpisah ditolak karena ukuran datanya kecil.

## Keputusan

### Ganti password

- `POST /api/v1/auth/change-password` dengan `current_password` dan `new_password`; berhasil = 204.
- Password lama wajib benar. Bila salah, jawabannya 422, bukan 401, agar pengguna tidak dikeluarkan.
- Panjang password mengikuti aturan yang ada (10 sampai 128). Password baru tidak boleh sama dengan yang lama.
- Percobaan dibatasi per pengguna dengan batas yang sama seperti login.
- Sesi lain milik pengguna itu dicabut; sesi yang sedang dipakai tetap masuk.
- Dicatat di audit tanpa isi password.
- Di layar: tombol "Ganti password" di bawah nama pengguna, dengan isian ulangan password baru.

### Pencarian

- `GET /sales` dan `GET /purchases` menerima `search`, `from`, `to` (YYYY-MM-DD, inklusif). Masing-masing boleh dikirim sendiri.
- `search` mencocokkan sebagian, tidak membedakan huruf besar dan kecil, maksimal 50 karakter. `%` dan `_` dianggap huruf biasa. Penjualan: nomor struk. Pembelian: nomor atau nomor faktur supplier.
- `from` setelah `to`, atau format tanggal salah, ditolak 422.
- Saringan lama (`cashier_session_id`, `supplier_id`) tetap berlaku dan bisa digabung.
- Tanpa isian tanggal, layar menampilkan semua riwayat seperti sekarang.

## Diserahkan ke pelaksana

Tata letak persis isian saringan, nama komponen, dan pesan kosong.
