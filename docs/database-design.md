# Database Design — Sembako POS

Versi 0.1 | PostgreSQL | Draft schema contract, bukan migration executable

Lihat [PRD](PRD.md), [Architecture](architecture.md), [Business Rules](business-rules.md), [API](api-specification.md), [Checklist](task-checklist.md).

## 1. Konvensi

- PK UUID, generated server; FK RESTRICT untuk histori (tidak cascade delete transaksi). `timestamptz` UTC. `created_at` default now; `updated_at` dikelola saat update.
- Uang total/price/nilai persediaan: `bigint` IDR nonnegatif, tanpa float; delta uang signed. Kuantitas dan faktor: `numeric(20,6)`; operasi eksak, reject overflow/precision berlebih, faktor positif. Intermediate arithmetic NUMERIC/decimal exact. API decimal dan money sebagai string.
- Kolom NOT NULL kecuali `?`; PK/FK dan unique constraints eksplisit; status enum via CHECK atau lookup, bukan string bebas. Gunakan `version bigint` mulai 1 untuk mutable aggregates dan optimistic concurrency.
- Banyak usaha pada satu database (lihat "Pemisahan antar usaha"). `products` adalah SKU barang yang fungible; per unit bukan SKU produk baru.
- Struktur sebenarnya ada di `migrations/` (berkas bernomor, tidak diubah setelah dirilis). Tabel di bawah menjelaskan kolom inti dan tidak mengulang `business_id` serta `outlet_id`.

## 2. ERD inti

```mermaid
erDiagram
  CATEGORIES ||--o{ PRODUCTS : classifies
  BRANDS o|--o{ PRODUCTS : brands
  PRODUCTS ||--|{ PRODUCT_UNITS : supports
  UNITS ||--o{ PRODUCT_UNITS : defines
  PRODUCT_UNITS ||--o{ PRODUCT_BARCODES : identifies
  PRODUCT_UNITS ||--o{ PRODUCT_PRICE_HISTORY : prices
  PRODUCT_UNITS ||--o| PACKAGING_EDGES : parent
  PRODUCT_UNITS ||--o{ PACKAGING_EDGES : child
  PRODUCTS ||--|| INVENTORIES : balances
  INVENTORIES ||--o{ INVENTORY_BUCKETS : tracks
  PRODUCT_UNITS ||--o| INVENTORY_BUCKETS : physical_unit
  PRODUCTS ||--o{ STOCK_MOVEMENTS : records
  USERS ||--o{ CASHIER_SESSIONS : operates
  REGISTERS ||--o{ CASHIER_SESSIONS : hosts
  CASHIER_SESSIONS ||--o{ SALES : posts
  SALES ||--|{ SALE_ITEMS : contains
  PRODUCT_UNITS ||--o{ SALE_ITEMS : sold_as
  SALES ||--|{ SALE_PAYMENTS : paid_by
  SUPPLIERS ||--o{ PURCHASES : supplies
  PURCHASES ||--|{ PURCHASE_ITEMS : contains
  PRODUCT_UNITS ||--o{ PURCHASE_ITEMS : bought_as
  PURCHASES ||--|{ PURCHASE_PAYMENTS : paid_by
  CASHIER_SESSIONS ||--o{ CASH_MOVEMENTS : tracks
```

## 3. Master tables (F1)

Notasi: PK, FK, UQ; `?` nullable. Common timestamps/versions ditambahkan ke mutable master rows kecuali disebutkan.

