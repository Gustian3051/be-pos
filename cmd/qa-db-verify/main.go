package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

type reportFile struct {
	SchemaVersion        int                   `json:"schema_version"`
	RunID                string                `json:"run_id"`
	Scenario             string                `json:"scenario"`
	StartedAt            string                `json:"started_at"`
	FinishedAt           *string               `json:"finished_at"`
	Status               string                `json:"status"`
	APIBaseURL           string                `json:"api_base_url"`
	LoginUsername        string                `json:"login_username"`
	Marker               string                `json:"marker"`
	Steps                []reportStep          `json:"steps"`
	PersistedRecords     persistedRecords      `json:"persisted_records"`
	Totals               reportTotals          `json:"totals"`
	Failure              any                   `json:"failure,omitempty"`
	DatabaseVerification *databaseVerification `json:"database_verification,omitempty"`
}

type reportStep struct {
	Module     string `json:"module"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Result     any    `json:"result,omitempty"`
	Error      any    `json:"error,omitempty"`
}

type reportTotals struct {
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

type databaseVerification struct {
	Status        string    `json:"status"`
	DatabaseName  string    `json:"database_name,omitempty"`
	ServerVersion string    `json:"server_version,omitempty"`
	VerifiedAt    string    `json:"verified_at"`
	Checks        []dbCheck `json:"checks"`
}

type dbCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type persistedRecords struct {
	LoginDevice struct {
		DeviceCode string `json:"device_code"`
		UserID     string `json:"user_id"`
		StoreID    string `json:"store_id"`
	} `json:"login_device"`
	Store struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		BusinessType string `json:"business_type"`
	} `json:"store"`
	Users map[string]struct {
		ID       string `json:"id"`
		Username string `json:"username"`
		Role     string `json:"role"`
	} `json:"users"`
	Employees map[string]struct {
		ID         string `json:"id"`
		Code       string `json:"code"`
		UserID     string `json:"user_id"`
		SalaryType string `json:"salary_type"`
	} `json:"employees"`
	Shift struct {
		ID               string `json:"id"`
		OpeningAmount    int64  `json:"opening_amount"`
		Status           string `json:"status"`
		ExpectedAmount   int64  `json:"expected_amount"`
		ActualAmount     int64  `json:"actual_amount"`
		DifferenceAmount int64  `json:"difference_amount"`
	} `json:"shift"`
	CashMovements  []string `json:"cash_movements"`
	SalaryPayments map[string]struct {
		ID        string `json:"id"`
		NetSalary int64  `json:"net_salary"`
	} `json:"salary_payments"`
	Supplier struct {
		ID   string `json:"id"`
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"supplier"`
	Catalog struct {
		CategoryID string            `json:"category_id"`
		Units      map[string]string `json:"units"`
		Products   map[string]struct {
			ID     string `json:"id"`
			UnitID string `json:"unit_id"`
			SKU    string `json:"sku"`
		} `json:"products"`
	} `json:"catalog"`
	InventoryOpeningMovement string `json:"inventory_opening_movement"`
	Purchase                 struct {
		ID                         string `json:"id"`
		Number                     string `json:"number"`
		Total                      int64  `json:"total"`
		PaidAmount                 int64  `json:"paid_amount"`
		PaidAmountAfterDebtPayment int64  `json:"paid_amount_after_debt_payment"`
		Status                     string `json:"status"`
	} `json:"purchase"`
	StockOpname struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"stock_opname"`
	InventoryFinal struct {
		CoffeeQuantityMilli int64 `json:"coffee_quantity_milli"`
		MilkQuantityMilli   int64 `json:"milk_quantity_milli"`
	} `json:"inventory_final"`
	Customer struct {
		ID   string `json:"id"`
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"customer"`
	Sale struct {
		ID     string `json:"id"`
		Number string `json:"number"`
		Total  int64  `json:"total"`
		Status string `json:"status"`
	} `json:"sale"`
	CustomerReceivable struct {
		ID               string `json:"id"`
		OriginalAmount   int64  `json:"original_amount"`
		PaidAmount       int64  `json:"paid_amount"`
		Balance          int64  `json:"balance"`
		PaymentReference string `json:"payment_reference"`
	} `json:"customer_receivable"`
	PurchasePayable struct {
		ID             string `json:"id"`
		OriginalAmount int64  `json:"original_amount"`
		PaidAmount     int64  `json:"paid_amount"`
		Balance        int64  `json:"balance"`
	} `json:"purchase_payable"`
	ManualPayable struct {
		ID             string `json:"id"`
		OriginalAmount int64  `json:"original_amount"`
		PaidAmount     int64  `json:"paid_amount"`
		Balance        int64  `json:"balance"`
	} `json:"manual_payable"`
	SupplierReceivable struct {
		ID             string `json:"id"`
		OriginalAmount int64  `json:"original_amount"`
		PaidAmount     int64  `json:"paid_amount"`
		Balance        int64  `json:"balance"`
	} `json:"supplier_receivable"`
}

