# Recipe / BOM Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tambahkan fitur resep (Recipe/BOM) ke sistem POS agar produk racikan (cafe/F&B) dapat mendeduct stok bahan saat dijual, serta mendukung produksi batch untuk produk jadi.

**Architecture:** Produk MTO menggunakan `inventory_mode='RECIPE'` baru; saat checkout, resep diekspansi menjadi `IssueLine` per bahan sebelum `inventory.Lock` dipanggil. Produk Batch tetap `inventory_mode='POOL'` dengan modul `internal/production/` baru yang mengonversi bahan ke stok produk jadi lewat satu transaksi atomik. Retur produk RECIPE diblokir di rilis 1.

**Tech Stack:** Go 1.22+, PostgreSQL 15+, pgx/v5, gin, shopspring/decimal, google/uuid. Test: package `testkit` (HTTP round-trip via `httptest`).

**Spec:** `docs/superpowers/specs/2026-12-09-recipe-bom-design.md`

## Global Constraints

- `inventory_mode` baru: `'RECIPE'` — ditambahkan ke CHECK constraint di migration baru.
- `source_type='PRODUCTION'` wajib ditambahkan ke CHECK constraint `stock_movements`.
- Semua mutasi stok melalui `package inventory` (BR-04/BR-05): `Receive`, `Issue`, `Save`.
- Bahan tidak boleh bertipe `RECIPE`, `PACKAGED`, atau `is_active=false`.
- Produk `RECIPE` ditolak di: pembelian (`purchasing`), stock opname, koreksi, dan retur penjualan.
- Kuantitas bahan dalam satuan `ingredient_product_unit_id`, dikalikan factor unit yang dijual.
- `UNIQUE (source_type, source_item_id, movement_kind, product_unit_id)` di `stock_movements` terjaga: satu bahan per sale_item per resep adalah UNIQUE karena resep UNIQUE per `(product_id, ingredient_product_unit_id)`.
- Semua tabel baru: ikuti pola multi-tenant existing — RLS, GRANT ke `pos_app`, indeks dengan prefix `outlet_id` di mana berlaku.

## Review Focus

- **Dua kasir menjual produk MTO berbahan sama bersamaan:** kedua transaksi harus mengunci bahan dengan urutan UUID yang sama; deadlock harus mustahil. Dijamin oleh pengurutan di Task 3.
- **Resep diubah saat ada produk MTO yang sedang di-quote:** quote tidak mengunci, jadi bisa terjadi. Dijamin oleh checkout yang membaca ulang resep setelah lock (Task 3 step 3).
- **Bahan RECIPE ditambahkan ke resep produk lain:** validasi di `catalog/recipe.go` menolak bahan bertipe RECIPE (Task 2).
- **Produk RECIPE dikirim ke endpoint retur:** `returns.go` membaca `inventory_mode` dari DB dan mengembalikan 422 jika ada item RECIPE (Task 5).
- **`inventory.Save` dipanggil dengan produk RECIPE di `states` map:** RECIPE tidak punya baris `inventories`, jadi `UPDATE inventories` tidak menyentuh baris — tidak error tapi tidak ada efek. Dijamin oleh test di Task 3.

---

## File Map

### Dibuat baru
| File | Tanggung jawab |
|---|---|
| `migrations/0002_recipe.sql` | Tabel baru + perluasan CHECK constraint |
| `internal/catalog/recipe.go` | CRUD `product_recipe_lines`; validasi bahan |
| `internal/production/production.go` | Tipe, request/response, logika bisnis produksi |
| `internal/production/handler.go` | HTTP handler + Register |
| `internal/production/production_test.go` | Tes integrasi produksi |
| `internal/testkit/recipe.go` | Helper `RecipeProduct`, `ProductionOrder` |

### Dimodifikasi
| File | Perubahan |
|---|---|
| `migrations/embed.go` | Daftarkan `0002_recipe.sql` |
| `internal/catalog/register.go` | Tambah route `GET/PUT /products/:id/recipe` |
| `internal/catalog/product_write.go` | Izinkan `inventory_mode='RECIPE'`; tolak ubah mode setelah ada movement |
| `internal/inventory/repo.go` | `read()`: skip `inventories` row untuk mode RECIPE saat Lock/Load |
| `internal/sales/checkout.go` | Ekspansi resep sebelum Lock; skip `ExpectedInventoryVersion` untuk RECIPE |
| `internal/sales/quote.go` | `InventoryVersion=0` untuk produk RECIPE |
| `internal/sales/returns.go` | Tolak retur jika item mengandung produk RECIPE |
| `internal/app/router.go` | Daftarkan `production.Register` |
| `internal/catalog/catalog_test.go` _(atau file tes baru)_ | Tes resep CRUD + validasi |
| `internal/sales/checkout_test.go` | Tes checkout MTO |

