# API Specification — Sembako POS

Versi 0.1 | REST JSON | Base path `/api/v1` | Draft contract untuk implementasi OpenAPI 3.1

Rujukan: [PRD](PRD.md) · [Architecture](architecture.md) · [Database](database-design.md) · [Business Rules](business-rules.md) · [Checklist](task-checklist.md).

## 1. Konvensi kontrak

- Same-origin HTTPS, cookie session opaque; unsafe requests membutuhkan `X-CSRF-Token` kecuali login (Origin check). `GET /auth/me` mengembalikan CSRF token untuk session aktif. Login response juga mengembalikannya; jangan log token.
- JSON `Content-Type: application/json`. UUID sebagai string; timestamps RFC3339 UTC; tanggal laporan `YYYY-MM-DD` zona toko. Money IDR integer string (`"207000"`), quantity/factor decimal string (`"0.25"`), versi integer string untuk precision. Tidak ada float/exponent. ID dalam contoh berupa alias untuk keterbacaan; request sungguhan wajib UUID.
- Response success single: `{"data":{...}}`; list: `{"data":[...],"meta":{"next_cursor":null,"limit":25}}`. Cursor opaque, bound to filter/order; default limit 25, max 100. Transaction order descending posted_at/id. Master lists ascending normalized name/id.
- Header `X-Request-Id` pada response; `Idempotency-Key` wajib untuk posting sale/purchase, opening/adjust/unpack, open/close shift. Key 16–128 karakter ASCII aman (UUID disarankan), scope actor+operation, fingerprint path+canonical body. Replay committed response status/body; body berbeda → 409. Untuk mutation master gunakan `If-Match: "<version>"` (428 jika tidak ada, 412 mismatch); response ETag pada detail/master update. Master create tidak memakai If-Match.
- Unknown fields ditolak pada mutation; server memvalidasi panjang, jumlah, decimal scale, IDs, permission dan referensi. Maks 100 line per posting (target performa PRD 30 line). Server tidak menerima nilai COGS, total authoritative, actor_id, posted_at atau status dari client. Expected total hanya assertion.
- Financial fields disensor/dihilangkan untuk pengguna tanpa permission cost. Status error konsisten dan tidak memuat stack traces.

### Error envelope

```json
{
  "error": {
    "code": "PRICE_CHANGED",
    "message": "Harga produk berubah. Perbarui keranjang.",
    "details": [{"field":"items[0].expected_price_version","reason":"stale"}],
    "request_id": "req-example"
  }
}
```

| HTTP | Code umum | Makna |
|---|---|---|
| 400 | INVALID_JSON, INVALID_CURSOR | Format salah |
| 401 | UNAUTHENTICATED, INVALID_CREDENTIALS | Session tidak valid |
| 403 | FORBIDDEN, CSRF_INVALID | Permission/CSRF |
| 404 | NOT_FOUND | Resource tidak tersedia/terlihat |
| 409 | PRICE_CHANGED, INVENTORY_CHANGED, INSUFFICIENT_STOCK, PACKAGE_UNAVAILABLE, SHIFT_CLOSED, SHIFT_ALREADY_OPEN, IDEMPOTENCY_CONFLICT, DUPLICATE_SKU, DUPLICATE_BARCODE, UNIT_IMMUTABLE, INSUFFICIENT_DRAWER_CASH | Konflik state |
| 412 | VERSION_MISMATCH | Optimistic update stale |
| 422 | VALIDATION_ERROR, UNIT_NOT_SELLABLE, UNIT_NOT_PURCHASABLE, PAYMENT_MISMATCH, RESTRICTED_SALE, INVALID_UNPACK_PLAN | Domain rule gagal |
| 428 | PRECONDITION_REQUIRED | If-Match tidak ada |
| 429 | RATE_LIMITED | Limit request |
| 503 | TEMPORARILY_UNAVAILABLE | Retry aman dengan key sama |

## 2. Endpoint inventory MVP

