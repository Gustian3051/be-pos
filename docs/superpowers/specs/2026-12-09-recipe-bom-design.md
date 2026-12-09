# Design: Fitur Resep & Produksi (Recipe / BOM)

**Tanggal:** 2026-12-09  
**Status:** Menunggu persetujuan pemilik

---

## Intent & Latar Belakang

Sistem POS perlu mendukung bisnis cafe/restoran di samping toko retail.
Kebutuhan utama yang membedakan F&B dari retail adalah **produk racikan**:
"Kopi Susu Gula Aren" terbuat dari beberapa bahan baku yang stoknya harus
ikut berkurang ketika produk terjual.

Bahan baku diperlakukan sebagai **produk biasa di katalog** sehingga bisa
dibeli dari supplier melalui modul pembelian yang sudah ada.

---

## Goals

- Produk dapat memiliki resep: daftar bahan (product_unit) beserta
  kuantitasnya per satu porsi/unit terjual.
- Dua mode produksi untuk produk racikan:
  - **Made-to-Order (MTO)**: bahan dikurangi langsung saat checkout.
  - **Batch**: bahan dikonversi menjadi stok produk jadi melalui transaksi
    "Produksi"; saat dijual stok produk jadi yang berkurang (seperti retail).
- Checkout **memblokir** transaksi jika stok salah satu bahan MTO tidak cukup.
- Produk POOL/PACKAGED yang sudah ada tidak terpengaruh sama sekali.

## Non-Goals

- Sub-resep (bahan yang sendirinya adalah produk MTO) — ditunda.
- Resep berbeda per ukuran — rilis 1: satu resep per produk, kuantitas
  bahan **proporsional** terhadap factor unit yang dijual.
- Item "tetap per sajian" (gelas, tutup) yang tidak ikut skala — ditunda.
- Modifier/add-on (extra shot, less sugar) — bukan rilis ini.
- Riwayat/versi resep — tidak untuk rilis pertama.
- Approval/draft flow pada produksi — langsung posting (seperti pembelian).
- **Retur produk RECIPE dilarang di rilis 1.** Backend menolak retur
  jika item mengandung produk RECIPE; kasir melihat pesan penjelasan.
- Yield, susut, limbah batch — dicatat lewat stock opname yang sudah ada.

## Anti-Goals

- Jangan ubah perilaku checkout untuk produk POOL/PACKAGED.
- Stok produk MTO sendiri tidak dilacak (tidak ada row `inventories`
  untuk mode RECIPE).

---

## Constraints

- `inventory_mode` saat ini: `CHECK (inventory_mode IN ('POOL','PACKAGED'))`.
  Harus diperluas ke `('POOL','PACKAGED','RECIPE')`.
- `source_type` di `stock_movements` perlu tambah `'PRODUCTION'`
  ke CHECK constraint — wajib ada di migration baru.
- Semua mutasi stok tetap melalui `package inventory` (satu jalur,
  BR-04/BR-05).
- Multi-tenant: ikuti pola tabel existing — `business_id`, RLS policy,
  `GRANT` ke `pos_app`, indeks dimulai dengan `outlet_id`.
- Produk RECIPE ditolak di modul: pembelian, stock opname, koreksi stok,
  dan retur penjualan.

---

## Pendekatan yang Dipertimbangkan

| | A — MTO saja | B — Batch saja | **C — Hybrid (dipilih)** |
|---|---|---|---|
| Kompleksitas | Rendah | Sedang | Tinggi |
| Cocok untuk cafe | ✅ | ⚠️ | ✅ |
| Cocok untuk masakan batch | ❌ | ✅ | ✅ |
| Modul Produksi | Tidak | Ya | Ya |

**Alasan memilih C:** Klien membutuhkan keduanya — minuman dibuat
per-pesanan (MTO) dan masakan seperti ayam goreng dimasak dalam batch.

---

## Desain

### 1. `inventory_mode` Baru: `'RECIPE'`

