// Anotasi endpoint tambahan, ditulis tangan.
package swaggerdocs

// Extra01 godoc
// @Summary Alias lama pendaftaran toko dan pemilik
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /auth/bootstrap [post]
func Extra01() {}

// Extra02 godoc
// @Summary Hapus kategori yang belum dipakai
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /categories/{id} [delete]
func Extra02() {}

// Extra03 godoc
// @Summary Ubah satuan toko
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /units/{id} [put]
func Extra03() {}

// Extra04 godoc
// @Summary Hapus satuan yang belum dipakai
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /units/{id} [delete]
func Extra04() {}

// Extra05 godoc
// @Summary Komposisi resep menu
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /products/{id}/recipe [get]
func Extra05() {}

// Extra06 godoc
// @Summary Simpan komposisi resep menu
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /products/{id}/recipe [put]
func Extra06() {}

// Extra07 godoc
// @Summary Ubah satuan produk; field yang tidak dikirim dipertahankan
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param unit_id path string true "ID"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /product-units/{unit_id} [put]
func Extra07() {}

// Extra08 godoc
// @Summary Hapus satuan produk selain satuan dasar
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param unit_id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /product-units/{unit_id} [delete]
func Extra08() {}

// Extra09 godoc
// @Summary Hapus pelanggan tanpa riwayat
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /customers/{id} [delete]
func Extra09() {}

// Extra10 godoc
// @Summary Hapus karyawan dan nonaktifkan akunnya
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /employees/{id} [delete]
func Extra10() {}

// Extra11 godoc
// @Summary Hapus pemasok tanpa riwayat
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /suppliers/{id} [delete]
func Extra11() {}

// Extra12 godoc
// @Summary Detail pembelian
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /purchases/{id} [get]
func Extra12() {}

// Extra13 godoc
// @Summary Batalkan pesanan yang belum diterima dan belum dibayar
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /purchases/{id}/cancel [post]
func Extra13() {}

// Extra14 godoc
// @Summary Tutup pesanan yang diterima sebagian
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /purchases/{id}/close [post]
func Extra14() {}

// Extra15 godoc
// @Summary Isi hasil hitung stok pada draft opname
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /inventory/opnames/{id}/items [put]
func Extra15() {}

// Extra16 godoc
// @Summary Setujui komputer kasir yang menunggu persetujuan
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /admin/devices/{id}/approve [post]
func Extra16() {}

// Extra17 godoc
// @Summary Ringkasan stok
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /reports/inventory-overview [get]
func Extra17() {}

// Extra18 godoc
// @Summary Mutasi stok non-penjualan
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /reports/inventory-movements [get]
func Extra18() {}

// Extra19 godoc
// @Summary Daftar harga jual
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /reports/prices [get]
func Extra19() {}

// Extra20 godoc
// @Summary Pulihkan komputer kasir yang dicabut
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Router /admin/devices/{id}/restore [post]
func Extra20() {}

// Extra21 godoc
// @Summary Ubah aturan harga
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /price-rules/{id} [put]
func Extra21() {}

// Extra22 godoc
// @Summary Hapus aturan harga
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Router /price-rules/{id} [delete]
func Extra22() {}

// Extra30 godoc
// @Summary Unduh foto produk
// @Tags Catalog
// @Security BearerAuth
// @Param id path string true "ID"
// @Produce image/png
// @Success 200 {file} binary
// @Router /products/{id}/image [get]
func Extra30() {}

// Extra31 godoc
// @Summary Unggah foto produk
// @Tags Catalog
// @Security BearerAuth
// @Param id path string true "ID"
// @Accept mpfd
// @Produce json
// @Param file formData file true "JPEG, PNG, atau WebP"
// @Success 200 {object} Envelope
// @Failure 413 {object} Envelope
// @Failure 503 {object} Envelope
// @Router /products/{id}/image [put]
func Extra31() {}

// Extra32 godoc
// @Summary Hapus foto produk
// @Tags Catalog
// @Security BearerAuth
// @Param id path string true "ID"
// @Success 204
// @Router /products/{id}/image [delete]
func Extra32() {}

// Extra33 godoc
// @Summary Unduh logo toko
// @Tags Administration
// @Security BearerAuth
// @Produce image/png
// @Success 200 {file} binary
// @Router /admin/store/logo [get]
func Extra33() {}

// Extra34 godoc
// @Summary Unggah logo toko
// @Tags Administration
// @Security BearerAuth
// @Accept mpfd
// @Produce json
// @Param file formData file true "JPEG, PNG, atau WebP"
// @Success 200 {object} Envelope
// @Failure 413 {object} Envelope
// @Failure 503 {object} Envelope
// @Router /admin/store/logo [put]
func Extra34() {}

// Extra35 godoc
// @Summary Hapus logo toko
// @Tags Administration
// @Security BearerAuth
// @Success 204
// @Router /admin/store/logo [delete]
func Extra35() {}