Semua path berikut relatif terhadap `/api/v1`. `R` berarti read; `W` write. Permission sesuai BR-14; permission granular diperiksa server. Create/post umumnya 201; update/read 200; logout 204. Endpoint khusus state mengikuti response yang disebutkan.

| Method | Path | Permission / akses | Deskripsi |
|---|---|---|---|
| POST | /auth/login | Public (rate-limited) | Login dan cookie |
| GET | /auth/me | Authenticated | User, permissions, CSRF |
| POST | /auth/logout | Authenticated | Revoke session |
| POST | /auth/change-password | Authenticated (dibatasi per pengguna) | `current_password`, `new_password`; 204; sesi lain dicabut; password lama salah = 422 |
| GET, POST | /users | users.write | List/create |
| PATCH | /users/{id} | users.write | Update role, active, display name |
| POST | /users/{id}/reset-password | users.write | Set password baru, revoke sessions |
| GET | /roles | users.write | Role/permission seed |
| GET, PATCH | /settings/store | settings.read/write | Profil toko, timezone |
| GET, PATCH | /settings/compliance | compliance.write | Review eligibility, bukan override aturan |
| GET, POST | /registers | cashier.open / registers.write untuk read; registers.write untuk create | Terminal |
| PATCH | /registers/{id} | registers.write | Update terminal; tidak nonaktif saat shift open |
| GET, POST | /categories | catalog.read/write | List/create |
| PATCH | /categories/{id} | catalog.write + compliance.write bila klasifikasi berubah | Update |
| GET, POST | /brands | catalog.read/write | List/create |
| PATCH | /brands/{id} | catalog.write | Update |
| GET, POST | /units | catalog.read/write | Master unit |
| PATCH | /units/{id} | catalog.write | Update metadata, dimension immutable jika dipakai |
| GET, POST | /products | catalog.read/write | Search/list dan create aggregate |
| GET, PATCH | /products/{id} | catalog.read/write | Detail/update metadata |
| PUT | /products/{id}/unit-configuration | catalog.write (+ compliance.write untuk mapping restricted) | Replace konfigurasi sebelum ada histori; setelah itu hanya flags/non-struktural yang sah |
| PATCH | /products/{id}/units/{unitId}/price | pricing.write | Set harga, histori |
| GET | /products/{id}/units/{unitId}/price-history | pricing.write | Histori harga |
| POST | /products/{id}/units/{unitId}/barcodes | catalog.write | Tambah barcode |
| PATCH | /barcodes/{id} | catalog.write | Activate/deactivate |
| GET | /products/lookup?barcode=... | catalog.read | Resolve barcode → unit |
| GET | /inventory | inventory.read | Balances, low_stock filter, buckets |
| GET | /inventory/{productId} | inventory.read | Detail, version, physical availability |
| GET | /inventory/{productId}/movements | inventory.read | Mutasi; cost redacted |
| POST | /inventory/openings | inventory.opening | Opening stock |
| POST | /inventory/adjustments | inventory.adjust | Adjustment |
| POST | /inventory/unpacks | inventory.unpack | Standalone unpack |
| GET, POST | /suppliers | suppliers.read/write | Master supplier |
| PATCH | /suppliers/{id} | suppliers.write | Update |
| GET, POST | /purchases | purchasing.read/post | History dan post |
| GET | /purchases/{id} | purchasing.read | Detail; biaya sesuai reports.cost atau purchasing permission |
| POST | /cashier/sessions | cashier.open | Open shift |
| GET | /cashier/sessions/current | cashier.open | Own open shift / data:null |
| GET | /cashier/sessions/{id} | own / cashier.emergency_close | Detail, expected cash |
| POST | /cashier/sessions/{id}/close | cashier.close / cashier.emergency_close | Close |
| POST | /sales/quote | sales.post | Quote read-only; 200 |
| POST | /sales | sales.post | Checkout |
| GET | /sales | sales.read.own/all | History scoped |
| GET | /sales/{id} | sales.read.own/all | Detail scoped |
| GET | /sales/{id}/receipt | sales.read.own/all | Immutable receipt data |
| GET | /reports/sales | reports.sales | Omzet, count, payment summary |
| GET | /reports/profit | reports.cost | Omzet, HPP, gross profit |
| GET | /reports/stock | reports.stock | Current stock, low stock; value with cost permission |
| GET | /reports/shifts | cashier.emergency_close | Shift reconciliation |
| GET | /audit-logs | audit.read | Paginated audit metadata |
| GET | /products/import/template | catalog.write | Template Excel |
| POST | /products/import/check | catalog.write + pricing.write | multipart `file`; laporan tanpa menulis |
| POST | /products/import | catalog.write + pricing.write (+ inventory.opening bila ada stok) | 201 laporan; 422 `IMPORT_INVALID`; 409 `IMPORT_CHANGED`; tanpa Idempotency-Key karena SKU yang sudah ada ditolak |
| GET | /cashier/sessions/open | sales.return / cash.record / purchasing.correct | Shift terbuka (tanpa angka kas) untuk memilih laci |
| GET | /cash-entries?cashier_session_id= | cash.record, pemilik shift, atau emergency_close | Kas manual satu shift |
| POST | /cash-entries | cash.record | `cashier_session_id, kind (EXPENSE, BANK_DEPOSIT, OWNER_DRAW, CAPITAL_IN), amount_rp, note` |
| POST | /cash-entries/{id}/reverse | cash.record | `note`; sekali, selama shift terbuka |
| POST | /sales/{id}/returns/preview, /returns | sales.return | `reason, items[sale_item_id, quantity, condition], expected_total_rp, cashier_session_id, payments` |
| POST | /purchases/{id}/returns/preview, /returns | purchasing.correct | `reason, items[purchase_item_id, quantity], expected_refund_rp, cashier_session_id, payments` |
| POST | /purchases/{id}/corrections/preview, /corrections | purchasing.correct | `reason, items[purchase_item_id, new_cost_rp, expected_cost_rp], settlement (REGISTER, EXTERNAL), cashier_session_id` |