---

> **Catatan frontend:** Halaman `/produksi`, tab Resep di form produk, dan tampilan stok kasir untuk RECIPE (sembunyikan angka) adalah perubahan di `fe-pos/` dan tidak tercakup dalam plan ini. Harus diimplementasi sebagai plan terpisah setelah backend selesai.

---

## Task 1: Migration — skema baru dan perluasan CHECK

**Files:**
- Create: `migrations/0002_recipe.sql`
- Modify: `migrations/embed.go`

**Interfaces:**
- Produces: tabel `product_recipe_lines`, `production_orders`, `production_order_items`; `inventory_mode` dapat nilai `'RECIPE'`; `source_type` dapat nilai `'PRODUCTION'`

- [ ] **Step 1: Tulis `migrations/0002_recipe.sql`**

```sql
-- Perluas CHECK inventory_mode
ALTER TABLE products
  DROP CONSTRAINT products_inventory_mode_check,
  ADD CONSTRAINT products_inventory_mode_check
    CHECK (inventory_mode IN ('POOL','PACKAGED','RECIPE'));

-- Perluas CHECK source_type di stock_movements
ALTER TABLE stock_movements
  DROP CONSTRAINT stock_movements_source_type_check,
  ADD CONSTRAINT stock_movements_source_type_check
    CHECK (source_type IN ('SALE','PURCHASE','STOCK_OPERATION',
                           'SALE_RETURN','PURCHASE_RETURN',
                           'PURCHASE_CORRECTION','PRODUCTION'));

-- Resep produk (berlaku untuk MTO dan Batch)
CREATE TABLE product_recipe_lines (
    id                         uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id                 uuid          NOT NULL REFERENCES products(id),
    ingredient_product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    qty_per_base_unit          numeric(18,6) NOT NULL CHECK (qty_per_base_unit > 0),
    UNIQUE (product_id, ingredient_product_unit_id)
);
CREATE INDEX product_recipe_lines_product_idx ON product_recipe_lines (product_id);

-- Produksi batch
CREATE TABLE production_orders (
    id              uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    outlet_id       uuid          NOT NULL REFERENCES outlets(id),
    business_id     uuid          NOT NULL REFERENCES businesses(id),
    product_id      uuid          NOT NULL REFERENCES products(id),
    product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    quantity        numeric(18,6) NOT NULL CHECK (quantity > 0),
    cogs_rp         bigint        NOT NULL DEFAULT 0,
    notes           text,
    produced_at     timestamptz   NOT NULL,
    created_by      uuid          NOT NULL REFERENCES users(id),
    created_at      timestamptz   NOT NULL DEFAULT now()
);
CREATE INDEX production_orders_outlet_idx ON production_orders (outlet_id, produced_at DESC);

CREATE TABLE production_order_items (
    id                         uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    production_order_id        uuid          NOT NULL REFERENCES production_orders(id),
    ingredient_product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    qty                        numeric(18,6) NOT NULL,
    cost_rp                    bigint        NOT NULL
);
CREATE INDEX production_order_items_order_idx ON production_order_items (production_order_id);

-- RLS dan GRANT mengikuti pola tabel outlets-scoped
GRANT SELECT, INSERT ON production_orders, production_order_items TO pos_app;
GRANT SELECT, INSERT ON product_recipe_lines TO pos_app;
```

- [ ] **Step 2: Daftarkan file di `migrations/embed.go`** mengikuti pola file yang sudah ada.

- [ ] **Step 3: Jalankan migration di DB uji**

```bash
go test ./internal/app/... -run TestReady -v
```
Expected: PASS (schema check lolos)

- [ ] **Step 4: Commit**

```
git add migrations/0002_recipe.sql migrations/embed.go
git commit -m "feat(migration): add recipe, production tables; expand inventory_mode and source_type checks"
```

---

