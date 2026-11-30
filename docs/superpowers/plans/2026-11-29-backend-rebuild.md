# Backend Rebuild (F1 + F2) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Mengganti backend lama dengan backend POS toko sembako (F1 + F2) sesuai dokumen di `docs/`.

**Architecture:** Modular monolith Go di atas satu database PostgreSQL. Aturan stok, HPP, unpack dan pembayaran berupa fungsi murni; layanan pembelian dan penjualan menjalankannya dalam satu transaksi dengan lock eksplisit.

**Tech Stack:** Go 1.26.0, Gin, pgx/v5, PostgreSQL 17, shopspring/decimal, golang.org/x/crypto/argon2, swaggo/swag + gin-swagger, Docker Compose.

**Spec:** `docs/superpowers/specs/2026-11-29-backend-rebuild-design.md` (baca bersama `docs/{PRD,business-rules,api-specification,database-design,architecture,task-checklist}.md`)

## Global Constraints

- `go.mod`: `module github.com/pos/backend`, `go 1.26.0`. Database `pos`. Nama aplikasi netral di kode.
- Uang `int64` rupiah; kuantitas/faktor `numeric(20,6)` dan decimal exact. Tidak ada float. Di JSON keduanya string.
- Bentuk request/response, kode error dan status HTTP mengikuti `api-specification.md` bagian 1–8. Pesan error berbahasa Indonesia.
- Business Rules mengalahkan dokumen lain; spec bagian 5 mengalahkan semuanya.
- Skema hanya di `migrations/main.sql`; tidak ada file migrasi bernomor.
- Penulisan: READ COMMITTED + lock eksplisit. Urutan: idempotency → register → shift → store policy → products (UUID) → inventories (UUID) → buckets (product_unit UUID).
- Setiap mutasi sensitif/finansial menulis audit dalam transaksi yang sama.
- Setiap handler punya anotasi swaggo; keluaran di `docs/swagger/`. Swagger mati bila `APP_ENV=production`.
- Port Compose hanya `127.0.0.1`: `${API_PORT:-8080}`, `${DB_PORT:-5434}`. Container proyek lain tidak disentuh.
- **Tidak ada `git commit`** kecuali pemilik memintanya. Setiap task ditutup dengan verifikasi, bukan commit.
- Berhenti di akhir tiap tahap dan laporkan ke pemilik sebelum lanjut.

## Review Focus

