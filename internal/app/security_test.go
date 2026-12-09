package app_test

import (
	"bytes"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Izin tiap route (salah satu cukup). Daftar kosong = cukup login. Route baru
// yang tidak dicantumkan membuat tes gagal.
var routePermissions = map[string][]string{
	"GET /api/v1/auth/me": {}, "POST /api/v1/auth/logout": {}, "POST /api/v1/auth/change-password": {},
	"GET /api/v1/users": {"users.write"}, "POST /api/v1/users": {"users.write"}, "PATCH /api/v1/users/:id": {"users.write"},
	"POST /api/v1/users/:id/reset-password": {"users.write"}, "GET /api/v1/roles": {"users.write"},
	"GET /api/v1/settings/store": {"settings.read"}, "PATCH /api/v1/settings/store": {"settings.write"},
	"GET /api/v1/settings/compliance": {"compliance.write"}, "PATCH /api/v1/settings/compliance": {"compliance.write"},
	"GET /api/v1/registers": {"cashier.open", "registers.write"}, "POST /api/v1/registers": {"registers.write"},
	"PATCH /api/v1/registers/:id": {"registers.write"},
	"GET /api/v1/categories":      {"catalog.read"}, "POST /api/v1/categories": {"catalog.write"}, "PATCH /api/v1/categories/:id": {"catalog.write"},
	"GET /api/v1/brands": {"catalog.read"}, "POST /api/v1/brands": {"catalog.write"}, "PATCH /api/v1/brands/:id": {"catalog.write"},
	"GET /api/v1/units": {"catalog.read"}, "POST /api/v1/units": {"catalog.write"}, "PATCH /api/v1/units/:id": {"catalog.write"},
	"GET /api/v1/products": {"catalog.read"}, "POST /api/v1/products": {"catalog.write"}, "GET /api/v1/products/lookup": {"catalog.read"},
	"GET /api/v1/products/:id": {"catalog.read"}, "PATCH /api/v1/products/:id": {"catalog.write"},
	"PUT /api/v1/products/:id/unit-configuration":          {"catalog.write"},
	"PATCH /api/v1/products/:id/units/:unitId/price":       {"pricing.write"},
	"GET /api/v1/products/:id/units/:unitId/price-history": {"pricing.write"},
	"POST /api/v1/products/:id/units/:unitId/barcodes":     {"catalog.write"},
	"PATCH /api/v1/barcodes/:id":                           {"catalog.write"},
	"GET /api/v1/inventory":                                {"inventory.read"},
	"GET /api/v1/inventory/:productId":                     {"inventory.read"},
	"GET /api/v1/inventory/:productId/movements":           {"inventory.read"},
	"POST /api/v1/inventory/openings":                      {"inventory.opening"},
	"POST /api/v1/inventory/adjustments":                   {"inventory.adjust"},
	"POST /api/v1/inventory/unpacks":                       {"inventory.unpack"},
	"GET /api/v1/suppliers":                                {"suppliers.read"},
	"POST /api/v1/suppliers":                               {"suppliers.write"},
	"PATCH /api/v1/suppliers/:id":                          {"suppliers.write"},
	"GET /api/v1/purchases":                                {"purchasing.read"},
	"POST /api/v1/purchases":                               {"purchasing.post"},
	"GET /api/v1/purchases/:id":                            {"purchasing.read"},
	"GET /api/v1/cashier/sessions/open":                    {"sales.return", "cash.record", "purchasing.correct"},
	"GET /api/v1/cash-entries":                             {"cash.record", "cashier.open", "cashier.emergency_close"},
	"POST /api/v1/sales/:id/returns/preview":               {"sales.return"},
	"POST /api/v1/sales/:id/returns":                       {"sales.return"},
	"POST /api/v1/purchases/:id/returns/preview":           {"purchasing.correct"},
	"POST /api/v1/purchases/:id/returns":                   {"purchasing.correct"},
	"POST /api/v1/purchases/:id/corrections/preview":       {"purchasing.correct"},
	"POST /api/v1/purchases/:id/corrections":               {"purchasing.correct"},
	"GET /api/v1/products/import/template":                 {"catalog.write"},
	// Memeriksa dan menyimpan butuh catalog.write DAN pricing.write.
	"POST /api/v1/products/import/check":      {"pricing.write"},
	"POST /api/v1/products/import":            {"pricing.write"},
	"POST /api/v1/cash-entries":               {"cash.record"},
	"POST /api/v1/cash-entries/:id/reverse":   {"cash.record"},
	"POST /api/v1/cashier/sessions":           {"cashier.open"},
	"GET /api/v1/cashier/sessions/current":    {"cashier.open"},
	"GET /api/v1/cashier/sessions/:id":        {"cashier.open", "cashier.emergency_close"},
	"POST /api/v1/cashier/sessions/:id/close": {"cashier.close", "cashier.emergency_close"},
	"POST /api/v1/sales/quote":                {"sales.post"},
	"POST /api/v1/sales":                      {"sales.post"},
	"GET /api/v1/sales":                       {"sales.read.own", "sales.read.all"},
	"GET /api/v1/sales/:id":                   {"sales.read.own", "sales.read.all"},
	"GET /api/v1/sales/:id/receipt":           {"sales.read.own", "sales.read.all"},
	"GET /api/v1/reports/sales":               {"reports.sales"},
	"GET /api/v1/reports/profit":              {"reports.cost"},
	"GET /api/v1/reports/stock":               {"reports.stock"},
	"GET /api/v1/reports/shifts":              {"cashier.emergency_close"},
	"GET /api/v1/audit-logs":                  {"audit.read"},
	"GET /api/v1/products/:id/recipe":         {"catalog.read"},
	"PUT /api/v1/products/:id/recipe":         {"catalog.write"},
	"GET /api/v1/production-orders":           {"production.read"},
	"GET /api/v1/production-orders/:id":       {"production.read"},
	"POST /api/v1/production-orders":          {"production.post"},
}

func concrete(path string) string {
	const id = "00000000-0000-0000-0000-000000000000"
	return strings.NewReplacer(":id", id, ":unitId", id, ":productId", id).Replace(path)
}

func TestEveryRouteEnforcesAuthenticationAndPermission(t *testing.T) {
	a := testkit.NewApp(t)
	roles := map[string]*testkit.Client{}
	granted := map[string][]string{}
	for _, role := range []string{"OWNER", "ADMIN", "CASHIER", "PRICING"} {
		roles[role] = a.As(role)
		r := roles[role].Do("GET", "/api/v1/auth/me", nil)
		for i := 0; i < r.Len("data", "permissions"); i++ {
			granted[role] = append(granted[role], r.Str("data", "permissions", i))
		}
	}
	seen := 0
	for _, route := range a.Router.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v1/") || route.Path == "/api/v1/auth/login" {
			continue
		}
		key := route.Method + " " + route.Path
		need, listed := routePermissions[key]
		if !listed {
			t.Errorf("route belum ada di matriks: %s", key)
			continue
		}
		seen++
		path := concrete(route.Path)
		if r := a.Anonymous().Do(route.Method, path, nil); r.Status != 401 {
			t.Errorf("%s tanpa sesi: %d", key, r.Status)
		}
		if key == "POST /api/v1/auth/logout" {
			continue
		}
		for role, client := range roles {
			allowed := len(need) == 0 || slices.ContainsFunc(need, func(p string) bool { return slices.Contains(granted[role], p) })
			// Impor menulis barang beserta harga: butuh catalog.write juga.
			if strings.HasPrefix(key, "POST /api/v1/products/import") {
				allowed = allowed && slices.Contains(granted[role], "catalog.write")
			}
			r := client.Do(route.Method, path, nil)
			if forbidden := r.Status == 403; forbidden == allowed {
				t.Errorf("%s sebagai %s: %d, diizinkan=%v", key, role, r.Status, allowed)
			}
			if r.Status >= 500 {
				t.Errorf("%s sebagai %s: %d %s", key, role, r.Status, r.Body)
			}
		}
		if route.Method != "GET" {
			if r := roles["OWNER"].Do(route.Method, path, nil, "X-CSRF-Token", ""); r.Status != 403 || r.Str("error", "code") != "CSRF_INVALID" {
				t.Errorf("%s tanpa CSRF: %d %s", key, r.Status, r.Body)
			}
		}
	}
	if seen != len(routePermissions) {
		t.Errorf("matriks memuat %d route, router %d", len(routePermissions), seen)
	}
}