type verifier struct {
	tx     pgx.Tx
	checks []dbCheck
}

func (v *verifier) check(name string, query string, args ...any) error {
	var passed bool
	if err := v.tx.QueryRow(context.Background(), query, args...).Scan(&passed); err != nil {
		v.checks = append(v.checks, dbCheck{Name: name, Status: "failed", Detail: err.Error()})
		return fmt.Errorf("%s: %w", name, err)
	}
	if !passed {
		detail := "baris atau nilai yang diharapkan tidak ditemukan"
		v.checks = append(v.checks, dbCheck{Name: name, Status: "failed", Detail: detail})
		return fmt.Errorf("%s: %s", name, detail)
	}
	v.checks = append(v.checks, dbCheck{Name: name, Status: "passed", Detail: "sesuai"})
	return nil
}

func (v *verifier) valueCheck(name string, query string, expected int64, args ...any) error {
	var value int64
	if err := v.tx.QueryRow(context.Background(), query, args...).Scan(&value); err != nil {
		v.checks = append(v.checks, dbCheck{Name: name, Status: "failed", Detail: err.Error()})
		return fmt.Errorf("%s: %w", name, err)
	}
	if value != expected {
		detail := fmt.Sprintf("nilai aktual %d, diharapkan %d", value, expected)
		v.checks = append(v.checks, dbCheck{Name: name, Status: "failed", Detail: detail})
		return fmt.Errorf("%s: %s", name, detail)
	}
	v.checks = append(v.checks, dbCheck{Name: name, Status: "passed", Detail: fmt.Sprintf("nilai %d sesuai", value)})
	return nil
}

func main() {
	var reportPath string
	var databaseURL string
	flag.StringVar(&reportPath, "report", "", "lokasi laporan JSON hasil skenario API")
	flag.StringVar(&databaseURL, "database-url", "", "DATABASE_URL PostgreSQL; bila kosong dibaca dari environment/.env")
	flag.Parse()

	if strings.TrimSpace(reportPath) == "" {
		fmt.Fprintln(os.Stderr, "-report wajib diisi")
		os.Exit(2)
	}
	if err := verifyAndUpdate(reportPath, databaseURL); err != nil {
		fmt.Fprintf(os.Stderr, "verifikasi database gagal: %v\n", err)
		os.Exit(1)
	}
}