1. Request kedua dengan `Idempotency-Key` sama saat yang pertama belum commit: menunggu lalu mendapat response yang sama, bukan 500 atau dokumen ganda. (test di Task 4)
2. User dinonaktifkan atau role dicabut saat sesinya aktif: request berikutnya langsung 401/403. (Task 3)
3. Pembelian dan checkout bersamaan pada produk yang sama dengan urutan baris terbalik: keduanya selesai tanpa 500 akibat deadlock. (Task 14)
4. Barcode dari scanner membawa spasi/CR/LF: tetap ditemukan, nol di depan utuh. (Task 7)
5. Pencarian berisi `%`, `_` atau `\`: diperlakukan sebagai huruf biasa. (Task 7)

## Struktur File

```text
cmd/{api,migrate,bootstrap-owner,reconcile,loadtest}/main.go
internal/app/                 router.go, swagger_test.go
internal/testkit/             database per tes, helper HTTP, seed
internal/platform/{config,db,httpx,idempotency,num,clock,observability}/
internal/{audit,auth,settings,compliance,catalog,inventory,purchasing,cashier,payments,sales,reporting}/
migrations/main.sql
infra/db/init-roles.sh
scripts/{backup.sh,restore.sh}
docs/swagger/                 hasil swag (generated)
```

Tiap domain: `model.go` (tipe), `rules.go` (fungsi murni), `repo.go` (SQL), `service.go` (transaksi), `handler.go` (HTTP + anotasi), dipecah lagi bila membesar. Setiap domain mengekspor `Register(rg *gin.RouterGroup, d httpx.Deps)`; `Deps` berada di `internal/platform/httpx` agar tidak siklik.

Perintah verifikasi standar (dipakai semua task; "VERIFY" berarti ini):

```bash
docker compose up -d --wait postgres
export TEST_DATABASE_URL='postgres://pos_owner:pos_owner@127.0.0.1:5434/pos?sslmode=disable'
gofmt -l . && go vet ./... && go test ./...
```
Lulus bila `gofmt -l` kosong dan semua paket `ok`. Setiap task: tulis tes → jalankan, pastikan gagal → implementasi → VERIFY.

---

# Tahap 1 — Fondasi dan Auth

### Task 1: Bersihkan kode lama dan tipe angka

**Files:** Delete: `cmd/ internal/ migrations/ scripts/ seeds/ README.md go.sum` (semua sudah ada di commit `d401db6`; pastikan `git status` hanya menunjukkan perubahan `docs/` sebelum menghapus). Create: `go.mod`, `internal/platform/num/{money.go,qty.go,num_test.go}`.

**Produces:**
```go
type Money int64                       // JSON string, mis. "207000"
func ParseMoney(s string) (Money, error)   // digit saja, >=0, muat int64
type Qty struct{ decimal.Decimal }     // JSON string kanonik tanpa nol buntut
func ParseQty(s string) (Qty, error)   // ^\d{1,14}(\.\d{1,6})?$ , boleh nol; pemanggil menolak nol bila perlu
func LineTotal(q Qty, unitPrice Money) (Money, error)   // round half up
func RoundHalfUp(d decimal.Decimal) (Money, error)      // error bila overflow
func AddMoney(a, b Money) (Money, error)
```
Keduanya juga implement `sql.Scanner`/`driver.Valuer`.

- [ ] Tes: `ParseQty` menolak `"1e3"`, `"1,5"`, `"1.0000001"`, `"-1"`, `""`, `".5"`; `ParseMoney` menolak `"1.0"`, `"9223372036854775808"`; `LineTotal("0.25",15000)==3750`; `LineTotal("0.5",3)==2`; unmarshal JSON angka (bukan string) ditolak.
- [ ] Implementasi; VERIFY (tanpa database).

### Task 2: Config, database, migrasi, HTTP dasar, Compose

**Files:** Create: `internal/platform/{config,db,httpx,clock}/`, `internal/testkit/db.go`, `internal/app/router.go`, `cmd/{api,migrate}/main.go`, `migrations/main.sql`, `infra/db/init-roles.sh`, `docker-compose.yml`, `Dockerfile`, `.env.example`, `.dockerignore`, `.github/workflows/ci.yml`.

**Produces:**
```go
// config
type Config struct{ Env, HTTPAddr, DatabaseURL, AppOrigin string; TrustedProxies []string
  MaxBodyBytes int64; SessionIdleTTL, SessionAbsoluteTTL time.Duration; LoginRateLimit int; LoginRateWindow time.Duration }
func Load() (Config, error)
// db
func Open(ctx context.Context, url string) (*pgxpool.Pool, error)
func InTx(ctx context.Context, p *pgxpool.Pool, opts pgx.TxOptions, fn func(pgx.Tx) error) error // ulang 40001/40P01 maks 3x; lalu & lock_timeout (55P03) -> httpx 503 TEMPORARILY_UNAVAILABLE
func Migrate(ctx context.Context, p *pgxpool.Pool, sqlPath string) error   // advisory lock; schema_migrations(version,checksum); checksum beda -> error
func CheckSchema(ctx context.Context, p *pgxpool.Pool, sqlPath string) error
// httpx
type Detail struct{ Field, Reason string }
type Error struct{ Status int; Code, Message string; Details []Detail }
func NewError(status int, code, msg string, d ...Detail) *Error
func Fail(c *gin.Context, err error)                 // non-*Error -> 500 INTERNAL tanpa detail, dicatat di log
func Data(c *gin.Context, status int, data any)
func List(c *gin.Context, data any, next *string, limit int)
func DecodeStrict(c *gin.Context, dst any) error     // unknown field, JSON ganda, body kosong -> INVALID_JSON
func IfMatch(c *gin.Context) (int64, error)          // 428 bila tidak ada; pemanggil mengembalikan 412 VERSION_MISMATCH
func Page(c *gin.Context) (cursor []string, limit int, err error)  // default 25, maks 100, cursor opaque terikat filter
func EncodeCursor(filterHash string, parts ...string) string
// testkit
func NewDB(t *testing.T) *pgxpool.Pool  // CREATE DATABASE acak, jalankan main.sql, DROP saat selesai; t.Fatal bila TEST_DATABASE_URL kosong
```
- `httpx.Deps{Pool *pgxpool.Pool; Cfg config.Config; Clock clock.Clock; Log *slog.Logger}`; `clock.Clock` = `interface{ Now() time.Time }` (UTC).
- Middleware: `X-Request-Id`, security headers, CORS hanya `APP_ORIGIN`, batas body, log JSON, recovery.
- `init-roles.sh` membuat `pos_owner` (pemilik skema, CREATEDB) dan `pos_app` (runtime). `main.sql` memberi GRANT ke `pos_app` bila role ada.
- Compose: `postgres` (17-alpine), `migrate`, `api`; non-root; healthcheck. Dockerfile `golang:1.26-alpine`. CI `go-version: "1.26.0"`: gofmt, vet, swag drift, migrate dua kali, `go test -race`, build, `docker build`.

- [ ] Tes: `Migrate` dua kali tanpa error; file diubah → error checksum; `DecodeStrict` menolak field asing; envelope error memuat `request_id`; `/health/live` 200; `/health/ready` 503 bila skema belum ada.
- [ ] Implementasi; VERIFY; `docker compose up -d --wait` lalu `curl -fsS http://127.0.0.1:${API_PORT:-8080}/health/ready`. Bila port 8080 terpakai, set `API_PORT` di `.env` lokal.

