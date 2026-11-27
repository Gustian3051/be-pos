// Anotasi Swagger. Ubah langsung di sini, lalu regenerasi docs/ dengan swag.
package swaggerdocs

// APIError mendeskripsikan kesalahan API standar.
type APIError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// Envelope adalah respons standar seluruh API JSON.
type Envelope struct {
	Data  map[string]interface{} `json:"data,omitempty"`
	Error *APIError              `json:"error,omitempty"`
	Meta  map[string]interface{} `json:"meta,omitempty"`
}

// GenericRequest mewakili payload JSON khusus setiap endpoint.
type GenericRequest struct {
	Payload map[string]interface{} `json:"payload,omitempty"`
}

// RegisterRequest mendaftarkan toko dan akun pemilik baru.
type RegisterRequest struct {
	StoreName    string `json:"store_name"`
	BusinessType string `json:"business_type"`
	Username     string `json:"username"`
	FullName     string `json:"full_name"`
	Password     string `json:"password"`
}

// LoginRequest masuk tanpa meminta identitas toko dari pengguna.
type LoginRequest struct {
	Username          string `json:"username"`
	Password          string `json:"password"`
	DeviceCode        string `json:"device_code"`
	DeviceName        string `json:"device_name"`
	DeviceFingerprint string `json:"device_fingerprint"`
}

// PostAuthRegister godoc
// @Summary Mendaftarkan toko dan akun pemilik baru
// @Tags Auth
// @Produce json
// @Accept json
// @Param request body RegisterRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /auth/register [post]
func PostAuthRegister() {}

// PostAuthLogin godoc
// @Summary Masuk menggunakan username dan password
// @Tags Auth
// @Produce json
// @Accept json
// @Param request body LoginRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Failure 401 {object} Envelope
// @Router /auth/login [post]
func PostAuthLogin() {}

// PostAuthRefresh godoc
// @Summary Rotasi refresh token
// @Tags Auth
// @Produce json
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /auth/refresh [post]
func PostAuthRefresh() {}

// PostAuthLogout godoc
// @Summary Mencabut refresh token
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 204
// @Router /auth/logout [post]
func PostAuthLogout() {}

// PostAuthOfflineGrant godoc
// @Summary Membuat grant login lokal yang terbatas waktu
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /auth/offline-grant [post]
func PostAuthOfflineGrant() {}

// GetMe godoc
// @Summary Profil pengguna aktif
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /me [get]
func GetMe() {}

// GetCategories godoc
// @Summary Daftar kategori
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /categories [get]
func GetCategories() {}

// PostCategories godoc
// @Summary Tambah kategori
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /categories [post]
func PostCategories() {}

// PutCategoriesId godoc
// @Summary Ubah kategori dengan optimistic version
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /categories/{id} [put]
func PutCategoriesId() {}

// GetUnits godoc
// @Summary Daftar satuan
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /units [get]
func GetUnits() {}

// PostUnits godoc
// @Summary Tambah satuan
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /units [post]
func PostUnits() {}

// GetProducts godoc
// @Summary Cari produk berdasarkan nama SKU atau barcode
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param q query string false "q"
// @Param page query integer false "page"
// @Param limit query integer false "limit"
// @Success 200 {object} Envelope
// @Router /products [get]
func GetProducts() {}

// PostProducts godoc
// @Summary Tambah produk
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /products [post]
func PostProducts() {}

// GetProductsId godoc
// @Summary Detail produk dan multi-satuan
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /products/{id} [get]
func GetProductsId() {}

// PutProductsId godoc
// @Summary Ubah/nonaktifkan produk
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /products/{id} [put]
func PutProductsId() {}

// DeleteProductsId godoc
// @Summary Hapus produk baru yang belum memiliki riwayat khusus pemilik
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 204
// @Failure 409 {object} Envelope
// @Router /products/{id} [delete]
func DeleteProductsId() {}

