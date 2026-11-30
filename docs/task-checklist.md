# Task Checklist — Sembako POS

Versi 0.1 | Status per 29 November 2026: seluruh 6 tahap backend F1 + F2 selesai dikerjakan di branch `rebuild-backend`, belum di-commit; review independen selesai dan 3 temuan penting diperbaiki. Frontend (`fe-pos`, branch `rebuild-frontend`): seluruh 5 tahap selesai; review independen frontend selesai, 1 temuan kritis dan 7 penting diperbaiki. Lihat bagian "Evidence".

Rujukan: [PRD](PRD.md) · [Architecture](architecture.md) · [Database](database-design.md) · [Business Rules](business-rules.md) · [API](api-specification.md).

## 0. Cara menggunakan checklist

Urutkan fase F0 → F1 → F2 → F3 → F4 → F5. Jangan implementasi UI transaksi sebelum unit, harga, inventory dan transaction tests lulus. ID task stabil; catat PR/commit, evidence test dan keputusan ADR per task. Checklist dicentang hanya jika acceptance criteria dan bukti pengujian terpenuhi. Semua estimasi/prioritas perlu disesuaikan jumlah developer, hardware dan cakupan rollout.

### F0 — Discovery dan keputusan (gate sebelum coding)

- [ ] T-001 Konfirmasi single-store, multi-kasir, IDR, timezone, Next.js/Go/PostgreSQL/Compose, deployment LAN/cloud dan online-first. Output: ADR disetujui.
- [ ] T-002 Observasi alur toko: pembelian, penjualan per unit, kemasan fisik, stok curah, shift, kesalahan transaksi, bon dan retur. Output: contoh 20 SKU nyata tanpa data sensitif.
- [ ] T-003 Verifikasi perangkat scanner/keyboard, printer 58/80 mm, browser, jaringan dan kebutuhan offline. Output: device matrix + proof print.
- [ ] T-004 Review pajak/PKP, PP 28/2024 Pasal 434 dan aturan daerah; tentukan SOP restricted goods, lokasi, kelayakan pelanggan; review dengan pihak kompeten. Output: policy sign-off; default disabled jika belum diverifikasi.
- [ ] T-005 Pilih versi dependency supported, pin lockfile dan Docker images, tentukan CI dan target dataset; definisikan recovery/security/retention. Output: engineering spike dan backlog.
- [ ] T-006 Sepakati rollout: pilot MVP, retur dan koreksi posted sebelum produksi penuh, kebutuhan expiry/utang jika esensial. Output: release gate.

## F1 — Core system (FR-01 sampai FR-09)

### Epic 1 — Bootstrap

- [x] T-101 Inisialisasi monorepo, Next.js TS, Go module, lint, config env validation, `.env.example` tanpa secret. DoD: build dan lint clean.
  - 29-11-2026: Go module dan Next.js (dua repo, bukan monorepo), lint dan build bersih di keduanya, `.env.example` tanpa secret.
- [ ] T-102 Compose postgres/api/web/proxy/migrate; persistent volume, non-root images, healthchecks, DB internal network. DoD: clean boot, restart data persisten.
  - Sebagian: Compose backend dan `Dockerfile`/Compose web (non-root, healthcheck), boot bersih teruji. Belum: Nginx; DB dibuka di 127.0.0.1.
- [x] T-103 Migration runner version/checksum/advisory lock; migration role dan runtime role terbatas. DoD: fresh/upgrade/re-run tests.
  - 29-11-2026: migrator dengan checksum dan advisory lock, role `pos_owner`/`pos_app`; tes fresh, re-run dan drift. Uji upgrade ditunda (satu `main.sql` selama belum produksi, spec 5.2).
- [ ] T-104 DB test harness PostgreSQL asli, fixtures idempotent, clock abstraction, request ID/error envelope, decimal types. DoD: CI unit dan integration tests berjalan.
  - Sebagian: harness PostgreSQL asli, clock, request ID, error envelope, tipe desimal. Belum: CI belum pernah dijalankan di GitHub.
- [ ] T-105 OpenAPI skeleton, shared types generation, CI contract drift check. DoD: lint spec dan generated client compile.
  - Sebagian: Swagger 2.0 (tipe uang/kuantitas diperbaiki), tipe frontend dibuat otomatis dan lolos typecheck. Belum: lint spec dan CI frontend.

### Epic 2 — Auth/RBAC (FR-01)

- [x] T-110 users/roles/permissions/sessions migrations, seed owner bootstrap aman. DoD: no default password di production.
  - 29-11-2026: tabel dan seed role/izin; `cmd/bootstrap-owner`, tanpa password bawaan.
- [x] T-111 Login/logout/me, password hashing, cookie, expiration/revocation, CSRF dan rate limit. DoD: expired/revoked/invalid sessions ditolak.
  - 29-11-2026: tes `internal/auth` untuk login, logout, me, cookie, batas idle/absolut, revoke, CSRF, rate limit.