### Task 3: Auth, RBAC, user, audit

**Files:** Create: `internal/audit/`, `internal/auth/`, `cmd/bootstrap-owner/main.go`; modify `main.sql` (users, roles, permissions, user_roles, role_permissions, auth_sessions, audit_logs; seed).

**Produces:**
```go
// audit
type Event struct{ ActorID *uuid.UUID; Action, EntityType string; EntityID *uuid.UUID; Before, After any; Reason string }
func Append(ctx context.Context, tx pgx.Tx, e Event) error   // request_id diambil dari ctx
// auth
type Actor struct{ UserID, SessionID uuid.UUID; Username, DisplayName string; Permissions map[string]bool }
func (a Actor) Has(p string) bool
func From(c *gin.Context) Actor
func Authenticate(d httpx.Deps) gin.HandlerFunc          // sesi + CSRF untuk unsafe method; izin dibaca dari DB tiap request
func Require(anyOf ...string) gin.HandlerFunc
func HashPassword(pw string) (string, error)
func VerifyPassword(hash, pw string) bool
```
Permission: `catalog.read catalog.write pricing.write inventory.read inventory.opening inventory.adjust inventory.unpack suppliers.read suppliers.write purchasing.read purchasing.post cashier.open cashier.close cashier.emergency_close sales.post sales.read.own sales.read.all reports.sales reports.cost reports.stock users.write settings.read settings.write registers.write compliance.write audit.read`.

Role: `OWNER` semua; `ADMIN` = `catalog.read catalog.write inventory.read inventory.opening inventory.adjust inventory.unpack suppliers.read suppliers.write purchasing.read purchasing.post reports.stock`; `CASHIER` = `catalog.read inventory.read inventory.unpack cashier.open cashier.close sales.post sales.read.own`; `PRICING` = `pricing.write`.

Sesi: token 32 byte acak, simpan SHA-256; cookie `pos_session` HttpOnly, SameSite=Lax, Path=/, Secure di production; CSRF = base64(HMAC-SHA256(token,"csrf")). Idle 30m, absolut 12h. Username dinormalisasi `lower(trim())`; password min 10. Login: cek `Origin` bila ada, rate limit per IP+username, pesan sama untuk user tak ada dan password salah. Endpoint: `/auth/{login,me,logout}`, `/users`, `/users/{id}`, `/users/{id}/reset-password`, `/roles`.

`bootstrap-owner -username -display-name`, password dari `BOOTSTRAP_OWNER_PASSWORD`; menolak bila owner aktif sudah ada.

- [ ] Tes: login benar mengembalikan cookie+CSRF; POST tanpa CSRF → 403 `CSRF_INVALID`; sesi revoked/idle>30m/umur>12h → 401; reset password dan nonaktif mencabut sesi; **user dinonaktifkan/role dicabut → request berikutnya 401/403**; CASHIER ke `/users` → 403; percobaan login ke-11 dalam semenit → 429; owner aktif terakhir tidak bisa dinonaktifkan/dicabut; response tak memuat hash; audit tak memuat password.
- [ ] Implementasi; VERIFY.

