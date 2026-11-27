package integration

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func (s *store) version(table, id string) int64 {
	s.t.Helper()
	return s.count(`SELECT version FROM `+table+` WHERE id=$1`, id)
}

func TestS37S38PartialUpdatesKeepOtherFields(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000, map[string]any{"brand": "Merek", "barcode": "BR-" + short(), "minimum_stock_milli": 3000, "initial_unit": map[string]any{"unit_id": s.unit, "conversion_factor_milli": 1000, "sale_price": 5000, "purchase_price": 3000, "sale_price_reseller": 4500, "is_default_sale": true}})

	status(t, e.do("PUT", "/product-units/"+p.unit, s.owner, map[string]any{"unit_id": s.unit, "conversion_factor_milli": 1000, "sale_price": 6000, "version": s.version("product_units", p.unit)}), http.StatusOK, "update harga jual saja")
	equal(t, e.count(`SELECT purchase_price FROM product_units WHERE id=$1`, p.unit), 3000, "harga beli")
	equal(t, e.count(`SELECT sale_price_reseller FROM product_units WHERE id=$1`, p.unit), 4500, "harga reseller")
	equal(t, e.count(`SELECT sale_price_general FROM product_units WHERE id=$1`, p.unit), 6000, "harga umum mengikuti")

	sku := e.text(`SELECT sku FROM products WHERE id=$1`, p.id)
	status(t, e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"base_unit_id": s.unit, "sku": sku, "name": "Nama baru", "status": "active", "version": s.version("products", p.id)}), http.StatusOK, "update nama")
	equal(t, e.text(`SELECT brand FROM products WHERE id=$1`, p.id), "Merek", "brand")
	equal(t, e.count(`SELECT minimum_stock_milli FROM products WHERE id=$1`, p.id), 3000, "stok minimum")
	equal(t, e.count(`SELECT count(*) FROM products WHERE id=$1 AND barcode IS NOT NULL`, p.id), 1, "barcode")

	customer := s.customer()
	e.exec(`UPDATE customers SET blocked=true,credit_limit=500000,status='inactive' WHERE id=$1`, customer)
	code := e.text(`SELECT code FROM customers WHERE id=$1`, customer)
	status(t, e.do("PUT", "/customers/"+customer, s.owner, map[string]any{"code": code, "name": "Ganti", "phone": "0812", "version": s.version("customers", customer)}), http.StatusOK, "update telepon")
	equal(t, e.count(`SELECT credit_limit FROM customers WHERE id=$1 AND blocked AND status='inactive'`, customer), 500000, "blokir, limit, status")
	rejected(t, e.do("PUT", "/customers/"+customer, s.owner, map[string]any{"code": code, "name": "Tanpa versi"}), "versi wajib")

	e.exec(`UPDATE stores SET require_debt_approval=true,allow_negative_stock=true WHERE id=$1`, s.id)
	status(t, e.do("PUT", "/admin/store", s.owner, map[string]any{"name": "Toko", "business_type": "grocery", "timezone": "Asia/Jakarta", "receipt_footer": "Terima kasih", "version": s.version("stores", s.id)}), http.StatusOK, "update struk")
	equal(t, e.count(`SELECT count(*) FROM stores WHERE id=$1 AND require_debt_approval AND allow_negative_stock`, s.id), 1, "pengaturan toko")

	e.exec(`UPDATE units SET allows_fraction=true WHERE id=$1`, s.box)
	unitCode := e.text(`SELECT code FROM units WHERE id=$1`, s.box)
	status(t, e.do("PUT", "/units/"+s.box, s.owner, map[string]any{"code": unitCode, "name": "Ganti nama"}), http.StatusOK, "update satuan")
	equal(t, e.count(`SELECT count(*) FROM units WHERE id=$1 AND allows_fraction`, s.box), 1, "allows_fraction")
}

func (s *store) employee(role string, extra map[string]any) (id, username string) {
	s.t.Helper()
	username = s.user(role)
	body := map[string]any{"user_id": s.text(`SELECT id::text FROM users WHERE username=$1`, username), "position": "Kasir", "hire_date": "2026-01-05", "salary_type": "daily", "salary_rate": 80000, "phone": "0811"}
	for k, v := range extra {
		body[k] = v
	}
	return s.must("POST", "/employees", s.owner, body).Data["id"].(string), username
}

