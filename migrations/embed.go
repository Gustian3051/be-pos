// Package migrations menanam berkas migrasi ke dalam binary. Berkas yang sudah
// dirilis tidak boleh diubah; perubahan struktur ditambahkan sebagai berkas baru.
package migrations

import "embed"

//go:embed *.sql
var Files embed.FS
