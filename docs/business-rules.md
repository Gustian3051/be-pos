# Business Rules — Sembako POS

Versi 0.1 | Normatif untuk domain MVP | Perubahan harus disinkronkan dengan [PRD](PRD.md), [architecture](architecture.md), [database](database-design.md), [API](api-specification.md) dan [checklist](task-checklist.md).

## BR-01 — Identitas produk

Satu SKU mewakili barang fungible (merek, varian, isi dasar, kualitas yang sama). Unit penjualan bukan SKU baru. SKU unik setelah normalisasi; barcode unik global per string, mempertahankan nol di depan. Produk tidak aktif tidak bisa dijual/dibeli, tetapi histori dan koreksi berotorisasi tetap tersedia. Tidak ada hard delete setelah referensi. Perubahan klasifikasi yang mengubah legalitas berlaku untuk transaksi berikutnya, bukan transaksi lama.

## BR-02 — Unit dasar dan kuantitas

Setiap produk memiliki satu base unit, faktor 1. `base_qty = quantity × conversion_factor`. Faktor absolut menuju base, bukan parent relatif. Unit berdimensi sama (COUNT/MASS/VOLUME). Tidak melakukan konversi volume ke massa tanpa SKU terpisah/desain khusus. Quantity > 0 dan kelipatan quantity_step. Numeric precision maksimal 6 desimal, hasil konversi harus representable secara eksak; tidak dibulatkan diam-diam. COUNT dan PACKAGED menggunakan bilangan bulat, POOL MASS/VOLUME dapat memakai pecahan. Contoh 0,25 kg × 1000 gram/kg = 250 gram. Unit dapat dibeli namun tidak dijual, atau sebaliknya. Unit dasar tidak wajib sellable. Unit dan faktor, step, mode dan edge tidak dapat diubah setelah transaksi/mutasi pertama; harga dapat berubah.

## BR-03 — Harga

Harga jual positif, independen per product_unit, dalam rupiah per 1 unit. Harga dus tidak wajib lebih murah per base; UI boleh memberi peringatan tetapi tidak mengubah harga. Harga berubah hanya dengan permission dan reason, increment price_version, catat histori. Checkout menerima expected_unit_price_rp dan expected_price_version; mismatch → PRICE_CHANGED; re-quote dan konfirmasi. Harga transaksi tidak diambil ulang dari master saat laporan. Harga modal bukan harga jual. Diskon, pajak otomatis, promo dan free items bukan MVP; kalkulasi tambahan memerlukan kontrak terpisah. Baris yang menghasilkan line_total 0 ditolak MVP. Harga di bawah HPP diizinkan dengan warning nonblocking bagi owner/admin; kasir tidak melihat HPP. Tidak ada override harga manual pada checkout MVP.

## BR-04 — POOL dan PACKAGED

POOL: base_qty saja. Penjualan menggunakan faktor tanpa syarat kemasan asli; label unit seperti karung pada beras curah adalah takaran. Jika karung utuh wajib, gunakan PACKAGED SKU terpisah. PACKAGED: bucket per unit fisik; hanya barang yang benar-benar tersedia pada unit tersebut boleh diserahkan. `sum(bucket_qty × factor) = base_qty`. Pembelian 5 dus tidak membuat 5 dus dan 500 sachet sekaligus. Base balance ekuivalen bukan stock sellable per kemasan.

PACKAGED graph harus acyclic, semua unit non-base memiliki tepat satu child (base tidak punya child), `factor_parent = child_count × factor_child`; child_count integer > 1. Setiap chain menuju base. Unpack mengurangi parent dan menambah child; total base dan nilai tidak berubah. Tidak ada repack/up-conversion di MVP; tidak boleh menjual dus utuh dari kumpulan sachet lepas. Kemasan besar dipenuhi dahulu, kemudian unit kecil; quote menghasilkan rencana pembukaan yang deterministik (lihat architecture). Rencana unpack berupa langkah parent_unit, parent_qty, child_unit; server memvalidasi edge, bucket dan konfirmasi. Checkout boleh melakukan unpack hanya sesuai rencana yang telah disetujui; perubahan stok → requote. Unpack mandiri juga memerlukan confirmation dan reason. Kasir wajib benar-benar membuka kemasan sesuai rencana; software tidak dapat memastikan tindakan fisik. Jika batal sebelum commit, stok tidak berubah; jika kemasan fisik sudah dibuka namun checkout gagal, catat unpack mandiri, lalu re-quote. Jangan menggunakan pembukaan kemasan untuk melewati policy penjualan produk terbatas.

