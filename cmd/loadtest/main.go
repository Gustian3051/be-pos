// Command loadtest mengukur target PRD pada database BUANGAN: p95 pencarian
// < 300 ms pada 10.000 SKU dan p95 checkout 30 baris < 1 detik dengan 5 kasir.
// Nama database wajib berakhiran _load agar data sungguhan tidak tersentuh.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/sales"
	"github.com/pos/backend/migrations"
)

const (
	password   = "beban-uji-12345"
	hotItems   = 200 // produk laris yang diperebutkan antarkasir
	lines      = 30
	scarceQty  = 10
	maxRetries = 20
)

func main() {
	dbURL := flag.String("db", "", "URL database buangan (pemilik skema), nama berakhiran _load")
	api := flag.String("api", "http://127.0.0.1:8091", "alamat API yang memakai database tersebut")
	skus := flag.Int("skus", 10000, "jumlah produk")
	cashiers := flag.Int("cashiers", 5, "kasir bersamaan")
	perCashier := flag.Int("sales", 20, "penjualan per kasir")
	searches := flag.Int("searches", 100, "pencarian per kasir")
	flag.Parse()
	if err := run(*dbURL, *api, *skus, *cashiers, *perCashier, *searches); err != nil {
		log.Fatal(err)
	}
}

func run(dbURL, api string, skus, cashiers, perCashier, searches int) error {
	u, err := url.Parse(dbURL)
	if err != nil || !strings.HasSuffix(u.Path, "_load") {
		return errors.New("-db wajib dan nama database harus berakhiran _load")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, migrations.SQL); err != nil {
		return err
	}
	started := time.Now()
	scarce, err := seed(ctx, pool, skus, cashiers)
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	log.Printf("seed %d SKU dan %d kasir: %s", skus, cashiers, time.Since(started).Round(time.Millisecond))

	clients := make([]*client, cashiers)
	for i := range clients {
		if clients[i], err = login(api, fmt.Sprintf("kasir%d", i+1), pool, ctx, i); err != nil {
			return err
		}
	}
	units, err := unitIDs(ctx, pool)
	if err != nil {
		return err
	}

	var search, quote, sale samples
	var conflicts, failures, scarceSold atomic.Int64
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range searches {
				term := fmt.Sprintf("Barang beban %d", rand.IntN(skus))
				begin := time.Now()
				status, _, err := c.do("GET", "/api/v1/products?sellable=true&limit=25&search="+url.QueryEscape(term), nil)
				search.add(time.Since(begin))
				if err != nil || status != 200 {
					failures.Add(1)
				}
			}
		}()
	}
	wg.Wait()

	for _, c := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perCashier {
				if err := c.sell(pick(units), &quote, &sale, &conflicts); err != nil {
					log.Printf("checkout: %v", err)
					failures.Add(1)
				}
			}
			// Berebut stok terbatas: jumlah yang terjual tidak boleh melebihi stok.
			for range scarceQty {
				var ignored samples
				if err := c.sell([]string{scarce}, &ignored, &ignored, &conflicts); err == nil {
					scarceSold.Add(1)
				} else if !errors.Is(err, errSoldOut) {
					log.Printf("stok terbatas: %v", err)
					failures.Add(1)
				}
			}
		}()
	}
	wg.Wait()

	search.report("pencarian", 300*time.Millisecond)
	quote.report("quote 30 baris", 0)
	sale.report("checkout 30 baris", time.Second)
	log.Printf("konflik versi diulang: %d, kegagalan: %d", conflicts.Load(), failures.Load())
	log.Printf("stok terbatas %d, terjual %d", scarceQty, scarceSold.Load())

	mismatches, err := inventory.Reconcile(ctx, pool, slices.Concat(purchasing.Checks, cashier.Checks, sales.Checks)...)
	if err != nil {
		return err
	}
	log.Printf("rekonsiliasi: %d selisih", len(mismatches))
	if failures.Load() > 0 || scarceSold.Load() != scarceQty || len(mismatches) > 0 {
		return errors.New("uji beban gagal: ada kegagalan, oversell/undersell, atau selisih")
	}
	return nil
}

