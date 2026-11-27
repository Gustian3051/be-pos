package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/seed"
)

func stringsContains(s, part string) bool { return strings.Contains(s, part) }

func (s *store) push(kind string, payload map[string]any) map[string]any {
	s.t.Helper()
	id := uuid.NewString()
	if v, ok := payload["id"].(string); ok {
		id = v
	}
	r := s.do("POST", "/sync/push", s.owner, map[string]any{"operations": []any{map[string]any{"id": id, "device_sequence": s.seq.Add(1), "type": kind, "payload": payload}}})
	var out struct {
		Data struct {
			Operations []map[string]any `json:"operations"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil || len(out.Data.Operations) != 1 {
		s.t.Fatalf("push: %d %s", r.Status, r.Body)
	}
	return out.Data.Operations[0]
}

func TestT18SyncAppliesInputValidationAndAudit(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	base := map[string]any{"product_id": p.id, "movement_type": "purchase", "quantity_milli": 1000, "reason": "palsu"}
	equal(t, s.push("inventory.adjust", base)["status"], any("failed"), "movement_type purchase")
	base = map[string]any{"product_id": p.id, "movement_type": "adjustment", "quantity_milli": 1000, "reason": ""}
	r := s.push("inventory.adjust", base)
	equal(t, r["status"], any("failed"), "tanpa alasan")
	equal(t, r["error_code"], any("validation_error"), "kode")
	equal(t, s.balance(p), 10000, "stok tidak berubah")

	audits := func(action string) int64 {
		return e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action=$2`, s.id, action)
	}
	before := audits("inventory.adjust")
	base["reason"] = "koreksi sah"
	equal(t, s.push("inventory.adjust", base)["status"], any("succeeded"), "penyesuaian sah")
	equal(t, audits("inventory.adjust"), before+1, "audit penyesuaian")

	sale := s.saleBody(p, 1, 1000, "qris", nil)
	equal(t, s.push("sale.create", sale)["status"], any("succeeded"), "penjualan sah")
	equal(t, audits("sale.create"), 1, "audit penjualan")
}

func TestT19OfflineSaleUsesPriceAtTransactionTime(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	now := time.Now().UTC()
	// Promo 8000 berlaku sampai satu jam lalu.
	e.must("POST", "/product-units/"+p.unit+"/price-rules", s.owner, map[string]any{"minimum_quantity_milli": 1000, "price": 8000, "effective_from": now.Add(-5 * time.Hour), "effective_until": now.Add(-time.Hour)})

	offline := s.saleBody(p, 1, 8000, "qris", map[string]any{"business_at": now.Add(-2 * time.Hour)})
	r := s.push("sale.create", offline)
	equal(t, r["status"], any("succeeded"), "harga saat transaksi: "+stringify(r))

	online := e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 8000, "qris", map[string]any{"business_at": now.Add(-2 * time.Hour)}))
	status(t, online, http.StatusUnprocessableEntity, "penjualan online tidak boleh memakai promo kedaluwarsa")

	pull := e.must("GET", "/sync/pull", s.owner, nil)
	if !stringsContains(string(pull.Body), `"price_rules"`) {
		t.Fatalf("pull tidak memuat price_rules: %s", pull.Body)
	}
	rules, _ := pull.Data["price_rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("jumlah price_rules %d: %s", len(rules), pull.Body)
	}
	equal(t, rules[0].(map[string]any)["product_unit_id"], any(p.unit), "product_unit_id berupa string UUID")
}

func stringify(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestT20SyncReturnsBusinessCodes(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	r := s.push("sale.create", s.saleBody(p, 1, 1000, "qris", nil))
	equal(t, r["status"], any("failed"), "status")
	equal(t, r["error_code"], any("insufficient_stock"), "kode stok")
	s.stock(p, 5)
	equal(t, s.push("sale.create", s.saleBody(p, 1, 999, "qris", nil))["error_code"], any("payment_mismatch"), "kode pembayaran")
	equal(t, s.push("sale.create", s.saleBody(p, 1, 1000, "cash", nil))["error_code"], any("shift_required"), "kode sif")

	bad := s.saleBody(p, 1, 1000, "qris", nil)
	bad["items"] = []any{map[string]any{"product_unit_id": uuid.NewString(), "quantity_milli": 1000}}
	r = s.push("sale.create", bad)
	equal(t, r["error_code"], any("not_found"), "kode produk tidak ada")
	message, _ := r["message"].(string)
	if stringsContains(strings.ToLower(message), "sql") || stringsContains(message, "rows") {
		t.Errorf("pesan mentah database bocor: %q", message)
	}
}

func TestT21BaseUnitChangeCannotBreakConversions(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	update := func(p product, base string) response {
		var sku, name string
		var version int64
		if err := e.db.QueryRow(context.Background(), `SELECT sku,name,version FROM products WHERE id=$1`, p.id).Scan(&sku, &name, &version); err != nil {
			t.Fatal(err)
		}
		return e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"base_unit_id": base, "sku": sku, "name": name, "product_kind": "stock", "status": "active", "version": version})
	}
	multi := s.product(1000)
	e.must("POST", "/products/"+multi.id+"/units", s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 12000, "sale_price": 11000})
	status(t, update(multi, s.box), http.StatusConflict, "ganti satuan dasar produk multi-satuan")
	status(t, update(multi, s.unit), http.StatusOK, "update tanpa ganti satuan dasar")

	single := s.product(1000)
	status(t, update(single, s.box), http.StatusOK, "ganti satuan dasar produk satu satuan")
	equal(t, e.text(`SELECT unit_id::text FROM product_units WHERE id=$1`, single.unit), s.box, "baris satuan dasar ikut berganti")
	equal(t, e.count(`SELECT conversion_factor_milli FROM product_units WHERE id=$1`, single.unit), 1000, "faktor tetap 1000")
}

func TestT22GrocerySeederCanRunTwice(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	file, err := os.Open("../../seeds/grocery_products_500.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	products, err := seed.LoadGroceryProducts(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target, err := seed.ResolveStore(ctx, e.db, s.id, "")
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err = seed.SeedGroceryProducts(ctx, e.db, target, products); err != nil {
			t.Fatalf("seed ke-%d: %v", run, err)
		}
	}

	// Barcode milik produk lain tetap harus ditolak.
	a, b := s.product(1000), s.product(1000)
	if _, err = e.db.Exec(ctx, `UPDATE product_units SET barcode='BC-UNIK-1' WHERE id=$1`, a.unit); err != nil {
		t.Fatal(err)
	}
	if _, err = e.db.Exec(ctx, `UPDATE product_units SET barcode='BC-UNIK-1' WHERE id=$1`, b.unit); err == nil {
		t.Error("barcode ganda antar satuan produk lolos")
	}
	if _, err = e.db.Exec(ctx, `UPDATE products SET barcode='BC-UNIK-1' WHERE id=$1`, b.id); err == nil {
		t.Error("barcode satuan produk lain dipakai sebagai barcode produk")
	}
}
