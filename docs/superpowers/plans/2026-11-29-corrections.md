# Retur, Koreksi Pembelian dan Kas Masuk/Keluar Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Kesalahan jual, kesalahan beli dan uang yang keluar dari laci tercatat sebagai dokumen baru, dengan stok, kas, HPP dan laba tetap benar.

**Architecture:** Dokumen pembalik bernomor di tabel sendiri; dokumen asal tidak disentuh. Backend: perluasan modul `cashier`, `sales`, `purchasing`, `reporting`. Frontend: dialog pada layar shift, rincian nota dan rincian pembelian.

**Tech Stack:** Go 1.26, Gin, pgx, PostgreSQL 17; Next.js 16, React 19, TanStack Query, decimal.js; Vitest, Playwright.

**Spec:** [2026-11-29-corrections-design.md](../specs/2026-11-29-corrections-design.md)

## Global Constraints

- **Tanpa commit.** Skema hanya di `migrations/main.sql` (satu file). Database dev `pos` **tidak** dibuat ulang tanpa persetujuan pengguna; tes memakai database sekali pakai, e2e memakai `pos_e2e`.
- Uang `num.Money` (rupiah bulat, string di JSON); kuantitas `num.Qty`. Pembulatan half-up kumulatif.
- Setiap POST dokumen: `Idempotency-Key`, satu transaksi, alasan wajib (maks 500), audit.
- Urutan lock: idempotency → shift → produk (via `inventory.Lock`) → inventory → bucket. Dokumen asal **tidak** di-lock (`pos_app` tanpa UPDATE).
- Izin: `sales.return`, `cash.record`, `purchasing.correct`; role `RETUR` (+`sales.read.all`), `KAS`, `KOREKSI`; OWNER semua. Pemegang izin boleh memakai shift terbuka milik siapa pun.
- Nomor: `KS-`, `SR-`, `PR-`, `PC-` diikuti 6 digit.
- Teks layar Indonesia, target sentuh 44 px.
- Tes backend: `export TEST_DATABASE_URL='postgres://pos_owner:pos_owner@127.0.0.1:5434/pos?sslmode=disable'`.

## Review Focus

1. Dua retur bersamaan atas baris yang sama: hanya sebatas jumlah asli yang berhasil (Task 3, Task 4).
2. Harga produk sudah berubah setelah penjualan: retur memakai harga nota (Task 3).
3. Retur bertahap sampai penuh: jumlah uang tepat sama dengan nilai baris (Task 3).
4. Uang keluar melebihi kas laci: ditolak tanpa perubahan apa pun (Task 2, Task 3).
5. Shift ditutup antara layar dibuka dan tombol ditekan: `SHIFT_CLOSED`, tidak tercatat (Task 2).

---

### Task 1: Skema, izin dan daftar shift terbuka

**Files:** Modify `migrations/main.sql`, `internal/cashier/{session.go,handler.go}`, `internal/app/security_test.go`; Test `internal/cashier/open_list_test.go`.

**Interfaces — Produces:**
- Tabel `cash_entries`, `sale_returns`/`_items`/`_payments`, `purchase_returns`/`_items`/`_payments`, `purchase_corrections`/`_items`; sequence `cash_entry_number_seq`, `sale_return_number_seq`, `purchase_return_number_seq`, `purchase_correction_number_seq`. `stock_movements.source_type` + `SALE_RETURN|PURCHASE_RETURN|PURCHASE_CORRECTION`; `cash_movements.source_type` + `CASH_ENTRY|SALE_RETURN|PURCHASE_RETURN|PURCHASE_CORRECTION`. Semua tabel baru: `REVOKE UPDATE, DELETE` untuk `pos_app`.
- `cashier.LockAnyOpenSession(ctx, tx, id) (Session, error)` dan `cashier.RequireCash(ctx, tx, sessionID, amount) error` (`INSUFFICIENT_DRAWER_CASH`).
- `GET /cashier/sessions/open` → `[{id, register_code, cashier_name, opened_at}]`, `Require(sales.return, cash.record, purchasing.correct)`.

- [ ] Tulis tes: OWNER melihat shift kasir (tanpa field `*cash*`); CASHIER 403; role `RETUR`, `KAS`, `KOREKSI` ada dan 200; shift tertutup tidak muncul. Jalankan, harus gagal (role/route belum ada).
- [ ] Skema + seed + handler; matriks route. `go test ./internal/cashier/ ./internal/app/ ./internal/platform/...` ok.

### Task 2: Kas masuk/keluar (backend)

**Files:** Create `internal/cashier/entries.go`, `entries_test.go`; Modify `checks.go`, `security_test.go`.

**Interfaces — Produces:**
- `POST /cash-entries` `{cashier_session_id, kind, amount_rp, note}`; `kind` = `EXPENSE|BANK_DEPOSIT|OWNER_DRAW` (OUT) | `CAPITAL_IN` (IN). 201 `Entry{id, number, cashier_session_id, kind, direction, amount_rp, note, actor_name, posted_at, reverses_id, reversed}`.
- `POST /cash-entries/{id}/reverse` `{note}` → 201 `Entry` berarah kebalikan.
- `GET /cash-entries?cashier_session_id=` → semua entri shift; boleh `cash.record`, pemilik shift, atau `cashier.emergency_close`.

