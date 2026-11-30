# Impor Produk dan Stok Awal Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Barang, satuan, harga, barcode dan stok awal masuk dari satu file Excel, semua atau tidak sama sekali.

**Architecture:** Paket `internal/importer`: baca `.xlsx` → susun rencana (fungsi murni atas data yang sudah ada) → terapkan dalam satu transaksi lewat fungsi katalog dan stok awal yang sama dengan layar. Memeriksa dan menyimpan memakai jalur yang sama.

**Tech Stack:** Go 1.26, `github.com/xuri/excelize/v2`, Gin, pgx; Next.js 16.

**Spec:** [2026-11-29-product-import-design.md](../specs/2026-11-29-product-import-design.md) — aturan kolom, angka, satuan, batas dan pesan ada di sana.

## Global Constraints

- Tanpa commit, tanpa perubahan skema. Satu dependensi baru: `excelize`.
- File ≤ 1 MB, ≤ 2.000 baris isi. Semua atau tidak sama sekali.
- Izin: `catalog.write` + `pricing.write`; `inventory.opening` bila ada stok.
- Teks Indonesia. Tes: `TEST_DATABASE_URL='postgres://pos_owner:pos_owner@127.0.0.1:5434/pos?sslmode=disable'`.

## Review Focus

1. Barcode bernilai angka di Excel (nol di depan, notasi ilmiah, > 15 digit) (Task 2).
2. Angka `1.125` di sel angka vs sel teks (Task 2).
3. Satu kesalahan di baris akhir: tidak ada satu pun yang tersimpan, termasuk satuan dan kategori baru (Task 3).
4. File yang sama diunggah dua kali atau bersamaan: stok awal tidak ganda (Task 3).
5. File besar (2.000 baris) selesai di bawah batas waktu server dan layar (Task 3).

---

### Task 1: Fungsi pembuatan produk dan stok awal bisa dipakai ulang

**Files:** Modify `internal/catalog/{product_write.go,barcode.go}`, `internal/inventory/commands.go`.

**Interfaces — Produces:**
- `catalog.CreateTx(ctx, tx, d httpx.Deps, actor auth.Actor, in CreateProductRequest) (uuid.UUID, error)` (SKU dan nama sudah divalidasi; tanpa audit).
- `catalog.NormalizeBarcode(raw string) (string, error)`.
- `inventory.PostOpening(ctx, tx, d httpx.Deps, actor, in OpeningRequest) (Operation, error)` tanpa batas 100 baris.

- [ ] Pindahkan badan handler ke fungsi-fungsi itu tanpa mengubah perilaku. `go test ./internal/catalog/ ./internal/inventory/` tetap ok (tes yang ada adalah jaringnya).

### Task 2: Membaca file dan menyusun rencana

**Files:** Create `internal/importer/{sheet.go,numbers.go,plan.go,plan_test.go,template.go}`.

**Interfaces — Produces:**
- `Read(data []byte) (rows []Row, err error)`; `Row{Line int; Cells map[string]Cell}`, `Cell{Text string; Number bool}`.
- `Build(rows []Row, have Existing) Plan`; `Plan{Products []Product; NewUnits []NewUnit; NewCategories, NewBrands []string; StockRows int; StockValue num.Money; Errors, Warnings []Issue}`; `Issue{Row int; Column, Message string}`.
- `Template() ([]byte, error)`; lembar `Barang`, `Contoh`, `Petunjuk`; kolom sku dan barcode berformat teks.

- [ ] Tes `Build` atas `.xlsx` yang dibuat di tes: contoh kopi tiga satuan (faktor 1/10/100, kemasan, stok 20/10/4 dengan modal), beras curah kg+karung isi 25 (stok karung `2,5`, kelipatan 0,001, dimensi MASS), `1.125` sel angka = 1,125 dan teks `1.125` = 1125, barcode angka → peringatan, angka 16 digit → kesalahan, nol di depan pada teks tetap, SKU/barcode kembar dan sudah ada, kata terlarang, kategori terbatas dan nonaktif, satuan baru dua dimensi, nama satuan ambigu, kolom tak dikenal, baris pertama berisi `isi`, `dari satuan` tak dikenal atau berputar, stok tanpa modal, baris SKU tidak berurutan, harga di bawah modal → peringatan, > 2.000 baris, bukan xlsx. Template yang dibuat lolos `Read` dengan nol baris. Jalankan, gagal.
- [ ] Implementasi sampai `go test ./internal/importer/` ok.

### Task 3: Endpoint dan penyimpanan

**Files:** Create `internal/importer/{apply.go,handler.go,handler_test.go}`; Modify `internal/app/{router.go,security_test.go}`.

**Interfaces — Produces:**
- `GET /products/import/template` → xlsx. `POST /products/import/check` (multipart `file`) → 200 `Report`. `POST /products/import` → 201 `Report`; ada kesalahan → 422 `IMPORT_INVALID` dengan detail.
- `Report{products, units int; new_units[{name,dimension}]; new_categories[]; new_brands[]; stock_rows int; stock_value_rp; error_count int; errors[≤200]; warnings[≤200]}`.

- [ ] Tes: periksa tidak menulis apa pun; simpan membuat produk, harga + riwayat, barcode, stok, ledger, audit; rekonsiliasi kosong; satu kesalahan → 422 dan jumlah units/categories/products tetap; kirim ulang → 422 SKU sudah ada, stok tetap; dua bersamaan → tepat satu 201; CASHIER 403; ADMIN tanpa pricing 403; ADMIN+PRICING 201; tanpa file 422; > 1 MB ditolak; 2.000 produk selesai < 20 detik. Jalankan, gagal.
- [ ] Implementasi; `go test ./...`; `sh scripts/swagger.sh`.

### Task 4: Layar impor

**Files:** Create `fe-pos/src/features/catalog/import/{ImportProducts.tsx,import.test.tsx}`, `src/app/(app)/produk/impor/page.tsx`; Modify `src/lib/api/client.ts` (FormData), `src/app/(app)/produk/page.tsx`.

- [ ] Tes: `api()` mengirim FormData tanpa `Content-Type` JSON; tombol Impor nonaktif sebelum diperiksa atau bila ada kesalahan; kesalahan tampil dengan nomor baris; ganti file menghapus pratinjau; jawaban hilang → pesan "periksa daftar produk"; tautan impor hanya dengan izin. Gagal → implementasi → `npm run check` ok.

### Task 5: E2E, dokumentasi, review

- [ ] E2E dengan fixture `.xlsx`: unduh template, unggah, pratinjau, impor, barang muncul di kasir/persediaan; axe; 390 px.
- [ ] `go vet ./... && go test ./...`, `npm run check`, `npm run test:e2e`; README, API spec, checklist, audit A6; review independen; bangun ulang `api`.