// PostProductsIdUnits godoc
// @Summary Tambah konversi satuan dan harga
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /products/{id}/units [post]
func PostProductsIdUnits() {}

// GetProductUnitsUnitIdPriceRules godoc
// @Summary Riwayat aturan harga
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param unit_id path string true "unit_id"
// @Success 200 {object} Envelope
// @Router /product-units/{unit_id}/price-rules [get]
func GetProductUnitsUnitIdPriceRules() {}

// PostProductUnitsUnitIdPriceRules godoc
// @Summary Tambah harga grosir atau harga efektif
// @Tags Catalog
// @Produce json
// @Security BearerAuth
// @Param unit_id path string true "unit_id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /product-units/{unit_id}/price-rules [post]
func PostProductUnitsUnitIdPriceRules() {}

// GetInventoryBalances godoc
// @Summary Saldo dan stok minimum
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /inventory/balances [get]
func GetInventoryBalances() {}

// GetInventoryProductsProductIdCard godoc
// @Summary Kartu stok append-only
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Param product_id path string true "product_id"
// @Success 200 {object} Envelope
// @Router /inventory/products/{product_id}/card [get]
func GetInventoryProductsProductIdCard() {}

// PostInventoryAdjustments godoc
// @Summary Penyesuaian rusak hilang atau pemakaian pribadi
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /inventory/adjustments [post]
func PostInventoryAdjustments() {}

// PostInventoryOpnames godoc
// @Summary Membuat stok opname
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /inventory/opnames [post]
func PostInventoryOpnames() {}

// PostInventoryOpnamesIdConfirm godoc
// @Summary Konfirmasi dan bentuk mutasi selisih
// @Tags Inventory
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /inventory/opnames/{id}/confirm [post]
func PostInventoryOpnamesIdConfirm() {}

// GetSales godoc
// @Summary Cari transaksi
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /sales [get]
func GetSales() {}

// PostSales godoc
// @Summary Transaksi penjualan atomik dan idempoten
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Param Idempotency-Key header string false "Idempotency-Key"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Failure 422 {object} Envelope
// @Router /sales [post]
func PostSales() {}

// GetSalesId godoc
// @Summary Detail transaksi item dan pembayaran
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /sales/{id} [get]
func GetSalesId() {}

// GetSalesIdReceipt godoc
// @Summary Payload struk digital atau ESC/POS
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /sales/{id}/receipt [get]
func GetSalesIdReceipt() {}

// PostSalesIdReturns godoc
// @Summary Retur parsial tanpa menghapus transaksi asal
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /sales/{id}/returns [post]
func PostSalesIdReturns() {}

// PostSalesIdVoid godoc
// @Summary Void penuh dengan reversal stok dan pembayaran
// @Tags Sales
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /sales/{id}/void [post]
func PostSalesIdVoid() {}

// GetCustomers godoc
// @Summary Daftar pelanggan
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /customers [get]
func GetCustomers() {}

// PostCustomers godoc
// @Summary Tambah pelanggan
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /customers [post]
func PostCustomers() {}

// PutCustomersId godoc
// @Summary Ubah pelanggan batas utang atau blokir
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /customers/{id} [put]
func PutCustomersId() {}

// GetReceivables godoc
// @Summary Piutang dan filter jatuh tempo
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /receivables [get]
func GetReceivables() {}

// PostReceivablesIdPayments godoc
// @Summary Pembayaran utang sebagian atau penuh
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /receivables/{id}/payments [post]
func PostReceivablesIdPayments() {}

// GetReceivablesIdReminder godoc
// @Summary Payload pengingat WhatsApp yang harus dikonfirmasi manual
// @Tags Customer Debt
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /receivables/{id}/reminder [get]
func GetReceivablesIdReminder() {}

// GetSuppliers godoc
// @Summary Daftar pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /suppliers [get]
func GetSuppliers() {}

// PostSuppliers godoc
// @Summary Tambah pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /suppliers [post]
func PostSuppliers() {}