### Task 4: Idempotency, settings, compliance policy, register, Swagger

**Files:** Create: `internal/platform/idempotency/`, `internal/settings/` (store, compliance, registers), `internal/app/swagger_test.go`; modify `main.sql` (idempotency_keys, store_settings singleton `timezone='Asia/Jakarta'`, registers).

**Produces:**
```go
// idempotency
type Request struct{ ActorID uuid.UUID; Operation, Key string; Hash []byte }
type Result struct{ Status int; Body any; ResourceID *uuid.UUID }
func FromHTTP(c *gin.Context, actorID uuid.UUID, operation string, body any) (Request, error) // key 16–128 ASCII aman; hash = sha256(path + JSON kanonik)
func Run(ctx context.Context, p *pgxpool.Pool, r Request, fn func(pgx.Tx) (Result, error)) (status int, body []byte, err error)
// settings
type Policy struct{ Eligible bool; PolicyVersion int64; StoreName, Address, Timezone string }
func LockPolicy(ctx context.Context, tx pgx.Tx, exclusive bool) (Policy, error) // FOR SHARE / FOR UPDATE
```
`Run` mengklaim dengan INSERT ke PK `(actor_id,operation,key)` di dalam transaksi bisnis (klaim kedua menunggu), lalu replay byte response yang tersimpan; hash beda → 409 `IDEMPOTENCY_CONFLICT`; rollback tidak menyisakan klaim.

Mengubah `address` menonaktifkan eligibility dan menaikkan `policy_version`. PATCH master memakai If-Match + ETag. Register tidak bisa dinonaktifkan saat ada shift open (dites di Task 11).

- [ ] Tes: key sama berurutan → fn sekali, byte sama; **dua goroutine key sama, fn pertama ditahan → keduanya dapat response sama, fn sekali**; body beda → 409; fn error → key bisa dipakai lagi; alamat berubah → `restricted_sales_eligible=false`; If-Match hilang → 428, usang → 412.
- [ ] `TestSwaggerCoversRoutes`: setiap route Gin di bawah `/api/v1` dan `/health` ada di `docs/swagger/swagger.json` dengan method yang sama. Generate: `go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/api/main.go -o docs/swagger --parseInternal --outputTypes go,json,yaml`.
- [ ] Implementasi; VERIFY. **Checkpoint tahap 1** (AT-01 auth, AT-22, AT-29).

---

# Tahap 2 — Katalog

### Task 5: Kategori, merek, unit

**Files:** `internal/catalog/{master_*.go}`; `main.sql` (categories, brands, units).
Endpoint sesuai API bagian 2; nama unik setelah trim, tanpa beda huruf besar/kecil. Dimensi unit tidak bisa diubah bila dipakai (409 `UNIT_IMMUTABLE`).

- [ ] Tes: CRUD + cursor stabil; duplikat → 409; CASHIER write → 403; ubah `regulatory_class` tanpa `compliance.write` → 403.
- [ ] Implementasi; VERIFY.

### Task 6: Produk, konversi, kemasan, kepatuhan

**Files:** `internal/compliance/rules.go`, `internal/catalog/{product_*.go,graph.go}`; `main.sql` (products, product_units, packaging_edges, product_barcodes, product_price_history, inventories, inventory_buckets; deferred trigger tepat satu base unit).

**Produces:**
```go
func compliance.AllowedCodes(class string) []string  // TOBACCO: PACK,CARTON; CIGAR: STICK,PACK,BOX; E_CIGARETTE: DEVICE,CARTRIDGE,BOTTLE,PACK
func compliance.Restricted(class string) bool        // class != GENERAL
func compliance.UnitAllowed(class string, code *string) bool
type compliance.SaleUnit struct{ Class string; PackagingCode *string }
func compliance.CheckSale(p settings.Policy, units []compliance.SaleUnit, confirmed *bool) error // 422 RESTRICTED_SALE

type catalog.UnitSpec struct{ ProductUnitID, UnitID uuid.UUID; Factor, Step num.Qty; Dimension string }
type catalog.EdgeSpec struct{ ParentUnitID, ChildUnitID uuid.UUID; ChildCount int64 }
func catalog.ValidateGraph(mode string, baseUnitID uuid.UUID, units []UnitSpec, edges []EdgeSpec) error
```
Aturan graph: BR-02, BR-04, DB bagian 3. Aturan produk terbatas dan harga: spec 5.4 (tanpa `pricing.write` harga diabaikan→ null dan `is_sellable=false`; tanpa kode sah → `is_sellable=false`; perubahan klasifikasi efektif lewat ganti kategori butuh `compliance.write`; perubahan kelas kategori menonaktifkan *penjualan* unit terlarang secara atomik, `is_active` tetap).
Catatan: `selling_price_rp` yang dikirim tanpa `pricing.write` **diabaikan**, bukan ditolak.
Setelah ada movement (`EXISTS stock_movements`, tabel dibuat di Task 9; sediakan hook `hasHistory(ctx,tx,productID)` yang di tahap ini membaca `inventories.version > 1`), hanya flag yang boleh berubah dan SKU tidak bisa diubah.

