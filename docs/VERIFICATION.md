# Laporan Verifikasi Backend

Tanggal verifikasi: 18 Juli 2026.

## Pemeriksaan yang berhasil

- Seluruh 71 file `.go` berhasil diparsing tanpa kesalahan sintaks.
- Seluruh file `.go` sudah sesuai format `gofmt`.
- Kontrak OpenAPI 3.1 berhasil diparsing dan memuat 63 path serta 81 operasi API.
- Artefak Swagger 2.0 (`docs/swagger.yaml`, `docs/swagger.json`, dan anotasi Go) berhasil dibuat ulang dari `docs/openapi.yaml`.
- Alur akun–karyawan diperiksa agar akun dibuat terlebih dahulu pada toko aktif, akun pemilik tidak dapat dipakai sebagai akun karyawan, dan satu akun hanya dapat terhubung ke satu karyawan.
- Kode karyawan dibuat oleh backend melalui pencacah per toko dengan pola `KK0001`, `KK0002`, dan seterusnya. Kode tidak dikirim dari frontend dan tidak dapat diubah pada proses pembaruan.
- Migrasi kompatibilitas menyiapkan pencacah dari kode lama, melepaskan relasi lama yang memakai akun pemilik, menyelaraskan nama karyawan dengan nama akun, dan memasang validasi relasi pada database.

## Batas verifikasi lokal

Lingkungan verifikasi hanya menyediakan Go 1.23.2, sedangkan proyek menetapkan Go 1.25.9. Karena itu, `go test`, `go vet`, dan build binary penuh belum dapat dijalankan di lingkungan ini. Pemeriksaan tersebut harus dijalankan pada komputer pengembang atau CI yang menggunakan Go 1.25.9 dan memiliki akses ke dependensi modul.

## Perintah verifikasi lanjutan

```bash
go version
go mod download
gofmt -w .
go vet ./...
go test ./... -race -coverprofile=coverage.out
go build ./cmd/api ./cmd/migrate
```

Sebelum penerapan ke toko, lakukan backup database, jalankan `go run ./cmd/migrate`, lalu uji alur: buat akun non-pemilik di Administrasi, tambahkan data Karyawan & Gaji, dan pastikan kode otomatis bertambah tanpa duplikasi.