`/health/live` dan `/health/ready` di luar `/api/v1`; minimal response, bukan endpoint data publik. Rute static `/products/lookup` diprioritaskan sebelum `/{id}`. `GET /products?search=kopi&category_id=...&sellable=true&cursor=...&limit=25`; sellable view menyembunyikan unit terlarang dan harga modal. Filter inventory `low_stock=true`. Reports `?from=2026-11-01&to=2026-11-30&format=json|csv` (tanggal akhir inklusif, server ubah ke half-open UTC; max range 366 hari untuk MVP). Current stock report tidak menerima filter tanggal historis. CSV `text/csv` UTF-8, formula injection protection, permission sama.

## 3. Auth dan master data payload

Login: `POST /auth/login` body `{"code":"ABC234","username":"cashier01","password":"<password>"}` (karyawan; kode tidak membedakan huruf besar) atau `{"email":"...","password":"..."}` (pemilik utama) → 200 cookie + `data:{user:{id,username,display_name},permissions:[...],csrf_token,timezone,business:{code,name},outlet:{id,name}}`. Kode, username, password atau status usaha yang salah menjawab 401 yang sama. Dibatasi 10/menit per alamat+akun dan 300/menit per alamat (429). Semua endpoint lain hanya melihat data usaha pada sesi; ID milik usaha lain dijawab seperti ID yang tidak ada. `GET /auth/me` format sama. User create: username, display_name, password, role_ids; patch: display_name, role_ids, is_active; reset: new_password. Jangan pernah mengembalikan password/hash. Logout revoke session dan clear cookie.

Riwayat: `GET /sales` dan `GET /purchases` menerima `search` (sebagian nomor; pembelian juga nomor faktur; maks 50, `%` dan `_` literal) serta `from`/`to` (`YYYY-MM-DD`, zona toko, inklusif, boleh salah satu).

Master category: `name, regulatory_class, is_active`; brand: `name,is_active`; unit: `name,symbol,dimension,is_active`; supplier: `name,phone?,address?,is_active`; register: `code,name,is_active`. PATCH mengirim subset field mutable. Store: `name,address,timezone`; compliance: `restricted_sales_eligible,reason` (reviewed_at dan policy_version server). Revisi lokasi/address menonaktifkan eligibility sampai review ulang. Tidak ada endpoint untuk override larangan unit.