- [x] T-112 Permission middleware + field-level redaction + user management. DoD: semua route matrix tested; kasir tidak melihat HPP.
  - 29-11-2026: matriks izin dan 401/CSRF diuji untuk seluruh route; HPP tidak pernah dikirim ke kasir.
- [x] T-113 Login page, protected layout, navigation sesuai permission, session expiry UX. DoD: direct URL unauthorized ditolak server.
  - 29-11-2026: login, layout terlindungi, menu sesuai izin, sesi habis kembali ke login; Playwright 7 skenario. Penolakan akses diuji di server.
- [x] T-114 Audit append-only dan logging redaction. DoD: perubahan master sensitif terekam, secret tidak terekam.
  - 29-11-2026: audit append-only; perubahan katalog teruji tercatat; password dan token tidak masuk audit atau log.

### Epic 3 — Catalog, conversion, pricing (FR-02–05,09)

- [x] T-120 Migrations settings/categories/brands/units/products/product_units/barcodes/price_history/packaging_edges. DoD: FK, unique, checks dan graph invariants.
  - 29-11-2026: seluruh tabel di `migrations/main.sql`; trigger tepat satu unit dasar. Aturan graph kemasan diperiksa di service.
- [x] T-121 Implement CRUD master, product aggregate, immutable post-history rules, If-Match. DoD: create atomic, duplikasi SKU/barcode ditolak.
  - 29-11-2026: tes `internal/catalog`. Aturan "terkunci setelah ada histori" diuji dengan mutasi stok asli (tahap 3).
- [x] T-122 Conversion engine exact decimal: factor, step, COUNT/MASS/VOLUME, graph, integer packaged, overflow. DoD: unit tests valid/invalid, no float.
  - 29-11-2026: `graph_test.go` dan `internal/platform/num`.
- [x] T-123 Independent unit price, history version, policy flags. DoD: harga satuan berbeda, histori tidak berubah, stale price detected.
  - 29-11-2026: harga independen, histori, dan harga usang ditolak saat checkout (`PRICE_CHANGED`).
- [x] T-124 Barcode lookup dan product search/pagination; benchmark dataset. DoD: barcode leading zero, unit benar, search target PRD.
  - 29-11-2026: uji beban 10.000 SKU, 5 kasir: pencarian p95 39 ms (target < 300 ms).
- [x] T-125 Policy restricted products server-side, semantic mapping dan settings eligibility, lock policy, default disabled. DoD: direct API bypass dan unit terlarang ditolak.
  - 29-11-2026: unit terlarang, toko tidak layak, tanpa konfirmasi dan versi kebijakan usang ditolak di quote/checkout. Daftar kode kemasan tetap perlu ditinjau secara hukum (T-004).
- [x] T-126 UI master data mobile-first, unit editor, graph preview, barcode, harga, active status. DoD: kopi, mi, beras curah bisa dibuat melalui UI; errors jelas.
  - 29-11-2026: data induk, editor satuan dengan pratinjau susunan, harga dan barcode (`fe-pos`). Playwright membuat kopi, mi dan beras curah lewat layar.

### Epic 4 — Inventory engine (FR-06–08)

- [x] T-130 Migrations inventories, buckets, stock_operations/items, immutable movements. DoD: product create balance zero; no negative balance; indexes.
  - 29-11-2026: tabel, constraint saldo nonnegatif, trigger bucket = saldo, ledger tanpa UPDATE/DELETE untuk role runtime.
- [x] T-131 Transaction-aware inventory service, global lock order, sequence allocation, reconcile. DoD: rollback dan concurrent update tests.
  - 29-11-2026: `inventory.Lock`/`Save`; tes rollback dokumen multi-baris dan dua koreksi bersamaan.
- [x] T-132 POOL conversions and PACKAGED physical buckets, explicit unpack, no repack. DoD: package shortage differs from base shortage.
  - 29-11-2026: `PACKAGE_UNAVAILABLE` terpisah dari `INSUFFICIENT_STOCK`; membuka ke atas ditolak.
- [x] T-133 Weighted-average value engine + cumulative COGS allocation, rounding, zero-stock residual. DoD: BR-08 vectors A/B/C lulus.
  - 29-11-2026: `internal/inventory/rules_test.go`.
- [x] T-134 Opening and adjustment commands, reason and permission, idempotency claim/replay. DoD: duplicate opening/adjustment tidak menambah dua kali.
  - 29-11-2026: `internal/inventory/api_test.go`.
- [x] T-135 Inventory list/detail/movements/unpack UI, low stock, bucket display. DoD: ekuivalen tidak ditampilkan sebagai kemasan utuh.
  - 29-11-2026: daftar, detail, kartu stok, kemasan fisik terpisah dari jumlah setara, stok awal, koreksi, buka kemasan (`fe-pos`, Playwright).
- [x] T-136 Reconciliation job read-only, monitoring mismatch. DoD: deliberate fixture discrepancy detected, no auto mutation.
  - 29-11-2026: `cmd/reconcile` (kode keluar 1 bila selisih). Penjadwalan dan alert adalah tugas operator.

