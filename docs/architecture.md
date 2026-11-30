# Architecture — Sembako POS

Versi 0.1 | 29 November 2026 | Draft engineering

Dokumen pendamping: [PRD](PRD.md) · [Database](database-design.md) · [Rules](business-rules.md) · [API](api-specification.md) · [Checklist](task-checklist.md).

## 1. Architectural decisions

| ADR | Keputusan | Alasan / trade-off |
|---|---|---|
| ADR-01 | Modular monolith Go, Next.js frontend terpisah | Satu transaksi DB untuk penjualan, stok, pembayaran; lebih mudah dioperasikan daripada microservices. |
| ADR-02 | PostgreSQL sebagai source of truth | ACID, constraints, row-level locks, query laporan. Tidak perlu Redis/Kafka di MVP. |
| ADR-03 | Unit dasar per produk, konversi absolut, dua mode stok | POOL sederhana, PACKAGED menjamin ketersediaan kemasan fisik. |
| ADR-04 | Harga unit independen, snapshot transaksi | Mendukung eceran/grosir tanpa menulis ulang histori. |
| ADR-05 | Moving weighted average berbasis nilai persediaan | HPP konsisten, tidak perlu lot costing MVP; nilai integer IDR dengan rounding eksplisit. |
| ADR-06 | Online-first, multi-kasir | Tidak ada conflict resolution offline di MVP. LAN deployment dapat mengurangi ketergantungan internet. |
| ADR-07 | Session opaque, cookie same-origin | Revokasi mudah, token tidak tersimpan pada localStorage. |
| ADR-08 | Docker Compose + reverse proxy | Reproducible deployment; backup dan secrets terpisah. |
| ADR-09 | Pembayaran non-tunai manual | Tidak mengklaim verifikasi bank; gateway membutuhkan state machine terpisah. |
| ADR-10 | Banyak usaha pada satu database, dipisahkan Row Level Security | Satu kali migrasi dan cadangan; query yang lupa menyaring tetap tidak bocor. Lingkup dipasang setiap koneksi dipinjam, sehingga tidak boleh ada pooler mode transaksi di depan PostgreSQL. |

## 2. Context dan deployment

```mermaid
flowchart LR
  C[Kasir / admin / owner] -->|HTTPS| N[Nginx]
  S[Scanner keyboard wedge] --> C
  C --> P[Printer browser 58/80 mm]
  N -->|UI| W[Next.js]
  N -->|/api/v1| A[Go REST API]
  W -->|SSR internal jika diperlukan| A
  A --> D[(PostgreSQL)]
  M[Migration one-shot] --> D
  B[Backup job] --> D
  B --> E[Encrypted offsite backup]
```

- Nginx satu origin publik; Next.js tidak menerapkan ulang business logic. SSR meneruskan cookie secara aman; mutation menggunakan API yang sama.
- `web`, `api`, `postgres`, `proxy` dan `migrate` pada Compose; `backup` dijalankan scheduler host atau container terjadwal. Postgres tidak dipublikasikan ke internet. Dev bind localhost bila diperlukan.
- Volume persisten PostgreSQL; konfigurasi/proxy/certificates terpisah; backup bukan sekadar volume snapshot tanpa konsistensi DB.
- Dev menggunakan Compose dan data dummy; staging dan production memiliki DB, credentials dan secret sendiri. Image tag/digest dan dependency lockfile dipin setelah spike kompatibilitas.

## 3. Stack dan struktur repository

Frontend: Next.js App Router, TypeScript, Tailwind CSS, shadcn/ui, TanStack Query untuk server state; Zustand hanya cart/UI state. Backend: Go, net/http atau router ringan, pgx/pgxpool, SQL eksplisit (sqlc opsional), migrations SQL versioned. Testing: Go testing, PostgreSQL integration, Vitest, Playwright. OpenAPI 3.1 dihasilkan/dipelihara saat implementasi dari spesifikasi ini.