## BR-05 — Stok dan pembelian

Semua movement melalui inventory engine dan transaction. Stok tidak pernah negatif, termasuk bucket. Opening hanya jika belum ada movement. Receipt mencatat kuantitas, unit aktual dan total biaya perolehan per line; pembelian MVP berarti diterima dan dibayar penuh. Harga beli supplier dapat berbeda dan tidak mengubah harga jual otomatis. `new_qty=old_qty+received_base_qty`, `new_value=old_value+acquisition_cost_rp`. Input perolehan mencakup alokasi biaya/diskon aktual bila ada; total pembayaran sama dengan jumlah cost line. Adjustment IN membutuhkan nilai perolehan eksplisit, OUT menggunakan HPP rata-rata. Adjustment tidak dapat digunakan untuk membatalkan transaksi penjualan atau menyembunyikan kas; alasan, otorisasi dan audit wajib. Stok minimum: alert saat `base_qty <= minimum_base_qty`.

## BR-06 — Checkout atomik dan stale state

Validasi user, permission, open shift, produk, unit, harga, qty, compliance, inventory version, bucket dan payment. Gabungkan demand base per produk untuk validasi stok, meskipun produk muncul pada beberapa baris/units. Harga dan stok dikunci, server menghitung seluruh total; quote tidak reservasi. Semua perubahan penjualan, payment, unpack/ledger, saldo, HPP, kas dan audit commit bersama. Bila satu gagal → rollback seluruhnya. Jika dua kasir membeli stok terakhir, hanya satu boleh commit. Jika shift ditutup lebih dulu → checkout ditolak; jika checkout commit dulu, close memasukkannya. Tidak ada pengeditan atau penghapusan transaksi posted. Idempotency key reuse body sama → replay; body beda → conflict. Gunakan key yang sama saat status commit belum diketahui. Detail dan cetak ulang tidak mengubah stok/uang.

## BR-07 — Money dan rounding

Uang IDR integer bigint; API string untuk menjaga presisi JS. Hitung menggunakan decimal/NUMERIC exact. `line_total = round_half_up(quantity × unit_price_rp)` ke rupiah utuh. `sale_total = sum(line_total)`; tidak membulatkan total kembali. Pembayaran total applied harus tepat sama. Kuantitas dan faktor string maksimal 6 desimal; hanya format desimal biasa, tanpa exponent/pemisah ribuan. Intermediate calculations tidak boleh overflow bigint; tolak sebelum persist. UI rupiah localized, payload canonical tanpa separator. Per line rounding, sehingga dua baris pecahan dapat berbeda dari satu baris gabungan; frontend gabungkan line dengan unit dan price sama sebelum quote, backend menolak duplicate product_unit pada satu dokumen penjualan. Untuk multi-unit barang yang sama, line order canonical berdasarkan product_unit UUID untuk alokasi HPP (nomor line tetap urutan request).

## BR-08 — Moving weighted average HPP

Saldo nilai persediaan (V, rupiah utuh) dan jumlah dasar (Q) adalah source of truth. Harga modal rata-rata tampilan `V/Q`, tidak menjadi angka input yang dibulatkan sebelum costing. Untuk total pengeluaran suatu produk sejumlah S dalam satu dokumen, dengan 0 < S <= Q:

```text
if S == Q: COGS = V
else: COGS = round_half_up(V × S / Q)
new_Q = Q - S
new_V = V - COGS
```

Alokasikan COGS antar line secara deterministik dengan cumulative rounding: urutkan line berdasarkan product_unit UUID lalu line_no; cost line i = round_half_up(V × cumulative_qty_i / Q) - round_half_up(V × cumulative_qty_prev / Q). Baris terakhir menghabiskan sisa nilai tepat jika stok habis. Semua movement value_delta = negatif cost line; saldo akhir konsisten. Terima barang baru menambah nilai aktual, unpack nilai nol. Untuk issue adjustment multi-line gunakan formula dan order yang sama. Retur F3 lihat BR-13. Laporan HPP dari snapshot sale_items, bukan dari saldo sekarang. Laba kotor = penjualan - HPP; laba bersih bukan saldo kas dan belum tersedia MVP.

### Test vector A — mixed-unit coffee

| Tahap | Dus | Renceng | Sachet | Base qty | Nilai Rp |
|---|---:|---:|---:|---:|---:|
| Beli 5 dus | 5 | 0 | 0 | 500 | 750.000 |
| Buka 1 dus | 4 | 10 | 0 | 500 | 750.000 |
| Buka 1 renceng | 4 | 9 | 10 | 500 | 750.000 |
| Jual 1 dus, 2 renceng, 3 sachet | 3 | 7 | 7 | 377 | 565.500 |