// PutSuppliersId godoc
// @Summary Ubah pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /suppliers/{id} [put]
func PutSuppliersId() {}

// GetPurchases godoc
// @Summary Daftar pembelian
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /purchases [get]
func GetPurchases() {}

// PostPurchases godoc
// @Summary Catat pembelian dengan pembayaran penuh atau sebagian
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /purchases [post]
func PostPurchases() {}

// GetPurchasesSuggestions godoc
// @Summary Saran pemesanan berdasarkan stok minimum
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /purchases/suggestions [get]
func GetPurchasesSuggestions() {}

// PostPurchasesIdReceive godoc
// @Summary Terima barang tambah stok batch dan HPP
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /purchases/{id}/receive [post]
func PostPurchasesIdReceive() {}

// PostPurchasesIdReturns godoc
// @Summary Retur pembelian dan koreksi kewajiban
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /purchases/{id}/returns [post]
func PostPurchasesIdReturns() {}

// GetPayables godoc
// @Summary Daftar hutang pemasok dari pembelian atau pencatatan manual
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /payables [get]
func GetPayables() {}

// PostPayables godoc
// @Summary Catat hutang pemasok secara manual
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 422 {object} Envelope
// @Router /payables [post]
func PostPayables() {}

// GetPayablesIdPayments godoc
// @Summary Riwayat cicilan hutang pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /payables/{id}/payments [get]
func GetPayablesIdPayments() {}

// PostPayablesIdPayments godoc
// @Summary Bayar cicilan hutang pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /payables/{id}/payments [post]
func PostPayablesIdPayments() {}

// GetSupplierReceivables godoc
// @Summary Daftar piutang kepada pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /supplier-receivables [get]
func GetSupplierReceivables() {}

// PostSupplierReceivables godoc
// @Summary Catat piutang pemasok secara manual
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 422 {object} Envelope
// @Router /supplier-receivables [post]
func PostSupplierReceivables() {}

// GetSupplierReceivablesIdPayments godoc
// @Summary Riwayat penerimaan cicilan piutang pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /supplier-receivables/{id}/payments [get]
func GetSupplierReceivablesIdPayments() {}

// PostSupplierReceivablesIdPayments godoc
// @Summary Terima cicilan piutang pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /supplier-receivables/{id}/payments [post]
func PostSupplierReceivablesIdPayments() {}

// GetSupplierDebtsSummary godoc
// @Summary Ringkasan hutang dan piutang pemasok
// @Tags Purchasing
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /supplier-debts/summary [get]
func GetSupplierDebtsSummary() {}

// GetShiftsCurrent godoc
// @Summary Sif aktif perangkat
// @Tags Cash
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /shifts/current [get]
func GetShiftsCurrent() {}

// PostShifts godoc
// @Summary Buka sif
// @Tags Cash
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /shifts [post]
func PostShifts() {}

// PostShiftsIdClose godoc
// @Summary Tutup sif dan rekonsiliasi kas
// @Tags Cash
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /shifts/{id}/close [post]
func PostShiftsIdClose() {}

// PostCashMovements godoc
// @Summary Kas masuk keluar modal owner draw atau koreksi
// @Tags Cash
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /cash-movements [post]
func PostCashMovements() {}

// GetReportsSalesSummary godoc
// @Summary Omzet HPP dan estimasi laba kotor
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /reports/sales-summary [get]
func GetReportsSalesSummary() {}

// GetReportsProducts godoc
// @Summary Produk terlaris atau lambat bergerak
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /reports/products [get]
func GetReportsProducts() {}

// GetReportsInventory godoc
// @Summary Stok mutasi dan nilai persediaan
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /reports/inventory [get]
func GetReportsInventory() {}

// GetReportsReceivables godoc
// @Summary Ringkasan piutang
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /reports/receivables [get]
func GetReportsReceivables() {}