```text
sembako-pos/
  apps/web/
    src/app/(auth)/login/
    src/app/(workspace)/{dashboard,pos,products,inventory,purchases,reports,settings}/
    src/features/{auth,catalog,pos,inventory,purchasing,reports}/
    src/components/ui/
    src/lib/{api,auth,format}/
    tests/
  services/api/
    cmd/{api,migrate,seed}/
    internal/
      auth/        # session, users, RBAC
      catalog/     # products, units, barcodes, prices
      compliance/  # policy validation
      inventory/   # balance, buckets, cost, ledger
      purchasing/  # receive and post
      sales/       # quote and checkout orchestration
      payments/    # payment validation and entries
      cashier/     # shifts and cash entries
      reporting/   # read models
      audit/       # append-only audit events
      platform/{db,http,config,clock,observability}/
    migrations/
    tests/integration/
  contracts/openapi.yaml
  infra/{nginx,backup}/
  compose.yaml
  .env.example
  docs/         # enam dokumen perencanaan
```

Setiap domain memiliki use case/service, domain model, repository interface dan adapter seperlunya. Hindari package generic yang mencampur semua bisnis. Service orchestration mengatur transaksi, bukan repository individual. Tidak ada circular dependency; lint dependency boundaries saat CI.

## 4. Domain ownership

| Modul | Kepemilikan | Interface utama (konseptual) |
|---|---|---|
| Auth | users, roles, permissions, sessions | Authenticate, Authorize |
| Catalog | products, units, edges, prices, barcodes | GetSellableUnit, GetCurrentPrice, ValidateUnitGraph |
| Compliance | regulated classification, store eligibility | ValidateSale(policy, units, attestation) |
| Inventory | inventories, buckets, movements | LockProducts, Receive, Unpack, Issue, Adjust |
| Purchasing | suppliers, purchases, items | PostPurchase |
| Sales | sales, items | Quote, Checkout |
| Payments | sale/purchase payments | ValidateAndRecord |
| Cashier | registers, shifts, cash movements | Open, LockOpenShift, Close, RecordCash |
| Reporting | read-only queries | SalesSummary, StockSummary, ShiftSummary |
| Audit | audit_logs, idempotency (platform) | Append, ClaimKey, CompleteKey |

Sales dan Purchasing menggunakan inventory service dalam `pgx.Tx` yang sama, tidak melalui HTTP internal. Semua query yang mengubah saldo harus menggunakan service ini. Catalog tidak mengubah saldo langsung.

## 5. Inventory engine

`base_qty` adalah jumlah ekuivalen unit dasar, bukan jumlah kemasan fisik. `POOL` menyimpan satu saldo; `PACKAGED` menyimpan saldo dan bucket unit fisik. Invariant `sum(bucket.qty * factor) = inventory.base_qty`. Pembelian masuk bucket aktual, unpack dari parent ke child sesuai edge integer; tidak ada repack otomatis. Graph adalah tree berakar pada base unit (arah parent besar ke child kecil); setiap non-base tepat satu edge turun, dapat memiliki beberapa parent besar yang menuju child yang sama. Faktor absolut adalah hasil perkalian edge. Lihat BR-04.

Checkout menggunakan rencana unpack eksplisit dengan konfirmasi operator. Quote menghitung ketersediaan dengan simulasi bucket; prioritas memenuhi permintaan kemasan terbesar dahulu, lalu sisa unit kecil; pilih sumber kemasan terkecil yang memadai pada rantai yang valid. Jika alternatif cabang tidak unik, gunakan urutan factor lalu ID; operator dapat memilih rencana manual yang tervalidasi. Server memvalidasi rencana yang dikonfirmasi; jika keadaan berubah, kembalikan konflik, jangan membuka kemasan lain tanpa persetujuan.

HPP dibebankan menggunakan integer rupiah dari nilai persediaan sebelum penjualan. Pemakaian desimal menggunakan NUMERIC, tidak float. Rounding dan alokasi nilai mengikuti BR-07/08; unpack bernilai nol secara agregat.