**Gate F1:** Auth and core engine tests pass; SKU, factors, independent prices, packaging, compliance, ledger and costing verified with real PostgreSQL. Stop jika ada invariant gagal.

## F2 — MVP (FR-10–16)

### Epic 5 — Supplier, purchases, cashier shifts

- [x] T-201 Supplier/purchase/purchase_items/payments schemas, supplier CRUD. DoD: referensi supplier dan snapshots benar.
  - 29-11-2026: tabel pembelian, CRUD supplier, snapshot nama supplier tetap setelah diganti.
- [x] T-202 Post purchase atomik: validate unit, acquisition cost, payments, receipt buckets, value ledger, version, idempotency. DoD: fixture receipt Rp750.000/500 sachet.
  - 29-11-2026: `internal/purchasing`; fixture 5 dus Rp750.000 = 500 sachet, retry tidak menggandakan.
- [x] T-203 Purchase UI dan history, payment source REGISTER/EXTERNAL, receipt full. DoD: payment mismatch ditolak; cost visible only authorized.
  - 29-11-2026: supplier, input pembelian, riwayat dan detail; tunai REGISTER/EXTERNAL; pembayaran tidak pas ditolak (Playwright). Biaya hanya tampil dengan purchasing.read.
- [x] T-204 Registers, cashier_sessions, cash_movements migration, unique open indexes. DoD: concurrent open hanya satu berhasil.
  - 29-11-2026: registers, cashier_sessions, cash_movements dan index unik shift terbuka; dua buka shift bersamaan hanya satu berhasil.
- [x] T-205 Open/close shift, cash expected, variance, notes, emergency audit, drawer sufficiency; close-vs-checkout lock. DoD: shift closed menolak transaksi.
  - 29-11-2026: termasuk lock tutup-shift terhadap checkout (diuji bersamaan).
- [x] T-206 Shift UI, opening cash, drawer summary, close flow. DoD: kasir hanya akses shift sendiri.
  - 29-11-2026: buka/tutup shift, hitung kas tanpa melihat angka seharusnya, tutup darurat owner (Playwright). Ringkasan laci hanya modal awal dan kas seharusnya (sesuai API). Tabel semua shift di HP perlu dirapikan.

### Epic 6 — Sales POS

- [x] T-210 Sales/items/payments migrations and snapshots including store/cashier receipt names/address; transaction number sequence. DoD: immutable posted rows.
  - 29-11-2026: tabel, snapshot nama toko/alamat/kasir, nomor `SL-`, baris posted tidak bisa diubah.
- [x] T-211 Quote read-only consistent snapshot, combined demand, price/inventory/policy version, deterministic unpack plan. DoD: no stock mutation on quote.
  - 29-11-2026: quote read-only REPEATABLE READ, rencana buka kemasan deterministik; stok tidak berubah.
- [x] T-212 Checkout orchestration: lock, validate, exact totals, HPP, buckets, stock movements, payments, cash, audit, idempotency response. DoD: all-or-nothing transaction.
  - 29-11-2026: checkout atomik dan idempoten; kegagalan disuntik membatalkan semuanya.
- [x] T-213 Cash/mixed/manual QRIS/transfer, change, references, expected total and non-cash reconciliation SOP. DoD: manual status clearly identified.
  - 29-11-2026: pembayaran manual berlabel `MANUAL`; SOP rekonsiliasi non-tunai di README.
- [x] T-214 POS UI mobile/tablet/desktop, keyboard search/scanner, unit selector, quantity step, merged cart, quote and unpack confirmation. DoD: usable without product photos.
  - 29-11-2026: kasir susunan kartu + keranjang, scan keyboard berurutan, pemilih satuan, step, gabung baris, konfirmasi buka kemasan. Diuji pada 1366x768 dan 390x844; ukuran tablet belum diuji khusus.
- [x] T-215 Payment UI and timeout recovery: disable duplicate click, persist pending request key/body for recovery, re-quote on known conflicts, do not persist session secret. DoD: unknown result never blindly creates second sale.
  - 29-11-2026: klik ganda satu kirim; hasil tidak diketahui disimpan dan dikirim ulang dengan key sama, juga setelah muat ulang; harga/stok usang quote ulang tanpa kirim otomatis.
- [x] T-216 History and receipt endpoint, print 58/80 mm, print failure/reprint. DoD: no duplicate payment/stock writes.
  - 29-11-2026: riwayat, detail, struk 58/80 mm dari snapshot, cetak ulang hanya membaca. Printer fisik belum diuji.

### Epic 7 — Reporting, operations dan release

- [x] T-220 Reports sales, profit, stock and shifts, timezone filters, CSV escape. DoD: report totals reconcile posted data; permission tests.
  - 29-11-2026: `internal/reporting`; zona toko, CSV aman formula, izin per laporan.