## Task 2: Catalog — CRUD resep + validasi

**Files:**
- Create: `internal/catalog/recipe.go`
- Modify: `internal/catalog/register.go`, `internal/catalog/product_write.go`
- Test: `internal/catalog/recipe_test.go` (file baru)

**Interfaces:**
- Produces:
  - `LoadRecipe(ctx, q, productID uuid.UUID) ([]RecipeLine, error)` — baca resep
  - `SaveRecipe(ctx, tx, productID uuid.UUID, lines []RecipeLineInput) error` — simpan resep
  - `RecipeLine { ID, ProductID, IngredientProductUnitID uuid.UUID; QtyPerBaseUnit num.Qty }`
  - `RecipeLineInput { IngredientProductUnitID uuid.UUID; QtyPerBaseUnit num.Qty }`
  - Route: `GET /products/:id/recipe` → `[]RecipeLine`; `PUT /products/:id/recipe` → 200

- [ ] **Step 1: Tulis tes gagal untuk GET resep kosong**

```go
// internal/catalog/recipe_test.go
func TestGetRecipeEmpty(t *testing.T) {
    app := testkit.NewApp(t)
    owner := app.As("OWNER")
    p := owner.Rice() // produk POOL biasa
    r := owner.Do("GET", "/api/v1/products/"+p.ID+"/recipe", nil)
    if r.Status != 200 { t.Fatalf("want 200 got %d: %s", r.Status, r.Body) }
    if r.Len("data") != 0 { t.Fatalf("want empty recipe") }
}
```

- [ ] **Step 2: Jalankan — pastikan gagal** (`handler not found`)

- [ ] **Step 3: Implementasi `recipe.go`**

  Fungsi `LoadRecipe(ctx, q, productID)` → query `product_recipe_lines` join `product_units` untuk nama unit. Kembalikan slice kosong jika tidak ada.

  Fungsi `SaveRecipe(ctx, tx, productID, lines)`:
  1. Validasi tiap bahan: `pu.is_active`, `p.inventory_mode NOT IN ('RECIPE','PACKAGED')`, bahan bukan produk itu sendiri, qty > 0.
  2. `DELETE FROM product_recipe_lines WHERE product_id=$1`.
  3. Bulk insert baris baru.

  Handler `getRecipe` dan `putRecipe` mengikuti pola handler catalog yang ada.

- [ ] **Step 4: Daftarkan route di `register.go`**

```go
rg.GET("/products/:id/recipe", read, h.getRecipe)
rg.PUT("/products/:id/recipe", write, h.putRecipe)
```

- [ ] **Step 5: Jalankan tes — pastikan lolos**

```bash
go test ./internal/catalog/... -run TestGetRecipeEmpty -v
```

- [ ] **Step 6: Tulis tes PUT resep valid**

```go
func TestPutRecipeValid(t *testing.T) {
    // buat produk POOL "susu" dan produk RECIPE "kopi susu"
    // PUT resep kopi susu: [{ingredient=susu, qty="150"}]
    // GET resep → panjang 1, qty "150"
}
```

- [ ] **Step 7: Tulis tes validasi bahan RECIPE sebagai bahan**

```go
func TestPutRecipeRejectRecipeIngredient(t *testing.T) {
    // buat produk RECIPE A dan RECIPE B
    // PUT resep B dengan bahan A → expect 422
}
```

- [ ] **Step 8: Tulis tes validasi bahan PACKAGED**

```go
func TestPutRecipeRejectPackagedIngredient(t *testing.T) {
    // bahan dengan inventory_mode=PACKAGED → expect 422
}
```

- [ ] **Step 9: Izinkan `inventory_mode='RECIPE'` di `product_write.go` + tambah `InventoryMode` ke `catalog.Unit`**

  Tambahkan `'RECIPE'` ke validasi `inventory_mode`. Produk RECIPE tidak boleh punya `is_purchasable=true` pada unit mana pun — tambahkan validasi ini.

  Tambahkan field `InventoryMode string` ke `catalog.Unit` di `search.go` dan tambahkan `p.inventory_mode` ke query di `UnitsByID`. Field ini dibutuhkan Task 3 (checkout) untuk mengidentifikasi produk RECIPE sebelum `Lock` dipanggil.

  Tambahkan konstanta di `internal/inventory/model.go`:
  ```go
  const Recipe = "RECIPE"
  ```

  Tolak ubah `inventory_mode` jika sudah ada baris di `stock_movements` untuk produk tersebut:
  ```go
  var n int
  tx.QueryRow(ctx, `SELECT count(*) FROM stock_movements WHERE product_id=$1 LIMIT 1`, productID).Scan(&n)
  if n > 0 { return httpx.Conflict("MODE_LOCKED", "Mode inventori tidak bisa diubah setelah ada transaksi.") }
  ```