Produk MTO menggunakan `inventory_mode = 'RECIPE'`.  
Produk Batch tetap `inventory_mode = 'POOL'` karena mereka memiliki stok
sendiri — resep hanya dipakai oleh modul Produksi.

Perubahan `inventory_mode` setelah ada `stock_movements` atau baris
`inventories` **dilarang** (validasi di backend).

---

### 2. Skema Database Baru

#### `product_recipe_lines`
Mendefinisikan bahan untuk satu produk (berlaku MTO maupun Batch).

```sql
CREATE TABLE product_recipe_lines (
    id                         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id                 uuid        NOT NULL REFERENCES products(id),
    ingredient_product_unit_id uuid        NOT NULL REFERENCES product_units(id),
    -- kuantitas dalam satuan ingredient_product_unit_id per 1 satuan dasar produk
    qty_per_base_unit          numeric(18,6) NOT NULL CHECK (qty_per_base_unit > 0),
    UNIQUE (product_id, ingredient_product_unit_id)
);
CREATE INDEX product_recipe_lines_product_idx ON product_recipe_lines (product_id);
```

`qty_per_base_unit` = jumlah bahan (dalam satuan `ingredient_product_unit_id`)
per **1 satuan dasar** produk racikan. Jika unit yang dijual ber-factor > 1,
kuantitas bahan dikalikan factor secara otomatis saat checkout/produksi.

Validasi resep:
- Bahan tidak boleh produk itu sendiri.
- Bahan tidak boleh bertipe `RECIPE` (tidak ada sub-resep).
- Bahan tidak boleh `is_active = false`.
- Bahan tidak boleh `inventory_mode = 'PACKAGED'` (rilis 1: hindari
  kompleksitas unpack otomatis).
- Kuantitas > 0.

---

#### `production_orders`
Transaksi batch: mengonversi bahan menjadi stok produk jadi.  
Langsung posting (tidak ada draft), gunakan `Idempotency-Key` seperti
pola `postSale`.

```sql
CREATE TABLE production_orders (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    outlet_id       uuid        NOT NULL REFERENCES outlets(id),
    business_id     uuid        NOT NULL REFERENCES businesses(id),
    product_id      uuid        NOT NULL REFERENCES products(id),
    product_unit_id uuid        NOT NULL REFERENCES product_units(id),
    quantity        numeric(18,6) NOT NULL CHECK (quantity > 0),
    -- cost snapshot: total value bahan yang dikonsumsi
    cogs_rp         bigint      NOT NULL DEFAULT 0,
    notes           text,
    produced_at     timestamptz NOT NULL,
    created_by      uuid        NOT NULL REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX production_orders_outlet_idx ON production_orders (outlet_id, produced_at DESC);
```

---

#### `production_order_items`
Snapshot bahan yang dikonsumsi saat produksi dikonfirmasi.

```sql
CREATE TABLE production_order_items (
    id                         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    production_order_id        uuid        NOT NULL REFERENCES production_orders(id),
    ingredient_product_unit_id uuid        NOT NULL REFERENCES product_units(id),
    qty                        numeric(18,6) NOT NULL,
    cost_rp                    bigint      NOT NULL  -- snapshot cost bahan saat produksi
);
CREATE INDEX production_order_items_order_idx ON production_order_items (production_order_id);
```

---

### 3. Perubahan di Checkout (`sales/checkout.go`)

Urutan operasi untuk cart yang mengandung produk RECIPE:

1. **Ekspansi resep** sebelum `Lock`: ubah setiap item RECIPE menjadi
   daftar `IssueLine` per bahan (dengan `SourceItemID` = ID sale_item asal).
   Produk non-RECIPE tetap menjadi `IssueLine` seperti sekarang.
2. **Gabungkan** semua product_id bahan ke daftar `Lock`, **urut by ID**
   (mencegah deadlock).
3. **Skip** asersi `ExpectedInventoryVersion` untuk produk RECIPE
   (tidak ada baris `inventories` untuk mode ini).