- [x] T-221 Dashboard UI, date filters, gross profit (not net), low stock. DoD: empty/loading/error states.
  - 29-11-2026: dashboard dengan filter tanggal zona toko, laba kotor, stok menipis, shift terakhir; keadaan memuat/kosong/gagal (`fe-pos`).
- [ ] T-222 Backup/restore script, encrypted offsite, checksum, schedule, restore drill isolated. DoD: RPO/RTO measured and documented.
  - Sebagian: backup terenkripsi + checksum, restore hanya ke database baru, drill lulus (backup 2 s, restore 3 s untuk 4 MB data uji). Belum: salinan offsite dan penjadwalan (tugas operator); RTO nyata belum diukur pada data dan perangkat produksi.
- [ ] T-223 Structured logs, metrics, readiness, reconciliation alerts; incident runbook. DoD: fail DB readiness, recover and observe.
  - Sebagian: log JSON, readiness, rekonsiliasi dengan kode keluar, runbook di README. Belum: metrics dan alert (di luar spec).
- [ ] T-224 Security review: SQL injection, CSRF, XSS, IDOR, auth rate limit, dependency scans Go/npm, secret detection. DoD: critical/high findings resolved or reviewed.
  - Sebagian: injection, CSRF, IDOR, izin route, rate limit; `npm install` melaporkan 0 kerentanan di frontend. Belum: `govulncheck` untuk backend dan deteksi secret.
- [ ] T-225 Load/concurrency testing (10k SKU, 5 cashiers, 30 lines), evaluate query plans. DoD: targets PRD measured, no oversell.
  - Sebagian: 10.000 SKU, 5 kasir, 30 baris: checkout p95 86 ms (target < 1 s), tanpa oversell. Belum: evaluasi query plan.
- [ ] T-226 E2E Playwright and physical UAT: owner setup → opening/purchase → shift → scan/multi-unit → pay → print → reports → close. DoD: test evidence and owner approval.
  - Sebagian: alur penuh setup, stok awal, pembelian, shift, scan multi-satuan, bayar, cetak, laporan, tutup lulus di Playwright pada 390x844 dan 1366x768. Belum: UAT dengan perangkat fisik dan persetujuan pemilik.
- [ ] T-227 Deployment staging/pilot, migration backup, non-destructive smoke, rollback/restore SOP, operator training. DoD: all MVP gates pass.

**Gate MVP pilot:** seluruh MUST F1/F2, critical acceptance tests, backup/restore, security dan policy review lulus. Pilot only dengan SOP untuk transaksi salah; produksi penuh setelah F3 return/correction minimum siap dan kebutuhan wajib toko dipenuhi.

## F3 — Inventory & finance extension (FR-17–20)

- [x] T-301 Desain detail reversal/retur, refund limits, physical disposition, purchase refund/carrying-cost difference, net reports; review accounting. Output: ADR, API, migration update.
- [x] T-302 Implement sale/purchase returns immutable, cumulative limits, audit, concurrent protection; tests partial/full/retry. Gate produksi penuh untuk koreksi operasional.
  - 29-11-2026: retur penjualan, retur supplier, koreksi harga beli (lihat Evidence). Review akuntansi atas pembagian selisih koreksi harga belum dilakukan pihak akuntansi.
- [ ] T-303 Stock opname snapshot/version, recount conflicts, approval and adjustments.
- [ ] T-304 Customers, receivables/payables, partial settlement, credit limits, allocation and history; no duplicate revenue at settlement.
- [ ] T-305 Expenses, authorized cash in/out, discounts and net sale snapshots, report P&L operational. Tax treatment reviewed first.
  - Sebagian 29-11-2026: kas masuk/keluar dan laba setelah biaya dari laci. Belum: diskon, biaya di luar laci, tinjauan pajak.
- [ ] T-306 UAT retur, koreksi, stock opname, bon dan pelunasan; migrate upgrade with historical checksum/reconciliation; full rollout sign-off.

## F4 — Advanced (FR-21)

- [ ] T-401 Batch/lot/expiry, FEFO, recall and physical migration plan.
- [ ] T-402 Customer-group pricing, price precedence and validity periods.
- [ ] T-403 Payment gateway verified webhook/signature/idempotency and pending/settlement state machine.
- [ ] T-404 Native printer integration only if browser print insufficient; hardware matrix.
- [ ] T-405 Offline sync design, stock reservation/conflict policy, local encryption, audit and crash recovery; no unsupported offline checkout.
- [ ] T-406 Restock suggestions, product performance, optional barcode generator.

## F5 — SaaS (optional)

- [ ] T-501 Validate market, tenancy and multi-store requirements; threat model isolation.
- [ ] T-502 Tenant/store schema, authorization, migration, transfer inventory, per-store pricing and reporting.
- [ ] T-503 Subscription, tenant provisioning, backup/restore isolation, billing and support; independent security tests.

## Acceptance test matrix (mandatory F1/F2)