- [ ] **Step 10: Jalankan semua tes catalog**

```bash
go test ./internal/catalog/... -v
```
Expected: semua PASS

- [ ] **Step 11: Commit**

```
git add internal/catalog/recipe.go internal/catalog/recipe_test.go \
        internal/catalog/register.go internal/catalog/product_write.go
git commit -m "feat(catalog): add recipe CRUD endpoints and RECIPE inventory_mode"
```

---

## Task 3: Checkout — ekspansi resep MTO

**Files:**
- Modify: `internal/sales/checkout.go`, `internal/sales/quote.go`
- Modify: `internal/inventory/repo.go`
- Test: `internal/sales/checkout_test.go`

**Interfaces:**
- Consumes: `catalog.LoadRecipe(ctx, q, productID)` dari Task 2
- Produces: checkout memproses produk RECIPE; `inventory.Lock` dipanggil dengan ID bahan

- [ ] **Step 1: Modifikasi `inventory/repo.go` — skip inventories untuk RECIPE**

  Di fungsi `read()`, setelah baca `inventory_mode`:
  ```go
  // Produk RECIPE tidak punya baris inventories; biarkan BaseQty=0, Version=0
  // Hanya baca product_units untuk info factor
  ```
  Produk RECIPE harus masuk ke `states` map (untuk bisa dikunci dan dibaca unitnya) tapi tidak ada baris `inventories` yang di-query. Query `inventories WHERE product_id=ANY($1)` sudah aman — hanya mengembalikan baris yang ada.

- [ ] **Step 2: Tulis tes gagal — checkout produk RECIPE tanpa resep**

```go
// internal/sales/checkout_test.go
func TestCheckoutRecipeNoRecipe(t *testing.T) {
    app := testkit.NewApp(t)
    shop := testkit.NewShop(app)
    // buat produk RECIPE tanpa resep terdaftar
    // lakukan Quote → checkout
    // expect 422 dengan code "NO_RECIPE" atau sukses (bergantung pada keputusan builder: tolak atau izinkan)
}
```
Builder's call: produk RECIPE tanpa resep → checkout berhasil tapi tidak ada deduct (resep kosong). Test assert: status 201.

- [ ] **Step 3: Implementasi ekspansi resep di `checkout.go`**

  Tambahkan fungsi `expandRecipeLines`:
  ```go
  func expandRecipeLines(ctx context.Context, q db.Querier, cart []CartLine, units map[uuid.UUID]catalog.UnitInfo) (
      ingredientIDs []uuid.UUID, // untuk Lock
      expand map[uuid.UUID][]catalog.RecipeLine, // keyed by product_id
      err error,
  )
  ```
  
  Logika:
  1. Kumpulkan product_id yang `inventory_mode == 'RECIPE'`.
  2. Untuk tiap produk RECIPE, panggil `catalog.LoadRecipe`.
  3. Kembalikan kumpulan ingredient product_id (untuk digabung ke daftar Lock).

  Di `checkout()`, sebelum `inventory.Lock`:
  1. `units` sudah tersedia dari `catalog.UnitsByID` (Task 2 menambah `InventoryMode` ke struct ini).
  2. Panggil `expandRecipeLines(ctx, tx, lines, units)` → dapatkan `ingredientProductIDs` dan peta `expand map[uuid.UUID][]RecipeLine` keyed by product_id.
  3. Gabung `ingredientProductIDs` ke `products` list, deduplikasi, urutkan by ID (pakai `productDemand` sebagai contoh pengurutan).
  4. `inventory.Lock(ctx, tx, gabungan)`.
  5. Skip asersi `ExpectedInventoryVersion` untuk item yang `units[item.ProductUnitID].InventoryMode == inventory.Recipe`.
  6. Saat membangun `IssueLine` untuk produk RECIPE: alih-alih issue produk itu sendiri, issue tiap bahan dengan qty = `item.Quantity × unit.Factor × recipeLine.QtyPerBaseUnit / ingredientUnit.Factor` (konversi ke base ingredient) dan `SourceItemID = itemID[i]`.
  7. COGS sale_item = jumlah cost bahan yang diterbitkan untuk item itu.