### Create product aggregate

`POST /products`

```json
{
  "sku":"COFFEE-A",
  "name":"Kopi Sachet A",
  "category_id":"cat-id",
  "brand_id":null,
  "base_unit_id":"sachet-unit-id",
  "inventory_mode":"PACKAGED",
  "minimum_base_qty":"50",
  "is_active":true,
  "units":[
    {"unit_id":"sachet-unit-id","factor":"1","quantity_step":"1","selling_price_rp":"2000","is_sellable":true,"is_purchasable":true,"is_active":true,"barcodes":["0012345678901"]},
    {"unit_id":"renceng-unit-id","factor":"10","quantity_step":"1","selling_price_rp":"18000","is_sellable":true,"is_purchasable":true,"is_active":true,"barcodes":[]},
    {"unit_id":"dus-unit-id","factor":"100","quantity_step":"1","selling_price_rp":"165000","is_sellable":true,"is_purchasable":true,"is_active":true,"barcodes":[]}
  ],
  "packaging_edges":[
    {"parent_unit_id":"dus-unit-id","child_unit_id":"renceng-unit-id","child_count":"10"},
    {"parent_unit_id":"renceng-unit-id","child_unit_id":"sachet-unit-id","child_count":"10"}
  ]
}
```

201 returns aggregate `id,sku,name,category_id,brand_id,base_unit_id,inventory_mode,minimum_base_qty,is_active,version,units[],packaging_edges[]`. Each unit has `id` (product_unit_id), `unit_id`, `symbol`, `factor`, `quantity_step`, `selling_price_rp`, `price_version`, flags, barcode records. Edges in response use product_unit IDs. Create inventory row zero in same transaction. For restricted products, each unit also requires policy-reviewed `restricted_packaging_code` from a server-defined allowlist; only actor with compliance.write may set it. Restricted unit mapping must be validated by compliance module. `PUT unit-configuration` accepts base_unit_id, inventory_mode, units and edges; uses master IDs to resolve units, preserves existing IDs; no price updates for existing units here (omit selling_price_rp or supply unchanged); post-history only permitted flag changes, new units require separate reviewed migration/design if graph changes. Barcode patch: is_active. Price patch body `{"selling_price_rp":"18500","reason":"Penyesuaian harga"}`; If-Match product_unit version; return updated unit/ETag. Product patch supports sku/name/category/brand/minimum/is_active; sku immutable after history (snapshot retained). Unit read for kasir omits purchase and cost metadata where unnecessary.

## 4. Inventory commands

`GET /inventory/{productId}` sample response data:

```json
{
  "product_id":"coffee-id",
  "base_qty":"500",
  "base_unit":"sachet",
  "inventory_mode":"PACKAGED",
  "version":"2",
  "low_stock":false,
  "buckets":[{"product_unit_id":"dus-id","quantity":"5"},{"product_unit_id":"renceng-id","quantity":"0"},{"product_unit_id":"sachet-id","quantity":"0"}]
}
```

Add `value_rp` and `average_cost_per_base` (decimal display only, max 6 decimals) with cost permission. POOL buckets empty. No `available_dus` from floor(base_qty/factor); availability is physical buckets plus valid opening of ancestors. Movements list data: id, source_type/id/item_id, kind, product_unit_id, base_delta, bucket_delta, qty_after, sequence_no, created_at; value fields only authorized.

| Command | Request fields (besides idempotency key) |
|---|---|
| openings | reason; items[]: product_unit_id, quantity, acquisition_cost_rp, expected_inventory_version |
| adjustments | reason; items[]: product_unit_id, direction IN/OUT, quantity, acquisition_cost_rp (IN only), expected_inventory_version |
| unpacks | reason, confirmed:true; steps[]: parent_product_unit_id, parent_quantity, child_product_unit_id, expected_inventory_version |