- [ ] Tes unit `ValidateGraph`: base factor≠1, siklus, dimensi beda, `factor_parent != child_count*factor_child`, `child_count=1`, POOL ber-edge, PACKAGED factor/step pecahan, POOL `step*factor` >6 desimal → semuanya error; kopi 1/10/100 valid; mi 1/40 valid.
- [ ] Tes API: create atomik (barcode duplikat → tidak ada produk tersisa); baris inventory nol dibuat; SKU duplikat beda huruf → 409 `DUPLICATE_SKU`; ADMIN: harga null, tak sellable; ADMIN+PRICING: harga tersimpan; ADMIN memindah rokok ke GENERAL → 403; unit rokok berkode `STICK` tidak bisa sellable; replace konfigurasi dengan If-Match.
- [ ] Implementasi; VERIFY.

### Task 7: Harga, barcode, lookup, pencarian

**Files:** `internal/catalog/{price_*.go,barcode_*.go,search_*.go}`.

**Produces** (dipakai quote/pembelian):
```go
type catalog.Unit struct{ ID, ProductID uuid.UUID; SKU, ProductName, UnitName, Symbol, Class string; Factor, Step num.Qty
  PriceRp *num.Money; PriceVersion int64; Sellable, Purchasable, Active, ProductActive bool; PackagingCode *string }
func catalog.UnitsByID(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]Unit, error)
```
(`db.Querier` = interface `Query/QueryRow/Exec`, tambahkan di `platform/db`.)

Harga: >0, alasan wajib, If-Match versi product_unit, history; mengisi harga tidak mengaktifkan penjualan. Respons ubah harga memuat `below_cost_warning` hanya untuk `reports.cost`. Barcode: `strings.TrimSpace`, tetap string. Kasir tidak menerima field biaya; view `sellable=true` menyembunyikan unit terlarang.

- [ ] Tes: AT-03 bagian harga (tiga harga independen, history versi naik, harga 0 → 422); AT-04; **lookup `" 0012345678901\r\n"` menemukan unit yang benar**; **search `"%"`, `"_"`, `"\\"` hanya cocok literal**; ADMIN tanpa PRICING → 403; `/products/lookup` tidak tertangkap `/{id}`.
- [ ] Implementasi; VERIFY; regenerate swagger. **Checkpoint tahap 2** (AT-02, 03, 04, 12 konfigurasi, 27).

---

# Tahap 3 — Mesin Stok

### Task 8: Aturan stok murni

**Files:** `internal/inventory/{model.go,rules.go,unpack.go,rules_test.go}`.

**Produces:**
```go
type UnitInfo struct{ ID uuid.UUID; Factor num.Qty; ParentOf *uuid.UUID /* child */; ChildCount int64 }
type State struct{ ProductID uuid.UUID; Mode string; BaseQty num.Qty; Value num.Money; Version int64
  Units map[uuid.UUID]UnitInfo; Buckets map[uuid.UUID]int64 }
type Movement struct{ ProductID, ProductUnitID, SourceItemID uuid.UUID; Kind string; BaseDelta decimal.Decimal
  BucketDelta *int64; ValueDelta int64; QtyAfter num.Qty; ValueAfter num.Money }
type IssueLine struct{ SourceItemID, ProductUnitID uuid.UUID; Quantity num.Qty; LineNo int }
type UnpackStep struct{ ParentProductUnitID uuid.UUID; ParentQuantity int64; ChildProductUnitID uuid.UUID }

func (s *State) Receive(kind string, itemID, unitID uuid.UUID, qty num.Qty, cost num.Money) (Movement, error)
func (s *State) Issue(kind string, lines []IssueLine) (moves []Movement, cogs map[uuid.UUID]num.Money /* per SourceItemID */, err error)
func (s *State) Unpack(itemID uuid.UUID, st UnpackStep) ([]Movement, error)
func (s *State) PlanUnpack(demand map[uuid.UUID]num.Qty) ([]UnpackStep, error)
func (s *State) ValidatePlan(demand map[uuid.UUID]num.Qty, plan []UnpackStep) error
```
Error: 409 `INSUFFICIENT_STOCK`, 409 `PACKAGE_UNAVAILABLE`, 422 `INVALID_UNPACK_PLAN`.

