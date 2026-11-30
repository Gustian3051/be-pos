package importer_test

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"sync"
	"testing"
	"time"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/testkit"
)

const (
	checkPath = "/api/v1/products/import/check"
	savePath  = "/api/v1/products/import"
)

func upload(c *testkit.Client, path string, file []byte) testkit.Response {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("file", "barang.xlsx")
	_, _ = part.Write(file)
	_ = w.Close()
	return c.Do("POST", path, body.String(), "Content-Type", w.FormDataContentType())
}

func counts(t *testing.T, a *testkit.App) (out string) {
	t.Helper()
	for _, table := range []string{"products", "units", "categories", "brands", "product_barcodes", "stock_operations"} {
		var n int
		if err := a.Owner.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%d ", n)
	}
	return out
}

func TestImportCheckThenSave(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	file := sheet(t, coffee()...)

	check := upload(owner, checkPath, file)
	if check.Status != 200 || check.Get("data", "products") != float64(2) || check.Get("data", "units") != float64(4) ||
		check.Get("data", "error_count") != float64(0) || check.Str("data", "stock_value_rp") != "780000" {
		t.Fatalf("periksa: %d %s", check.Status, check.Body)
	}
	if got := counts(t, a); got != "0 0 0 0 0 0 " {
		t.Fatalf("periksa menulis: %s", got)
	}

	saved := upload(owner, savePath, file)
	if saved.Status != 201 || saved.Get("data", "products") != float64(2) {
		t.Fatalf("simpan: %d %s", saved.Status, saved.Body)
	}
	if got := counts(t, a); got != "2 4 2 0 2 1 " {
		t.Fatalf("isi: %s", got)
	}
	list := owner.Do("GET", "/api/v1/products?search=KOPI-A", nil)
	id := list.Str("data", 0, "id")
	product := owner.Do("GET", "/api/v1/products/"+id, nil)
	if product.Str("data", "inventory_mode") != "PACKAGED" || product.Str("data", "units", 2, "selling_price_rp") != "165000" ||
		product.Str("data", "minimum_base_qty") != "50" || product.Len("data", "packaging_edges") != 2 {
		t.Fatalf("produk: %s", product.Body)
	}
	stock := owner.Do("GET", "/api/v1/inventory/"+id, nil)
	if stock.Str("data", "base_qty") != "520" || stock.Str("data", "value_rp") != "780000" {
		t.Fatalf("stok: %s", stock.Body)
	}
	var history, audits int
	if err := a.Owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM product_price_history),
		(SELECT count(*) FROM audit_logs WHERE action='product.import')`).Scan(&history, &audits); err != nil || history != 4 || audits != 1 {
		t.Fatalf("riwayat %d audit %d %v", history, audits, err)
	}
	if got, err := inventory.Reconcile(t.Context(), a.Pool); err != nil || len(got) != 0 {
		t.Fatalf("rekonsiliasi: %v %v", got, err)
	}

	// Kirim ulang: ditolak, tidak ada stok ganda.
	again := upload(owner, savePath, file)
	if again.Status != 422 || again.Str("error", "code") != "IMPORT_INVALID" {
		t.Fatalf("ulang: %d %s", again.Status, again.Body)
	}
	if got := counts(t, a); got != "2 4 2 0 2 1 " {
		t.Fatalf("ulang mengubah: %s", got)
	}
}

// Satu kesalahan di baris terakhir: satuan dan kategori baru pun tidak tersimpan.
func TestImportIsAllOrNothing(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	file := sheet(t, append(coffee(), r("X", "Barang X", "Baru", "pcs", "harga jual", "mahal"))...)
	check := upload(owner, checkPath, file)
	if check.Status != 200 || check.Get("data", "error_count") != float64(1) || check.Get("data", "errors", 0, "row") != float64(6) {
		t.Fatalf("periksa: %s", check.Body)
	}
	if r := upload(owner, savePath, file); r.Status != 422 || counts(t, a) != "0 0 0 0 0 0 " {
		t.Fatalf("simpan: %d %s", r.Status, counts(t, a))
	}
}

func TestImportAccessAndBadFiles(t *testing.T) {
	a := testkit.NewApp(t)
	file := sheet(t, coffee()...)
	for name, roles := range map[string][]string{"kasir": {"CASHIER"}, "admin tanpa harga": {"ADMIN"}} {
		c := a.As(roles...)
		for _, path := range []string{checkPath, savePath} {
			if r := upload(c, path, file); r.Status != 403 {
				t.Errorf("%s %s: %d", name, path, r.Status)
			}
		}
	}
	if r := a.As("CASHIER").Do("GET", "/api/v1/products/import/template", nil); r.Status != 403 {
		t.Errorf("template kasir: %d", r.Status)
	}
	admin := a.As("ADMIN", "PRICING")
	if r := admin.Do("GET", "/api/v1/products/import/template", nil); r.Status != 200 || r.Body[:2] != "PK" {
		t.Errorf("template: %d", r.Status)
	}
	for name, content := range map[string][]byte{"bukan excel": []byte("halo"), "terlalu besar": make([]byte, 1<<20+1)} {
		if r := upload(admin, checkPath, content); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := admin.Do("POST", checkPath, "{}"); r.Status != 422 {
		t.Errorf("tanpa berkas: %d %s", r.Status, r.Body)
	}
	if r := upload(admin, savePath, file); r.Status != 201 {
		t.Errorf("admin+harga: %d %s", r.Status, r.Body)
	}
}

func TestImportConcurrently(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	file := sheet(t, coffee()...)
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status[i] = upload(owner, savePath, file).Status
		}()
	}
	wg.Wait()
	created := 0
	for _, s := range status {
		if s == 201 {
			created++
		} else if s != 409 && s != 422 {
			t.Errorf("status: %v", status)
		}
	}
	if created != 1 || counts(t, a) != "2 4 2 0 2 1 " {
		t.Fatalf("bersamaan: %v %s", status, counts(t, a))
	}
}

// Batas di bawah WriteTimeout server (60 s). Di jaringan Compose sekitar 13 s.
func TestImportManyRows(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	var rows [][]any
	for i := range 2000 {
		rows = append(rows, r(fmt.Sprintf("S-%04d", i), fmt.Sprintf("Barang %d", i), "Umum", "pcs",
			"harga jual", 1000, "barcode", fmt.Sprintf("2%011d", i), "stok awal", 3, "total modal", 1500))
	}
	started := time.Now()
	saved := upload(owner, savePath, sheet(t, rows...))
	took := time.Since(started)
	t.Logf("2000 baris: %s", took)
	if saved.Status != 201 || saved.Get("data", "products") != float64(2000) || took > 45*time.Second {
		t.Fatalf("%d %s %s", saved.Status, took, saved.Body)
	}
	if got, err := inventory.Reconcile(t.Context(), a.Pool); err != nil || len(got) != 0 {
		t.Fatalf("rekonsiliasi: %v %v", got, err)
	}
}