// GetReportsPayables godoc
// @Summary Ringkasan utang pemasok
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /reports/payables [get]
func GetReportsPayables() {}

// GetReportsExportType godoc
// @Summary Ekspor CSV sesuai filter periode
// @Tags Reports
// @Produce json
// @Security BearerAuth
// @Param type path string true "type"
// @Success 200 {object} Envelope
// @Router /reports/export/{type} [get]
func GetReportsExportType() {}

// PostSyncPush godoc
// @Summary Push batch operasi idempoten
// @Tags Sync
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Success 207 {object} Envelope
// @Router /sync/push [post]
func PostSyncPush() {}

// GetSyncPull godoc
// @Summary Pull master data berdasarkan cursor
// @Tags Sync
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /sync/pull [get]
func GetSyncPull() {}

// GetSyncDevices godoc
// @Summary Kesehatan sinkronisasi perangkat
// @Tags Sync
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /sync/devices [get]
func GetSyncDevices() {}

// GetAdminRoles godoc
// @Summary Daftar role dan permission
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /admin/roles [get]
func GetAdminRoles() {}

// GetAdminUsers godoc
// @Summary Daftar pengguna
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /admin/users [get]
func GetAdminUsers() {}

// PostAdminUsers godoc
// @Summary Buat akun pengguna pada toko aktif
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Router /admin/users [post]
func PostAdminUsers() {}

// PutAdminUsersId godoc
// @Summary Ubah role atau status pengguna
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /admin/users/{id} [put]
func PutAdminUsersId() {}

// PostAdminUsersIdResetPassword godoc
// @Summary Reset password
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 204
// @Router /admin/users/{id}/reset-password [post]
func PostAdminUsersIdResetPassword() {}

// GetAdminStore godoc
// @Summary Konfigurasi toko
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /admin/store [get]
func GetAdminStore() {}

// PutAdminStore godoc
// @Summary Ubah konfigurasi terversi
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /admin/store [put]
func PutAdminStore() {}

// PostAdminDevicesIdRevoke godoc
// @Summary Cabut perangkat dan seluruh refresh token
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 204
// @Router /admin/devices/{id}/revoke [post]
func PostAdminDevicesIdRevoke() {}

// GetAdminAuditLogs godoc
// @Summary Audit log append-only
// @Tags Administration
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /admin/audit-logs [get]
func GetAdminAuditLogs() {}

// GetEmployees godoc
// @Summary Daftar karyawan khusus pemilik
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Success 200 {object} Envelope
// @Router /employees [get]
func GetEmployees() {}

// PostEmployees godoc
// @Summary Hubungkan akun dan buat kode karyawan otomatis
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /employees [post]
func PostEmployees() {}

// PutEmployeesId godoc
// @Summary Ubah akun terkait status dan sistem gaji karyawan
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 200 {object} Envelope
// @Router /employees/{id} [put]
func PutEmployeesId() {}

// GetEmployeesIdSalaries godoc
// @Summary Riwayat pembayaran gaji karyawan
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Success 200 {object} Envelope
// @Router /employees/{id}/salaries [get]
func GetEmployeesIdSalaries() {}

// PostEmployeesIdSalaries godoc
// @Summary Catat pembayaran gaji bulanan harian atau per jam
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Accept json
// @Param request body GenericRequest true "Payload JSON"
// @Success 201 {object} Envelope
// @Failure 409 {object} Envelope
// @Router /employees/{id}/salaries [post]
func PostEmployeesIdSalaries() {}

// DeleteEmployeesIdSalariesSalaryId godoc
// @Summary Hapus catatan pembayaran gaji yang salah
// @Tags Employees & Payroll
// @Produce json
// @Security BearerAuth
// @Param id path string true "id"
// @Param salary_id path string true "salary_id"
// @Success 204
// @Router /employees/{id}/salaries/{salary_id} [delete]
func DeleteEmployeesIdSalariesSalaryId() {}