func TestS39S40EmployeeUpdateAndDeactivation(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	id, username := s.employee("cashier", nil)
	status(t, e.do("PUT", "/employees/"+id, s.owner, map[string]any{"position": "Kepala", "version": s.version("employees", id)}), http.StatusOK, "update jabatan")
	equal(t, e.count(`SELECT salary_rate FROM employees WHERE id=$1 AND salary_type='daily' AND phone='0811'`, id), 80000, "gaji dan telepon")

	login := e.login(username, "kasir-karyawan")
	status(t, login, http.StatusOK, "login")
	token := login.Data["access_token"].(string)
	status(t, e.do("PUT", "/employees/"+id, s.owner, map[string]any{"status": "inactive", "version": s.version("employees", id)}), http.StatusOK, "nonaktifkan")
	equal(t, e.login(username, "kasir-karyawan").Code, "account_inactive", "tidak bisa login")
	status(t, e.do("GET", "/me", token, nil), http.StatusUnauthorized, "sesi lama ditolak")
	equal(t, e.count(`SELECT count(*) FROM refresh_tokens rt JOIN users u ON u.id=rt.user_id WHERE u.username=$1 AND rt.revoked_at IS NULL`, username), 0, "token dicabut")

	removed, other := s.employee("cashier", nil)
	status(t, e.do("DELETE", "/employees/"+removed, s.owner, nil), http.StatusNoContent, "hapus")
	equal(t, e.login(other, "kasir-hapus").Code, "account_inactive", "akun ikut nonaktif")
}

func TestS41ToS46ProductUnits(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"barcode": "A-" + short(), "initial_unit": map[string]any{"unit_id": s.unit, "conversion_factor_milli": 1000, "sale_price": 1000, "is_default_sale": true}})
	box := s.must("POST", "/products/"+p.id+"/units", s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 12000, "sale_price": 11000, "purchase_price": 12000}).Data["id"].(string)
	s.must("POST", "/product-units/"+box+"/price-rules", s.owner, map[string]any{"minimum_quantity_milli": 1000, "price": 9000})

	// S44: koreksi isi satuan menghitung ulang HPP awal.
	e.exec(`UPDATE product_costs SET average_cost_per_base_milli=1000,last_cost_per_base_milli=1000 WHERE product_id=$1`, p.id)
	status(t, e.do("PUT", "/product-units/"+box, s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 24000, "sale_price": 11000, "purchase_price": 12000, "version": s.version("product_units", box)}), http.StatusOK, "koreksi faktor")
	equal(t, e.count(`SELECT average_cost_per_base_milli FROM product_costs WHERE product_id=$1`, p.id), 500, "HPP dikoreksi")

	// S41
	status(t, e.do("DELETE", "/product-units/"+box, s.owner, nil), http.StatusNoContent, "hapus satuan ber-price-rule")
	// S42
	rejected(t, e.do("DELETE", "/product-units/"+p.unit, s.owner, nil), "hapus satuan dasar")

	// S43
	barcode := "B-" + short()
	sku := e.text(`SELECT sku FROM products WHERE id=$1`, p.id)
	status(t, e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"base_unit_id": s.unit, "sku": sku, "name": "P", "barcode": barcode, "status": "active", "version": s.version("products", p.id)}), http.StatusOK, "ganti barcode produk")
	equal(t, e.text(`SELECT barcode FROM product_units WHERE id=$1`, p.unit), barcode, "barcode satuan dasar")
	other := "C-" + short()
	status(t, e.do("PUT", "/product-units/"+p.unit, s.owner, map[string]any{"unit_id": s.unit, "conversion_factor_milli": 1000, "barcode": other, "version": s.version("product_units", p.unit)}), http.StatusOK, "ganti barcode satuan")
	equal(t, e.text(`SELECT barcode FROM products WHERE id=$1`, p.id), other, "barcode produk")

	// S46
	update := func(extra map[string]any) response {
		body := map[string]any{"base_unit_id": s.unit, "sku": sku, "name": "P", "status": "active", "version": s.version("products", p.id)}
		for k, v := range extra {
			body[k] = v
		}
		return e.do("PUT", "/products/"+p.id, s.owner, body)
	}
	rejected(t, update(map[string]any{"name": "   "}), "nama spasi")
	rejected(t, update(map[string]any{"sku": "ada spasi"}), "SKU tidak valid")
	rejected(t, update(map[string]any{"minimum_stock_milli": -1}), "stok minimum negatif")
	rejected(t, update(map[string]any{"product_kind": "menu"}), "menu tanpa resep")
	status(t, update(map[string]any{"category_id": "", "sku": sku}), http.StatusOK, "kategori kosong")
}

