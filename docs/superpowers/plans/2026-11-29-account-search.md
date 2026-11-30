# Ganti Password dan Pencarian Riwayat Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna bisa mengganti password sendiri, dan riwayat penjualan serta pembelian bisa dicari.

**Architecture:** Satu endpoint baru di modul `auth`; parameter `search`, `from`, `to` pada dua daftar yang sudah memakai `db.Filter` + `db.ListNewest`. Frontend menambah satu dialog dan satu komponen saringan yang dipakai dua layar.

**Tech Stack:** Go 1.26, Gin, pgx; Next.js 16, React 19, TanStack Query; Vitest, Playwright.

**Spec:** [docs/superpowers/specs/2026-11-29-account-search-design.md](../specs/2026-11-29-account-search-design.md)

## Global Constraints

- **Tidak ada commit** di kedua repo. Langkah "Commit" ditiadakan; perubahan dibiarkan di working tree.
- Tanpa perubahan `migrations/main.sql`.
- Backend di `d:\project\be-pos`, frontend di `D:\project\fe-pos`. Container proyek lain tidak disentuh.
- Password 10 sampai 128 karakter, tidak dipangkas spasinya, tidak pernah masuk log atau audit.
- Password lama salah dijawab 422, bukan 401.
- `search` maksimal 50 karakter; `%` dan `_` literal. Tanggal `YYYY-MM-DD` menurut zona toko, inklusif.
- Teks layar dan pesan galat berbahasa Indonesia; target sentuh minimal 44 px.
- Tes backend: `export TEST_DATABASE_URL='postgres://pos_owner:pos_owner@127.0.0.1:5434/pos?sslmode=disable'`.

## Review Focus

1. Password lama salah: pengguna tetap masuk dan melihat pesan, tidak terlempar ke login (Task 1, Task 3).
2. Penjualan dekat tengah malam: masuk tanggal menurut zona toko, bukan UTC (Task 2).
3. Hanya `from` atau hanya `to` yang diisi: tetap menyaring (Task 2).
4. Saringan aktif lalu "Muat lagi": halaman berikutnya tetap tersaring (Task 2).
5. Kasir mencari nomor struk milik kasir lain: hasil kosong, bukan bocor (Task 2).

---

### Task 1: Endpoint ganti password

**Files:**
- Modify: `internal/auth/handler.go` (route, handler, limiter)
- Modify: `internal/app/security_test.go` (matriks route)
- Test: `internal/auth/change_password_test.go`

**Interfaces:**
- Produces: `POST /api/v1/auth/change-password`, body `{current_password, new_password}`, 204. Galat: 422 `VALIDATION_ERROR` (field `current_password` atau `new_password`), 429 `RATE_LIMITED`.

- [ ] **Step 1: Write the failing test**

```go
package auth_test

import (
	"testing"
	"time"

	"github.com/pos/backend/internal/testkit"
)

const nextPassword = "sandi-baru-98765"

func TestChangeOwnPassword(t *testing.T) {
	a := testkit.NewApp(t)
	id, username := a.CreateUser("CASHIER")
	here, _ := a.Login(username, testkit.Password)
	there, _ := a.Login(username, testkit.Password)
	change := func(current, next string) testkit.Response {
		return here.Do("POST", "/api/v1/auth/change-password", testkit.JSON{"current_password": current, "new_password": next})
	}

	for name, in := range map[string][3]string{
		"password lama salah": {"salah-sekali-123", nextPassword, "current_password"},
		"terlalu pendek":      {testkit.Password, "pendek", "new_password"},
		"sama dengan lama":    {testkit.Password, testkit.Password, "new_password"},
	} {
		r := change(in[0], in[1])
		if r.Status != 422 || r.Str("error", "details", 0, "field") != in[2] {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := here.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
		t.Fatalf("sesi hilang setelah salah: %d", r.Status)
	}

	if r := change(testkit.Password, nextPassword); r.Status != 204 {
		t.Fatalf("ganti: %d %s", r.Status, r.Body)
	}
	if r := here.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
		t.Fatalf("sesi ini: %d", r.Status)
	}
	if r := there.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("sesi lain masih hidup: %d", r.Status)
	}
	if _, r := a.Login(username, testkit.Password); r.Status != 401 {
		t.Fatalf("password lama: %d", r.Status)
	}
	if _, r := a.Login(username, nextPassword); r.Status != 200 {
		t.Fatalf("password baru: %d", r.Status)
	}
	var count int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs WHERE action='user.change_password' AND actor_id=$1
		AND before_data IS NULL AND after_data IS NULL`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit: %d %v", count, err)
	}
}

