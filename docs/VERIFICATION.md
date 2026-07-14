# Laporan Verifikasi Backend

Tanggal verifikasi: 14 Juli 2026.

## Pemeriksaan yang berhasil

- Seluruh file `.go` berhasil diparsing dan diformat oleh formatter Go berbasis WebAssembly.
- Tidak ditemukan import internal yang mengarah ke package yang tidak ada pada source lengkap.
- Migration `001_initial_schema.sql` dan `002_seed_development.sql` berhasil dieksekusi berurutan pada PostgreSQL WebAssembly dan membentuk 31 tabel.
- Dokumen OpenAPI 3.1 dan Swagger 2.0 berhasil diparsing dan mendokumentasikan 55 path serta 66 operasi API.
- Seluruh 66 operasi pada router cocok satu per satu dengan kontrak API dan anotasi Swaggo.
- Swagger UI terpasang pada `/swagger/index.html`; artefak `docs.go`, JSON, dan YAML tersedia untuk penggunaan tanpa generator saat runtime.
- Satu ZIP lengkap lulus pemeriksaan integritas arsip.
- Source tidak berisi TODO/FIXME, password pemilik default, atau token produksi.
- GitHub Actions tersedia untuk meregenerasi Swaggo lalu menjalankan `gofmt`, `go vet`, race test, coverage, dan build dengan Go 1.25.x.

## Batas verifikasi lokal

Container penyusunan tidak menyediakan compiler Go maupun Docker daemon. Karena itu, build binary, race test, dan integration test terhadap PostgreSQL native harus dijalankan oleh GitHub Actions atau komputer pengembang setelah ekstraksi. Hasil tidak boleh dinyatakan production-ready sebelum workflow CI berstatus hijau dan UAT AT-01 sampai AT-12 selesai.

## Perintah verifikasi lanjutan

```bash
go mod tidy
go install github.com/swaggo/swag/cmd/swag@v1.16.4
make swagger
gofmt -w .
go vet ./...
go test ./... -race -coverprofile=coverage.out
go build ./cmd/api ./cmd/migrate
docker compose up --build
```

Jalankan pengujian API menggunakan `docs/openapi.yaml`, kemudian catat hasil UAT terhadap `docs/SRS_TRACEABILITY.md`.