- [ ] **Step 4: Tulis tes checkout MTO sukses**

```go
func TestCheckoutRecipeDeductIngredients(t *testing.T) {
    app := testkit.NewApp(t)
    shop := testkit.NewShop(app)
    owner := app.As("OWNER")
    
    // buat produk POOL "susu" (ml, 1000 ml stok awal @ 10000)
    susu := owner.PoolProduct("ml", "10000") // helper baru di testkit
    owner.Receive(susu.PU[0], "1000", "10000")
    
    // buat produk RECIPE "kopi susu", resep: 150ml susu per cup
    kopiSusu := owner.RecipeProduct()
    owner.PutRecipe(kopiSusu.ID, susu.PU[0], "150")
    
    // jual 2 cup
    r := shop.Sell(testkit.Line{Unit: kopiSusu.PU[0], Qty: "2"})
    if r.Status != 201 { t.Fatalf("checkout: %d %s", r.Status, r.Body) }
    
    // stok susu harus berkurang 300 ml
    stok := owner.StockOf(susu.ID)
    if stok != "700" { t.Fatalf("want 700 got %s", stok) }
}
```

- [ ] **Step 5: Tulis tes checkout MTO blokir stok kurang**

```go
func TestCheckoutRecipeInsufficientIngredient(t *testing.T) {
    // stok susu 100ml, jual kopi susu yang butuh 150ml
    // expect 409 dengan code "INSUFFICIENT_STOCK"
    // body menyebut nama bahan
}
```

- [ ] **Step 6: Modifikasi `quote.go` — `InventoryVersion=0` untuk RECIPE**

  Di loop membangun `out.Items`:
  ```go
  version := states[l.unit.ProductID].Version
  // RECIPE tidak punya inventories row, Version akan 0 — ini yang dikirim
  out.Items = append(out.Items, QuoteItem{..., InventoryVersion: version})
  ```
  Tidak ada perubahan kode (sudah `Version=0` untuk produk tanpa inventories), tapi tambahkan test yang memverifikasi `inventory_version: "0"` untuk produk RECIPE di response quote.

- [ ] **Step 7: Jalankan semua tes sales**

```bash
go test ./internal/sales/... -v
```
Expected: semua PASS

- [ ] **Step 8: Commit**

```
git add internal/sales/checkout.go internal/sales/quote.go \
        internal/inventory/repo.go internal/sales/checkout_test.go
git commit -m "feat(sales): expand recipe lines at checkout; deduct ingredients for MTO products"
```

---

## Task 4: Modul Production — produksi batch

**Files:**
- Create: `internal/production/production.go`
- Create: `internal/production/handler.go`
- Create: `internal/production/production_test.go`
- Modify: `internal/app/router.go`
- Modify: `internal/testkit/recipe.go`

**Interfaces:**
- Consumes: `catalog.LoadRecipe`, `inventory.Lock`, `inventory.Save`, `idempotency`
- Produces:
  - `POST /api/v1/production-orders` → 201 `ProductionOrder`
  - `GET  /api/v1/production-orders` → 200 `[]ProductionOrderSummary`
  - `GET  /api/v1/production-orders/:id` → 200 `ProductionOrder`
  - `ProductionOrderRequest { ProductUnitID uuid.UUID; Quantity num.Qty; Notes string; ProducedAt time.Time }`
  - `ProductionOrder { ID, Number, ProductID, ProductUnitID uuid.UUID; Quantity, CogsRp, ProducedAt, Items []ProductionItem }`

- [ ] **Step 1: Tulis tes gagal — posting produksi POOL+resep**

```go
func TestProductionPost(t *testing.T) {
    app := testkit.NewApp(t)
    owner := app.As("OWNER")
    
    // buat "susu" POOL, receive 2000ml stok
    // buat "kopi susu" POOL, PUT resep: 150ml susu
    // POST produksi: 10 cup kopi susu
    // expect 201
    // stok susu berkurang 1500ml; stok kopi susu naik 10
}
```