func verifyAndUpdate(reportPath, databaseURL string) error {
	body, err := os.ReadFile(reportPath)
	if err != nil {
		return fmt.Errorf("membaca laporan: %w", err)
	}
	var report reportFile
	if err := json.Unmarshal(body, &report); err != nil {
		return fmt.Errorf("mengurai laporan: %w", err)
	}

	started := time.Now()
	startedAt := started.UTC().Format(time.RFC3339Nano)
	verification := &databaseVerification{Status: "running", VerifiedAt: startedAt, Checks: []dbCheck{}}
	report.DatabaseVerification = verification

	fail := func(cause error) error {
		verification.Status = "failed"
		report.Status = "failed"
		report.Totals.Failed++
		finishedAt := time.Now().UTC().Format(time.RFC3339Nano)
		report.FinishedAt = &finishedAt
		report.Steps = append(report.Steps, reportStep{
			Module: "Verifikasi Database Langsung", Name: "Cocokkan ID dan nilai akhir langsung pada PostgreSQL",
			Status: "failed", StartedAt: startedAt, FinishedAt: finishedAt,
			DurationMS: time.Since(started).Milliseconds(),
			Error:      map[string]any{"name": "DatabaseVerificationFailure", "message": cause.Error()},
		})
		report.Failure = map[string]any{"name": "DatabaseVerificationFailure", "message": cause.Error()}
		_ = writeReports(reportPath, &report)
		return cause
	}

	if report.Status != "passed" {
		return fail(errors.New("skenario API belum berstatus passed; verifikasi langsung dibatalkan"))
	}
	if err := validateManifest(report.PersistedRecords); err != nil {
		return fail(err)
	}

	if strings.TrimSpace(databaseURL) == "" {
		_ = godotenv.Load()
		databaseURL = os.Getenv("DATABASE_URL")
	}
	if strings.TrimSpace(databaseURL) == "" {
		return fail(errors.New("DATABASE_URL tidak tersedia"))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return fail(fmt.Errorf("menghubungkan PostgreSQL: %w", err))
	}
	defer conn.Close(context.Background())

	var databaseName, serverVersion string
	if err := conn.QueryRow(ctx, `SELECT current_database(), current_setting('server_version')`).Scan(&databaseName, &serverVersion); err != nil {
		return fail(fmt.Errorf("membaca identitas PostgreSQL: %w", err))
	}
	verification.DatabaseName = databaseName
	verification.ServerVersion = serverVersion

	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fail(fmt.Errorf("memulai transaksi verifikasi: %w", err))
	}
	defer tx.Rollback(context.Background())

	v := &verifier{tx: tx}
	if err := runChecks(v, report.PersistedRecords); err != nil {
		verification.Checks = v.checks
		return fail(err)
	}
	if err := tx.Commit(ctx); err != nil {
		verification.Checks = v.checks
		return fail(fmt.Errorf("menyelesaikan transaksi verifikasi: %w", err))
	}

	verification.Checks = v.checks
	verification.Status = "passed"
	verification.VerifiedAt = time.Now().UTC().Format(time.RFC3339Nano)
	report.Totals.Passed++
	finishedAt := time.Now().UTC().Format(time.RFC3339Nano)
	report.FinishedAt = &finishedAt
	report.Steps = append(report.Steps, reportStep{
		Module: "Verifikasi Database Langsung", Name: "Cocokkan ID dan nilai akhir langsung pada PostgreSQL",
		Status: "passed", StartedAt: startedAt, FinishedAt: finishedAt,
		DurationMS: time.Since(started).Milliseconds(),
		Result:     map[string]any{"database_name": databaseName, "server_version": serverVersion, "checks_passed": len(v.checks)},
	})
	if err := writeReports(reportPath, &report); err != nil {
		return err
	}
	fmt.Printf("Verifikasi langsung PostgreSQL LULUS: %d pemeriksaan pada database %s.\n", len(v.checks), databaseName)
	return nil
}

func validateManifest(records persistedRecords) error {
	required := map[string]string{
		"store_id":               records.LoginDevice.StoreID,
		"owner_user_id":          records.LoginDevice.UserID,
		"device_code":            records.LoginDevice.DeviceCode,
		"cashier_user_id":        records.Users["cashier"].ID,
		"barista_user_id":        records.Users["barista"].ID,
		"cashier_employee_id":    records.Employees["cashier"].ID,
		"barista_employee_id":    records.Employees["barista"].ID,
		"shift_id":               records.Shift.ID,
		"supplier_id":            records.Supplier.ID,
		"coffee_product_id":      records.Catalog.Products["coffee"].ID,
		"milk_product_id":        records.Catalog.Products["milk"].ID,
		"menu_product_id":        records.Catalog.Products["menu"].ID,
		"purchase_id":            records.Purchase.ID,
		"customer_id":            records.Customer.ID,
		"sale_id":                records.Sale.ID,
		"receivable_id":          records.CustomerReceivable.ID,
		"purchase_payable_id":    records.PurchasePayable.ID,
		"manual_payable_id":      records.ManualPayable.ID,
		"supplier_receivable_id": records.SupplierReceivable.ID,
	}
	for name, value := range required {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("manifest laporan tidak lengkap: %s kosong", name)
		}
	}
	return nil
}