func TestChangePasswordIsRateLimited(t *testing.T) {
	a := testkit.NewApp(t)
	client := a.As("CASHIER")
	try := func() int {
		return client.Do("POST", "/api/v1/auth/change-password",
			testkit.JSON{"current_password": "salah-sekali-123", "new_password": nextPassword}).Status
	}
	for i := range 10 {
		if got := try(); got != 422 {
			t.Fatalf("percobaan %d: %d", i+1, got)
		}
	}
	if got := try(); got != 429 {
		t.Fatalf("ke-11: %d", got)
	}
	a.Clock.Advance(time.Minute)
	if got := try(); got != 422 {
		t.Fatalf("setelah jendela: %d", got)
	}
}
```

Di `routePermissions` tambahkan `"POST /api/v1/auth/change-password": {}`.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/auth/ -run Change -v`
Expected: FAIL, status 404.

- [ ] **Step 3: Implement `func (h *handler) changePassword(c *gin.Context)`**

Route `g.POST("/auth/change-password", h.changePassword)` (di belakang `Authenticate`, tanpa `Require`). Tipe `ChangePasswordRequest{CurrentPassword, NewPassword string}` dengan anotasi swag (`@Success 204`, `@Failure 422`, `@Failure 429`, `@Security CSRFToken`, `@Router /api/v1/auth/change-password [post]`). Urutan: decode ketat → `h.limiter.allow("change|"+userID, now)` → `validPassword("new_password", …)` → tolak bila sama dengan `current_password` → baca hash → `VerifyPassword` (tolak panjang > `maxPasswordLen` dulu) → hash baru di luar transaksi → dalam `db.InTx`: `UPDATE users … WHERE id=$1 AND password_hash=$3` (hash lama; 0 baris = password lama salah, agar reset oleh OWNER yang berbarengan tidak tertimpa), cabut sesi `user_id=$1 AND id<>actor.SessionID AND revoked_at IS NULL`, `audit.Append` `user.change_password`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/auth/ ./internal/app/`
Expected: ok.

---

### Task 2: Saringan riwayat penjualan dan pembelian

**Files:**
- Create: `internal/platform/httpx/dates.go`
- Modify: `internal/sales/history.go` (`listSales`), `internal/purchasing/purchase.go` (`listPurchases`)
- Test: `internal/sales/history_search_test.go`, `internal/purchasing/search_test.go`

**Interfaces:**
- Produces: `httpx.DateBounds(c *gin.Context, zone string) (start, end *time.Time, err error)`; nil bila parameter kosong; `end` = awal hari sesudah `to`.
- Produces: `GET /sales?search&from&to` dan `GET /purchases?search&from&to`.

- [ ] **Step 1: Write the failing tests**

`history_search_test.go`:

```go
package sales_test

import "testing"