- [ ] Tes (modal laci 200000): EXPENSE 20000 → expected 180000; CAPITAL_IN 50000 → 230000; OUT 300000 → 409 `INSUFFICIENT_DRAWER_CASH` dan expected tetap; amount 0 / note kosong / kind salah → 422; CASHIER tanpa izin → 403, GET shift sendiri 200, shift orang lain 404; reverse mengembalikan expected, reverse kedua 409, reverse atas reversal 422; setelah shift ditutup: entry dan reverse → 409 `SHIFT_CLOSED`; key sama diulang → satu entri; key sama untuk reverse entri berbeda → 409; `inventory.Reconcile(..., cashier.Checks...)` kosong. Jalankan, gagal.
- [ ] Implementasi + check `cash_entry_movement`. Tes ok.

### Task 3: Retur penjualan (backend)

**Files:** Create `internal/sales/returns.go`, `returns_test.go`, `internal/payments/refund.go`, `refund_test.go`, `internal/platform/num/portion.go`, `portion_test.go`; Modify `history.go` (id baris, `returned_qty`, `returns`), `checks.go`, `security_test.go`.

**Interfaces — Produces:**
- `num.Portion(total Money, done, add, whole decimal.Decimal, already Money) Money` = `round(total×(done+add)/whole) − already`.
- `payments.ValidateRefund(total, in)` (satu tunai, tanpa `tendered`, non-tunai wajib referensi; total 0 → harus kosong).
- `POST /sales/{id}/returns/preview` `{items:[{sale_item_id, quantity, condition}]}` → `{total_rp, items:[{sale_item_id, quantity, condition, refund_rp}]}`; `condition` = `SELLABLE|DAMAGED`.
- `POST /sales/{id}/returns` `{reason, items, expected_total_rp, cashier_session_id, payments}` → 201 `SaleReturn{id, number, sale_id, posted_at, actor_name, reason, total_rp, items, payments}`. `cashier_session_id` wajib tepat bila ada tunai. Izin `sales.return`.
- `GET /sales/{id}` → `items[].id`, `items[].returned_qty`, `returns[]`.

- [ ] Tes `Portion`: total 10000, whole 3 → bertahap 3333, 3334, 3333.
- [ ] Tes API (nota campuran 207000; baris renceng 2 @18000, HPP 30000): retur 1 renceng SELLABLE → 18000, stok +10 sachet pada bucket renceng, nilai +15000, expected kas turun 18000; harga renceng diubah dulu menjadi 19000, refund tetap 18000; DAMAGED → stok tidak berubah, `loss_rp` = HPP; melebihi sisa → 422; baris dibagi SELLABLE+DAMAGED dalam satu dokumen dihitung kumulatif; `expected_total_rp` beda → 409 `RETURN_CHANGED`; pembayaran ≠ total → 422 `PAYMENT_MISMATCH`; tunai > kas laci → 409 dan tidak ada baris; QRIS tanpa shift → 201, kas tetap; produk nonaktif boleh; CASHIER → 403; `RETUR`+CASHIER boleh meretur nota kasir lain; key diulang → satu; key sama untuk nota lain → 409; dua retur bersamaan atas sisa 1 → tepat satu 201; role runtime (testkit memakai `pos_app`); rekonsiliasi kosong. Jalankan, gagal.
- [ ] Implementasi + checks (`sale_return_limit`, `sale_return_totals`, `sale_return_cash`). `go test ./internal/sales/ ./internal/payments/ ./internal/platform/...` ok.

### Task 4: Retur supplier dan koreksi harga (backend)

**Files:** Create `internal/purchasing/{returns.go,correction.go,returns_test.go,correction_test.go}`; Modify `inventory/rules.go` (`Revalue`), `payments/refund.go`, `purchase.go` (detail), `security_test.go`.

**Interfaces — Produces:**
- `(*inventory.State).Revalue(kind string, itemID, unitID uuid.UUID, delta num.Money) (Movement, error)` (jumlah 0; nilai ≥ 0 dan 0 bila stok 0).
- `payments.ValidateSupplierRefund(total, in)` (tunai: `cash_source` `REGISTER|EXTERNAL`).
- `POST /purchases/{id}/returns/preview` `{items:[{purchase_item_id, quantity}]}` → `{refund_rp, items}`; `POST /purchases/{id}/returns` `{reason, items, expected_refund_rp, cashier_session_id, payments}`.
- `POST /purchases/{id}/corrections/preview` `{items:[{purchase_item_id, new_cost_rp, expected_cost_rp}]}` → `{delta_rp, inventory_delta_rp, variance_rp}`; `POST /purchases/{id}/corrections` `{reason, items, settlement: REGISTER|EXTERNAL, cashier_session_id}`.
- `GET /purchases/{id}` → `items[].returned_qty`, `items[].effective_cost_rp`, `returns[]`, `corrections[]`.