func runChecks(v *verifier, r persistedRecords) error {
	storeID := r.LoginDevice.StoreID
	ownerID := r.LoginDevice.UserID
	if err := v.check("Toko dan profil Kafe & Restoran", `SELECT EXISTS(SELECT 1 FROM stores WHERE id=$1 AND business_type='cafe_restaurant')`, storeID); err != nil {
		return err
	}
	if err := v.check("Akun pemilik tetap aktif", `SELECT EXISTS(SELECT 1 FROM users u JOIN roles ro ON ro.id=u.role_id WHERE u.id=$1 AND u.store_id=$2 AND u.status='active' AND ro.code='owner')`, ownerID, storeID); err != nil {
		return err
	}
	if err := v.check("Perangkat login pengujian tersimpan", `SELECT EXISTS(SELECT 1 FROM devices WHERE store_id=$1 AND code=$2 AND status='active')`, storeID, r.LoginDevice.DeviceCode); err != nil {
		return err
	}

	for _, key := range []string{"cashier", "barista"} {
		user := r.Users[key]
		if err := v.check("Akun "+key+" tersimpan sebagai kasir dan sudah dinonaktifkan", `SELECT EXISTS(SELECT 1 FROM users u JOIN roles ro ON ro.id=u.role_id WHERE u.id=$1 AND u.store_id=$2 AND lower(u.username)=lower($3) AND u.status='inactive' AND ro.code='cashier')`, user.ID, storeID, user.Username); err != nil {
			return err
		}
		employee := r.Employees[key]
		if err := v.check("Relasi akun–karyawan "+key+" dan kode otomatis", `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND store_id=$2 AND user_id=$3 AND employee_code=$4 AND employee_code ~ '^KK[0-9]+$' AND salary_type=$5)`, employee.ID, storeID, employee.UserID, employee.Code, employee.SalaryType); err != nil {
			return err
		}
	}
	if err := v.check("Kode karyawan tidak duplikat", `SELECT (SELECT employee_code FROM employees WHERE id=$1) <> (SELECT employee_code FROM employees WHERE id=$2)`, r.Employees["cashier"].ID, r.Employees["barista"].ID); err != nil {
		return err
	}
	for _, key := range []string{"daily", "hourly"} {
		payment := r.SalaryPayments[key]
		employeeKey := "cashier"
		if key == "hourly" {
			employeeKey = "barista"
		}
		if err := v.check("Pembayaran gaji "+key+" tersimpan dan nilainya tepat", `SELECT EXISTS(SELECT 1 FROM employee_salary_payments WHERE id=$1 AND store_id=$2 AND employee_id=$3 AND net_salary=$4 AND salary_type=$5)`, payment.ID, storeID, r.Employees[employeeKey].ID, payment.NetSalary, key); err != nil {
			return err
		}
	}

	if err := v.check("Sif tersimpan dengan rekonsiliasi benar", `SELECT EXISTS(SELECT 1 FROM cash_shifts WHERE id=$1 AND store_id=$2 AND opening_amount=$3 AND status=$4 AND COALESCE(expected_amount,0)=$5 AND COALESCE(actual_amount,0)=$6 AND COALESCE(difference_amount,0)=$7)`, r.Shift.ID, storeID, r.Shift.OpeningAmount, r.Shift.Status, r.Shift.ExpectedAmount, r.Shift.ActualAmount, r.Shift.DifferenceAmount); err != nil {
		return err
	}
	for index, movementID := range r.CashMovements {
		if err := v.check(fmt.Sprintf("Mutasi kas eksplisit %d tersimpan", index+1), `SELECT EXISTS(SELECT 1 FROM cash_movements WHERE id=$1 AND store_id=$2 AND shift_id=$3)`, movementID, storeID, r.Shift.ID); err != nil {
			return err
		}
	}
	if err := v.check("Pengeluaran gaji tunai terhubung ke sif", `SELECT EXISTS(SELECT 1 FROM cash_movements WHERE store_id=$1 AND shift_id=$2 AND reference_id=$3 AND direction='out' AND amount=$4)`, storeID, r.Shift.ID, r.SalaryPayments["hourly"].ID, r.SalaryPayments["hourly"].NetSalary); err != nil {
		return err
	}

	if err := v.check("Pemasok tersimpan", `SELECT EXISTS(SELECT 1 FROM suppliers WHERE id=$1 AND store_id=$2 AND code=$3)`, r.Supplier.ID, storeID, r.Supplier.Code); err != nil {
		return err
	}
	if err := v.check("Kategori produk tersimpan", `SELECT EXISTS(SELECT 1 FROM categories WHERE id=$1 AND store_id=$2)`, r.Catalog.CategoryID, storeID); err != nil {
		return err
	}
	for key, unitID := range r.Catalog.Units {
		if err := v.check("Satuan "+key+" tersedia pada toko", `SELECT EXISTS(SELECT 1 FROM units WHERE id=$1 AND store_id=$2)`, unitID, storeID); err != nil {
			return err
		}
	}
	for _, key := range []string{"coffee", "milk", "menu"} {
		product := r.Catalog.Products[key]
		if err := v.check("Produk "+key+" dan satuan jual tersimpan", `SELECT EXISTS(SELECT 1 FROM products p JOIN product_units pu ON pu.product_id=p.id WHERE p.id=$1 AND p.store_id=$2 AND p.sku=$3 AND pu.id=$4)`, product.ID, storeID, product.SKU, product.UnitID); err != nil {
			return err
		}
	}
	if err := v.valueCheck("Resep menu memiliki dua bahan", `SELECT count(*) FROM product_recipe_items WHERE recipe_product_id=$1 AND ingredient_product_id IN ($2,$3)`, 2, r.Catalog.Products["menu"].ID, r.Catalog.Products["coffee"].ID, r.Catalog.Products["milk"].ID); err != nil {
		return err
	}

	if err := v.check("Mutasi stok awal tersimpan", `SELECT EXISTS(SELECT 1 FROM stock_movements WHERE id=$1 AND store_id=$2 AND product_id=$3 AND movement_type='opening')`, r.InventoryOpeningMovement, storeID, r.Catalog.Products["coffee"].ID); err != nil {
		return err
	}
	if err := v.check("Pembelian tersimpan dan nilai pembayaran akhir tepat", `SELECT EXISTS(SELECT 1 FROM purchases WHERE id=$1 AND store_id=$2 AND supplier_id=$3 AND total=$4 AND paid_amount=$5 AND status=$6)`, r.Purchase.ID, storeID, r.Supplier.ID, r.Purchase.Total, r.Purchase.PaidAmountAfterDebtPayment, r.Purchase.Status); err != nil {
		return err
	}
	if err := v.valueCheck("Pembelian memiliki dua item", `SELECT count(*) FROM purchase_items WHERE purchase_id=$1`, 2, r.Purchase.ID); err != nil {
		return err
	}
	if err := v.check("Penerimaan pembelian tersimpan", `SELECT EXISTS(SELECT 1 FROM purchase_receipts WHERE purchase_id=$1 AND store_id=$2)`, r.Purchase.ID, storeID); err != nil {
		return err
	}
	if err := v.check("Stok opname terkonfirmasi", `SELECT EXISTS(SELECT 1 FROM stock_opnames WHERE id=$1 AND store_id=$2 AND status='confirmed')`, r.StockOpname.ID, storeID); err != nil {
		return err
	}
	if err := v.valueCheck("Saldo akhir kopi sesuai mutasi", `SELECT COALESCE(sum(quantity_milli),0) FROM stock_movements WHERE store_id=$1 AND product_id=$2`, r.InventoryFinal.CoffeeQuantityMilli, storeID, r.Catalog.Products["coffee"].ID); err != nil {
		return err
	}
	if err := v.valueCheck("Saldo akhir susu sesuai mutasi", `SELECT COALESCE(sum(quantity_milli),0) FROM stock_movements WHERE store_id=$1 AND product_id=$2`, r.InventoryFinal.MilkQuantityMilli, storeID, r.Catalog.Products["milk"].ID); err != nil {
		return err
	}

	if err := v.check("Pelanggan tersimpan", `SELECT EXISTS(SELECT 1 FROM customers WHERE id=$1 AND store_id=$2 AND code=$3)`, r.Customer.ID, storeID, r.Customer.Code); err != nil {
		return err
	}
	if err := v.check("Penjualan tersimpan dengan nilai tepat", `SELECT EXISTS(SELECT 1 FROM sales WHERE id=$1 AND store_id=$2 AND customer_id=$3 AND total=$4 AND status=$5)`, r.Sale.ID, storeID, r.Customer.ID, r.Sale.Total, r.Sale.Status); err != nil {
		return err
	}
	if err := v.valueCheck("Penjualan memiliki satu item menu", `SELECT count(*) FROM sale_items WHERE sale_id=$1`, 1, r.Sale.ID); err != nil {
		return err
	}
	if err := v.valueCheck("Penjualan memiliki pembayaran tunai dan hutang", `SELECT count(*) FROM payments WHERE sale_id=$1 AND direction='in' AND method IN ('cash','debt')`, 2, r.Sale.ID); err != nil {
		return err
	}
	if err := v.check("Piutang pelanggan dan cicilan tersimpan", `SELECT EXISTS(SELECT 1 FROM receivables WHERE id=$1 AND store_id=$2 AND sale_id=$3 AND original_amount=$4 AND paid_amount=$5 AND balance=$6 AND status='open')`, r.CustomerReceivable.ID, storeID, r.Sale.ID, r.CustomerReceivable.OriginalAmount, r.CustomerReceivable.PaidAmount, r.CustomerReceivable.Balance); err != nil {
		return err
	}
	if err := v.check("Pembayaran piutang pelanggan tersimpan", `SELECT EXISTS(SELECT 1 FROM payments WHERE store_id=$1 AND receivable_id=$2 AND amount=$3 AND reference=$4 AND direction='in')`, storeID, r.CustomerReceivable.ID, r.CustomerReceivable.PaidAmount, r.CustomerReceivable.PaymentReference); err != nil {
		return err
	}

	if err := v.check("Hutang pembelian dan cicilan tersimpan", `SELECT EXISTS(SELECT 1 FROM payables WHERE id=$1 AND store_id=$2 AND purchase_id=$3 AND original_amount=$4 AND paid_amount=$5 AND balance=$6 AND source='purchase' AND status='open')`, r.PurchasePayable.ID, storeID, r.Purchase.ID, r.PurchasePayable.OriginalAmount, r.PurchasePayable.PaidAmount, r.PurchasePayable.Balance); err != nil {
		return err
	}
	if err := v.check("Hutang manual pemasok dan cicilan tersimpan", `SELECT EXISTS(SELECT 1 FROM payables WHERE id=$1 AND store_id=$2 AND supplier_id=$3 AND purchase_id IS NULL AND original_amount=$4 AND paid_amount=$5 AND balance=$6 AND source='manual' AND status='open')`, r.ManualPayable.ID, storeID, r.Supplier.ID, r.ManualPayable.OriginalAmount, r.ManualPayable.PaidAmount, r.ManualPayable.Balance); err != nil {
		return err
	}
	if err := v.check("Piutang manual kepada pemasok dan cicilan tersimpan", `SELECT EXISTS(SELECT 1 FROM supplier_receivables WHERE id=$1 AND store_id=$2 AND supplier_id=$3 AND original_amount=$4 AND paid_amount=$5 AND balance=$6 AND status='open')`, r.SupplierReceivable.ID, storeID, r.Supplier.ID, r.SupplierReceivable.OriginalAmount, r.SupplierReceivable.PaidAmount, r.SupplierReceivable.Balance); err != nil {
		return err
	}
	if err := v.check("Riwayat cicilan hutang pembelian tersimpan", `SELECT EXISTS(SELECT 1 FROM payments WHERE store_id=$1 AND payable_id=$2 AND amount=$3 AND direction='out')`, storeID, r.PurchasePayable.ID, r.PurchasePayable.PaidAmount); err != nil {
		return err
	}
	if err := v.check("Riwayat cicilan hutang manual tersimpan", `SELECT EXISTS(SELECT 1 FROM payments WHERE store_id=$1 AND payable_id=$2 AND amount=$3 AND direction='out')`, storeID, r.ManualPayable.ID, r.ManualPayable.PaidAmount); err != nil {
		return err
	}
	if err := v.check("Riwayat penerimaan piutang pemasok tersimpan", `SELECT EXISTS(SELECT 1 FROM payments WHERE store_id=$1 AND supplier_receivable_id=$2 AND amount=$3 AND direction='in')`, storeID, r.SupplierReceivable.ID, r.SupplierReceivable.PaidAmount); err != nil {
		return err
	}

	auditObjects := []struct{ action, objectID string }{
		{"user.create", r.Users["cashier"].ID},
		{"user.create", r.Users["barista"].ID},
		{"employee.create", r.Employees["cashier"].ID},
		{"employee.create", r.Employees["barista"].ID},
		{"purchase.create", r.Purchase.ID},
		{"sale.create", r.Sale.ID},
		{"inventory.adjust", r.InventoryOpeningMovement},
	}
	for _, item := range auditObjects {
		if err := v.check("Audit "+item.action+" untuk objek "+item.objectID, `SELECT EXISTS(SELECT 1 FROM audit_logs WHERE store_id=$1 AND action=$2 AND object_id=$3)`, storeID, item.action, item.objectID); err != nil {
			return err
		}
	}
	return nil
}