func TestHistorySearch(t *testing.T) {
	shop, coffee := stocked(t)
	// 23:59:59 tanggal 10 dan 00:00 tanggal 11 menurut Asia/Jakarta.
	for _, at := range []string{"2026-01-10T16:59:59Z", "2026-01-10T17:00:00Z"} {
		sale := shop.Sell(line(coffee.PU[0], "1"))
		if sale.Status != 201 {
			t.Fatalf("jual: %d %s", sale.Status, sale.Body)
		}
		if _, err := shop.App.Owner.Exec(t.Context(), `UPDATE sales SET posted_at=$2 WHERE id=$1`, sale.Str("data", "id"), at); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(query string) []string {
		r := shop.Cashier.Do("GET", "/api/v1/sales?"+query, nil)
		if r.Status != 200 {
			t.Fatalf("%s: %d %s", query, r.Status, r.Body)
		}
		out := []string{}
		for i := range r.Len("data") {
			out = append(out, r.Str("data", i, "number"))
		}
		return out
	}
	for query, want := range map[string]string{
		"search=000002":                  "SL-000002",
		"search=sl-00000":                "SL-000002,SL-000001",
		"search=%25":                     "",
		"search=_":                       "",
		"from=2026-01-11":                "SL-000002",
		"to=2026-01-10":                  "SL-000001",
		"from=2026-01-10&to=2026-01-10":  "SL-000001",
		"search=000001&from=2026-01-11":  "",
	} {
		if got := strings.Join(numbers(query), ","); got != want {
			t.Errorf("%s: %q, mau %q", query, got, want)
		}
	}
	for _, query := range []string{"from=kemarin", "to=2026-13-01", "from=2026-01-11&to=2026-01-10", "search=" + strings.Repeat("a", 51), "search=%00"} {
		if r := shop.Cashier.Do("GET", "/api/v1/sales?"+query, nil); r.Status != 422 {
			t.Errorf("%s: %d %s", query, r.Status, r.Body)
		}
	}
	first := shop.Cashier.Do("GET", "/api/v1/sales?search=SL&limit=1", nil)
	next := shop.Cashier.Do("GET", "/api/v1/sales?search=SL&limit=1&cursor="+first.Str("meta", "next_cursor"), nil)
	if first.Str("data", 0, "number") != "SL-000002" || next.Str("data", 0, "number") != "SL-000001" || next.Str("meta", "next_cursor") != "" {
		t.Fatalf("halaman: %s | %s", first.Body, next.Body)
	}
	other := testkit.NewShop(shop.App)
	if r := other.Cashier.Do("GET", "/api/v1/sales?search=000001", nil); r.Status != 200 || r.Len("data") != 0 {
		t.Fatalf("kasir lain: %d %s", r.Status, r.Body)
	}
}
```

(impor `strings` dan `testkit`).

`search_test.go` (paket `purchasing_test`):

```go
func TestPurchaseSearch(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee := owner.Coffee()
	supplier := owner.Supplier()
	post := func(invoice, version string) string {
		r := owner.Post("/api/v1/purchases", JSON{"supplier_id": supplier, "supplier_invoice": invoice,
			"items": []JSON{line(coffee.PU[2], "1", "150000", version)}, "payments": transfer("150000")})
		if r.Status != 201 {
			t.Fatalf("beli: %d %s", r.Status, r.Body)
		}
		return r.Str("data", "id")
	}
	old := post("FAK-77A", "1")
	post("NOTA_9", "2")
	if _, err := a.Owner.Exec(t.Context(), `UPDATE purchases SET posted_at='2026-01-10T03:00:00Z' WHERE id=$1`, old); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"search=fak-77":                           "PU-000001",
		"search=000002":                           "PU-000002",
		"search=_9":                               "PU-000002",
		"search=%25":                              "",
		"to=2026-01-10":                           "PU-000001",
		"from=2026-01-11":                         "PU-000002",
		"supplier_id=" + supplier + "&search=FAK": "PU-000001",
	} {
		r := owner.Do("GET", "/api/v1/purchases?"+query, nil)
		got := []string{}
		for i := range r.Len("data") {
			got = append(got, r.Str("data", i, "number"))
		}
		if r.Status != 200 || strings.Join(got, ",") != want {
			t.Errorf("%s: %d %v, mau %q", query, r.Status, got, want)
		}
	}
	if r := owner.Do("GET", "/api/v1/purchases?from=x", nil); r.Status != 422 {
		t.Errorf("tanggal salah: %d", r.Status)
	}
}
```

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/sales/ ./internal/purchasing/ -run Search -v`
Expected: FAIL, saringan diabaikan (semua baris kembali).

- [ ] **Step 3: Implement**