| Tabel | Kolom inti dan constraint |
|---|---|
| businesses | id PK; code text UQ (6 karakter tanpa yang mirip); name; status CHECK ACTIVE/SUSPENDED |
| outlets | id PK; business_id FK; name; timezone; address; restricted_sales_eligible bool default false; policy_version; policy_reviewed_at?; version. Menggantikan `store_settings`. |
| categories | id PK; name text UQ; regulatory_class text CHECK GENERAL/TOBACCO/CIGAR/E_CIGARETTE; is_active bool; version |
| brands | id PK; name text UQ; is_active bool; version |
| units | id PK; name text; symbol text UQ; dimension text CHECK COUNT/MASS/VOLUME; is_active bool; version |
| products | id PK; sku text UQ; name text; category_id FK; brand_id FK?; base_unit_id FK units; inventory_mode CHECK POOL/PACKAGED; minimum_base_qty numeric >=0; is_active bool; version |
| product_units | id PK; product_id FK; unit_id FK; factor numeric >0; quantity_step numeric >0; selling_price_rp bigint? >=0; price_version bigint; is_sellable bool; restricted_packaging_code text? (policy-reviewed semantic code); is_purchasable bool; is_active bool; version; UQ(product_id,unit_id); UQ(product_id,id) |
| packaging_edges | parent_product_unit_id PK; product_id FK; child_product_unit_id; child_count bigint >1; composite FKs (product_id,parent/child) → product_units; parent != child |
| product_barcodes | id PK; product_unit_id FK; barcode text UQ; is_active bool |
| product_price_history | id PK; product_unit_id FK; price_version bigint; old_price_rp bigint?; new_price_rp bigint?; changed_by FK users; changed_at; reason text; UQ(product_unit_id,price_version) |
| suppliers | id PK; name text; phone text?; address text?; is_active bool; version |

Base product_unit ditemukan lewat `product_units.unit_id = products.base_unit_id` pada product_id yang sama; factor=1 dan hanya satu karena UQ. Tambahkan deferred constraint trigger untuk memastikan tepat satu base row saat commit create product dan mencegah penghapusan base row. Semua unit harus berdimensi sama dengan base; graph PACKAGED valid dan lengkap, factor(parent)=factor(child) × child_count, tanpa siklus dan berakhir di base. POOL tanpa edges. Cross-table constraints diuji pada service dengan product row lock; deferred triggers untuk graph/base disarankan sebagai defense-in-depth. PACKAGED semua step=1, factor integer. POOL step × factor harus representable dalam scale 6. `is_sellable` mensyaratkan harga non-null dan policy allowed; 0 harga tidak diizinkan pada MVP (CHECK kondisional). Harga awal memiliki history version 1; perubahan hanya melalui price endpoint.

Master yang pernah dipakai tidak dihapus. Base unit/mode/factor/step/edge tidak diubah setelah stock movement atau transaksi posted pertama; koreksi dengan SKU baru dan transfer/koreksi terotorisasi, bukan edit histori. Category/classification edit harus mengunci produk terkait dan menonaktifkan unit terlarang secara atomik. Inaktivasi unit dengan bucket positif ditolak hingga saldo dipindah melalui jalur yang sah.

## Pemisahan antar usaha

- Setiap tabel milik usaha punya `business_id` (default `app_business_id()`), `UNIQUE (business_id, id)` dan kebijakan RLS `business_isolation`. `businesses` punya kebijakan sendiri.
- Data milik cabang juga punya `outlet_id` (default `app_outlet_id()`).
- Foreign key antar tabel usaha menyertakan `business_id`; keunikan teks (SKU, username, barcode, nomor dokumen) berlaku per usaha.
- Saldo: `inventories` PK (product_id, outlet_id), `inventory_buckets` PK (product_unit_id, outlet_id). Barang harus di depan; urutan sebaliknya membuat pencarian membaca seluruh stok.
- Nomor dokumen dari `number_counters` per usaha lewat `next_number(kind)`; barisnya terkunci sampai commit, jadi diambil sesudah pekerjaan berat.
- Penjaga: tes `internal/platform/db` menolak tabel baru yang tidak mengikuti aturan ini.

## 4. Auth, terminal dan audit (F1/F2)