- [ ] Tes retur: beli 5 dus 750000, retur 1 dus → refund 150000, nilai keluar 150000; dengan pembelian kedua 5 dus 1000000 lebih dulu, retur 1 dus dari yang pertama → refund 150000, nilai 175000 (selisih −25000); dus sudah dibuka → 409 `PACKAGE_UNAVAILABLE`; melebihi beli → 422; baris Rp0 → 201 tanpa pembayaran; refund tunai REGISTER menambah kas; ADMIN → 403, ADMIN+KOREKSI → 201; bersamaan → satu.
- [ ] Tes koreksi: beli 5 dus tercatat 75000, jual 1 dus, koreksi menjadi 750000 → delta 675000, persediaan 540000, selisih 135000, nilai stok 600000, HPP nota lama tetap; stok 0 → semua selisih; delta negatif tidak membuat nilai < 0; dua baris produk sama (Q=1000, stok 400) → masing-masing 40%; koreksi kedua memakai harga berlaku; `expected_cost_rp` usang → 409; delta 0 → 422; baris sudah diretur → 409 `LINE_RETURNED`; REGISTER naik harga = kas keluar (dan ditolak bila kurang), turun = kas masuk; retur setelah koreksi memakai harga baru; rekonsiliasi kosong. Jalankan, gagal.
- [ ] Implementasi + checks. `go test ./internal/purchasing/ ./internal/inventory/ ./internal/payments/` ok.

### Task 5: Laporan

**Files:** Modify `internal/reporting/handler.go`, `cmd/reconcile/main.go`; Test `internal/reporting/corrections_test.go`.

**Interfaces — Produces:**
- `SalesReport`: `gross_rp`, `return_rp`, `total_rp` (bersih), `payment_breakdown` bersih, `daily[]` dengan field yang sama.
- `ProfitReport` (+`daily[]`): `revenue_rp`, `cogs_rp` (bersih), `gross_profit_rp`, `damaged_loss_rp`, `purchase_variance_rp` (positif = untung), `expense_rp`, `net_after_rp` = `gross − damaged − expense + variance`. CSV memuat kolom baru.

- [ ] Tes: skenario nota 207000/HPP 184500, retur layak 1 renceng (18000/15000), retur rusak 1 sachet (2000/1500), biaya 20000, dibatalkan 5000 dari biaya kedua → angka tepat; dokumen tanggal lain muncul pada harinya sendiri, hari penjualan tidak berubah; setor bank tidak masuk biaya. Gagal.
- [ ] Implementasi; `go test ./...` ok; `sh scripts/swagger.sh`; `npm run gen:api`.

### Task 6: Layar kas

**Files:** Create `fe-pos/src/features/shift/CashEntries.tsx`, `OpenShiftSelect.tsx`, `cash.test.tsx`; Modify `MyShift.tsx`, `ShiftList.tsx`, `lib/pending`, `features/settings` (nama role bila perlu).

- [ ] Tes: tanpa `cash.record` tidak ada tombol; catat biaya mengirim body dan `Idempotency-Key`; batalkan meminta keterangan; respons hilang masuk daftar belum pasti. Gagal → implementasi → `npx vitest run` ok.

### Task 7: Layar retur penjualan

**Files:** Create `fe-pos/src/features/sales/ReturnDialog.tsx`, `return.test.tsx`; Modify `app/(app)/penjualan/[id]/page.tsx`, `History.tsx`.

- [ ] Tes: tombol **Retur** hanya dengan izin dan sisa > 0; pratinjau memakai nilai server; tunai memerlukan pilihan shift; QRIS memerlukan referensi; body tepat; daftar retur tampil; bukti retur bisa dicetak. Gagal → implementasi → ok.

### Task 8: Layar retur supplier dan koreksi harga

**Files:** Create `fe-pos/src/features/purchasing/{ReturnDialog.tsx,CorrectionDialog.tsx,corrections.test.tsx}`; Modify `History.tsx`.

- [ ] Tes: izin; pratinjau koreksi menampilkan bagian stok dan selisih; body tepat; riwayat tampil. Gagal → implementasi → ok.

### Task 9: Layar laporan, e2e, dokumentasi

**Files:** Modify `features/reports/{Reports,Dashboard}.tsx`, `features/inventory/InventoryDetail.tsx` (label mutasi); Create `fe-pos/tests/e2e/x-corrections.spec.ts`; docs `api-specification.md`, `business-rules.md`, `database-design.md`, README keduanya, `task-checklist.md` (T-301, T-302, sebagian T-305), `audit-fitur.md`.

- [ ] E2E: kas keluar → retur 1 barang tunai → koreksi harga → laporan laba menampilkan baris baru → tutup shift cocok; di 390 px dialog retur tanpa gulir samping; axe tanpa pelanggaran serius.
- [ ] `go vet ./... && go test ./...`, `npm run check`, `npm run test:e2e`, tes race di Docker untuk `sales`, `purchasing`, `cashier`.
- [ ] Review independen, satu putaran perbaikan. Minta persetujuan membuat ulang database `pos`.