| Test | Requirement / rule | Given / When / Then | Status (29-11-2026) |
|---|---|---|---|
| AT-01 | FR-01 / BR-14 | Cashier calls admin price endpoint or profit report → 403; sale response excludes HPP. | ✅ Lulus |
| AT-02 | FR-03 / BR-02 | Base factor not 1, cycle, dimension mismatch, invalid step, excess precision → reject. | ✅ Lulus |
| AT-03 | FR-04 / BR-03 | Set sachet 2000, renceng 18000, dus 165000 → all independent; update price then checkout old quote → 409. | ✅ Lulus |
| AT-04 | FR-05 | Duplicate barcode rejected; leading-zero barcode resolves correct unit. | ✅ Lulus |
| AT-05 | FR-06/07 / BR-04/08 | Buy 5 dus cost 750000; explicit unpack then sell 1 dus+2 renceng+3 sachet → qty 377; buckets 3/7/7; COGS 184500; value 565500; revenue 207000; profit 22500. | ✅ Lulus |
| AT-06 | BR-04 | 120 loose sachets but no dus; request 1 dus → PACKAGE_UNAVAILABLE; no mutation. | ✅ Lulus |
| AT-07 | BR-02/08 | POOL 3000 g value 37000; sell 0.25 kg → 250 g issued, COGS 3083; sell remaining → value zero. | ✅ Lulus |
| AT-08 | BR-06 | Two checkouts for last unit, same version, different keys → one success, one conflict; no negative quantity. | ✅ Lulus |
| AT-09 | BR-06 | Inject failure after stock/payment writes before commit → all rolled back, no completed key. | ✅ Lulus |
| AT-10 | BR-06 | Same key/body repeated and concurrent → one sale and identical committed response; altered body → 409. | ✅ Lulus |
| AT-11 | BR-10 | Cash tender 210000 applied 207000 → change 3000; cash drawer +207000; mixed payments exact; mismatch rejected. | ✅ Lulus |
| AT-12 | BR-09 | Restricted sale disabled, barred unit, missing attestation or ineligible buyer → reject; direct API cannot bypass. | ✅ Lulus |
| AT-13 | BR-11 | Open shift 200000, sale 207000 cash → expected 407000; actual 406000 requires note and variance -1000. | ✅ Lulus |
| AT-14 | BR-06/11 | Close concurrent checkout → serialization, either sale included in close or sale rejected; no posting after close. | ✅ Lulus |
| AT-15 | FR-13 | Printer failure and reprint → transaction/stock unchanged. | ✅ Lulus (sisi API; printer di luar cakupan) |
| AT-16 | BR-03/12 | Change master price/name after sale → receipt and historic profit unchanged. | ✅ Lulus |
| AT-17 | NFR-04 | Sale at UTC 17:00 maps to next local date Asia/Jakarta; boundaries not duplicated. | ✅ Lulus |
| AT-18 | NFR-05 | Restore backup to new DB; schema, row counts, ledger/buckets/payments match. | ✅ Lulus |
| AT-19 | FR-08 / BR-05 | Opening twice denied, adjustment without reason denied, negative OUT rejected. | ✅ Lulus |
| AT-20 | BR-04/06 | Quote proposes unpack; another sale changes stock; checkout stale version rejected, no silent plan substitution. | ✅ Lulus |
| AT-21 | BR-07 | Decimal/money overflow, float/exponent, duplicate unit line, rounded zero line → reject; allocation residual exact. | ✅ Lulus |
| AT-22 | NFR-03 | Missing CSRF, revoked session, IDOR, injection payload, forbidden field → appropriate error; no secrets in logs. | ✅ Lulus |
| AT-23 | FR-10 / BR-10 | Cash purchase REGISTER exceeding drawer rejected; EXTERNAL purchase not counted in drawer. | ✅ Lulus |
| AT-24 | FR-06 | Reconciliation matches ledger sum, bucket invariant and value after all fixtures; deliberately corrupt test fixture detected. | ✅ Lulus |
| AT-25 | FR-07 | Physically opened pack after failed checkout → standalone unpack recorded with audit, new quote required. | ✅ Lulus |
| AT-26 | FR-09 | Policy changes concurrently with checkout; lock/version ensures either old valid transaction completed before change or reject under new policy. | ✅ Lulus |
| AT-27 | FR-02/03 | Change conversion after transaction or deactivate unit with positive bucket → reject; update price allowed. | ✅ Lulus |
| AT-28 | NFR-07 | Mobile and desktop screen, keyboard scanner, touch checkout, printed 58/80 mm receipt validated. | 🟡 Sebagian: tata letak HP/laptop, scan keyboard dan tombol cetak teruji di browser; perangkat dan printer 58/80 fisik belum |
| AT-29 | NFR-05 | Migration fresh/upgrade/re-run; unchanged historical snapshots, constraints present, no-op repeat. | 🟡 Sebagian: fresh dan re-run; uji upgrade ditunda (spec 5.2) |
| AT-30 | FR-12 | Response lost after commit → retry same key returns prior receipt, no duplicate. | ✅ Lulus |

## Evidence template