| Tabel | Kolom inti |
|---|---|
| users | id PK; username text UQ per usaha (normalized); email? UQ seluruh server (hanya pemilik utama, ditulis operator); display_name; password_hash; is_active; version |
| roles | id PK; code text UQ; name |
| permissions | id PK; code text UQ |
| user_roles | user_id FK; role_id FK; PK(user_id,role_id) |
| role_permissions | role_id FK; permission_id FK; PK(role_id,permission_id) |
| auth_sessions | id PK; user_id FK; token_hash bytea UQ; csrf_secret/hash; created_at; last_seen_at; expires_at; revoked_at? |
| registers | id PK; code UQ; name; is_active; version |
| cashier_sessions | id PK; register_id FK; user_id FK; status OPEN/CLOSED; opened_at; opening_cash_rp >=0; closed_at?; expected_cash_rp?; actual_cash_rp?; variance_rp? signed; close_note?; version |
| audit_logs | id PK; actor_id FK users?; action; entity_type; entity_id UUID?; request_id; before_data jsonb?; after_data jsonb?; reason?; created_at |
| idempotency_keys | actor_id FK users; operation text; key text; request_hash bytea; response_status int?; response_body jsonb?; resource_id UUID?; created_at; PK(actor_id,operation,key) |

Partial unique indexes: one OPEN shift per register; one OPEN shift per user. CLOSED membutuhkan close fields, `variance=actual-expected`. Idempotency response null hanya selama uncommitted claim, transaction final harus memiliki response; tidak menyimpan secret pada response. Session/auth records dipisah dari shift.

## 5. Inventory dan ledger (F1)

| Tabel | Kolom inti |
|---|---|
| inventories | product_id PK/FK products; base_qty numeric >=0; value_rp bigint >=0; version; updated_at; CHECK(base_qty<>0 OR value_rp=0) |
| inventory_buckets | product_id; product_unit_id PK; quantity bigint >=0; FK(product_id,product_unit_id) → product_units; FK product_id → inventories |
| stock_operations | id PK; type OPENING/ADJUSTMENT/UNPACK; status POSTED; actor_id FK; reason text; posted_at |
| stock_operation_items | id PK; operation_id FK; product_id FK; product_unit_id; quantity numeric >0; direction IN/OUT/UNPACK; factor_snapshot numeric; value_rp bigint?; child_unit_id UUID?; child_count_snapshot bigint?; composite FK unit/product |
| stock_movements | id PK; product_id FK; product_unit_id; source_type; source_id UUID; source_item_id UUID; movement_kind; base_delta numeric signed; bucket_delta bigint? signed; value_delta_rp bigint signed; qty_after numeric >=0; value_after_rp bigint >=0; created_at; sequence_no bigint; composite FK(product_id,product_unit_id) |

`stock_movements` immutable, ordered per product by `sequence_no` (UQ product_id,sequence_no), assigned under product/inventory lock. `source_type` + source_id + source_item_id polymorphic reference: source existence validated in same transaction (constraint triggers recommended) and indexed. Unique `(source_type,source_item_id,movement_kind,product_unit_id)` prevents duplicate effect; each unpack step is its own source item. Source_type SALE/PURCHASE/STOCK_OPERATION for F1/F2; extend for returns later. Normal receipts/issues write one movement per source line; unpack writes two movements (UNPACK_OUT and UNPACK_IN), both `base_delta=0`, `value_delta=0`, signed bucket deltas. POOL `bucket_delta=NULL`. PACKAGED opening/adjustments/receive/issue use physical unit bucket. Qty/value after is aggregate state after each movement; unpack pair atomic. Invariant ledger sums equal balance and value; bucket sum equals base_qty at commit. Deferred constraint trigger for bucket consistency if feasible; reconciliation query is mandatory regardless.

Opening stock: one operation per product (service guard under lock; check no movement yet). Adjust IN requires explicit acquisition value; OUT uses current average; no free edit of value or quantity. `stock_operations` and items are immutable after posting.

## 6. Sales, purchasing and cash (F2)