`DateBounds` memakai `time.ParseInLocation(time.DateOnly, …)`; galat `Invalid("from"|"to", …)`; `to` sebelum `from` → `Invalid("to", …)`. Tanpa batas 366 hari karena daftar berhalaman. Handler: zona dari `auth.From(c).Timezone`; `search` lewat `httpx.OptionalText("search", v, 50)`; kondisi `t.number ILIKE ?` (penjualan), `(t.number ILIKE ? OR t.supplier_invoice ILIKE ?)` (pembelian) dengan `db.Like`; `t.posted_at >= ?`, `t.posted_at < ?`. Tambahkan `@Param` swag.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/sales/ ./internal/purchasing/ ./internal/platform/...`
Expected: ok.

- [ ] **Step 5: Regenerate Swagger**

Run: `sh scripts/swagger.sh && go test ./internal/app/`
Expected: ok. Lalu di `D:\project\fe-pos`: `npm run gen:api`.

---

### Task 3: Dialog ganti password

**Files:**
- Create: `fe-pos/src/features/auth/ChangePassword.tsx`
- Modify: `fe-pos/src/components/layout/AppShell.tsx` (`Account`)
- Test: `fe-pos/src/features/auth/change-password.test.tsx`

**Interfaces:**
- Consumes: endpoint Task 1; `FormDialog`, `Field`, `TextInput` dari `@/components/form/fields`.
- Produces: `export function ChangePassword()`.

- [ ] **Step 1: Write the failing test**

```tsx
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { mockApi, renderWithSession } from '@/test/render'
import { ChangePassword } from './ChangePassword'

async function fill(current: string, next: string, again: string) {
  await userEvent.click(screen.getByRole('button', { name: 'Ganti password' }))
  await userEvent.type(screen.getByLabelText('Password lama'), current)
  await userEvent.type(screen.getByLabelText('Password baru'), next)
  await userEvent.type(screen.getByLabelText('Ulangi password baru'), again)
  await userEvent.click(screen.getByRole('button', { name: 'Simpan password' }))
}

it('ulangan berbeda ditolak tanpa memanggil server', async () => {
  const calls = mockApi(() => ({ status: 204 }))
  renderWithSession(<ChangePassword />, [])
  await fill('sandi-lama-123', 'sandi-baru-98765', 'sandi-baru-98766')
  expect(await screen.findByRole('alert')).toHaveTextContent('tidak sama')
  expect(calls).toHaveLength(0)
})

it('berhasil: mengirim keduanya, menutup dialog dan memberi tahu', async () => {
  const calls = mockApi(() => ({}))
  renderWithSession(<ChangePassword />, [])
  await fill('sandi-lama-123', 'sandi-baru-98765', 'sandi-baru-98765')
  expect(await screen.findByRole('status')).toHaveTextContent('Password diganti')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(calls[0]).toMatchObject({ method: 'POST', url: '/api/v1/auth/change-password', body: { current_password: 'sandi-lama-123', new_password: 'sandi-baru-98765' } })
})