func TestS45OpnameWithoutDifferenceIsRespected(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	box := s.must("POST", "/products/"+p.id+"/units", s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 12000, "sale_price": 11000}).Data["id"].(string)
	s.must("POST", "/inventory/adjustments", s.owner, map[string]any{"id": uuid.NewString(), "product_id": p.id, "product_unit_id": box, "movement_type": "adjustment", "quantity_milli": 1000, "reason": "satu dus"})
	opname := s.must("POST", "/inventory/opnames", s.owner, map[string]any{"items": []any{map[string]any{"product_id": p.id, "physical_quantity_milli": 12000}}}).Data["id"].(string)
	s.must("POST", "/inventory/opnames/"+opname+"/confirm", s.owner, nil)
	status(t, e.do("PUT", "/product-units/"+box, s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 24000, "sale_price": 11000, "version": s.version("product_units", box)}), http.StatusOK, "koreksi faktor")
	equal(t, s.balance(p), 12000, "stok yang sudah dihitung fisik tidak diubah")
}

func TestS47S48ConflictsAndStoreSettings(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	name := "Kategori " + short()
	s.must("POST", "/categories", s.owner, map[string]any{"name": name})
	status(t, e.do("POST", "/categories", s.owner, map[string]any{"name": name}), http.StatusConflict, "kategori ganda")
	status(t, e.do("POST", "/units", s.owner, map[string]any{"code": "pcs", "name": "x"}), http.StatusConflict, "satuan ganda")
	customer := map[string]any{"code": "C" + short(), "name": "A"}
	s.must("POST", "/customers", s.owner, customer)
	status(t, e.do("POST", "/customers", s.owner, customer), http.StatusConflict, "pelanggan ganda")

	removed := e.text(`SELECT name FROM categories WHERE store_id=$1 AND name<>$2 ORDER BY name LIMIT 1`, s.id, name)
	e.exec(`DELETE FROM categories WHERE store_id=$1 AND name=$2`, s.id, removed)
	settings := map[string]any{"name": "Toko", "business_type": "grocery", "timezone": "Asia/Jakarta", "version": s.version("stores", s.id)}
	status(t, e.do("PUT", "/admin/store", s.owner, settings), http.StatusOK, "simpan tanpa ganti jenis")
	equal(t, e.count(`SELECT count(*) FROM categories WHERE store_id=$1 AND name=$2`, s.id, removed), 0, "kategori terhapus tidak muncul lagi")
}

func TestS51ReseedKeepsOperationalData(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	seedTwice(t, e, s, func() {
		id := e.text(`SELECT id::text FROM products WHERE store_id=$1 AND sku='GRC-0001'`, s.id)
		e.exec(`UPDATE products SET status='inactive' WHERE id=$1`, id)
		e.exec(`UPDATE product_units SET sale_price=12345,sale_price_general=12345 WHERE product_id=$1`, id)
		e.exec(`UPDATE product_costs SET average_cost_per_base_milli=777 WHERE product_id=$1`, id)
	})
	id := e.text(`SELECT id::text FROM products WHERE store_id=$1 AND sku='GRC-0001'`, s.id)
	equal(t, e.text(`SELECT status FROM products WHERE id=$1`, id), "inactive", "status")
	equal(t, e.count(`SELECT sale_price FROM product_units WHERE product_id=$1`, id), 12345, "harga jual")
	equal(t, e.count(`SELECT average_cost_per_base_milli FROM product_costs WHERE product_id=$1`, id), 777, "HPP")
}