| Tabel | Kolom inti |
|---|---|
| sales | id PK; number text UQ; cashier_session_id FK; cashier_id FK; store_name_snapshot; store_address_snapshot; cashier_name_snapshot; status POSTED; total_rp bigint >0; cogs_rp bigint >=0; posted_at; policy_version bigint; eligibility_confirmed bool?; currency CHECK IDR |
| sale_items | id PK; sale_id FK; line_no int; product_id FK; product_unit_id; sku_snapshot; product_name_snapshot; unit_name_snapshot; factor_snapshot numeric; quantity numeric >0; base_qty numeric >0; unit_price_rp bigint >0; price_version bigint; line_total_rp bigint >=0; cogs_rp bigint >=0; UQ(sale_id,line_no); composite FK unit/product |
| sale_payments | id PK; sale_id FK; method CASH/QRIS/TRANSFER; amount_rp bigint >0; tendered_rp bigint?; change_rp bigint?; external_reference text?; verification MANUAL; recorded_at |
| purchases | id PK; number text UQ; supplier_id FK; supplier_name_snapshot; actor_id FK; cashier_session_id FK?; supplier_invoice text?; status POSTED; total_rp bigint >0; posted_at |
| purchase_items | id PK; purchase_id FK; line_no int; product_id FK; product_unit_id; sku/name/unit snapshots; quantity numeric >0; factor_snapshot; base_qty numeric >0; acquisition_cost_rp bigint >=0; UQ(purchase_id,line_no); composite FK unit/product |
| purchase_payments | id PK; purchase_id FK; method CASH/QRIS/TRANSFER; amount_rp bigint >0; cash_source REGISTER/EXTERNAL?; external_reference text?; recorded_at |
| cash_movements | id PK; cashier_session_id FK; direction IN/OUT; amount_rp bigint >0; source_type SALE_PAYMENT/PURCHASE_PAYMENT; source_id UUID; actor_id FK; created_at; UQ(source_type,source_id) |

Sales lines snapshot all financial and unit fields. Purchases acquisition_cost includes allocated procurement costs/discounts before submit; no automatic tax/freight allocation MVP. Payments sum equals document total (deferred check or transaction service); CASH sale `tendered=amount+change`, others tendered/change null. At most one CASH payment per sale; QRIS/transfer reference required; manual verification recorded. Cash purchase with REGISTER requires open shift and permission; EXTERNAL records separate cash outside drawer (not included in shift). Non-cash purchase cash_source null. No sales status DRAFT persisted; cart client-side; POSTED immutable. No update/delete route for posted transactions. Sale/purchase number generated via separate DB sequences, gaps allowed (not fiscal numbering). Cash movement uses amount applied, not tendered. Opening cash lives in shift header, not ledger.

## 7. Indexes and query patterns

| Index | Query |
|---|---|
| products(lower(name)), products(sku) UQ | exact/prefix search; optional pg_trgm GIN after measurement |
| product_units(product_id), product_barcodes(barcode) UQ | catalog/unit scan |
| products(category_id), products(brand_id) | filters |
| stock_movements(product_id,sequence_no) UQ | reconciliation and history |
| stock_movements(source_type,source_id) | traceability |
| sales(posted_at,id), sales(cashier_session_id,posted_at) | reports/shift |
| sale_items(sale_id), sale_items(product_id) | details/product analytics |
| purchases(posted_at,id), purchases(supplier_id,posted_at) | purchasing history |
| purchase_items(purchase_id), payments(parent FK) | details |
| cash_movements(cashier_session_id,created_at) | close shift |
| auth_sessions(token_hash) UQ, auth_sessions(expires_at) | session lookup/cleanup |
| audit_logs(entity_type,entity_id,created_at), audit_logs(created_at) | audit |

Index all other FK referencing columns when join/delete checks justify; avoid redundant indexes already covered by composite leading keys. Use stable keyset pagination `(posted_at,id)` for transactions. Search normalization and case-insensitive SKU uniqueness via normalized text or expression unique index. Barcode string preserves leading zeros; no numeric conversion.