4. `State.Issue` pada bahan menolak lewat `insufficient()` → error 422
   dengan pesan yang menyebut nama bahan yang kurang dan stok tersedia.
5. Produk POOL/PACKAGED: perilaku tidak berubah sama sekali.
6. `cogs_rp` untuk sale_item produk RECIPE = jumlah cost bahan yang
   diterbitkan (dihitung dari `State.Issue` tiap bahan).

---

### 4. Modul Baru: `internal/production/`

**Alur konfirmasi produksi (satu langkah, langsung posting):**

1. Validasi: produk harus `inventory_mode = 'POOL'` dan punya
   `product_recipe_lines`.
2. Hitung kebutuhan bahan: `quantity × qty_per_base_unit` (dikonversi ke
   satuan dasar bahan via factor).
3. Periksa stok bahan di outlet → blokir jika tidak cukup.
4. Dalam satu transaksi DB (urutan penting untuk cost):
   a. `Issue` tiap bahan → `stock_movements` dengan
      `source_type='PRODUCTION'`, `movement_kind='PRODUCTION_CONSUME'`.
   b. Hitung `total_cost` = jumlah `ValueDelta` bahan yang diterbitkan.
   c. `Receive` produk jadi dengan `cost = total_cost` →
      `movement_kind='PRODUCTION_OUTPUT'`.
   d. Simpan `production_order_items` sebagai snapshot (qty + cost per bahan).
   e. Simpan `production_orders.cogs_rp = total_cost`.

**Endpoint** (mengikuti pola route yang ada, bukan `/outlets/:id/...`):

```
POST /production-orders          — posting produksi (dengan Idempotency-Key)
GET  /production-orders          — list (filter by outlet dari session)
GET  /production-orders/:id      — detail
```

---

### 5. Perubahan di `internal/catalog/`

- `recipe.go` baru: CRUD `product_recipe_lines`.
- Validasi hapus produk: tolak jika masih jadi bahan di resep lain.
- Validasi nonaktifkan produk: peringatkan jika masih jadi bahan aktif.
- Tolak perubahan `inventory_mode` jika sudah ada movement/inventories.

**Endpoint:**
```
GET  /products/:id/recipe   — baca resep
PUT  /products/:id/recipe   — simpan/ganti seluruh resep
```

---

### 6. Perubahan Frontend

| Halaman | Perubahan |
|---|---|
| `/produk/[id]` | Tambah tab "Resep" jika mode=RECIPE atau mode=POOL+punya resep |
| `/produk/baru` | Pilihan mode tambah `RECIPE` |
| `/kasir` | Error 422 bahan kurang tampil dengan nama bahan + stok tersedia; kolom stok disembunyikan untuk produk RECIPE |
| `/produksi` (baru) | List + form produksi batch |

---

### 7. Permission Baru

| Permission | Pemegang |
|---|---|
| `production.read` | Manajer, staf dapur |
| `production.post` | Manajer, staf dapur |

---

## Keputusan Builder

| Topik | Keputusan |
|---|---|
| Resep per-unit | Per-produk; kuantitas proporsional terhadap factor |
| Sub-resep | Ditolak di validasi backend dengan pesan jelas |
| Draft produksi | Tidak ada; langsung posting + Idempotency-Key |
| Bahan PACKAGED | Ditolak di validasi resep (rilis 1) |
| `qty_per_base_unit` | Dalam satuan `ingredient_product_unit_id`, bukan base unit produk |
| Kasir stok RECIPE | Sembunyikan angka stok (tampilkan "—") untuk produk RECIPE |
| Yield/susut batch | Dicatat lewat stock opname yang sudah ada |
| `actual_qty` | Dihapus dari `production_order_items`; simpan `qty` aktual = planned |
| Retur RECIPE | Diblokir di backend; kasir melihat pesan penjelasan |
| Multi-tenant | Ikuti pola existing: `business_id`, RLS, GRANT ke `pos_app` |
| source_type produksi | `'PRODUCTION'` — wajib ditambah ke CHECK constraint migration |