func writeReports(jsonPath string, report *reportFile) error {
	body, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("membuat JSON laporan: %w", err)
	}
	if err := os.WriteFile(jsonPath, append(body, '\n'), 0o644); err != nil {
		return fmt.Errorf("menulis JSON laporan: %w", err)
	}
	markdownPath := strings.TrimSuffix(jsonPath, filepath.Ext(jsonPath)) + ".md"
	if err := os.WriteFile(markdownPath, []byte(buildMarkdown(report)), 0o644); err != nil {
		return fmt.Errorf("menulis laporan Markdown: %w", err)
	}
	return nil
}

func buildMarkdown(report *reportFile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Laporan Pengujian Otomatis – %s\n\n", report.Scenario)
	fmt.Fprintf(&b, "- **Run ID:** `%s`\n", report.RunID)
	fmt.Fprintf(&b, "- **Status akhir:** %s\n", strings.ToUpper(report.Status))
	fmt.Fprintf(&b, "- **Mulai:** %s\n", report.StartedAt)
	if report.FinishedAt != nil {
		fmt.Fprintf(&b, "- **Selesai:** %s\n", *report.FinishedAt)
	}
	fmt.Fprintf(&b, "- **Akun:** `%s`\n", report.LoginUsername)
	fmt.Fprintf(&b, "- **Penanda data:** `%s`\n", report.Marker)
	fmt.Fprintf(&b, "- **Langkah lulus:** %d\n- **Langkah gagal:** %d\n\n", report.Totals.Passed, report.Totals.Failed)
	b.WriteString("## Hasil per langkah\n\n| Modul | Pengujian | Status | Durasi |\n|---|---|---:|---:|\n")
	for _, step := range report.Steps {
		label := "GAGAL"
		if step.Status == "passed" {
			label = "LULUS"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %d ms |\n", step.Module, step.Name, label, step.DurationMS)
	}
	if report.DatabaseVerification != nil {
		b.WriteString("\n## Verifikasi langsung PostgreSQL\n\n")
		fmt.Fprintf(&b, "- **Status:** %s\n", strings.ToUpper(report.DatabaseVerification.Status))
		fmt.Fprintf(&b, "- **Database:** `%s`\n", report.DatabaseVerification.DatabaseName)
		fmt.Fprintf(&b, "- **Versi server:** `%s`\n\n", report.DatabaseVerification.ServerVersion)
		b.WriteString("| Pemeriksaan | Status | Detail |\n|---|---:|---|\n")
		for _, check := range report.DatabaseVerification.Checks {
			label := "GAGAL"
			if check.Status == "passed" {
				label = "LULUS"
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", check.Name, label, check.Detail)
		}
	}
	persisted, _ := json.MarshalIndent(report.PersistedRecords, "", "  ")
	b.WriteString("\n## Data yang tersimpan\n\n```json\n")
	b.Write(persisted)
	b.WriteString("\n```\n\nSemua data pengujian dibiarkan tersimpan di database dan dapat dicari menggunakan Run ID atau penanda data di atas.\n")
	return b.String()
}