## 8. Illustrative DDL (selected core constraints)

```sql
-- Excerpt: assumes products and units already created.
CREATE TABLE inventories (
  product_id uuid PRIMARY KEY REFERENCES products(id) ON DELETE RESTRICT,
  base_qty numeric(20,6) NOT NULL DEFAULT 0 CHECK (base_qty >= 0),
  value_rp bigint NOT NULL DEFAULT 0 CHECK (value_rp >= 0),
  version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (base_qty <> 0 OR value_rp = 0)
);
CREATE UNIQUE INDEX one_open_register
  ON cashier_sessions(register_id) WHERE status = 'OPEN';
CREATE UNIQUE INDEX one_open_cashier
  ON cashier_sessions(user_id) WHERE status = 'OPEN';
-- Lock examples within an already-started transaction:
SELECT id FROM products WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE;
SELECT product_id, base_qty, value_rp, version FROM inventories
  WHERE product_id = ANY($1::uuid[]) ORDER BY product_id FOR UPDATE;
```

This is a design excerpt, not a complete migration. Migration must create tables in dependency order, role grants, deferred checks and indexes; avoid silent coercion of excess decimal scale in API validation.

## 9. Worked fixture

Product COFFEE-A; base sachet factor 1; renceng factor 10; dus factor 100. Edges dus→10 renceng, renceng→10 sachet. Opening/receipt 5 dus at total Rp750.000 → base 500, value 750000, bucket dus=5, others=0. Checkout 1 dus, 2 renceng, 3 sachet with explicit unpack: open 1 dus (10 renceng), open 1 renceng (10 sachet). Final buckets dus=3, renceng=7, sachet=7 → 377 base. HPP Rp184.500; value remaining Rp565.500; sales Rp207.000; laba kotor Rp22.500. Price unit snapshot: 165000/18000/2000.

## Dokumen koreksi (ditambahkan 29-11-2026)

`cash_entries`, `sale_returns` (+ `_items`, `_payments`), `purchase_returns` (+ `_items`, `_payments`), `purchase_corrections` (+ `_items`). Semuanya append-only untuk role runtime. `stock_movements` dan `cash_movements` menerima source type baru; koreksi harga membuat mutasi bernilai tanpa jumlah. Sumber kebenaran: `migrations/main.sql`.

## 10. F3/F4 schema extension (not MVP migration)

| Extension | Tables / required design |
|---|---|
| Returns | sale_returns, sale_return_items, purchase_returns, purchase_return_items, refund_payments; FK original item; cumulative returned qty and amount constraints under locks; sale return physical bucket validated; immutable compensation |
| Stock opname | stock_counts, stock_count_items; expected qty/bucket snapshot/version, counted qty, approval; post adjustment only if versions unchanged |
| Credit | customers, receivables, payables, settlements, settlement_allocations; credit limits/due dates, status derived from outstanding; ledger of allocations |
| Expenses | expenses, expanded cash_movements source types; authorization and separate reporting |
| Discounts | line/order discount snapshots, deterministic allocation; return based on net line value |
| Batch/expiry | inventory_lots, lot_buckets, FEFO allocation, expiry/recall; migrate balances only after physical lot reconciliation |

Before F3 implementation, extend status/constraints and API contracts with migration and tests; do not retrofit by editing posted rows.

## 11. Migration and integrity tests

Versioned forward migrations, advisory migration lock, checksum validation; seed roles/permissions idempotently, test data only dev. Test clean DB and upgrade from prior release; compare historical rows and ledger totals; run repeat migration no-op. Backup before migration; incompatible schema requires restore/forward fix plan. Reconciliation compares inventory totals to ledger, PACKAGED bucket quantities to ledger bucket deltas and sum conversions, sales/purchase totals to items/payments, shift expected cash to movements. Negative balances, missing source refs, illegal UOM, historical mutation and duplicate keys must be rejected.