## 6. Checkout sequence

```mermaid
sequenceDiagram
  actor C as Cashier
  participant W as Next.js
  participant A as Go API
  participant D as PostgreSQL
  C->>W: Pilih unit dan jumlah
  W->>A: POST /sales/quote
  A->>D: Read consistent snapshot
  A-->>W: Harga, total, rencana unpack, versi
  C->>W: Konfirmasi pembayaran dan unpack
  W->>A: POST /sales + Idempotency-Key
  A->>D: BEGIN; claim key; lock shift, policy, products, inventories
  A->>D: Validasi ulang; update bucket, saldo, nilai
  A->>D: Insert sale, items, payments, movements, audit, response
  alt Semua valid
    A->>D: COMMIT
    A-->>W: 201 + receipt ID
    W-->>C: Cetak struk
  else Konflik atau error
    A->>D: ROLLBACK
    A-->>W: Error terstruktur; refresh quote bila perlu
  end
```

Quote read-only, tidak memesan stok. Checkout body membawa expected price/version, inventory version serta unpack plan. Server menghitung ulang nilai; nilai dari client hanya assertion. `201` hanya setelah commit. Pada network timeout, UI mempertahankan key dan body yang sama hingga hasil diketahui; tidak mengulang dengan key baru. Receipt read-only.

## 7. Concurrency, transactions dan idempotency

- PostgreSQL READ COMMITTED untuk write dengan explicit locks; quote memakai read-only REPEATABLE READ agar konsisten. Query mutation pendek, tidak memanggil printer/gateway dalam transaksi.
- Urutan lock global: idempotency record (bila ada) → register bila diperlukan → shift (jika terkait) → store/policy config row (shared/read atau exclusive saat edit) → products dalam urutan UUID → inventories dalam urutan UUID → buckets dalam urutan product_unit_id → source transaction row bila fase retur. Jika operation tidak membutuhkan suatu resource, lewati; jangan mengambil lock sebelumnya setelah lock yang lebih akhir. Source IDs dibaca awal tanpa lock, divalidasi ulang setelah lock. Semua path termasuk harga, konversi, koreksi, pembelian, unpack dan close mematuhi urutan.
- Untuk operasi yang melibatkan shift, pembelian dan checkout memegang lock shift sampai commit; close menggunakan lock yang sama. Register lock menserialisasi open shift, partial unique index menjaga invariant.
- Produk row menjadi guard terhadap edit unit, harga dan policy klasifikasi. Config policy dikunci pada transaksi terkait; perubahan aturan tidak boleh lolos di tengah checkout. Inventory rows dibuat saat produk dibuat.
- Claim `(actor_id, operation, idempotency_key)` dengan unique constraint dan request hash canonical (path + body + scope). Jika sudah commit dengan hash sama, replay status/body; hash berbeda → 409. Key dan response tersimpan satu transaksi dengan efek bisnis; rollback tidak meninggalkan sukses palsu. Key transaksi uang/stok disimpan selama umur transaksi, tidak dihapus otomatis di MVP.
- Deadlock/serialization failure: bounded retry server untuk transaksi aman, lalu 503 retryable. Lock timeout: 503; client boleh retry key yang sama. Constraint terakhir menolak saldo negatif.
- Kasir tidak boleh mengandalkan optimistic UI sebagai bukti transaksi berhasil. Tombol bayar disabled selama request, tetapi backend tetap wajib idempotent.

## 8. Security

