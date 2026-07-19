package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		log.Fatal(err)
	}
	entries, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		log.Fatal(err)
	}
	sort.Strings(entries)
	for _, path := range entries {
		version := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&exists); err != nil {
			log.Fatal(err)
		}
		if exists {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(body)); err != nil {
			log.Fatalf("migration %s: %v", version, err)
		}
		// Every successful migration must be recorded by the runner. Older
		// migration files also insert their own version, so ON CONFLICT keeps
		// this compatible while preventing future migrations from being
		// applied without a schema_migrations record.
		if _, err := conn.Exec(ctx, `
			INSERT INTO schema_migrations(version)
			VALUES ($1)
			ON CONFLICT (version) DO NOTHING
		`, version); err != nil {
			log.Fatalf("record migration %s: %v", version, err)
		}
		fmt.Printf("applied %s\n", version)
	}
	if err := applyCompatibilityRepairs(ctx, conn); err != nil {
		log.Fatalf("compatibility repairs: %v", err)
	}
}

func applyCompatibilityRepairs(ctx context.Context, conn *pgx.Conn) error {
	_, err := conn.Exec(ctx, `
ALTER TABLE IF EXISTS cash_movements ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';
UPDATE cash_movements SET fund_source='cashier' WHERE fund_source IS NULL OR fund_source='';
ALTER TABLE IF EXISTS cash_movements ALTER COLUMN fund_source SET DEFAULT 'cashier';
ALTER TABLE IF EXISTS cash_movements ALTER COLUMN fund_source SET NOT NULL;
ALTER TABLE IF EXISTS cash_movements DROP CONSTRAINT IF EXISTS cash_movements_fund_source_check;
ALTER TABLE IF EXISTS cash_movements ADD CONSTRAINT cash_movements_fund_source_check CHECK(fund_source IN ('cashier','owner'));
ALTER TABLE IF EXISTS cash_movements DROP CONSTRAINT IF EXISTS cash_movements_movement_type_check;
ALTER TABLE IF EXISTS cash_movements ADD CONSTRAINT cash_movements_movement_type_check CHECK(movement_type IN ('income','expense','capital','owner_draw','correction'));
ALTER TABLE IF EXISTS cash_movements DROP CONSTRAINT IF EXISTS cash_movements_direction_check;
ALTER TABLE IF EXISTS cash_movements ADD CONSTRAINT cash_movements_direction_check CHECK(direction IN ('in','out'));
ALTER TABLE IF EXISTS cash_movements ALTER COLUMN id SET DEFAULT gen_random_uuid();
CREATE INDEX IF NOT EXISTS cash_movements_shift_source_time_idx ON cash_movements(store_id,shift_id,fund_source,created_at DESC,id) WHERE shift_id IS NOT NULL;

ALTER TABLE IF EXISTS payments ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';
UPDATE payments SET fund_source='cashier' WHERE fund_source IS NULL OR fund_source='';
ALTER TABLE IF EXISTS payments ALTER COLUMN fund_source SET DEFAULT 'cashier';
ALTER TABLE IF EXISTS payments ALTER COLUMN fund_source SET NOT NULL;

ALTER TABLE IF EXISTS purchases ALTER COLUMN status TYPE varchar(32);
ALTER TABLE IF EXISTS purchases DROP CONSTRAINT IF EXISTS purchases_status_check;
ALTER TABLE IF EXISTS purchases ADD CONSTRAINT purchases_status_check
  CHECK(status IN ('draft','partially_received','received','cancelled','returned'));

ALTER TABLE IF EXISTS purchase_items ADD COLUMN IF NOT EXISTS received_quantity_milli bigint NOT NULL DEFAULT 0;
UPDATE purchase_items SET received_quantity_milli = 0 WHERE received_quantity_milli IS NULL;
UPDATE purchase_items SET received_quantity_milli = quantity_milli WHERE received_quantity_milli > quantity_milli;
ALTER TABLE IF EXISTS purchase_items DROP CONSTRAINT IF EXISTS purchase_items_received_quantity_check;
ALTER TABLE IF EXISTS purchase_items ADD CONSTRAINT purchase_items_received_quantity_check
  CHECK (received_quantity_milli >= 0 AND received_quantity_milli <= quantity_milli);

CREATE TABLE IF NOT EXISTS purchase_receipts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  purchase_id uuid NOT NULL REFERENCES purchases(id),
  notes text NOT NULL DEFAULT '',
  received_by uuid NOT NULL REFERENCES users(id),
  received_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS purchase_receipts_purchase_time_idx ON purchase_receipts(purchase_id, received_at DESC);
CREATE INDEX IF NOT EXISTS purchase_receipts_store_purchase_idx ON purchase_receipts(store_id, purchase_id);

CREATE TABLE IF NOT EXISTS purchase_receipt_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  receipt_id uuid NOT NULL REFERENCES purchase_receipts(id) ON DELETE CASCADE,
  purchase_item_id uuid NOT NULL REFERENCES purchase_items(id),
  product_id uuid NOT NULL REFERENCES products(id),
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  cost_total bigint NOT NULL DEFAULT 0 CHECK(cost_total >= 0)
);
ALTER TABLE IF EXISTS purchase_receipt_items ADD COLUMN IF NOT EXISTS cost_total bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS purchase_receipt_items_receipt_idx ON purchase_receipt_items(receipt_id);
CREATE INDEX IF NOT EXISTS purchase_receipt_items_purchase_item_idx ON purchase_receipt_items(purchase_item_id);

ALTER TABLE IF EXISTS payments ADD COLUMN IF NOT EXISTS tendered_amount bigint NOT NULL DEFAULT 0;
ALTER TABLE IF EXISTS payments ADD COLUMN IF NOT EXISTS change_amount bigint NOT NULL DEFAULT 0;
UPDATE payments SET tendered_amount=amount WHERE tendered_amount=0 AND amount>0;
ALTER TABLE IF EXISTS payments DROP CONSTRAINT IF EXISTS payments_tendered_amount_check;
ALTER TABLE IF EXISTS payments ADD CONSTRAINT payments_tendered_amount_check CHECK(tendered_amount >= 0);
ALTER TABLE IF EXISTS payments DROP CONSTRAINT IF EXISTS payments_change_amount_check;
ALTER TABLE IF EXISTS payments ADD CONSTRAINT payments_change_amount_check CHECK(change_amount >= 0);
ALTER TABLE IF EXISTS purchases ADD COLUMN IF NOT EXISTS due_date date;

CREATE OR REPLACE FUNCTION prevent_cross_product_barcode_collision()
RETURNS trigger AS $$
DECLARE
  target_store_id uuid;
BEGIN
  IF TG_TABLE_NAME = 'products' THEN
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM product_units pu
      WHERE pu.store_id = NEW.store_id
        AND pu.barcode = NEW.barcode
        AND pu.product_id <> NEW.id
    ) THEN
      RAISE EXCEPTION 'barcode already used by product unit' USING ERRCODE = '23505';
    END IF;
  ELSIF TG_TABLE_NAME = 'product_units' THEN
    SELECT store_id INTO target_store_id FROM products WHERE id = NEW.product_id;
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM products
      WHERE store_id = target_store_id
        AND barcode = NEW.barcode
        AND id <> NEW.product_id
    ) THEN
      RAISE EXCEPTION 'barcode already used by product' USING ERRCODE = '23505';
    END IF;
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM product_units pu
      WHERE pu.store_id = target_store_id
        AND pu.barcode = NEW.barcode
        AND pu.id <> NEW.id
    ) THEN
      RAISE EXCEPTION 'barcode already used by another product unit' USING ERRCODE = '23505';
    END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_products_barcode_cross_check ON products;
CREATE TRIGGER trg_products_barcode_cross_check BEFORE INSERT OR UPDATE OF barcode, store_id ON products FOR EACH ROW EXECUTE FUNCTION prevent_cross_product_barcode_collision();
DROP TRIGGER IF EXISTS trg_product_units_barcode_cross_check ON product_units;
CREATE TRIGGER trg_product_units_barcode_cross_check BEFORE INSERT OR UPDATE OF barcode, product_id ON product_units FOR EACH ROW EXECUTE FUNCTION prevent_cross_product_barcode_collision();

CREATE TABLE IF NOT EXISTS employee_code_counters (
  store_id uuid PRIMARY KEY REFERENCES stores(id) ON DELETE CASCADE,
  last_value bigint NOT NULL DEFAULT 0 CHECK(last_value >= 0)
);
INSERT INTO employee_code_counters(store_id,last_value)
SELECT store_id,COALESCE(MAX(
  CASE WHEN employee_code ~ '^KK[0-9]{1,18}$' THEN substring(employee_code FROM 3)::bigint ELSE 0 END
),0)
FROM employees
GROUP BY store_id
ON CONFLICT(store_id) DO UPDATE
SET last_value=GREATEST(employee_code_counters.last_value,EXCLUDED.last_value);

ALTER TABLE IF EXISTS employees ADD COLUMN IF NOT EXISTS salary_type varchar(16) NOT NULL DEFAULT 'monthly';
ALTER TABLE IF EXISTS employees ADD COLUMN IF NOT EXISTS salary_rate bigint NOT NULL DEFAULT 0;
UPDATE employees SET salary_type='monthly' WHERE salary_type IS NULL OR salary_type='';
UPDATE employees SET salary_rate=monthly_salary WHERE salary_rate=0 AND monthly_salary>0;
ALTER TABLE IF EXISTS employees DROP CONSTRAINT IF EXISTS employees_salary_type_check;
ALTER TABLE IF EXISTS employees ADD CONSTRAINT employees_salary_type_check CHECK(salary_type IN ('monthly','daily','hourly'));
ALTER TABLE IF EXISTS employees DROP CONSTRAINT IF EXISTS employees_salary_rate_check;
ALTER TABLE IF EXISTS employees ADD CONSTRAINT employees_salary_rate_check CHECK(salary_rate >= 0);

ALTER TABLE IF EXISTS employee_salary_payments ADD COLUMN IF NOT EXISTS period_start date;
ALTER TABLE IF EXISTS employee_salary_payments ADD COLUMN IF NOT EXISTS period_end date;
ALTER TABLE IF EXISTS employee_salary_payments ADD COLUMN IF NOT EXISTS salary_type varchar(16) NOT NULL DEFAULT 'monthly';
ALTER TABLE IF EXISTS employee_salary_payments ADD COLUMN IF NOT EXISTS unit_rate bigint NOT NULL DEFAULT 0;
ALTER TABLE IF EXISTS employee_salary_payments ADD COLUMN IF NOT EXISTS work_quantity_milli bigint NOT NULL DEFAULT 1000;
UPDATE employee_salary_payments
SET period_start=COALESCE(period_start,period),
    period_end=COALESCE(period_end,(period + INTERVAL '1 month - 1 day')::date),
    salary_type=COALESCE(NULLIF(salary_type,''),'monthly'),
    unit_rate=CASE WHEN unit_rate=0 THEN base_salary ELSE unit_rate END,
    work_quantity_milli=CASE WHEN work_quantity_milli<=0 THEN 1000 ELSE work_quantity_milli END;
ALTER TABLE IF EXISTS employee_salary_payments ALTER COLUMN period_start SET NOT NULL;
ALTER TABLE IF EXISTS employee_salary_payments ALTER COLUMN period_end SET NOT NULL;
ALTER TABLE IF EXISTS employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_employee_id_period_key;
ALTER TABLE IF EXISTS employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_salary_type_check;
ALTER TABLE IF EXISTS employee_salary_payments ADD CONSTRAINT employee_salary_payments_salary_type_check CHECK(salary_type IN ('monthly','daily','hourly'));
ALTER TABLE IF EXISTS employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_unit_rate_check;
ALTER TABLE IF EXISTS employee_salary_payments ADD CONSTRAINT employee_salary_payments_unit_rate_check CHECK(unit_rate >= 0);
ALTER TABLE IF EXISTS employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_work_quantity_check;
ALTER TABLE IF EXISTS employee_salary_payments ADD CONSTRAINT employee_salary_payments_work_quantity_check CHECK(work_quantity_milli > 0);
ALTER TABLE IF EXISTS employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_period_range_check;
ALTER TABLE IF EXISTS employee_salary_payments ADD CONSTRAINT employee_salary_payments_period_range_check CHECK(period_end >= period_start);
CREATE UNIQUE INDEX IF NOT EXISTS employee_salary_monthly_unique ON employee_salary_payments(employee_id,period) WHERE salary_type='monthly';
CREATE UNIQUE INDEX IF NOT EXISTS employee_salary_work_range_unique ON employee_salary_payments(employee_id,salary_type,period_start,period_end) WHERE salary_type IN ('daily','hourly');

ALTER TABLE IF EXISTS payables ALTER COLUMN purchase_id DROP NOT NULL;
ALTER TABLE IF EXISTS payables ADD COLUMN IF NOT EXISTS source varchar(16) NOT NULL DEFAULT 'purchase';
ALTER TABLE IF EXISTS payables ADD COLUMN IF NOT EXISTS reference_number varchar(128) NOT NULL DEFAULT '';
ALTER TABLE IF EXISTS payables ADD COLUMN IF NOT EXISTS description text NOT NULL DEFAULT '';
ALTER TABLE IF EXISTS payables ADD COLUMN IF NOT EXISTS created_by uuid REFERENCES users(id);
UPDATE payables p
SET source=CASE WHEN p.purchase_id IS NULL THEN 'manual' ELSE 'purchase' END,
    reference_number=COALESCE(NULLIF(p.reference_number,''),pu.invoice_number,''),
    description=COALESCE(NULLIF(p.description,''),'Sisa pembayaran pembelian '||pu.number,'Hutang pemasok'),
    created_by=COALESCE(p.created_by,pu.created_by)
FROM purchases pu
WHERE pu.id=p.purchase_id;
ALTER TABLE IF EXISTS payables DROP CONSTRAINT IF EXISTS payables_source_check;
ALTER TABLE IF EXISTS payables ADD CONSTRAINT payables_source_check CHECK(source IN ('purchase','manual'));

CREATE TABLE IF NOT EXISTS supplier_receivables (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  supplier_id uuid NOT NULL REFERENCES suppliers(id),
  original_amount bigint NOT NULL CHECK(original_amount > 0),
  paid_amount bigint NOT NULL DEFAULT 0 CHECK(paid_amount >= 0),
  balance bigint NOT NULL CHECK(balance >= 0),
  due_date date,
  status varchar(16) NOT NULL DEFAULT 'open' CHECK(status IN ('open','paid','cancelled')),
  reference_number varchar(128) NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '',
  created_by uuid REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE IF EXISTS payments ADD COLUMN IF NOT EXISTS supplier_receivable_id uuid REFERENCES supplier_receivables(id);
CREATE INDEX IF NOT EXISTS payables_supplier_status_due_idx ON payables(store_id,supplier_id,status,due_date,id);
CREATE INDEX IF NOT EXISTS supplier_receivables_store_status_due_idx ON supplier_receivables(store_id,status,due_date,id);
CREATE INDEX IF NOT EXISTS supplier_receivables_supplier_status_idx ON supplier_receivables(store_id,supplier_id,status,id);
CREATE INDEX IF NOT EXISTS payments_supplier_receivable_idx ON payments(supplier_receivable_id,paid_at,id) WHERE supplier_receivable_id IS NOT NULL;

-- Alur akun karyawan: lepaskan relasi lama yang salah dengan akun pemilik,
-- lalu jadikan nama akun sebagai sumber identitas karyawan.
UPDATE employees e
SET user_id=NULL
FROM users u
JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
WHERE e.user_id=u.id AND e.store_id=u.store_id AND r.code='owner';

UPDATE employees e
SET full_name=u.full_name
FROM users u
WHERE e.user_id=u.id AND e.store_id=u.store_id;

CREATE OR REPLACE FUNCTION enforce_employee_user_same_store()
RETURNS trigger AS $$
BEGIN
  IF NEW.user_id IS NOT NULL AND NOT EXISTS (
    SELECT 1
    FROM users u
    JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
    WHERE u.id=NEW.user_id
      AND u.store_id=NEW.store_id
      AND r.code<>'owner'
  ) THEN
    RAISE EXCEPTION 'employee user must be a non-owner account from the same store' USING ERRCODE='23503';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_employee_user_same_store ON employees;
CREATE TRIGGER trg_employee_user_same_store
BEFORE INSERT OR UPDATE OF user_id,store_id ON employees
FOR EACH ROW EXECUTE FUNCTION enforce_employee_user_same_store();

CREATE OR REPLACE FUNCTION prevent_linked_employee_owner_role()
RETURNS trigger AS $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM roles r
    WHERE r.id=NEW.role_id AND r.store_id=NEW.store_id AND r.code='owner'
  ) AND EXISTS (
    SELECT 1 FROM employees e WHERE e.store_id=NEW.store_id AND e.user_id=NEW.id
  ) THEN
    RAISE EXCEPTION 'linked employee account cannot become owner' USING ERRCODE='23514';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS trg_prevent_linked_employee_owner_role ON users;
CREATE TRIGGER trg_prevent_linked_employee_owner_role
BEFORE UPDATE OF role_id ON users
FOR EACH ROW EXECUTE FUNCTION prevent_linked_employee_owner_role();

`)
	return err
}