// seed mengisi data langsung lewat SQL, lengkap dengan ledger stok awalnya.
func seed(ctx context.Context, pool *pgxpool.Pool, skus, cashiers int) (string, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", err
	}
	var scarce string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var existing int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM products`).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return errors.New("database sudah berisi produk; buat database _load yang baru")
		}
		for i := range cashiers {
			id := uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES($1,$2,$2,$3)`,
				id, fmt.Sprintf("kasir%d", i+1), hash); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code='CASHIER'`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO registers(id,code,name) VALUES(gen_random_uuid(),$1,$1)`, fmt.Sprintf("L%d", i+1)); err != nil {
				return err
			}
		}
		category, unit, operation := uuid.New(), uuid.New(), uuid.New()
		statements := []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO categories(id,name,regulatory_class) VALUES($1,'Beban','GENERAL')`, []any{category}},
			{`INSERT INTO units(id,name,symbol,dimension) VALUES($1,'pcs','pcs','COUNT')`, []any{unit}},
			{`INSERT INTO products(id,sku,name,category_id,base_unit_id,inventory_mode)
				SELECT gen_random_uuid(), 'LOAD-'||i, 'Barang beban '||i, $1, $2, 'PACKAGED' FROM generate_series(0,$3::int) i`,
				[]any{category, unit, skus}}, // produk ke-skus adalah stok terbatas
			{`INSERT INTO product_units(id,product_id,unit_id,factor,quantity_step,selling_price_rp,price_version,is_sellable,is_purchasable)
				SELECT gen_random_uuid(), id, $1, 1, 1, 1500, 1, true, true FROM products`, []any{unit}},
			{`INSERT INTO product_barcodes(id,product_unit_id,barcode) SELECT gen_random_uuid(), pu.id, '899'||p.sku
				FROM product_units pu JOIN products p ON p.id=pu.product_id`, nil},
			{`INSERT INTO inventories(product_id,base_qty,value_rp,version)
				SELECT id, q, q*1000, 2 FROM (SELECT id, CASE WHEN sku='LOAD-'||$1::int THEN $2::int ELSE 100000 END AS q FROM products) p`,
				[]any{skus, scarceQty}},
			{`INSERT INTO inventory_buckets(product_id,product_unit_id,quantity)
				SELECT i.product_id, pu.id, i.base_qty::bigint FROM inventories i JOIN product_units pu ON pu.product_id=i.product_id`, nil},
			{`INSERT INTO stock_operations(id,type,actor_id,reason,posted_at)
				SELECT $1,'OPENING',id,'seed uji beban',now() FROM users LIMIT 1`, []any{operation}},
			{`INSERT INTO stock_operation_items(id,operation_id,product_id,product_unit_id,quantity,direction,factor_snapshot,value_rp)
				SELECT gen_random_uuid(), $1, i.product_id, pu.id, i.base_qty, 'IN', 1, i.value_rp
				FROM inventories i JOIN product_units pu ON pu.product_id=i.product_id`, []any{operation}},
			{`INSERT INTO stock_movements(product_id,product_unit_id,source_type,source_id,source_item_id,movement_kind,
					base_delta,bucket_delta,value_delta_rp,qty_after,value_after_rp,sequence_no)
				SELECT product_id,product_unit_id,'STOCK_OPERATION',operation_id,id,'OPENING',quantity,quantity::bigint,value_rp,quantity,value_rp,1
				FROM stock_operation_items`, nil},
		}
		for _, s := range statements {
			if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `SELECT pu.id::text FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE p.sku='LOAD-'||$1::int`, skus).Scan(&scarce)
	})
	if err != nil {
		return "", err
	}
	_, err = pool.Exec(ctx, `ANALYZE`)
	return scarce, err
}

func unitIDs(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	rows, err := pool.Query(ctx, `SELECT pu.id::text FROM product_units pu JOIN products p ON p.id=pu.product_id
		JOIN inventories i ON i.product_id=p.id WHERE i.base_qty > 1000 ORDER BY p.sku`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// pick: 3 baris dari produk laris (menimbulkan konflik), sisanya acak.
func pick(units []string) []string {
	chosen := map[string]bool{}
	out := make([]string, 0, lines)
	add := func(u string) {
		if !chosen[u] {
			chosen[u] = true
			out = append(out, u)
		}
	}
	for len(out) < 3 {
		add(units[rand.IntN(min(hotItems, len(units)))])
	}
	for len(out) < lines {
		add(units[rand.IntN(len(units))])
	}
	return out
}

type client struct {
	base, cookie, csrf, shift string
	http                      *http.Client
}

func (c *client) do(method, path string, body any, headers ...string) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if c.cookie == "" {
		for _, ck := range res.Cookies() {
			c.cookie = ck.Name + "=" + ck.Value
		}
	}
	return res.StatusCode, data, err
}

func login(api, username string, pool *pgxpool.Pool, ctx context.Context, index int) (*client, error) {
	c := &client{base: api, http: &http.Client{Timeout: 60 * time.Second}}
	status, body, err := c.do("POST", "/api/v1/auth/login", map[string]string{"username": username, "password": password})
	if err != nil || status != 200 {
		return nil, fmt.Errorf("login %s: %d %s %v", username, status, body, err)
	}
	var session struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &session); err != nil {
		return nil, err
	}
	c.csrf = session.Data.CSRF
	var register string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM registers WHERE code=$1`, fmt.Sprintf("L%d", index+1)).Scan(&register); err != nil {
		return nil, err
	}
	status, body, err = c.do("POST", "/api/v1/cashier/sessions",
		map[string]string{"register_id": register, "opening_cash_rp": "0"}, "Idempotency-Key", uuid.NewString())
	if err != nil || status != 201 {
		return nil, fmt.Errorf("buka shift: %d %s %v", status, body, err)
	}
	var opened struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &opened); err != nil {
		return nil, err
	}
	c.shift = opened.Data.ID
	return c, nil
}