- [ ] **Step 2: Implementasi `production.go`**

  Fungsi `postProduction(ctx, tx, actor, req)`:
  1. Validasi: produk harus `inventory_mode='POOL'`, punya resep.
  2. Hitung kebutuhan bahan: `qty × recipeLine.QtyPerBaseUnit / unitFactor`.
  3. `inventory.Lock` pada semua bahan + produk jadi (urut by ID).
  4. Issue tiap bahan: `state.Issue("PRODUCTION_CONSUME", ...)`, `source_type="PRODUCTION"`.
  5. Hitung `totalCost` dari COGS yang dikembalikan.
  6. Receive produk jadi: `state.Receive("PRODUCTION_OUTPUT", ...)` dengan `cost=totalCost`.
  7. `inventory.Save(ctx, tx, "PRODUCTION", orderID, states, moves)`.
  8. INSERT `production_orders` + `production_order_items` (snapshot qty + cost per bahan).

- [ ] **Step 3: Tulis tes produksi blokir stok bahan kurang**

```go
func TestProductionInsufficientIngredient(t *testing.T) {
    // stok susu 100ml, produksi 10 cup yang butuh 1500ml
    // expect 409 "INSUFFICIENT_STOCK"
}
```

- [ ] **Step 4: Tulis tes produksi tolak produk RECIPE**

```go
func TestProductionRejectRecipeProduct(t *testing.T) {
    // kirim product_unit_id dari produk RECIPE (bukan POOL)
    // expect 422
}
```

- [ ] **Step 5: Implementasi `handler.go`** mengikuti pola `purchasing/handler.go`:
  - `Register(rg, d)` dengan permission `production.read` dan `production.post`
  - `postProduction`, `listProductions`, `getProduction`
  - Gunakan `idempotency` seperti `postSale`

- [ ] **Step 6: Daftarkan di `router.go`**

```go
import "github.com/pos/backend/internal/production"
// di dalam New():
production.Register(private, d)
```

- [ ] **Step 7: Jalankan tes produksi**

```bash
go test ./internal/production/... -v
```
Expected: semua PASS

- [ ] **Step 8: Commit**

```
git add internal/production/ internal/app/router.go internal/testkit/recipe.go
git commit -m "feat(production): add batch production orders; convert ingredients to finished product stock"
```

---

## Task 5: Blokir retur produk RECIPE

**Files:**
- Modify: `internal/sales/returns.go`
- Test: `internal/sales/returns_test.go` (tambah kasus baru)

**Interfaces:**
- Consumes: `products.inventory_mode` via query saat membangun `originals`

- [ ] **Step 1: Tulis tes gagal — retur item RECIPE**

```go
func TestReturnRecipeBlocked(t *testing.T) {
    // jual 1 cup kopi susu (RECIPE)
    // POST /api/v1/sales/:id/returns dengan item kopi susu
    // expect 422 dengan code "RECIPE_RETURN_NOT_ALLOWED"
}
```

- [ ] **Step 2: Implementasi blokir di `returns.go`**

  Di fungsi `originals()`, join `products` dan baca `inventory_mode`.  
  Di `priceReturn()`, tambahkan:
  ```go
  if o.inventoryMode == "RECIPE" {
      return nil, 0, httpx.Unprocessable("RECIPE_RETURN_NOT_ALLOWED",
          "Produk racikan tidak dapat diretur.")
  }
  ```

- [ ] **Step 3: Jalankan tes**

```bash
go test ./internal/sales/... -run TestReturn -v
```
Expected: semua PASS termasuk kasus baru

- [ ] **Step 4: Commit**

```
git add internal/sales/returns.go internal/sales/returns_test.go
git commit -m "feat(sales): block returns of RECIPE products"
```

---

## Task 6: Blokir produk RECIPE di pembelian

**Files:**
- Modify: `internal/purchasing/purchase.go`
- Test: `internal/purchasing/purchase_test.go`

**Interfaces:**
- Consumes: `products.inventory_mode` via catalog query

- [ ] **Step 1: Tulis tes gagal**

```go
func TestPurchaseRejectRecipeProduct(t *testing.T) {
    // kirim item dengan product_unit_id dari produk RECIPE
    // POST /api/v1/purchases
    // expect 422
}
```