All post commands return 201 with `id,type,status,posted_at,affected_inventory_versions[]`; inventory version increments once per affected product per operation. Repeated product lines must have same expected version; adjustments cannot mix IN and OUT for same product in a single command MVP. Unpack sequence steps ordered by request and applied sequentially; server validates edges and physical balances. Opening may have multiple buckets of same product in one operation if no previous movements. No set absolute qty endpoint.

## 5. Purchases

`POST /purchases` with Idempotency-Key.

```json
{
  "supplier_id":"supplier-id",
  "supplier_invoice":"INV-001",
  "items":[{"product_unit_id":"dus-id","quantity":"5","acquisition_cost_rp":"750000","expected_inventory_version":"1"}],
  "payments":[{"method":"TRANSFER","amount_rp":"750000","external_reference":"manual-transfer-ref"}],
  "cashier_session_id":null
}
```

Payment method CASH has `cash_source: REGISTER|EXTERNAL`; for REGISTER include open cashier_session_id owned by actor (permission cashier.open plus purchasing.post); non-cash external_reference required. Return data id, number, status POSTED, supplier snapshot, items with base_qty and cost, payments, total_rp, posted_at, affected_inventory_versions. Read purchase summary may omit financial data if only inventory read; purchasing permissions explicitly allow procurement costs, not sales COGS. No draft/post separate receipt in MVP.

## 6. Shift

`POST /cashier/sessions` body `{"register_id":"register-id","opening_cash_rp":"200000"}`. 201 data id, register_id,user_id,status OPEN,opening_cash_rp,opened_at,version. Close: `POST /cashier/sessions/{id}/close` body `{"actual_cash_rp":"407000","close_note":""}`. Idempotency key required both. Server computes expected and variance; nonzero requires note, emergency close always requires reason in close_note. 200 data id,status CLOSED,opening/expected/actual/variance cash, opened_at,closed_at. No reopening.

## 7. Quote and checkout

Quote is read-only, no idempotency key. `POST /sales/quote`:

```json
{
  "cashier_session_id":"shift-id",
  "items":[
    {"product_unit_id":"sachet-id","quantity":"3"},
    {"product_unit_id":"renceng-id","quantity":"2"},
    {"product_unit_id":"dus-id","quantity":"1"}
  ]
}
```

Response 200 (after purchase 5 dus):

```json
{
  "data":{
    "items":[
      {"product_unit_id":"sachet-id","quantity":"3","factor":"1","base_qty":"3","unit_price_rp":"2000","price_version":"1","line_total_rp":"6000","inventory_version":"2"},
      {"product_unit_id":"renceng-id","quantity":"2","factor":"10","base_qty":"20","unit_price_rp":"18000","price_version":"1","line_total_rp":"36000","inventory_version":"2"},
      {"product_unit_id":"dus-id","quantity":"1","factor":"100","base_qty":"100","unit_price_rp":"165000","price_version":"1","line_total_rp":"165000","inventory_version":"2"}
    ],
    "unpack_plan":[
      {"parent_product_unit_id":"dus-id","parent_quantity":"1","child_product_unit_id":"renceng-id"},
      {"parent_product_unit_id":"renceng-id","parent_quantity":"1","child_product_unit_id":"sachet-id"}
    ],
    "total_rp":"207000",
    "requires_eligibility_confirmation":false,
    "policy_version":"1"
  }
}
```

Optional manual `unpack_plan` input on quote replaces suggested plan; validate feasibility and no unnecessary opening for checkout. Quote checks open shift and unit restrictions; customer eligibility confirmation occurs at checkout. No HPP fields for cashier. Quote fails for physical package unavailable or stock insufficient; no partial checkout.

`POST /sales`, header `Idempotency-Key: 7d19bcbe-c52e-46c9-9a4a-741384bdc623`:

```json
{
  "cashier_session_id":"shift-id",
  "items":[
    {"product_unit_id":"sachet-id","quantity":"3","expected_unit_price_rp":"2000","expected_price_version":"1","expected_inventory_version":"2"},
    {"product_unit_id":"renceng-id","quantity":"2","expected_unit_price_rp":"18000","expected_price_version":"1","expected_inventory_version":"2"},
    {"product_unit_id":"dus-id","quantity":"1","expected_unit_price_rp":"165000","expected_price_version":"1","expected_inventory_version":"2"}
  ],
  "unpack_plan":[
    {"parent_product_unit_id":"dus-id","parent_quantity":"1","child_product_unit_id":"renceng-id"},
    {"parent_product_unit_id":"renceng-id","parent_quantity":"1","child_product_unit_id":"sachet-id"}
  ],
  "unpack_confirmed":true,
  "expected_total_rp":"207000",
  "expected_policy_version":"1",
  "eligibility_confirmed":null,
  "payments":[{"method":"CASH","amount_rp":"207000","tendered_rp":"210000"}]
}
```

201 response:

```json
{
  "data":{
    "id":"sale-id",
    "number":"SL-000001",
    "status":"POSTED",
    "total_rp":"207000",
    "payments":[{"method":"CASH","amount_rp":"207000","tendered_rp":"210000","change_rp":"3000","verification":"MANUAL"}],
    "affected_inventory_versions":[{"product_id":"coffee-id","version":"3"}],
    "posted_at":"2026-11-29T07:40:00Z",
    "receipt_path":"/api/v1/sales/sale-id/receipt"
  }
}
```

If no unpack, send empty array and false. For restricted sale, attestation true and eligibility policy required; for ordinary sale null. All line quantities positive and unique product_unit_id; server validates expected values. Non-cash payment fields `method:QRIS|TRANSFER,amount_rp,external_reference`; tendered only CASH. Multiple methods accepted, one CASH maximum. Server computes change; client must not submit change_rp. Retry with same key/body on timeout returns original response; if price changed and no commit, obtain new quote and use new key for new confirmation. UI must not retry a changed body under key of uncertain committed request.

Receipt response `data:{number,posted_at,store_name_snapshot,store_address_snapshot,cashier_name_snapshot,items:[{sku,product_name,unit_name,quantity,unit_price_rp,line_total_rp}],total_rp,payments:[...],currency}`; store/cashier snapshots persisted at checkout. No HPP. Receipt formatting in Next.js print stylesheet, printing failure doesn't modify transaction.

## 8. Reports contract

`/reports/sales`: data `{from,to,transaction_count,total_rp,payment_breakdown:[{method,amount_rp}],daily:[{date,transaction_count,total_rp}]}`. `/reports/profit`: `{from,to,revenue_rp,cogs_rp,gross_profit_rp,daily:[...]}`; gross profit may be negative. `/reports/stock`: paginated current inventory with base_qty, low_stock, unit buckets, optional value. `/reports/shifts`: paginated shifts with opening/expected/actual/variance/status. Audit list: actor_id, action, entity_type/id, request_id, reason, created_at; sensitive fields redacted. Report CSV uses same scoped fields and filters as JSON.

Sejak 29-11-2026: `total_rp` dan rincian pembayaran laporan penjualan sudah dikurangi retur (ditambah `gross_rp`, `return_rp`); laporan laba menambah `damaged_loss_rp`, `purchase_variance_rp`, `expense_rp`, `net_after_rp`. Semua dihitung pada tanggal dokumennya. Semua POST di atas memakai `Idempotency-Key`. Detail aturan: [rancangan](superpowers/specs/2026-11-29-corrections-design.md).

## 9. F3+ candidates — not implemented in MVP

`/inventory/counts` (create/count/approve/post), `/customers`, `/receivables`, `/payables`, `/settlements`. These are reserved ideas, not stable API promises; request schemas, status machines, refunds, allocation, authorizations and tax behavior require separate review. No offline, tenant or gateway API until architecture changes are approved.

## 10. Contract verification

Generate OpenAPI with JSON schema for decimal/money/UUID, shared error envelope, security schemes, operation IDs, request/response examples and permission metadata. Test success, invalid input, missing permission, CSRF, stale versions, concurrent checkout, payment mismatch, packaging and restricted units; compare frontend generated types to OpenAPI in CI. This document is Markdown, not a machine-validated OpenAPI artifact.
