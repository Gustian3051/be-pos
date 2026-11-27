package integration

import (
	"bytes"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pos/backend/internal/config"
)

// withStorage mengaktifkan penyimpanan gambar memakai RustFS uji.
func withStorage(t *testing.T) func(*config.Config) {
	endpoint := os.Getenv("TEST_STORAGE_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_STORAGE_ENDPOINT tidak diisi")
	}
	return func(c *config.Config) {
		c.StorageEndpoint = endpoint
		c.StorageAccessKey = os.Getenv("TEST_STORAGE_ACCESS_KEY")
		c.StorageSecretKey = os.Getenv("TEST_STORAGE_SECRET_KEY")
		c.StorageBucket = "warungkasir-test"
		c.MaxImageBytes = 3 << 20
	}
}

func pngBytes(t *testing.T, size int) []byte {
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func (e *env) upload(path, token string, content []byte, headers ...string) response {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "gambar.png")
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = part.Write(content)
	_ = writer.Close()
	req := httptest.NewRequest("PUT", "/api/v1"+path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return parse(rec)
}

func (e *env) download(url, token string, headers ...string) *httptest.ResponseRecorder {
	return e.raw("GET", url, append([]string{"Authorization", "Bearer " + token}, headers...)...)
}

func TestImageUploadDownloadAndDelete(t *testing.T) {
	e := newEnv(t, withStorage(t))
	s := e.newStore()
	p := s.product(1000)
	cashier := e.token(s.user("cashier"), "kasir-gambar")
	path := "/products/" + p.id + "/image"
	picture := pngBytes(t, 8)

	status(t, e.upload(path, cashier, picture), http.StatusForbidden, "kasir tidak boleh mengunggah")
	rejected(t, e.upload(path, s.owner, []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")), "bukan gambar yang diizinkan")
	status(t, e.upload(path, s.owner, bytes.Repeat([]byte{0}, 4<<20)), http.StatusRequestEntityTooLarge, "terlalu besar")

	r := e.upload(path, s.owner, picture)
	status(t, r, http.StatusOK, "unggah")
	url, _ := r.Data["image_url"].(string)
	if !strings.HasPrefix(url, "/api/v1/products/"+p.id+"/image?v=") {
		t.Fatalf("image_url %q", url)
	}
	detail := e.must("GET", "/products/"+p.id, s.owner, nil)
	equal(t, detail.Data["product"].(map[string]any)["image_url"], any(url), "detail produk")
	if pull := string(e.must("GET", "/sync/pull", s.owner, nil).Body); !strings.Contains(pull, strings.ReplaceAll(url, "&", "\\u0026")) {
		t.Errorf("pull tidak memuat image_url")
	}

	got := e.download(url, cashier, "Accept-Encoding", "gzip")
	equal(t, got.Code, http.StatusOK, "unduh oleh kasir")
	equal(t, got.Header().Get("Content-Type"), "image/png", "tipe")
	equal(t, got.Header().Get("Content-Encoding"), "", "gambar tidak dikompresi ulang")
	if !bytes.Equal(got.Body.Bytes(), picture) {
		t.Errorf("isi berbeda: %d vs %d byte", got.Body.Len(), len(picture))
	}
	if !strings.Contains(got.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("cache: %q", got.Header().Get("Cache-Control"))
	}
	equal(t, e.download(url, cashier, "If-None-Match", got.Header().Get("ETag")).Code, http.StatusNotModified, "cache klien")

	other := e.newStore()
	equal(t, e.download(url, other.owner).Code, http.StatusNotFound, "toko lain tidak bisa melihat")
	status(t, e.upload(path, other.owner, picture), http.StatusNotFound, "toko lain tidak bisa menimpa")

	// Ganti gambar: URL berubah, objek lama dibuang.
	oldKey := e.text(`SELECT image_key FROM products WHERE id=$1`, p.id)
	second := e.upload(path, s.owner, pngBytes(t, 16))
	status(t, second, http.StatusOK, "ganti")
	if second.Data["image_url"] == any(url) || e.text(`SELECT image_key FROM products WHERE id=$1`, p.id) == oldKey {
		t.Error("URL/objek tidak berubah")
	}

	status(t, e.do("DELETE", path, s.owner, nil), http.StatusNoContent, "hapus")
	equal(t, e.download(path, s.owner).Code, http.StatusNotFound, "sudah terhapus")
	equal(t, e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action LIKE 'product.image%'`, s.id), 3, "audit")
}

func TestStoreLogo(t *testing.T) {
	e := newEnv(t, withStorage(t))
	s := e.newStore()
	picture := pngBytes(t, 8)
	cashier := e.token(s.user("cashier"), "kasir-logo")
	status(t, e.upload("/admin/store/logo", cashier, picture), http.StatusForbidden, "kasir")
	r := e.upload("/admin/store/logo", s.owner, picture)
	status(t, r, http.StatusOK, "unggah logo")
	url := r.Data["logo_url"].(string)
	equal(t, e.must("GET", "/admin/store", cashier, nil).Data["logo_url"], any(url), "pengaturan toko")
	equal(t, e.download(url, cashier).Code, http.StatusOK, "unduh")
	p := s.product(1000)
	s.stock(p, 1)
	v := s.sell(p, 1, 1000, "qris", nil)
	receipt := e.must("GET", "/sales/"+v.id+"/receipt", s.owner, nil)
	equal(t, receipt.Data["store"].(map[string]any)["logo_url"], any(url), "struk")
	status(t, e.do("DELETE", "/admin/store/logo", s.owner, nil), http.StatusNoContent, "hapus")
}

func TestImagesUnavailableWithoutStorage(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	r := e.upload("/products/"+p.id+"/image", s.owner, pngBytes(t, 8))
	status(t, r, http.StatusServiceUnavailable, "tanpa storage")
	equal(t, r.Code, "storage_unavailable", "kode")
}

func TestReviewRRefreshRevocationReasons(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	refresh := func(token string) response {
		return e.do("POST", "/auth/refresh", "", map[string]any{"refresh_token": token})
	}
	// Token yang dicabut karena logout tidak boleh mematikan sesi baru.
	old := e.login(s.username, "dev-a").Data["refresh_token"].(string)
	e.must("POST", "/auth/logout", "", map[string]any{"refresh_token": old})
	current := e.login(s.username, "dev-a").Data["refresh_token"].(string)
	status(t, refresh(old), http.StatusUnauthorized, "token logout")
	next := refresh(current)
	status(t, next, http.StatusOK, "sesi baru tetap hidup")

	// Refresh ganda berdekatan: yang kedua ditolak tanpa mematikan pemenangnya.
	token := next.Data["refresh_token"].(string)
	winner := refresh(token)
	status(t, winner, http.StatusOK, "pertama")
	status(t, refresh(token), http.StatusUnauthorized, "kedua")
	status(t, refresh(winner.Data["refresh_token"].(string)), http.StatusOK, "pemenang masih sah")
}

func TestReviewRPriceRuleHistoryKept(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	rule := e.must("POST", "/product-units/"+p.unit+"/price-rules", s.owner, map[string]any{"minimum_quantity_milli": 1000, "price": 8000, "effective_from": "2020-01-01T00:00:00Z"}).Data["id"].(string)
	offline := s.saleBody(p, 1, 8000, "qris", nil)
	offline["business_at"] = e.text(`SELECT to_char(now() AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"')`)
	e.exec(`SELECT pg_sleep(1.2)`)
	updated := e.must("PUT", "/price-rules/"+rule, s.owner, map[string]any{"price": 9000})
	equal(t, s.push("sale.create", offline)["status"], any("succeeded"), "harga lama untuk transaksi lama")
	s.sell(p, 1, 9000, "qris", nil)
	e.must("DELETE", "/price-rules/"+updated.Data["id"].(string), s.owner, nil)
	s.sell(p, 1, 10000, "qris", nil)
	equal(t, e.count(`SELECT count(*) FROM price_rules WHERE product_unit_id=$1`, p.unit), 2, "riwayat disimpan")
}