```text
Task ID:
PR / Commit:
Environment / DB migration version:
Test command:
Expected result:
Actual result:
Evidence (log / screenshot / test report):
Known limitation:
Reviewer:
Status: TODO / IN_PROGRESS / BLOCKED / DONE
```

## Evidence

### Tahap 1 — 29 November 2026

```text
Task ID: T-103, T-110, T-111 (selesai); T-101, T-102, T-104, T-105, T-112, T-114, T-120, T-204, T-223 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), migrations/main.sql
Test command: go vet ./... && go test ./... ; go test -race ./... di container golang:1.26
Expected result: semua paket ok
Actual result: semua paket ok
Evidence: smoke test dari volume kosong (bootstrap owner, login, GET /settings/store, Swagger 200)
Known limitation: CI GitHub belum dijalankan; AT-22 dan AT-29 baru sebagian (IDOR/injection dan uji upgrade belum)
Reviewer: belum ada (review independen dijadwalkan setelah tahap terakhir)
Status: IN_PROGRESS
```

### Tahap 2 — 29 November 2026

```text
Task ID: T-120, T-121, T-122 (selesai); T-114, T-123, T-124, T-125 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), migrations/main.sql
Test command: go vet ./... && go test ./... ; go test -race ./... di container golang:1.26
Expected result: semua paket ok
Actual result: semua paket ok; AT-02 dan AT-04 teruji
Evidence: internal/catalog/*_test.go
Known limitation: AT-03, AT-12 dan AT-27 baru sebagian (checkout dan mutasi stok belum ada)
Reviewer: belum ada
Status: IN_PROGRESS
```

### Tahap 3 — 29 November 2026

```text
Task ID: T-130, T-131, T-132, T-133, T-134, T-136 (selesai); T-135 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), migrations/main.sql
Test command: go vet ./... && go test ./... ; go test -race ./... di container golang:1.26
Expected result: semua paket ok
Actual result: semua paket ok; AT-06, AT-19, AT-24 dan vektor BR-08 A/B/C teruji
Evidence: internal/inventory/*_test.go ; cmd/reconcile bersih di stack Compose
Known limitation: Gate F1 belum penuh — penolakan produk terbatas saat quote/checkout (T-125) baru ada di tahap 5
Reviewer: belum ada
Status: IN_PROGRESS
```

### Tahap 4 — 29 November 2026

```text
Task ID: T-201, T-202, T-204 (selesai); T-203, T-205 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), migrations/main.sql
Test command: go vet ./... && go test ./... ; go test -race ./... di container golang:1.26
Expected result: semua paket ok
Actual result: semua paket ok; AT-23 teruji, AT-13 sebagian
Evidence: internal/cashier, internal/purchasing, internal/payments; cmd/reconcile bersih di stack Compose
Known limitation: kas dari penjualan belum ada
Reviewer: belum ada
Status: IN_PROGRESS
```

### Tahap 5 — 29 November 2026

```text
Task ID: T-123, T-125, T-205, T-210, T-211, T-212 (selesai); T-112, T-213, T-216 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), migrations/main.sql
Test command: go vet ./... && go test ./... ; go test -race ./... di container golang:1.26
Expected result: semua paket ok
Actual result: semua paket ok; AT-03, 05, 07-16, 20, 21, 25, 26, 30 teruji
Evidence: internal/sales/*_test.go ; cmd/reconcile bersih di stack Compose
Known limitation: gate F1 sudah terpenuhi; laporan, backup dan uji beban belum
Reviewer: belum ada
Status: IN_PROGRESS
```

### Tahap 6 — 29 November 2026

```text
Task ID: T-112, T-114, T-124, T-213, T-220 (selesai); T-102, T-222, T-223, T-224, T-225 (sebagian)
PR / Commit: belum di-commit (branch rebuild-backend)
Environment / DB migration version: Go 1.26.0, PostgreSQL 17 (Docker), Windows 11, migrations/main.sql
Test command: go vet ./... && go test -race ./... (container golang:1.26); cmd/loadtest; drill backup/restore; smoke dari volume kosong
Expected result: semua lulus
Actual result: semua lulus; AT-01, 17, 18, 22 teruji; pencarian p95 39 ms, checkout p95 86 ms
Evidence: docs/superpowers/plans/2026-11-29-backend-rebuild-evidence.md
Known limitation: CI belum dijalankan di GitHub; pemindaian dependency belum dijalankan; AT-29 (upgrade) ditunda
Reviewer: review independen 29-11-2026 (0 critical, 3 important diperbaiki, 8 minor ditunda)
Status: IN_PROGRESS
```

### Frontend tahap 1 — 29 November 2026

```text
Task ID: T-101, T-113 (selesai); T-105 (sebagian)
PR / Commit: belum di-commit (fe-pos branch rebuild-frontend)
Test command: npm run check ; npm run test:e2e ; go test ./... di be-pos
Expected result: semua lulus
Actual result: 31 tes unit, 7 skenario Playwright, build Next dan image Docker lulus
Known limitation: layar selain login masih placeholder
Reviewer: belum ada
Status: IN_PROGRESS
```