- Password Argon2id dengan salt unik, parameter ditentukan benchmark. Session token random ≥ 256 bit; simpan hash token, cookie `HttpOnly`, `Secure` produksi, `SameSite=Lax`, Path `/`. Rotation saat login, revoke logout/password change/user disabled; idle/absolute timeout configurable (baseline 30 menit/12 jam).
- CSRF token terikat session untuk unsafe methods, validasi Origin same-origin; login juga cek Origin dan rate limit. CORS default tidak mengizinkan origin lain. TLS, HSTS setelah HTTPS tervalidasi, CSP disesuaikan Next.js.
- Pemisahan usaha: role runtime disaring kebijakan `business_isolation` pada semua tabel, foreign key menyertakan `business_id`, dan akses sebelum usaha diketahui (login, sesi) hanya lewat fungsi `auth_*` yang sempit. API menolak start bila tersambung sebagai pemilik skema. Perintah operator memakai pemilik skema.
- Percobaan masuk dibatasi per alamat dan akun serta per alamat; produksi wajib mengisi proxy tepercaya.
- RBAC server-side per endpoint dan field (harga modal/keuntungan). Permission perubahan policy dibatasi; larangan hukum tidak dapat dioverride. Tidak menyimpan data kartu, identitas pembeli pada attestation, password, session atau secret dalam log.
- Parameterized SQL, limit body, pagination cap, validasi decimal string dan UUID; error publik tidak memuat stack trace atau SQL. Audit untuk perubahan sensitif dan financial mutation dalam transaksi yang sama. Audit akses terbatas; runtime DB role tanpa DELETE/UPDATE ledger dan audit; migration role terpisah.
- Backup terenkripsi, akses least privilege; incident SOP untuk kehilangan perangkat, revoke session dan restore.

## 9. Reporting dan data lifecycle

Laporan berdasarkan posted transactions dan snapshot, bukan master price terkini. Query range `[start,end)` UTC dikonversi dari business date zona toko. Laporan harian tidak menggunakan timezone browser. Index sesuai pola query; gunakan EXPLAIN ANALYZE pada dataset representatif. Tidak perlu read replica/materialized view sampai pengukuran menunjukkan kebutuhan.

Ledger append-only; reconciliation job read-only memeriksa sum deltas, value, bucket invariant, payment dan shift cash. Selisih memberi alert, bukan auto-fix. Koreksi dilakukan via reversal/adjustment yang diotorisasi sesuai rules. Data transaksi dan idempotency records tidak dihapus selama MVP; retention legal dan arsip ditentukan sebelum produksi.

## 10. Operations dan deployment flow

1. CI: lint, typecheck, unit tests, integration PostgreSQL asli, E2E, dependency/security scan, build image.
2. Backup sebelum migration production. Jalankan migration one-shot dengan advisory lock; gagal → deployment berhenti. API readiness memeriksa DB dan schema version.
3. Jalankan Compose; proxy hanya route service healthy. API `/health/live` untuk proses dan `/health/ready` untuk DB/schema; health tidak mengungkap konfigurasi.
4. Smoke test login, master read, dummy transaction di staging, audit, print; production smoke non-destructive.
5. Backup harian `pg_dump` custom format + checksum + encryption, salin off-host. Restore menggunakan `pg_restore` ke DB terisolasi, periksa migration version, ledger dan row counts. RPO/RTO target PRD, bukan jaminan.
6. Observability: JSON logs request_id, actor_id bila perlu, route, status, latency; metrics checkout success/conflict/5xx, DB pool, backup age, reconciliation failure. Alert kepada owner/operator.

Contoh command target setelah code dibuat (belum dapat dijalankan dari dokumen ini):

```bash
docker compose build
docker compose up -d postgres
docker compose run --rm migrate
docker compose up -d api web proxy
docker compose ps
docker compose logs -f api
```

## 11. Future evolution

F3 reversal, payable/receivable dan expense memakai modul monolith yang sama; F4 batch inventory mengubah dimensi bucket/valuation dan memerlukan migration khusus. Offline sync tidak sekadar cache: perlu local transaction IDs, allocation/reservation policy, conflict resolution, dan aturan pembayaran. Multi-store memerlukan dimensi lokasi pada saldo, transfer dan pricing; multi-tenant memerlukan tenant isolation, authorization dan migration yang didesain ulang. Tidak mengklaim dukungan tersebut sekarang.