it('password lama salah: pesan tampil dan dialog tetap terbuka', async () => {
  mockApi(() => ({ status: 422, error: { code: 'VALIDATION_ERROR', message: 'Data tidak valid.', details: [{ field: 'current_password', reason: 'password lama salah' }] } }))
  renderWithSession(<ChangePassword />, [])
  await fill('salah-sekali-123', 'sandi-baru-98765', 'sandi-baru-98765')
  expect(await screen.findByRole('alert')).toHaveTextContent('password lama salah')
  expect(screen.getByRole('dialog')).toBeVisible()
})
```

Mock `mockApi` selalu membuat body JSON; bila `api()` atau `Response` menolak status 204 dengan body, tes memakai status 200 seperti di atas.

- [ ] **Step 2: Run test to verify it fails**

Run: `npx vitest run src/features/auth/change-password.test.tsx`
Expected: FAIL, modul belum ada.

- [ ] **Step 3: Implement `ChangePassword`**

Tombol `Ganti password` (outline, `h-11 w-full`) membuka `FormDialog` (`submitLabel="Simpan password"`). Tiga `type="password"`, `required`, `autoComplete` `current-password`/`new-password`, `minLength={10}` `maxLength={128}` pada yang baru. Ulangan beda → `throw new Error('Ulangan password baru tidak sama.')`. Sukses → `<p role="status">Password diganti. Perangkat lain sudah dikeluarkan.</p>`. Dipasang di `Account` di atas tombol Keluar.

- [ ] **Step 4: Run tests**

Run: `npx vitest run`
Expected: semua lulus.

---

### Task 4: Saringan di layar riwayat

**Files:**
- Create: `fe-pos/src/components/form/HistoryFilter.tsx`
- Modify: `fe-pos/src/features/sales/History.tsx`, `fe-pos/src/features/purchasing/History.tsx`
- Test: `fe-pos/src/features/sales/history-filter.test.tsx`

**Interfaces:**
- Produces: `useHistoryFilter(): { search, setSearch, from, setFrom, to, setTo, params: Record<string,string> }` (`params` hanya isian yang tidak kosong; `search` dipangkas dan didebounce 300 ms) dan `HistoryFilter({ filter, searchLabel })`.

- [ ] **Step 1: Write the failing test**

```tsx
import { fireEvent, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { mockApi, renderWithSession } from '@/test/render'
import { PurchaseHistory } from '@/features/purchasing/History'
import { SalesHistory } from './History'

const empty = () => ({ data: [], meta: { next_cursor: null, limit: 25 } })

it('penjualan: nomor dan tanggal dikirim ke server, kosong memberi tahu', async () => {
  const calls = mockApi(empty)
  renderWithSession(<SalesHistory />, ['sales.read.own'])
  await screen.findByText('Belum ada penjualan.')
  expect(calls.at(-1)!.url).toBe('/api/v1/sales')
  await userEvent.type(screen.getByLabelText('Nomor struk'), ' 123 ')
  fireEvent.change(screen.getByLabelText('Dari tanggal'), { target: { value: '2026-11-01' } })
  await waitFor(() => expect(calls.at(-1)!.url).toBe('/api/v1/sales?search=123&from=2026-11-01'))
  expect(await screen.findByText('Tidak ada penjualan yang cocok.')).toBeVisible()
})

it('pembelian: nomor atau faktur dan sampai tanggal dikirim', async () => {
  const calls = mockApi(empty)
  renderWithSession(<PurchaseHistory />, ['purchasing.read'])
  await userEvent.type(screen.getByLabelText('Nomor atau faktur'), 'FAK')
  fireEvent.change(screen.getByLabelText('Sampai tanggal'), { target: { value: '2026-11-30' } })
  await waitFor(() => expect(calls.at(-1)!.url).toBe('/api/v1/purchases?search=FAK&to=2026-11-30'))
  expect(await screen.findByText('Tidak ada pembelian yang cocok.')).toBeVisible()
})
```

- [ ] **Step 2: Run test to verify it fails**

Run: `npx vitest run src/features/sales/history-filter.test.tsx`
Expected: FAIL, label tidak ditemukan.

- [ ] **Step 3: Implement**

Isian: kotak cari (`maxLength={50}`), `Dari tanggal`, `Sampai tanggal` (`type="date"`). Path = dasar + `URLSearchParams` dari `params` ditambah `cashier_session_id` / `supplier_id` yang sudah ada. Pesan kosong "…yang cocok." bila ada saringan apa pun.

- [ ] **Step 4: Run all checks**

Run: `npm run check`
Expected: tipe, lint 0 peringatan, tes dan build lulus.

---

### Task 5: E2E, dokumentasi dan stack berjalan

**Files:**
- Create: `fe-pos/tests/e2e/y-account-search.spec.ts` (berjalan setelah `register.spec.ts` yang membuat penjualan)
- Modify: `fe-pos/README.md` (hapus batasan pencarian), `be-pos/README.md`, `be-pos/docs/api-specification.md`, `be-pos/docs/task-checklist.md`, `be-pos/docs/audit-fitur.md` (A4, A5 selesai)

- [ ] **Step 1: Write the e2e scenarios**

(a) `pemilik` di `/penjualan`: ambil nomor baris pertama, isi `Nomor struk`, hanya baris itu yang tampil; isi `Dari tanggal` `2030-01-01`, tampil "Tidak ada penjualan yang cocok.".
(b) Dua konteks browser sebagai `admin`: ganti password di konteks pertama, konteks kedua diarahkan ke `/login` saat memuat ulang, konteks pertama tetap masuk; lalu kembalikan ke password e2e lewat dialog yang sama.
(c) Axe pada dialog ganti password dan layar penjualan tanpa pelanggaran serius.

- [ ] **Step 2: Run full suites**

Run (backend): `go vet ./... && go test ./...`
Run (frontend): `npm run check && npm run test:e2e`
Expected: semua lulus.

- [ ] **Step 3: Update docs, then restart the local stack**

Dokumen sesuai daftar Files; entri Evidence di checklist dengan angka hasil nyata.
Run: `docker compose up -d --build api` di `be-pos`, lalu `curl -s http://127.0.0.1:8090/health/ready`.
Expected: 200. Hanya service `api` proyek `pos`; data database tidak berubah.