Harga: dus 165.000, renceng 18.000, sachet 2.000. Total 207.000; HPP 123 × 1.500 = 184.500; laba kotor 22.500. Tiga dus fisik, bukan 3,77 dus utuh. Menjual 4 dus setelah transaksi ini ditolak walaupun sistem punya unit kecil.

### Test vector B — weight, cost remainder

Beras POOL, base gram; beli 1000 gram Rp12.000 dan 2000 gram Rp25.000 → 3000 gram, Rp37.000. Jual 0,25 kg (250 gram) dengan price Rp15.000/kg → revenue 3.750, HPP round(37000×250/3000)=3.083, sisa 2750 gram Rp33.917. Jika sisa dijual seluruhnya, HPP 33.917 dan nilai akhir 0. Tidak ada residual nilai saat stok nol.

### Test vector C — physical package conflict

120 sachet lepas, 0 renceng, 0 dus. Quote 1 dus ditolak `PACKAGE_UNAVAILABLE` meski 120 >= 100; quote 3 sachet valid. Tidak ada repack otomatis.

## BR-09 — Produk terbatas dan kepatuhan

Acuan PP 28/2024 Pasal 434: produk tembakau biasa tidak boleh dijual satuan batang; pengecualian satuan untuk cerutu dan rokok elektronik tidak menghapus pembatasan lain. Penjualan kepada orang di bawah 21 tahun dan perempuan hamil dilarang; ada ketentuan lokasi (radius 200 meter dari satuan pendidikan/tempat bermain anak), penempatan, serta kanal. MVP hanya POS petugas toko fisik. Produk terkontrol default disabled untuk penjualan hingga eligibility lokasi/operasional ditinjau. OWNER dengan permission compliance hanya dapat mendokumentasikan eligibility, bukan mengesampingkan larangan. Policy ditetapkan melalui kode/config terkontrol dan versioned, bukan toggle bebas per kasir.