Alokasi COGS (BR-08), `Q`,`V` = saldo sebelum dokumen, baris diurutkan `(ProductUnitID, LineNo)`:
`cost_i = round(V*cum_i/Q) - round(V*cum_{i-1}/Q)`; bila `cum == Q` maka `round(V*Q/Q)=V`.

Rencana unpack: proses unit yang diminta dari faktor terbesar; cadangkan yang tersedia; selama kurang, pilih leluhur ber-stok dengan faktor terkecil (seri: ID), buka satu per langkah turun sampai unit tersebut; gabungkan langkah `(parent,child)` berurutan. `ValidatePlan`: harus feasible, dan mengurangi `ParentQuantity` langkah mana pun sebanyak 1 harus membuatnya gagal (tidak ada pembukaan percuma).

- [ ] Tes: vektor A (5 dus 750000; jual 1 dus, 2 renceng, 3 sachet → rencana `dus→renceng×1, renceng→sachet×1`, bucket 3/7/7, base 377, COGS total 184500, value 565500); vektor B (COGS 3083, sisa 2750 / 33917, jual habis → value 0); vektor C (120 sachet: 1 dus → `PACKAGE_UNAVAILABLE`, 3 sachet valid, state tak berubah); alokasi tiga baris dengan sisa pembulatan berjumlah tepat; rencana dengan pembukaan percuma ditolak; error tidak memutasi `State`.
- [ ] Implementasi; VERIFY.

### Task 9: Persistensi stok, opening/adjust/unpack, query

**Files:** `internal/inventory/{repo.go,service.go,handler.go}`; `main.sql` (stock_operations, stock_operation_items, stock_movements; trigger deferred bucket = base_qty; REVOKE UPDATE/DELETE dari `pos_app`).

**Produces:**
```go
func Lock(ctx context.Context, tx pgx.Tx, productIDs []uuid.UUID) (map[uuid.UUID]*State, error) // products lalu inventories lalu buckets, urut UUID
func Save(ctx context.Context, tx pgx.Tx, sourceType string, sourceID uuid.UUID, states map[uuid.UUID]*State, moves []Movement) (map[uuid.UUID]int64 /* versi baru */, error)
```
`Save` memberi `sequence_no`, menaikkan versi sekali per produk. Endpoint API bagian 4 (idempotent, `expected_inventory_version` → 409 `INVENTORY_CHANGED`). Opening hanya bila belum ada movement. `value_rp`, `average_cost_per_base`, nilai movement hanya untuk `reports.cost`. Ganti `hasHistory` Task 6 dengan cek `stock_movements`.

- [ ] Tes: AT-19; opening replay tidak menggandakan; dua adjustment bersamaan versi sama → satu 409; unpack tanpa `confirmed` → 422; nilai/total base tak berubah saat unpack; kasir tak melihat `value_rp`; UPDATE `stock_movements` sebagai `pos_app` → permission denied; ubah faktor setelah movement → 409; harga tetap bisa diubah.
- [ ] Implementasi; VERIFY.

### Task 10: Rekonsiliasi

**Files:** `internal/inventory/reconcile.go`, `cmd/reconcile/main.go`.
**Produces:** `type Mismatch struct{ Check, EntityID, Detail string }`; `func Reconcile(ctx context.Context, q db.Querier) ([]Mismatch, error)`. Task 12 dan 14 menambah cek dokumen, pembayaran dan kas. Hanya baca; exit code 1 bila ada selisih.