### Frontend tahap 2 — 29 November 2026

```text
Task ID: T-126, T-135 (selesai)
PR / Commit: belum di-commit (fe-pos branch rebuild-frontend)
Test command: npm run check ; npm run test:e2e
Expected result: semua lulus
Actual result: 48 tes unit, 13 skenario Playwright lulus; tampilan diperiksa lewat tangkapan layar
Known limitation: uji di HP asli belum; kasir, pembelian, shift, laporan dan pengaturan belum ada
Reviewer: belum ada
Status: IN_PROGRESS
```

### Frontend tahap 3 — 29 November 2026

```text
Task ID: T-203, T-206 (selesai)
PR / Commit: belum di-commit (fe-pos branch rebuild-frontend)
Test command: npm run check ; npm run test:e2e
Expected result: semua lulus
Actual result: 54 tes unit, 16 skenario Playwright lulus
Known limitation: tabel semua shift di lebar HP harus digeser; hitung kas buta hanya di sisi layar
Reviewer: belum ada
Status: IN_PROGRESS
```

### Frontend tahap 4 — 29 November 2026

```text
Task ID: T-214, T-215, T-216 (selesai)
PR / Commit: belum di-commit (fe-pos branch rebuild-frontend)
Test command: npm run check ; npm run test:e2e
Expected result: semua lulus
Actual result: 66 tes unit, 20 skenario Playwright (termasuk AT-05 dari layar dan respons hilang tanpa penjualan ganda)
Known limitation: scanner dan printer fisik belum diuji
Reviewer: belum ada
Status: IN_PROGRESS
```

### Frontend tahap 5 — 29 November 2026

```text
Task ID: T-221 (selesai); T-102, T-224, T-226 (sebagian)
PR / Commit: belum di-commit (fe-pos branch rebuild-frontend)
Test command: npm run check ; npm run test:e2e ; docker build
Expected result: semua lulus
Actual result: 72 tes unit, 22 skenario Playwright (alur penuh HP dan laptop, axe tanpa pelanggaran serius), image web berjalan
Known limitation: perangkat fisik, HTTPS/LAN dan UAT belum
Reviewer: review independen 29-11-2026 (1 critical, 7 important diperbaiki; 7 minor ditunda); setelah perbaikan 91 tes unit dan 23 skenario Playwright lulus
Status: IN_PROGRESS
```

### Audit kelengkapan fitur — 29 November 2026

Hasil: [audit-fitur.md](audit-fitur.md). Pembacaan dokumen dan kode, tanpa perubahan kode; tidak ada task yang dicentang atau dibuka kembali.

### Ganti password dan pencarian riwayat — 29 November 2026

```text
Task ID: audit-fitur A4, A5 (di luar daftar task F1/F2); rencana docs/superpowers/plans/2026-11-29-account-search.md
PR / Commit: belum di-commit
Test command: go vet ./... && go test ./... ; npm run check ; npm run test:e2e
Expected result: semua lulus
Actual result: semua paket Go ok; 99 tes unit frontend, build ok; 26 skenario Playwright lulus dua kali
Known limitation: perangkat HP asli belum; lihat minor yang ditunda di bawah
Reviewer: review independen 29-11-2026: 0 critical, 2 important (diperbaiki dengan tes), minor ditunda: balapan login saat ganti password (juga pada reset), zona waktu dimuat tiap daftar, panjang password dihitung byte, pesan sukses tidak hilang, batal saat permintaan berjalan, percobaan salah tidak diaudit, e2e dapat meninggalkan password admin bila gagal di tengah, daftar berkedip saat saringan berubah
Status: DONE
```

Satu tes e2e lama (sesi hilang) ternyata bergantung pada waktu; dibuat menunggu halaman selesai memuat.

### Retur, koreksi pembelian, kas masuk/keluar — 29 November 2026

```text
Task ID: T-301, T-302 (selesai); T-305 (sebagian); audit-fitur A1, A2, A3
PR / Commit: belum di-commit
Test command: go vet ./... && go test ./... ; go test -race (sales, purchasing, cashier, reporting) ; npm run check ; npm run test:e2e
Expected result: semua lulus
Actual result: semua paket Go ok (tanpa cache); race ok; 119 tes unit frontend, build ok; 30 skenario Playwright lulus
Known limitation: perangkat fisik belum diuji (database dev sudah dibuat ulang 29-11-2026 dengan persetujuan pemilik)
Reviewer: review independen 29-11-2026: 0 critical, 2 important; retur ganda (dinaikkan menjadi critical), kas shift tertutup, laci terpilih diam-diam dan peringatan retur supplier diperbaiki dengan tes; sisanya ditunda: daftar laci basi setelah SHIFT_CLOSED, cetak bukti di HP belum diuji, pesan galat pratinjau menyesatkan, pembagian selisih tidak dikunci saat simpan, beberapa celah rekonsiliasi, kolom tabel laba, refund dan koreksi laci tidak terdaftar per shift
Status: IN_PROGRESS
```

