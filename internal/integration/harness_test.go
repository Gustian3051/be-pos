// Package integration menguji API terhadap PostgreSQL sungguhan.
//
// Jalankan setelah migrasi diterapkan pada database khusus uji:
//
//	DATABASE_URL=$TEST_DATABASE_URL go run ./cmd/migrate
//	TEST_DATABASE_URL=... go test ./internal/integration/
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/app"
	"github.com/pos/backend/internal/config"
	"github.com/pos/backend/internal/platform/audit"
)

const password = "kata-sandi-uji-12345"

type env struct {
	t      *testing.T
	db     *pgxpool.Pool
	router *gin.Engine
	cfg    config.Config
}

func newEnv(t *testing.T, mutate ...func(*config.Config)) *env {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL tidak diisi")
	}
	db, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	cfg := config.Config{
		JWTSecret: "integration-test-secret-0123456789-abcdef", AccessTokenTTL: time.Hour,
		RefreshTokenTTL: time.Hour, OfflineGrantTTL: 72 * time.Hour, MaxBodyBytes: 2 << 20,
		LoginRateLimit: 100000, LoginRateWindow: time.Minute, StoreTimezone: "Asia/Jakarta",
	}
	for _, m := range mutate {
		m(&cfg)
	}
	gin.SetMode(gin.ReleaseMode)
	return (&env{t: t, cfg: cfg}).withPool(db)
}

// withPool membangun API yang sama di atas pool lain.
func (e *env) withPool(db *pgxpool.Pool) *env {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := app.NewRouter(app.Dependencies{Config: e.cfg, DB: db, Log: log, Audit: audit.New(db, log)})
	return &env{t: e.t, cfg: e.cfg, db: db, router: router}
}

type response struct {
	Status int
	Body   []byte
	Data   map[string]any
	Code   string
}

func (e *env) do(method, path, token string, body any, headers ...string) response {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, "/api/v1"+path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return parse(rec)
}