- [ ] Tes AT-24: bersih setelah fixture; setelah saldo dirusak lewat koneksi owner → terdeteksi dan tidak diubah.
- [ ] Implementasi; VERIFY. **Checkpoint tahap 3 = gate F1.**

---

# Tahap 4 — Pembelian dan Shift

### Task 11: Supplier, shift, kas

**Files:** `internal/purchasing/supplier_*.go`, `internal/cashier/`; `main.sql` (suppliers, cashier_sessions, cash_movements, partial unique index OPEN per register dan per user).

**Produces:**
```go
type cashier.Session struct{ ID, RegisterID, UserID uuid.UUID; Status string; OpeningCash num.Money; Version int64 }
func cashier.LockOpenSession(ctx context.Context, tx pgx.Tx, sessionID, userID uuid.UUID) (Session, error) // 409 SHIFT_CLOSED; milik orang lain -> 404
func cashier.ExpectedCash(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID) (num.Money, error)
type cashier.Movement struct{ SessionID, SourceID, ActorID uuid.UUID; Direction, SourceType string; Amount num.Money }
func cashier.Record(ctx context.Context, tx pgx.Tx, m Movement) error
```
Endpoint API bagian 6. Selisih ≠ 0 wajib `close_note`; emergency close selalu wajib alasan + audit.

- [ ] Tes: dua open bersamaan (register sama) → satu 409 `SHIFT_ALREADY_OPEN`; AT-13 (200000 + movement 207000 → expected 407000, aktual 406000 tanpa note → 422, dengan note variance `-1000`); kasir lain tak bisa lihat/tutup; close kedua → `SHIFT_CLOSED`; register dengan shift open tak bisa dinonaktifkan.
- [ ] Implementasi; VERIFY.

### Task 12: Pembayaran dan pembelian

**Files:** `internal/payments/`, `internal/purchasing/purchase_*.go`; `main.sql` (purchases, purchase_items, purchase_payments, sequence `PU-`).

**Produces:**
```go
type payments.Input struct{ Method string; Amount num.Money; Tendered *num.Money; ExternalReference, CashSource string }
type payments.Payment struct{ payments.Input; Change *num.Money }
func payments.ValidateSale(total num.Money, in []Input) ([]Payment, error)      // 422 PAYMENT_MISMATCH
func payments.ValidatePurchase(total num.Money, in []Input) ([]Payment, error)
```
Posting: API bagian 5 dengan urutan lock; CASH `REGISTER` butuh `cashier.open`, shift sendiri, dana ≤ expected (409 `INSUFFICIENT_DRAWER_CASH`). Detail pembelian menampilkan biaya untuk `purchasing.read`; pemegang `inventory.read` saja tidak. Maks 100 baris.

- [ ] Tes: pembayaran sale (tendered 210000 applied 207000 → change 3000; dua CASH ditolak; non-tunai tanpa reference ditolak; mixed pas lolos); fixture 5 dus Rp750000 → base 500, value 750000, bucket dus 5; AT-23; replay key → satu pembelian; versi usang → 409; unit tak purchasable → 422 `UNIT_NOT_PURCHASABLE`; supplier snapshot tak berubah setelah rename; rekonsiliasi tetap bersih.
- [ ] Implementasi; VERIFY; regenerate swagger. **Checkpoint tahap 4.**

---

# Tahap 5 — Penjualan

### Task 13: Quote

**Files:** `internal/sales/{model.go,quote.go,handler.go}`.
**Produces:** `func (s *Service) Quote(ctx context.Context, actor auth.Actor, in QuoteInput) (Quote, error)`; `QuoteInput`/`Quote` persis API bagian 7. Transaksi REPEATABLE READ, `AccessMode: ReadOnly`. Demand digabung per produk. `product_unit_id` duplikat, `line_total` 0, kuantitas bukan kelipatan step → 422.

- [ ] Tes: response contoh API (total `207000`, dua langkah unpack); tidak ada perubahan stok/versi; AT-06; AT-21; unit produk nonaktif atau tak sellable → `UNIT_NOT_SELLABLE`; produk terbatas saat toko tidak eligible → `RESTRICTED_SALE`; `requires_eligibility_confirmation` benar; tak ada field HPP.
- [ ] Implementasi; VERIFY.

### Task 14: Checkout

