# Ketertelusuran SRS WarungKasir v1.0

Dokumen ini memetakan 68 kebutuhan fungsional SRS ke implementasi backend. Kebutuhan perangkat/UI dipenuhi pada sisi backend sebagai kontrak data; pencetakan, kamera, SQLite, dan rendering dashboard tetap menjadi tanggung jawab aplikasi klien.

| Kelompok | ID | Implementasi backend | Status |
|---|---|---|---|
| Autentikasi | AUTH-01–06 | `internal/auth`, refresh rotation, offline grant, session revoke, rate limiter, audit login | Terpenuhi |
| Produk | PROD-01–08 | `internal/catalog`, status nonaktif, barcode, multi-satuan, price rules, riwayat harga, pencarian | Terpenuhi |
| Persediaan | INV-01–08 | `internal/inventory`, append-only movement, opname, minimum stock, batch/expiry, negative-stock policy, stock card | Terpenuhi |
| Penjualan | SALE-01–12 | `internal/sales`, transaksi idempoten, multi-payment, server pricing, discount approval, receipt payload, return, void, search | Terpenuhi |
| Pelanggan/piutang | DEBT-01–07 | `internal/customer`, credit limit, blocked customer, partial payment, overdue filter, manual WhatsApp payload | Terpenuhi |
| Pembelian | PUR-01–07 | `internal/purchase`, supplier, purchase/receive, payable, weighted cost, purchase return, reorder suggestion | Terpenuhi |
| Kas/keuangan | FIN-01–05 | `internal/cash`, shift reconciliation, categorized movements, capital/owner draw/correction, audit | Terpenuhi |
| Laporan | REP-01–07 | `internal/report`, sales/profit, products, inventory value, receivable/payable, CSV export, RBAC | Terpenuhi |
| Sinkronisasi/admin/audit | SYNC-01–08 | `internal/sync`, UUID/device sequence, payload hash, retry, version conflict, config, audit, health, backup scripts | Terpenuhi |

## Kebutuhan nonfungsional

| ID | Bukti implementasi |
|---|---|
| NFR-PERF-01–02 | Index database, pencarian lokal di klien, pool koneksi, query terbatasi; target diverifikasi lewat load test di lingkungan deployment. |
| NFR-AVAIL-01–02 | Offline sync contract dan local queue API; server health checks dan graceful shutdown. Target SLA memerlukan monitoring produksi. |
| NFR-SEC-01–04 | TLS deployment requirement, bcrypt, JWT HS256, token rotation/revoke, CORS allow-list, body limit, rate limit, RBAC per endpoint. |
| NFR-PRIV-01 | Data pelanggan minimal, role restriction, audit, dan tidak ada password/token pada log. Kebijakan retensi ditentukan operator. |
| NFR-REL-01–02 | PostgreSQL transaction, serializable stock operations, advisory lock, UUID idempotency, device sequence, payload hash. |
| NFR-USE-01–02 | Di luar source backend; kontrak API mempertahankan alur maksimal dan error terstruktur untuk klien. |
| NFR-MAINT-01–02 | API `/api/v1`, OpenAPI 3.1, dokumentasi Swaggo interaktif, modular package, unit test, CI format/vet/race/build. |
| NFR-BACKUP-01 | `scripts/backup.sh`, `scripts/restore.sh`, checksum, retensi, dan panduan uji restore. |
| NFR-LOCALE-01 | Integer Rupiah, timezone tervalidasi, UTC pada penyimpanan, timezone toko pada konfigurasi. |
| NFR-OBS-01 | Structured `slog`, request/correlation ID, latency/status log, health endpoints, sync device health. |

## Kriteria penerimaan

AT-01 sampai AT-12 memiliki dukungan langsung dalam modul transaksi, sinkronisasi, multi-satuan, piutang, pembelian, retur, sif, RBAC, audit, dan target performa. Pengujian integrasi database dan UAT perangkat tetap wajib dijalankan pada CI/deployment yang memiliki Go dan PostgreSQL.