Klasifikasi GENERAL/TOBACCO/CIGAR/E_CIGARETTE; untuk tembakau biasa base unit bungkus, slop faktor sesuai isi, jangan sediakan unit batang sebagai unit jual; backend menolak unit yang dilarang walau request langsung. Untuk menghindari bypass label, mapping unit terkontrol menggunakan semantic unit/dimension dan kemasan legal yang disetujui saat setup; review oleh owner, bukan sekadar pencocokan teks 'batang'. Kemasan yang tidak diizinkan tidak dapat dibuka ke unit ilegal. Katalog jual menyembunyikan unit dilarang; quote dan checkout tetap menolak. Untuk produk terbatas, checkout membutuhkan `eligibility_confirmed=true` setelah petugas melakukan pengecekan yang diperlukan; jika tidak memenuhi syarat, ragu atau tidak dikonfirmasi → tolak. Simpan boolean dan policy_version, bukan DOB/ID atau data kehamilan. Penempatan/lokasi/usia tidak dapat dipastikan sepenuhnya oleh aplikasi; diperlukan SOP toko dan review hukum sebelum live. Tidak ada self-service, order publik atau override larangan. Rujukan: [JDIH BPK](https://peraturan.bpk.go.id/details/294077/pp-no-28-tahun-2024) dan [Kemenkes](https://kemkes.go.id/id/tekan-konsumsi-perokok-anak-dan-remaja). Peraturan daerah dan perubahan aturan wajib diperiksa sebelum deploy.

## BR-10 — Pembayaran

MVP lunas: sum(amount_rp) = sale_total. Satu cash entry maksimal; cash tendered >= applied, change = tendered - applied; QRIS/transfer dicatat manual dengan external_reference, tidak ada cash change. Mixed payment diperbolehkan; applied amount cash adalah net cash drawer increase. Tidak menyimpan nomor kartu, PIN atau OTP. Pembelian juga lunas, cash REGISTER memerlukan open shift dan dana cukup; cash EXTERNAL bukan pergerakan drawer. Pembayaran manual non-tunai tidak diberi label bank-verified. Jika pembayaran eksternal terjadi dan checkout gagal, operator menangani rekonsiliasi/refund melalui SOP; jangan charge lagi sebelum status diketahui. Tidak ada gateway authorization otomatis.

## BR-11 — Shift dan kas

Satu open shift per register dan per user; opening_cash >= 0. Checkout hanya shift OPEN milik actor, kecuali permission eksplisit operasi pembelian pada shift (baseline hanya shift sendiri). Close by shift owner, atau owner dengan permission emergency close dan audit reason. `expected_cash = opening_cash + sum(IN) - sum(OUT)`. `variance = actual - expected`; actual >= 0, reason mandatory jika variance != 0. Cash movement immutable. Pembelian dari drawer tidak boleh melebihi expected_cash; MVP tidak mendukung withdrawal/deposit terpisah, biaya operasional masuk F3. QRIS/transfer bukan drawer cash. Close tidak membuat transaksi koreksi otomatis. Tidak boleh reopen shift closed.

## BR-12 — Laporan dan tanggal

Business day menurut timezone toko (default Asia/Jakarta); simpan UTC, filter local date ke interval half-open UTC. Omzet MVP = sum posted sales total; HPP = sum sale_items.cogs; gross profit = omzet - HPP. Pembelian = sum posted purchases; bukan HPP penjualan. Jumlah transaksi = count posted sales. Stock value = current inventory value, tidak dijumlahkan dari selling_price. Ekspor CSV sesuai filter dan permission; escape formula injection untuk nilai teks. Kas drawer tidak sama dengan omzet atau laba. F3 memperhitungkan reversal/retur dan biaya. Laporan tidak boleh membocorkan biaya ke kasir.

## BR-13 — F3 rules (desain awal, belum kontrak MVP)

Retur referensi original posted item; cumulative qty tidak melebihi qty asli, refund cumulative tidak melebihi original net line amount. Alokasi refund dan HPP reversal berdasarkan cumulative original amount × returned qty / original qty dengan rounding, sisa tepat pada retur penuh. Barang layak jual masuk bucket fisik aktual yang diverifikasi; barang rusak tidak masuk sellable inventory dan perlu pencatatan loss terpisah. Purchase return menggunakan current carrying cost untuk stok keluar, nilai refund supplier sesuai dokumen asli; selisih dicatat terpisah, bukan mengedit nilai historis. Refund tidak melebihi batas pembayaran yang masih bisa dikembalikan dan membutuhkan otorisasi. Reversal dicatat pada tanggal posting reversal (laporan periode sebelumnya tidak berubah diam-diam). Credit: customer/supplier mandatory, outstanding = original - allocations - returns/credits, tidak negatif; pelunasan tidak mengubah omzet saat pelunasan. Stock count: snapshot version per produk, reject jika berubah sebelum post, apply delta adjustment dengan approval. Detail accounting, payment refunds, credit workflow dan tax rules memerlukan review sebelum F3 coding.

Retur penjualan, retur supplier, koreksi harga beli dan kas masuk/keluar sudah diimplementasikan (29-11-2026). Aturan yang berlaku, termasuk pembagian selisih koreksi harga dan pengecualian BR-11 (pemegang `sales.return`, `cash.record`, `purchasing.correct` boleh memakai shift terbuka milik siapa pun), ada di [rancangan](superpowers/specs/2026-11-29-corrections-design.md). Izin bawaan hanya OWNER; role `RETUR`, `KAS`, `KOREKSI` bisa diberikan.

## BR-14 — Authorization matrix (baseline)

| Permission | OWNER | ADMIN | CASHIER |
|---|---|---|---|
| catalog.read / inventory.read | Ya | Ya | Ya (tanpa biaya) |
| catalog.write / pricing.write | Ya | catalog.write saja (pricing grant terpisah) | Tidak |
| inventory.adjust / inventory.opening | Ya | Ya | Tidak |
| inventory.unpack | Ya | Ya | Ya |
| purchasing.post / purchasing.read | Ya | Ya | Tidak |
| cashier.open / cashier.close / sales.post / sales.read.own | Ya | Tidak | Ya |
| sales.read.all / reports.sales / reports.cost | Ya | Tidak secara default | Tidak |
| cashier.emergency_close / compliance.write / users.write / audit.read | Ya | Tidak | Tidak |

Role matrix adalah default seed, bukan hardcoded role checks. `reports.stock` untuk OWNER/ADMIN; `reports.cost` untuk OWNER; `reports.sales` untuk OWNER; `settings.read/write` dan `registers.write` untuk OWNER; `suppliers.read/write` untuk OWNER/ADMIN. Kasir dapat melihat struk sendiri; permission cost diperlukan untuk nilai modal di semua response. Login dan session self-service tidak memerlukan role tambahan.