// AT-22: payload injection diperlakukan sebagai data; rahasia tidak masuk log.
func TestInjectionAndLogHygiene(t *testing.T) {
	var logs bytes.Buffer
	a := testkit.NewApp(t, testkit.LogTo(&logs))
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	owner := a.As("OWNER")
	owner.Coffee()
	payload := `' OR 1=1; DROP TABLE users; --`
	if _, r := a.Login(payload, payload+"password"); r.Status != 401 {
		t.Fatalf("login: %d %s", r.Status, r.Body)
	}
	for _, path := range []string{"/api/v1/products?search=", "/api/v1/inventory?search=", "/api/v1/audit-logs?entity_type="} {
		r := owner.Do("GET", path+"%27%20OR%201%3D1%3B%20DROP%20TABLE%20users%3B%20--", nil)
		if r.Status != 200 || r.Len("data") != 0 {
			t.Fatalf("%s: %d %s", path, r.Status, r.Body)
		}
	}
	if r := owner.Do("GET", "/api/v1/products/lookup?barcode=%27%3BDROP", nil); r.Status != 404 {
		t.Fatalf("barcode: %d", r.Status)
	}
	name := owner.Do("POST", "/api/v1/brands", map[string]any{"name": "Robert'); DROP TABLE brands;--"})
	if name.Status != 201 || owner.Do("GET", "/api/v1/brands", nil).Len("data") != 1 {
		t.Fatalf("brand: %d %s", name.Status, name.Body)
	}
	var users int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM users`).Scan(&users); err != nil || users != 1 {
		t.Fatalf("users %d %v", users, err)
	}
	text := logs.String()
	if !strings.Contains(text, `"route":"/api/v1/auth/login"`) {
		t.Fatal("log request tidak tertangkap")
	}
	secrets := []string{testkit.Password, "DROP TABLE", owner.CSRF, owner.Cookies[0].Value, "argon2"}
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Errorf("log memuat rahasia atau masukan mentah: %q", secret[:6])
		}
	}
}

// T-114: perubahan master sensitif tercatat di audit.
func TestCatalogChangesAreAudited(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee := owner.Coffee()
	owner.Do("PATCH", "/api/v1/products/"+coffee.ID, map[string]any{"name": "Baru"}, "If-Match", "1")
	owner.Do("PATCH", "/api/v1/products/"+coffee.ID+"/units/"+coffee.PU[0]+"/price", map[string]any{"selling_price_rp": "2500", "reason": "naik"}, "If-Match", "1")
	owner.Do("PATCH", "/api/v1/categories/"+coffee.Category, map[string]any{"regulatory_class": "TOBACCO"}, "If-Match", "1")
	for _, action := range []string{"category.create", "category.update", "unit.create", "product.create", "product.update", "product.price"} {
		var n int
		if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs WHERE action=$1 AND actor_id=$2 AND request_id <> ''`,
			action, owner.UserID).Scan(&n); err != nil || n == 0 {
			t.Errorf("%s tidak tercatat (%d, %v)", action, n, err)
		}
	}
}