var errSoldOut = errors.New("stok habis")

// sell melakukan quote lalu checkout; konflik versi diulang dengan quote baru.
func (c *client) sell(units []string, quoteTimes, saleTimes *samples, conflicts *atomic.Int64) error {
	items := make([]map[string]any, len(units))
	for i, u := range units {
		items[i] = map[string]any{"product_unit_id": u, "quantity": "1"}
	}
	for range maxRetries {
		begin := time.Now()
		status, body, err := c.do("POST", "/api/v1/sales/quote", map[string]any{"cashier_session_id": c.shift, "items": items})
		quoteTimes.add(time.Since(begin))
		if err != nil {
			return err
		}
		if status == 409 && bytes.Contains(body, []byte("STOCK")) || status == 409 && bytes.Contains(body, []byte("PACKAGE")) {
			return errSoldOut
		}
		if status != 200 {
			return fmt.Errorf("quote %d %s", status, body)
		}
		var q struct {
			Data struct {
				Items []struct {
					Unit   string `json:"product_unit_id"`
					Qty    string `json:"quantity"`
					Price  string `json:"unit_price_rp"`
					PriceV string `json:"price_version"`
					StockV string `json:"inventory_version"`
				} `json:"items"`
				Plan   json.RawMessage `json:"unpack_plan"`
				Total  string          `json:"total_rp"`
				Policy string          `json:"policy_version"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &q); err != nil {
			return err
		}
		checkout := make([]map[string]any, len(q.Data.Items))
		for i, it := range q.Data.Items {
			checkout[i] = map[string]any{"product_unit_id": it.Unit, "quantity": it.Qty, "expected_unit_price_rp": it.Price,
				"expected_price_version": it.PriceV, "expected_inventory_version": it.StockV}
		}
		begin = time.Now()
		status, body, err = c.do("POST", "/api/v1/sales", map[string]any{
			"cashier_session_id": c.shift, "items": checkout, "unpack_plan": q.Data.Plan, "unpack_confirmed": false,
			"expected_total_rp": q.Data.Total, "expected_policy_version": q.Data.Policy, "eligibility_confirmed": nil,
			"payments": []map[string]string{{"method": "CASH", "amount_rp": q.Data.Total, "tendered_rp": q.Data.Total}},
		}, "Idempotency-Key", uuid.NewString())
		saleTimes.add(time.Since(begin))
		switch {
		case err != nil:
			return err
		case status == 201:
			return nil
		case status == 409 && bytes.Contains(body, []byte("INVENTORY_CHANGED")):
			conflicts.Add(1)
		case status == 409 && bytes.Contains(body, []byte("STOCK")):
			return errSoldOut
		default:
			return fmt.Errorf("checkout %d %s", status, body)
		}
	}
	return fmt.Errorf("masih konflik setelah %d percobaan", maxRetries)
}

type samples struct {
	mu     sync.Mutex
	values []time.Duration
}

func (s *samples) add(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values = append(s.values, d)
}

func (s *samples) report(name string, target time.Duration) {
	if len(s.values) == 0 {
		log.Printf("%s: tidak ada sampel", name)
		return
	}
	slices.Sort(s.values)
	at := func(p float64) time.Duration {
		return s.values[min(len(s.values)-1, int(p*float64(len(s.values))))].Round(time.Millisecond)
	}
	verdict := ""
	if target > 0 {
		verdict = fmt.Sprintf(" | target p95 < %s: %v", target, at(0.95) < target)
	}
	log.Printf("%s: n=%d p50=%s p95=%s maks=%s%s", name, len(s.values), at(0.5), at(0.95), at(1), verdict)
}