**Files:** `internal/sales/checkout.go`; `main.sql` (sales, sale_items, sale_payments, sequence `SL-`, REVOKE UPDATE/DELETE).
**Produces:** `func (s *Service) Checkout(ctx context.Context, tx pgx.Tx, actor auth.Actor, in CheckoutInput) (Sale, error)` dijalankan lewat `idempotency.Run`.
Urutan: shift → policy (share) → inventory.Lock → validasi harga/versi harga (`PRICE_CHANGED`), versi stok (`INVENTORY_CHANGED`), policy version, total, kepatuhan, rencana unpack → Unpack → Issue → insert sale/items/payments → Save → kas (applied CASH) → audit.
Setiap titik gagal harus bisa disuntik: field `Service.beforeCommit func() error` untuk tes.

- [ ] Tes: AT-05 (angka persis, laba 22500), AT-07, AT-08, AT-09 (suntik gagal → tak ada sale, movement, kas, idempotency key), AT-10, AT-11, AT-12, AT-14, AT-16 (sisi data), AT-20, AT-26, AT-30; `unpack_confirmed=false` dengan rencana → 422; AT-25 (unpack mandiri lalu quote ulang).
- [ ] Tes: **20 iterasi pembelian dan checkout bersamaan pada produk A,B dengan urutan baris terbalik → tanpa 500; rekonsiliasi bersih.**
- [ ] Implementasi; VERIFY.

### Task 15: Riwayat dan struk

**Files:** `internal/sales/{history.go}`.
`GET /sales` (posted_at desc,id), `/sales/{id}`, `/sales/{id}/receipt`; `sales.read.own` hanya miliknya (lain → 404); HPP hanya `reports.cost`; struk dari snapshot.

- [ ] Tes: AT-01 (bagian sale), AT-15, AT-16 (ubah nama/harga master → struk tetap), cursor tanpa duplikat.
- [ ] Implementasi; VERIFY; regenerate swagger. **Checkpoint tahap 5.**

---

# Tahap 6 — Laporan dan Operasional

### Task 16: Laporan dan audit log

**Files:** `internal/reporting/`, `internal/audit/handler.go`.
**Produces:** `func DayRange(from, to string, tz *time.Location) (start, end time.Time, err error)` (inklusif → half-open UTC, maks 366 hari); `func CSVSafe(s string) string` (awali `'` bila dimulai `= + - @`, tab atau CR). Embed `time/tzdata`. Endpoint API bagian 8, `format=json|csv`.

- [ ] Tes: AT-17 (`2026-11-29T17:00:00Z` masuk `2026-11-30` Jakarta); total laporan = jumlah data posted; gross profit bisa negatif; rentang 367 hari → 422; `CSVSafe("=1+1")=="'=1+1"`; matriks izin tiap laporan; audit list tanpa before/after sensitif.
- [ ] Implementasi; VERIFY.

### Task 17: Operasional, dokumentasi, verifikasi akhir

**Files:** `scripts/{backup,restore}.sh`, `cmd/loadtest/main.go`, `README.md`, `.env.example`; tandai bukti di `docs/superpowers/plans/2026-11-29-backend-rebuild-evidence.md`.
- [ ] Backup: `pg_dump -Fc`, enkripsi `openssl enc -aes-256-cbc -pbkdf2` dengan `BACKUP_PASSPHRASE`, `sha256sum`. Restore menolak tanpa `CONFIRM_RESTORE=<db>`, memeriksa checksum.
- [ ] Drill AT-18: restore ke database baru `pos_restore`, bandingkan jumlah baris, jalankan `cmd/reconcile` → bersih. Catat durasi.
- [ ] `loadtest`: seed 10.000 SKU, 5 kasir; ukur p95 pencarian (target <300 ms) dan checkout 30 baris (target <1 s); catat hasil apa adanya dan cek tidak oversell. Jalankan hanya pada database buangan.
- [ ] README: setup, bootstrap owner, Swagger, tes, backup, SOP koreksi transaksi pilot.
- [ ] Akhir: VERIFY; `docker run --rm --network host -v "$PWD":/src -w /src -e TEST_DATABASE_URL golang:1.26 go test -race ./...` (bila `--network host` tak jalan di Docker Desktop, pakai jaringan Compose); swagger tanpa diff; `docker build .`; `docker compose up -d --wait` dari volume kosong lalu smoke: bootstrap → login → produk → opening → shift → quote → checkout → struk → tutup shift. **Checkpoint tahap 6.**