### Impor produk dan stok awal — 29 November 2026

```text
Task ID: audit-fitur A6 (di luar daftar task F1/F2); rencana docs/superpowers/plans/2026-11-29-product-import.md
PR / Commit: belum di-commit
Test command: go vet ./... && go test ./... ; npm run check ; npm run test:e2e
Expected result: semua lulus; 2.000 baris di bawah batas server 60 s
Actual result: semua paket Go ok (tanpa cache); 124 tes unit frontend, build ok; 31 skenario Playwright lulus; 2.000 baris 13 s di jaringan Compose
Known limitation: hanya diuji dengan berkas buatan pustaka, belum dengan berkas yang disimpan Excel/Google Sheets/LibreOffice asli
Reviewer: review independen 29-11-2026: 0 critical, 4 important diperbaiki dengan tes (aturan susunan satuan baru ketahuan saat simpan, penyaring kata bisa dilewati, notasi ilmiah di sel teks, celah tes) ditambah 2 minor yang dinaikkan (sel tanggal/persen, galat rumus); ditunda: rumus tanpa nilai tersimpan dibaca kosong, peringatan dipotong 200 tanpa jumlah, 422 saat simpan tanpa rincian, 403 stok tanpa penjelasan, audit hanya satu ringkasan, uji 2.000 baris tidak lewat server HTTP
Status: IN_PROGRESS
```

### SOP kasir — 29 November 2026

```text
Task ID: audit-fitur A7; syarat PRD bagian 12 "SOP kasir tersedia"
PR / Commit: belum di-commit
Test command: render A4 lewat Chromium; perintah rekonsiliasi dijalankan di container
Expected result: 5 halaman tanpa terpotong; rekonsiliasi bersih
Actual result: sesuai
Known limitation: belum dicoba kasir sungguhan; belum disetujui pemilik; aplikasi belum bisa mencetak daftar harga untuk saat sistem mati
Status: IN_PROGRESS
```

### Data contoh — 29 November 2026

```text
Task ID: permintaan pemilik (cmd/seed)
PR / Commit: belum di-commit
Test command: go test ./internal/seed ./internal/importer
Expected result: 7 akun, semua role tercakup, barang dan stok konsisten, jalan ulang tidak menggandakan
Actual result: sesuai; database dev berisi 7 akun dan 37 barang, rekonsiliasi bersih
Known limitation: harga dan modal karangan; tidak memuat barang terbatas, pembelian atau penjualan
Status: DONE
```

### Audit per fitur dan daya saing — 30 November 2026

Hasil: [audit-kompetitif.md](audit-kompetitif.md). Pembacaan kode dan pencarian web, tanpa perubahan kode.

### Fondasi banyak toko (proyek 1 dari 4) — 30 November 2026

Rancangan: [spec](superpowers/specs/2026-11-30-multi-tenant-foundation-design.md) · [rencana](superpowers/plans/2026-11-30-multi-tenant-foundation.md).

- [x] Migrasi bernomor; lingkup usaha per koneksi; RLS dan foreign key komposit
- [x] Masuk dengan kode toko atau email; pemisahan diuji lewat API dan skema
- [x] Perintah `business` (create, reset-owner, status), rekonsiliasi per usaha, dua usaha contoh
- [x] Batas masuk per alamat; produksi wajib `TRUSTED_PROXIES`
- [x] Layar: dua cara masuk, nama usaha, kode toko di pengaturan
- [x] Uji beban 200 usaha
- [x] Tes race, review akhir (1 temuan penting dan 2 lainnya diperbaiki)
- [x] Cadangan dan pemulihan dicoba dengan struktur baru
- [x] Peralihan database `pos`: database lama dihapus atas permintaan pemilik, dua toko contoh, api dibangun ulang

```text
Task ID: fondasi banyak toko, Tugas 1-8
PR / Commit: belum di-commit
Test command: go test ./...; npm run check; npm run test:e2e; cmd/loadtest -others 200
Expected result: lulus; pencarian p95 < 300 ms; checkout 30 baris p95 < 1 s
Actual result: lulus (18 paket Go termasuk -race, 136 tes unit, 32 tes E2E); pencarian p95 45 ms; checkout p95 166 ms; 0 selisih pada 201 usaha
Known limitation: satu cabang per usaha; belum ada dashboard superadmin; angka beban dari satu mesin pengembangan
Status: DONE
```

## Definition of Done (per task)

- [ ] Acceptance criteria and linked BR/FR satisfied; relevant docs/OpenAPI updated.
- [ ] Unit/integration tests pass, relevant E2E and negative/concurrency tests added.
- [ ] No destructive migration without backup/upgrade plan; DB constraints validated.
- [ ] RBAC, errors, audit and sensitive data redaction reviewed.
- [ ] Code reviewed, CI green, evidence recorded; blockers disclosed.