func parse(rec *httptest.ResponseRecorder) response {
	out := response{Status: rec.Code, Body: rec.Body.Bytes()}
	var envelope struct {
		Data  any `json:"data"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(out.Body, &envelope) == nil {
		out.Data, _ = envelope.Data.(map[string]any)
		if envelope.Error != nil {
			out.Code = envelope.Error.Code
		}
	}
	return out
}

// must gagal bila status respons bukan 2xx.
func (e *env) must(method, path, token string, body any) response {
	e.t.Helper()
	r := e.do(method, path, token, body)
	if r.Status < 200 || r.Status > 299 {
		e.t.Fatalf("%s %s: status %d: %s", method, path, r.Status, r.Body)
	}
	return r
}

func (e *env) count(query string, args ...any) int64 {
	e.t.Helper()
	var n int64
	if err := e.db.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return n
}

func (e *env) text(query string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.db.QueryRow(context.Background(), query, args...).Scan(&s); err != nil {
		e.t.Fatalf("query %q: %v", query, err)
	}
	return s
}

type store struct {
	*env
	id, username, owner, unit, box, shiftID string
	seq                                     *atomic.Int64
}

func (e *env) login(username, device string) response {
	return e.do("POST", "/auth/login", "", map[string]any{
		"username": username, "password": password, "device_code": device,
		"device_name": device, "device_fingerprint": "fingerprint-" + device + "-000000",
	})
}

func (e *env) token(username, device string) string {
	e.t.Helper()
	r := e.login(username, device)
	if r.Status != http.StatusOK {
		e.t.Fatalf("login %s/%s: %d %s", username, device, r.Status, r.Body)
	}
	return r.Data["access_token"].(string)
}

func short() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:12] }

func (e *env) newStore() *store {
	e.t.Helper()
	username := "own" + short()
	e.must("POST", "/auth/register", "", map[string]any{
		"store_name": "Toko Uji", "business_type": "grocery", "username": username,
		"full_name": "Pemilik Uji", "password": password,
	})
	s := &store{env: e, username: username, seq: &atomic.Int64{}}
	s.owner = e.token(username, "owner-device")
	s.id = e.text(`SELECT store_id::text FROM users WHERE username=$1`, username)
	s.unit = e.text(`SELECT id::text FROM units WHERE store_id=$1 AND allows_fraction=false ORDER BY (code='PCS') DESC,code LIMIT 1`, s.id)
	s.box = e.text(`SELECT id::text FROM units WHERE store_id=$1 AND id<>$2 ORDER BY code LIMIT 1`, s.id, s.unit)
	return s
}

func (s *store) user(role string) string {
	s.t.Helper()
	roleID := s.text(`SELECT id::text FROM roles WHERE store_id=$1 AND code=$2`, s.id, role)
	username := role[:3] + short()
	s.must("POST", "/admin/users", s.owner, map[string]any{"role_id": roleID, "username": username, "full_name": "Staf Uji", "password": password})
	return username
}

type product struct{ id, unit string }

func (s *store) product(price int64, extra ...map[string]any) product {
	s.t.Helper()
	body := map[string]any{
		"base_unit_id": s.unit, "sku": "SKU-" + strings.ToUpper(short()), "name": "Produk " + short(),
		"initial_unit": map[string]any{"unit_id": s.unit, "conversion_factor_milli": 1000, "sale_price": price, "is_default_sale": true},
	}
	for _, m := range extra {
		for k, v := range m {
			body[k] = v
		}
	}
	r := s.must("POST", "/products", s.owner, body)
	id := r.Data["id"].(string)
	return product{id: id, unit: s.text(`SELECT id::text FROM product_units WHERE product_id=$1 AND unit_id=$2`, id, s.unit)}
}

func (s *store) stock(p product, qty int64, batch ...string) {
	s.t.Helper()
	body := map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": "opening", "quantity_milli": qty * 1000, "reason": "stok awal uji"}
	if len(batch) > 0 {
		body["batch_number"] = batch[0]
	}
	s.must("POST", "/inventory/adjustments", s.owner, body)
}

func (s *store) balance(p product) int64 {
	s.t.Helper()
	return s.count(`SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY seq DESC LIMIT 1),0)`, p.id)
}

func (s *store) openShift(token string) string {
	s.t.Helper()
	return s.must("POST", "/shifts", token, map[string]any{"opening_amount": 100000}).Data["id"].(string)
}

func (s *store) closeShift(token, id string) {
	s.t.Helper()
	s.must("POST", "/shifts/"+id+"/close", token, map[string]any{"actual_amount": 0, "notes": "tutup uji"})
}

func (s *store) customer() string {
	s.t.Helper()
	return s.must("POST", "/customers", s.owner, map[string]any{"code": "C" + short(), "name": "Pelanggan Uji"}).Data["id"].(string)
}

func (s *store) supplier() string {
	s.t.Helper()
	return s.must("POST", "/suppliers", s.owner, map[string]any{"code": "S" + short(), "name": "Pemasok Uji"}).Data["id"].(string)
}

// saleBody menyusun penjualan qty unit dengan satu metode pembayaran.
func (s *store) saleBody(p product, qty, amount int64, method string, extra map[string]any) map[string]any {
	body := map[string]any{
		"id": uuid.NewString(), "device_sequence": s.seq.Add(1),
		"items":    []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": qty * 1000}},
		"payments": []any{map[string]any{"method": method, "amount": amount}},
	}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

type sale struct{ id, item string }

func (s *store) sell(p product, qty, amount int64, method string, extra map[string]any) sale {
	s.t.Helper()
	body := s.saleBody(p, qty, amount, method, extra)
	s.must("POST", "/sales", s.owner, body)
	id := body["id"].(string)
	return sale{id: id, item: s.text(`SELECT id::text FROM sale_items WHERE sale_id=$1 LIMIT 1`, id)}
}

type purchase struct{ id, item string }

// buy membuat pembelian dan menerima seluruh barangnya.
func (s *store) buy(p product, qty, unitCost int64, extra map[string]any) purchase {
	s.t.Helper()
	body := map[string]any{
		"supplier_id": s.supplier(),
		"items":       []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": qty * 1000, "unit_cost": unitCost}},
	}
	for k, v := range extra {
		body[k] = v
	}
	id := s.must("POST", "/purchases", s.owner, body).Data["id"].(string)
	item := s.text(`SELECT id::text FROM purchase_items WHERE purchase_id=$1 LIMIT 1`, id)
	s.must("POST", "/purchases/"+id+"/receive", s.owner, map[string]any{"items": []any{map[string]any{"purchase_item_id": item, "quantity_milli": qty * 1000}}})
	return purchase{id: id, item: item}
}

func num(v any) int64 {
	f, ok := v.(float64)
	if !ok {
		return -1 << 62
	}
	return int64(f)
}

func status(t *testing.T, r response, want int, context string) {
	t.Helper()
	if r.Status != want {
		t.Fatalf("%s: status %d, ingin %d: %s", context, r.Status, want, r.Body)
	}
}

func equal[T comparable](t *testing.T, got, want T, context string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %s, ingin %s", context, fmt.Sprint(got), fmt.Sprint(want))
	}
}