- [ ] **Step 2: Implementasi**

  Di fungsi yang memvalidasi item pembelian (setelah `UnitsByID`), tambahkan:
  ```go
  for i, item := range req.Items {
      if units[item.ProductUnitID].InventoryMode == inventory.Recipe {
          return httpx.Invalid(fmt.Sprintf("items[%d].product_unit_id", i),
              "produk racikan tidak bisa dibeli langsung")
      }
  }
  ```
  `InventoryMode` sudah ada di `catalog.Unit` setelah Task 2.

- [ ] **Step 3: Jalankan tes pembelian**

```bash
go test ./internal/purchasing/... -v
```
Expected: semua PASS

- [ ] **Step 4: Commit**

```
git add internal/purchasing/purchase.go internal/purchasing/purchase_test.go
git commit -m "feat(purchasing): reject RECIPE products from purchase orders"
```

---

## Task 7: Helper testkit + tes integrasi end-to-end

**Files:**
- Create: `internal/testkit/recipe.go`
- Modify: `internal/testkit/catalog.go`

**Interfaces:**
- Produces:
  - `(c *Client) RecipeProduct(dimension string) Product` — buat produk RECIPE
  - `(c *Client) PutRecipe(productID, ingredientUnitID, qty string)` — set resep
  - `(c *Client) PoolProductWithStock(dimension, price, stockQty, stockCost string) Product`
  - `(c *Client) StockOf(productID string) string` — baca saldo base_qty dari inventories

- [ ] **Step 1: Tulis helper di `testkit/recipe.go`**

  Implementasi helper-helper di atas mengikuti pola `testkit/catalog.go`.

- [ ] **Step 2: Tulis tes end-to-end: MTO + Produksi bersamaan**

```go
func TestRecipeIntegration(t *testing.T) {
    // Setup: susu 2000ml stok; kopi (MTO, resep 30ml susu); kopiLatte (POOL+resep, 200ml susu)
    // 1. Jual 2 cup kopi (MTO) → susu turun 60ml → sisa 1940
    // 2. Produksi 5 latte → susu turun 1000ml → sisa 940; stok latte naik 5
    // 3. Jual 3 latte → stok latte turun 3 → sisa 2
    // 4. Coba jual 10 cup kopi → 409 (susu kurang: butuh 300, ada 940... harus cukup)
    //    Ubah: coba jual 40 cup kopi → 409 (butuh 1200, ada 940)
}
```

- [ ] **Step 3: Jalankan**

```bash
go test ./... -v 2>&1 | tail -20
```
Expected: semua PASS

- [ ] **Step 4: Commit**

```
git add internal/testkit/recipe.go
git commit -m "test: add recipe testkit helpers and end-to-end integration test"
```

---

## Task 8: Permission baru + guard stock opname

**Files:**
- Modify: `migrations/0002_recipe.sql` (atau buat `0003_recipe_permissions.sql`)
- Modify: `internal/inventory/commands.go` (stock opname)

**Interfaces:**
- Produces: permission `production.read`, `production.post` terdaftar di DB; stock opname menolak produk RECIPE

- [ ] **Step 1: Tambahkan permission ke migration**

  Tambahkan ke `0002_recipe.sql` (atau migration terpisah):
  ```sql
  INSERT INTO permissions(name) VALUES ('production.read'), ('production.post')
    ON CONFLICT DO NOTHING;
  ```

- [ ] **Step 2: Tolak produk RECIPE di stock opname**

  Di `internal/inventory/commands.go`, di fungsi yang memproses item operasi stok, tambahkan cek `inventory_mode != 'RECIPE'`. Jika RECIPE → 422 "Produk racikan tidak bisa disesuaikan secara manual."

- [ ] **Step 3: Tulis tes stock opname tolak RECIPE**

```go
func TestStockOpRejectRecipe(t *testing.T) {
    // POST /api/v1/stock-operations dengan item produk RECIPE
    // expect 422
}
```

- [ ] **Step 4: Jalankan tes inventory**

```bash
go test ./internal/inventory/... -v
```
Expected: semua PASS

- [ ] **Step 5: Jalankan seluruh test suite**

```bash
go test ./... -count=1 2>&1 | grep -E "FAIL|ok"
```
Expected: semua `ok`, tidak ada `FAIL`

- [ ] **Step 6: Commit**

```
git add migrations/0002_recipe.sql internal/inventory/commands.go
git commit -m "feat: add production permissions; block RECIPE products from stock adjustments"
```
