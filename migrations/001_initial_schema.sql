BEGIN;

-- =========================================================
-- 001 INITIAL SCHEMA
-- Berisi skema awal dan seluruh perubahan migration 002-012.
-- =========================================================

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS schema_migrations (
  version text PRIMARY KEY,
  applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE stores (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name varchar(150) NOT NULL,
  address text NOT NULL DEFAULT '',
  phone varchar(32) NOT NULL DEFAULT '',
  timezone varchar(64) NOT NULL DEFAULT 'Asia/Jakarta',
  receipt_footer text NOT NULL DEFAULT 'Terima kasih',
  allow_negative_stock boolean NOT NULL DEFAULT false,
  require_debt_approval boolean NOT NULL DEFAULT true,
  discount_approval_threshold_bps integer NOT NULL DEFAULT 1000 CHECK (discount_approval_threshold_bps BETWEEN 0 AND 10000),
  debt_approval_threshold bigint NOT NULL DEFAULT 0 CHECK (debt_approval_threshold >= 0),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE roles (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  code varchar(32) NOT NULL,
  name varchar(80) NOT NULL,
  permissions jsonb NOT NULL DEFAULT '[]'::jsonb,
  UNIQUE(store_id, code)
);

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  role_id uuid NOT NULL REFERENCES roles(id),
  username varchar(80) NOT NULL,
  full_name varchar(150) NOT NULL,
  password_hash text NOT NULL,
  pin_hash text,
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive','locked')),
  failed_login_count integer NOT NULL DEFAULT 0,
  locked_until timestamptz,
  last_login_at timestamptz,
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, username)
);

CREATE TABLE devices (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  code varchar(64) NOT NULL,
  name varchar(120) NOT NULL,
  fingerprint_hash text NOT NULL,
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','revoked')),
  last_sequence bigint NOT NULL DEFAULT 0,
  last_sync_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, code)
);

CREATE TABLE refresh_tokens (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id uuid NOT NULL REFERENCES users(id),
  device_id uuid REFERENCES devices(id),
  token_hash char(64) NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE categories (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  name varchar(120) NOT NULL,
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, name)
);

CREATE TABLE units (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  code varchar(24) NOT NULL,
  name varchar(80) NOT NULL,
  allows_fraction boolean NOT NULL DEFAULT false,
  UNIQUE(store_id, code)
);

CREATE TABLE suppliers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  code varchar(32) NOT NULL,
  name varchar(150) NOT NULL,
  phone varchar(32) NOT NULL DEFAULT '',
  address text NOT NULL DEFAULT '',
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, code)
);

CREATE TABLE products (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  category_id uuid REFERENCES categories(id),
  primary_supplier_id uuid REFERENCES suppliers(id),
  base_unit_id uuid NOT NULL REFERENCES units(id),
  sku varchar(64) NOT NULL,
  barcode varchar(128),
  name varchar(180) NOT NULL,
  brand varchar(100) NOT NULL DEFAULT '',
  minimum_stock_milli bigint NOT NULL DEFAULT 0 CHECK(minimum_stock_milli >= 0),
  track_batch boolean NOT NULL DEFAULT false,
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, sku),
  UNIQUE(store_id, barcode)
);

CREATE TABLE product_units (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_id uuid NOT NULL REFERENCES products(id),
  unit_id uuid NOT NULL REFERENCES units(id),
  conversion_factor_milli bigint NOT NULL CHECK(conversion_factor_milli > 0),
  sale_price bigint NOT NULL CHECK(sale_price >= 0),
  purchase_price bigint NOT NULL DEFAULT 0 CHECK(purchase_price >= 0),
  is_default_sale boolean NOT NULL DEFAULT false,
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(product_id, unit_id)
);

CREATE TABLE price_rules (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_unit_id uuid NOT NULL REFERENCES product_units(id),
  minimum_quantity_milli bigint NOT NULL CHECK(minimum_quantity_milli > 0),
  price bigint NOT NULL CHECK(price >= 0),
  effective_from timestamptz NOT NULL DEFAULT now(),
  effective_until timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK(effective_until IS NULL OR effective_until > effective_from)
);

CREATE TABLE product_costs (
  product_id uuid PRIMARY KEY REFERENCES products(id),
  last_cost_per_base_milli bigint NOT NULL DEFAULT 0,
  average_cost_per_base_milli bigint NOT NULL DEFAULT 0,
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE customers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  code varchar(32) NOT NULL,
  name varchar(150) NOT NULL,
  phone varchar(32) NOT NULL DEFAULT '',
  address text NOT NULL DEFAULT '',
  credit_limit bigint NOT NULL DEFAULT 0 CHECK(credit_limit >= 0),
  blocked boolean NOT NULL DEFAULT false,
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, code)
);

CREATE TABLE cash_shifts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  device_id uuid NOT NULL REFERENCES devices(id),
  opened_by uuid NOT NULL REFERENCES users(id),
  closed_by uuid REFERENCES users(id),
  opening_amount bigint NOT NULL CHECK(opening_amount >= 0),
  expected_amount bigint,
  actual_amount bigint,
  difference_amount bigint,
  status varchar(16) NOT NULL DEFAULT 'open' CHECK(status IN ('open','closed')),
  opened_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz
);
CREATE UNIQUE INDEX one_open_shift_per_device ON cash_shifts(device_id) WHERE status='open';

CREATE TABLE sales (
  id uuid PRIMARY KEY,
  store_id uuid NOT NULL REFERENCES stores(id),
  device_id uuid NOT NULL REFERENCES devices(id),
  shift_id uuid REFERENCES cash_shifts(id),
  cashier_id uuid NOT NULL REFERENCES users(id),
  customer_id uuid REFERENCES customers(id),
  number varchar(64) NOT NULL,
  device_sequence bigint NOT NULL,
  subtotal bigint NOT NULL CHECK(subtotal >= 0),
  item_discount bigint NOT NULL DEFAULT 0 CHECK(item_discount >= 0),
  transaction_discount bigint NOT NULL DEFAULT 0 CHECK(transaction_discount >= 0),
  rounding bigint NOT NULL DEFAULT 0,
  total bigint NOT NULL CHECK(total >= 0),
  cost_total bigint NOT NULL DEFAULT 0 CHECK(cost_total >= 0),
  notes text NOT NULL DEFAULT '',
  status varchar(16) NOT NULL DEFAULT 'completed' CHECK(status IN ('held','completed','voided','returned')),
  business_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  synced_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, number),
  UNIQUE(device_id, device_sequence)
);

CREATE TABLE sale_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  sale_id uuid NOT NULL REFERENCES sales(id),
  product_id uuid NOT NULL REFERENCES products(id),
  product_unit_id uuid NOT NULL REFERENCES product_units(id),
  product_name varchar(180) NOT NULL,
  unit_name varchar(80) NOT NULL,
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  unit_price bigint NOT NULL CHECK(unit_price >= 0),
  discount bigint NOT NULL DEFAULT 0 CHECK(discount >= 0),
  line_total bigint NOT NULL CHECK(line_total >= 0),
  cost_total bigint NOT NULL DEFAULT 0 CHECK(cost_total >= 0)
);

CREATE TABLE payments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  sale_id uuid REFERENCES sales(id),
  receivable_id uuid,
  payable_id uuid,
  shift_id uuid REFERENCES cash_shifts(id),
  method varchar(16) NOT NULL CHECK(method IN ('cash','transfer','qris','debt','other')),
  amount bigint NOT NULL CHECK(amount > 0),
  tendered_amount bigint NOT NULL DEFAULT 0 CHECK(tendered_amount >= 0),
  change_amount bigint NOT NULL DEFAULT 0 CHECK(change_amount >= 0),
  reference varchar(128) NOT NULL DEFAULT '',
  direction varchar(8) NOT NULL CHECK(direction IN ('in','out')),
  received_by uuid REFERENCES users(id),
  paid_at timestamptz NOT NULL DEFAULT now(),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE receivables (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  customer_id uuid NOT NULL REFERENCES customers(id),
  sale_id uuid NOT NULL REFERENCES sales(id),
  original_amount bigint NOT NULL CHECK(original_amount > 0),
  paid_amount bigint NOT NULL DEFAULT 0 CHECK(paid_amount >= 0),
  balance bigint NOT NULL CHECK(balance >= 0),
  due_date date,
  status varchar(16) NOT NULL DEFAULT 'open' CHECK(status IN ('open','paid','cancelled')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(sale_id)
);

ALTER TABLE payments ADD CONSTRAINT payments_receivable_fk FOREIGN KEY(receivable_id) REFERENCES receivables(id);

CREATE TABLE purchases (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  supplier_id uuid NOT NULL REFERENCES suppliers(id),
  number varchar(64) NOT NULL,
  invoice_number varchar(128) NOT NULL DEFAULT '',
  subtotal bigint NOT NULL CHECK(subtotal >= 0),
  discount bigint NOT NULL DEFAULT 0 CHECK(discount >= 0),
  additional_cost bigint NOT NULL DEFAULT 0 CHECK(additional_cost >= 0),
  total bigint NOT NULL CHECK(total >= 0),
  paid_amount bigint NOT NULL DEFAULT 0 CHECK(paid_amount >= 0),
  status varchar(32) NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','received','cancelled','returned')),
  purchased_at timestamptz NOT NULL,
  received_at timestamptz,
  due_date date,
  created_by uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, number)
);

CREATE TABLE purchase_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  purchase_id uuid NOT NULL REFERENCES purchases(id),
  product_id uuid NOT NULL REFERENCES products(id),
  product_unit_id uuid NOT NULL REFERENCES product_units(id),
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  unit_cost bigint NOT NULL CHECK(unit_cost >= 0),
  discount bigint NOT NULL DEFAULT 0 CHECK(discount >= 0),
  line_total bigint NOT NULL CHECK(line_total >= 0),
  batch_number varchar(128) NOT NULL DEFAULT '',
  expires_on date
);

ALTER TABLE payments ADD COLUMN purchase_id uuid REFERENCES purchases(id);

CREATE TABLE payables (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  supplier_id uuid NOT NULL REFERENCES suppliers(id),
  purchase_id uuid NOT NULL REFERENCES purchases(id),
  original_amount bigint NOT NULL CHECK(original_amount > 0),
  paid_amount bigint NOT NULL DEFAULT 0 CHECK(paid_amount >= 0),
  balance bigint NOT NULL CHECK(balance >= 0),
  due_date date,
  status varchar(16) NOT NULL DEFAULT 'open' CHECK(status IN ('open','paid','cancelled')),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(purchase_id)
);

ALTER TABLE payments ADD CONSTRAINT payments_payable_fk FOREIGN KEY(payable_id) REFERENCES payables(id);

CREATE TABLE stock_batches (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  product_id uuid NOT NULL REFERENCES products(id),
  batch_number varchar(128) NOT NULL,
  expires_on date,
  quantity_milli bigint NOT NULL DEFAULT 0,
  UNIQUE(store_id, product_id, batch_number)
);

CREATE TABLE stock_movements (
  id uuid PRIMARY KEY,
  store_id uuid NOT NULL REFERENCES stores(id),
  product_id uuid NOT NULL REFERENCES products(id),
  product_unit_id uuid REFERENCES product_units(id),
  unit_quantity_milli bigint,
  batch_id uuid REFERENCES stock_batches(id),
  device_id uuid REFERENCES devices(id),
  movement_type varchar(32) NOT NULL CHECK(movement_type IN
    ('opening','sale','sale_return','purchase','purchase_return','adjustment','damage','loss','personal_use','opname')),
  quantity_milli bigint NOT NULL CHECK(quantity_milli <> 0),
  balance_after_milli bigint NOT NULL,
  reference_type varchar(32) NOT NULL,
  reference_id uuid,
  reason text NOT NULL DEFAULT '',
  occurred_at timestamptz NOT NULL,
  created_by uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stock_movements_product_time_idx ON stock_movements(store_id, product_id, occurred_at, created_at);

CREATE TABLE stock_opnames (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  status varchar(16) NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','confirmed','cancelled')),
  notes text NOT NULL DEFAULT '',
  created_by uuid NOT NULL REFERENCES users(id),
  confirmed_by uuid REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  confirmed_at timestamptz
);

CREATE TABLE stock_opname_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  opname_id uuid NOT NULL REFERENCES stock_opnames(id),
  product_id uuid NOT NULL REFERENCES products(id),
  system_quantity_milli bigint NOT NULL,
  physical_quantity_milli bigint NOT NULL,
  difference_milli bigint NOT NULL,
  UNIQUE(opname_id, product_id)
);

CREATE TABLE cash_movements (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  shift_id uuid REFERENCES cash_shifts(id),
  movement_type varchar(32) NOT NULL CHECK(movement_type IN ('income','expense','capital','owner_draw','correction')),
  direction varchar(8) NOT NULL CHECK(direction IN ('in','out')),
  amount bigint NOT NULL CHECK(amount > 0),
  category varchar(80) NOT NULL,
  notes text NOT NULL DEFAULT '',
  reference_id uuid,
  created_by uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE return_transactions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  return_type varchar(16) NOT NULL CHECK(return_type IN ('sale','purchase')),
  source_id uuid NOT NULL,
  total bigint NOT NULL CHECK(total >= 0),
  reason text NOT NULL,
  created_by uuid NOT NULL REFERENCES users(id),
  approved_by uuid REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE return_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  return_id uuid NOT NULL REFERENCES return_transactions(id),
  source_item_id uuid NOT NULL,
  product_id uuid NOT NULL REFERENCES products(id),
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  amount bigint NOT NULL CHECK(amount >= 0)
);

CREATE TABLE sync_operations (
  id uuid PRIMARY KEY,
  store_id uuid NOT NULL REFERENCES stores(id),
  device_id uuid NOT NULL REFERENCES devices(id),
  device_sequence bigint NOT NULL,
  operation varchar(64) NOT NULL,
  entity_id uuid,
  payload jsonb NOT NULL,
  payload_hash char(64) NOT NULL,
  result jsonb,
  status varchar(16) NOT NULL CHECK(status IN ('processing','succeeded','failed','conflict')),
  error_code varchar(64),
  created_at timestamptz NOT NULL DEFAULT now(),
  processed_at timestamptz,
  UNIQUE(device_id, device_sequence)
);

CREATE TABLE audit_logs (
  id bigserial PRIMARY KEY,
  store_id uuid REFERENCES stores(id),
  actor_id uuid REFERENCES users(id),
  device_id uuid REFERENCES devices(id),
  action varchar(80) NOT NULL,
  object_type varchar(64) NOT NULL,
  object_id uuid,
  before_data jsonb,
  after_data jsonb,
  reason text NOT NULL DEFAULT '',
  request_id varchar(64) NOT NULL DEFAULT '',
  occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_lookup_idx ON audit_logs(store_id, object_type, object_id, occurred_at);

CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $$
BEGIN NEW.updated_at = now(); NEW.version = OLD.version + 1; RETURN NEW; END;
$$ LANGUAGE plpgsql;

DO $$
DECLARE table_name text;
BEGIN
  FOREACH table_name IN ARRAY ARRAY['stores','users','categories','suppliers','products','product_units','customers'] LOOP
    EXECUTE format('CREATE TRIGGER %I_touch BEFORE UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION touch_updated_at()', table_name, table_name);
  END LOOP;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS users_username_global_ci_unique
  ON users (lower(username));

UPDATE roles
SET permissions = CASE code
  WHEN 'owner' THEN '["*"]'::jsonb
  WHEN 'cashier' THEN '["sale.read","sale.create","customer.read","debt.read","debt.pay","shift.manage"]'::jsonb
  WHEN 'stock_admin' THEN '["product.manage","inventory.manage","purchase.manage","supplier.manage","report.operational"]'::jsonb
  WHEN 'supervisor' THEN '["sale.*","customer.read","debt.*","shift.*","cash.manage","report.operational","report.financial","approval.*"]'::jsonb
  ELSE permissions
END
WHERE code IN ('owner','cashier','stock_admin','supervisor');

CREATE TABLE employees (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  user_id uuid REFERENCES users(id),
  employee_code varchar(32) NOT NULL,
  full_name varchar(150) NOT NULL,
  position varchar(100) NOT NULL,
  phone varchar(32) NOT NULL DEFAULT '',
  hire_date date NOT NULL,
  monthly_salary bigint NOT NULL DEFAULT 0 CHECK(monthly_salary >= 0),
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, employee_code),
  UNIQUE(store_id, user_id)
);

CREATE TABLE employee_code_counters (
  store_id uuid PRIMARY KEY REFERENCES stores(id) ON DELETE CASCADE,
  last_value bigint NOT NULL DEFAULT 0 CHECK(last_value >= 0)
);

CREATE TABLE employee_salary_payments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  employee_id uuid NOT NULL REFERENCES employees(id),
  period date NOT NULL CHECK(period = date_trunc('month', period)::date),
  base_salary bigint NOT NULL CHECK(base_salary >= 0),
  bonus bigint NOT NULL DEFAULT 0 CHECK(bonus >= 0),
  deductions bigint NOT NULL DEFAULT 0 CHECK(deductions >= 0),
  net_salary bigint NOT NULL CHECK(net_salary >= 0 AND net_salary = base_salary + bonus - deductions),
  paid_on date NOT NULL,
  payment_method varchar(16) NOT NULL CHECK(payment_method IN ('cash','transfer','other')),
  notes text NOT NULL DEFAULT '',
  created_by uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(employee_id, period)
);

CREATE INDEX employees_store_status_idx ON employees(store_id, status, full_name);
CREATE INDEX employee_salary_store_period_idx ON employee_salary_payments(store_id, period DESC);

CREATE TRIGGER employees_touch
BEFORE UPDATE ON employees
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

ALTER TABLE stores
  ADD COLUMN business_type varchar(32) NOT NULL DEFAULT 'grocery'
  CHECK (business_type IN ('grocery','cafe_restaurant','pharmacy','building_materials','furniture','workshop_spareparts'));

ALTER TABLE products
  ADD COLUMN product_kind varchar(24) NOT NULL DEFAULT 'stock'
    CHECK (product_kind IN ('stock','ingredient','menu','medicine','material','service')),
  ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE product_recipes (
  product_id uuid PRIMARY KEY REFERENCES products(id) ON DELETE CASCADE,
  yield_quantity_milli bigint NOT NULL DEFAULT 1000 CHECK (yield_quantity_milli > 0),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE product_recipe_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  recipe_product_id uuid NOT NULL REFERENCES product_recipes(product_id) ON DELETE CASCADE,
  ingredient_product_id uuid NOT NULL REFERENCES products(id),
  quantity_milli bigint NOT NULL CHECK (quantity_milli > 0),
  UNIQUE(recipe_product_id, ingredient_product_id),
  CHECK(recipe_product_id <> ingredient_product_id)
);

CREATE INDEX product_recipe_items_ingredient_idx
  ON product_recipe_items(ingredient_product_id);

CREATE TRIGGER product_recipes_touch
BEFORE UPDATE ON product_recipes
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

DO $$
DECLARE
  legacy_store_id uuid;
BEGIN
  FOR legacy_store_id IN
    SELECT id
    FROM stores
    WHERE name = 'WarungKasir Demo'
      AND NOT EXISTS (
        SELECT 1 FROM users WHERE users.store_id = stores.id
      )
  LOOP
    BEGIN
      DELETE FROM roles WHERE store_id = legacy_store_id;
      DELETE FROM units WHERE store_id = legacy_store_id;
      DELETE FROM stores WHERE id = legacy_store_id;
    EXCEPTION
      WHEN foreign_key_violation THEN
        RAISE NOTICE 'Toko contoh % tidak dihapus karena telah memiliki data terkait.', legacy_store_id;
    END;
  END LOOP;
END $$;

ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_general bigint;
ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_reseller bigint;
ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_agent bigint;

UPDATE product_units
SET sale_price_general = COALESCE(sale_price_general, sale_price),
    sale_price_reseller = COALESCE(sale_price_reseller, sale_price_general, sale_price),
    sale_price_agent = COALESCE(sale_price_agent, sale_price_reseller, sale_price_general, sale_price);

ALTER TABLE product_units ALTER COLUMN sale_price_general SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_reseller SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_agent SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_general SET NOT NULL;
ALTER TABLE product_units ALTER COLUMN sale_price_reseller SET NOT NULL;
ALTER TABLE product_units ALTER COLUMN sale_price_agent SET NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'product_units_sale_price_general_check') THEN
    ALTER TABLE product_units ADD CONSTRAINT product_units_sale_price_general_check CHECK (sale_price_general >= 0);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'product_units_sale_price_reseller_check') THEN
    ALTER TABLE product_units ADD CONSTRAINT product_units_sale_price_reseller_check CHECK (sale_price_reseller >= 0);
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'product_units_sale_price_agent_check') THEN
    ALTER TABLE product_units ADD CONSTRAINT product_units_sale_price_agent_check CHECK (sale_price_agent >= 0);
  END IF;
END $$;

ALTER TABLE purchases ALTER COLUMN status TYPE varchar(32);
ALTER TABLE purchases DROP CONSTRAINT IF EXISTS purchases_status_check;
ALTER TABLE purchases ADD CONSTRAINT purchases_status_check CHECK(status IN ('draft','partially_received','received','cancelled','returned'));

ALTER TABLE purchase_items ADD COLUMN IF NOT EXISTS received_quantity_milli bigint NOT NULL DEFAULT 0;
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'purchase_items_received_quantity_check') THEN
    ALTER TABLE purchase_items ADD CONSTRAINT purchase_items_received_quantity_check CHECK (received_quantity_milli >= 0 AND received_quantity_milli <= quantity_milli);
  END IF;
END $$;

ALTER TABLE cash_movements ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'cash_movements_fund_source_check') THEN
    ALTER TABLE cash_movements ADD CONSTRAINT cash_movements_fund_source_check CHECK (fund_source IN ('cashier','owner'));
  END IF;
END $$;

ALTER TABLE payments ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';

ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_general bigint;
ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_reseller bigint;
ALTER TABLE product_units ADD COLUMN IF NOT EXISTS sale_price_agent bigint;

UPDATE product_units
SET sale_price_general = COALESCE(NULLIF(sale_price_general,0), sale_price),
    sale_price_reseller = COALESCE(NULLIF(sale_price_reseller,0), NULLIF(sale_price_general,0), sale_price),
    sale_price_agent = COALESCE(NULLIF(sale_price_agent,0), NULLIF(sale_price_reseller,0), NULLIF(sale_price_general,0), sale_price)
WHERE sale_price IS NOT NULL;

ALTER TABLE product_units ALTER COLUMN sale_price_general SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_reseller SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_agent SET DEFAULT 0;
ALTER TABLE product_units ALTER COLUMN sale_price_general SET NOT NULL;
ALTER TABLE product_units ALTER COLUMN sale_price_reseller SET NOT NULL;
ALTER TABLE product_units ALTER COLUMN sale_price_agent SET NOT NULL;

ALTER TABLE purchase_items ADD COLUMN IF NOT EXISTS received_quantity_milli bigint NOT NULL DEFAULT 0;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'purchase_items_received_quantity_check') THEN
    ALTER TABLE purchase_items ADD CONSTRAINT purchase_items_received_quantity_check CHECK (received_quantity_milli >= 0 AND received_quantity_milli <= quantity_milli);
  END IF;
END $$;

ALTER TABLE purchases ALTER COLUMN status TYPE varchar(32);
ALTER TABLE purchases DROP CONSTRAINT IF EXISTS purchases_status_check;
ALTER TABLE purchases ADD CONSTRAINT purchases_status_check CHECK(status IN ('draft','partially_received','received','cancelled','returned'));

CREATE TABLE IF NOT EXISTS purchase_receipts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  purchase_id uuid NOT NULL REFERENCES purchases(id),
  notes text NOT NULL DEFAULT '',
  received_by uuid NOT NULL REFERENCES users(id),
  received_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS purchase_receipts_purchase_time_idx ON purchase_receipts(purchase_id, received_at DESC);

CREATE TABLE IF NOT EXISTS purchase_receipt_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  receipt_id uuid NOT NULL REFERENCES purchase_receipts(id) ON DELETE CASCADE,
  purchase_item_id uuid NOT NULL REFERENCES purchase_items(id),
  product_id uuid NOT NULL REFERENCES products(id),
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  cost_total bigint NOT NULL DEFAULT 0 CHECK(cost_total >= 0)
);
CREATE INDEX IF NOT EXISTS purchase_receipt_items_receipt_idx ON purchase_receipt_items(receipt_id);

ALTER TABLE product_units ADD COLUMN IF NOT EXISTS store_id uuid;
UPDATE product_units pu
SET store_id = p.store_id
FROM products p
WHERE p.id = pu.product_id AND pu.store_id IS NULL;
ALTER TABLE product_units ALTER COLUMN store_id SET NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'product_units_store_id_fkey') THEN
    ALTER TABLE product_units
      ADD CONSTRAINT product_units_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);
  END IF;
END $$;

ALTER TABLE product_units ADD COLUMN IF NOT EXISTS barcode varchar(128);

UPDATE product_units pu
SET barcode = p.barcode
FROM products p
WHERE p.id = pu.product_id
  AND pu.barcode IS NULL
  AND p.barcode IS NOT NULL
  AND pu.conversion_factor_milli = 1000;

CREATE UNIQUE INDEX IF NOT EXISTS product_units_store_barcode_unique
  ON product_units(store_id, barcode)
  WHERE barcode IS NOT NULL AND barcode <> '';

ALTER TABLE purchase_items ADD COLUMN IF NOT EXISTS received_quantity_milli bigint NOT NULL DEFAULT 0;

UPDATE purchase_items
SET received_quantity_milli = 0
WHERE received_quantity_milli IS NULL;

UPDATE purchase_items
SET received_quantity_milli = quantity_milli
WHERE received_quantity_milli > quantity_milli;

ALTER TABLE purchase_items DROP CONSTRAINT IF EXISTS purchase_items_received_quantity_check;
ALTER TABLE purchase_items ADD CONSTRAINT purchase_items_received_quantity_check
  CHECK (received_quantity_milli >= 0 AND received_quantity_milli <= quantity_milli);

ALTER TABLE purchases ALTER COLUMN status TYPE varchar(32);
ALTER TABLE purchases DROP CONSTRAINT IF EXISTS purchases_status_check;
ALTER TABLE purchases ADD CONSTRAINT purchases_status_check
  CHECK(status IN ('draft','partially_received','received','cancelled','returned'));

CREATE TABLE IF NOT EXISTS purchase_receipts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  purchase_id uuid NOT NULL REFERENCES purchases(id),
  notes text NOT NULL DEFAULT '',
  received_by uuid NOT NULL REFERENCES users(id),
  received_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS purchase_receipts_purchase_time_idx
  ON purchase_receipts(purchase_id, received_at DESC);
CREATE INDEX IF NOT EXISTS purchase_receipts_store_purchase_idx
  ON purchase_receipts(store_id, purchase_id);

CREATE TABLE IF NOT EXISTS purchase_receipt_items (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  receipt_id uuid NOT NULL REFERENCES purchase_receipts(id) ON DELETE CASCADE,
  purchase_item_id uuid NOT NULL REFERENCES purchase_items(id),
  product_id uuid NOT NULL REFERENCES products(id),
  quantity_milli bigint NOT NULL CHECK(quantity_milli > 0),
  base_quantity_milli bigint NOT NULL CHECK(base_quantity_milli > 0),
  cost_total bigint NOT NULL DEFAULT 0 CHECK(cost_total >= 0)
);
CREATE INDEX IF NOT EXISTS purchase_receipt_items_receipt_idx
  ON purchase_receipt_items(receipt_id);
CREATE INDEX IF NOT EXISTS purchase_receipt_items_purchase_item_idx
  ON purchase_receipt_items(purchase_item_id);

UPDATE purchase_items pi
SET received_quantity_milli = LEAST(pi.quantity_milli, receipt_totals.received_quantity_milli)
FROM (
  SELECT purchase_item_id, COALESCE(sum(quantity_milli),0)::bigint AS received_quantity_milli
  FROM purchase_receipt_items
  GROUP BY purchase_item_id
) receipt_totals
WHERE receipt_totals.purchase_item_id = pi.id
  AND receipt_totals.received_quantity_milli > pi.received_quantity_milli;

UPDATE purchases p
SET status = CASE
    WHEN progress.ordered_quantity_milli > 0
      AND progress.received_quantity_milli >= progress.ordered_quantity_milli THEN 'received'
    WHEN progress.received_quantity_milli > 0 THEN 'partially_received'
    ELSE p.status
  END,
  received_at = CASE
    WHEN progress.ordered_quantity_milli > 0
      AND progress.received_quantity_milli >= progress.ordered_quantity_milli
      THEN COALESCE(p.received_at, now())
    WHEN progress.received_quantity_milli > 0 THEN NULL
    ELSE p.received_at
  END
FROM (
  SELECT purchase_id,
         COALESCE(sum(quantity_milli),0)::bigint AS ordered_quantity_milli,
         COALESCE(sum(received_quantity_milli),0)::bigint AS received_quantity_milli
  FROM purchase_items
  GROUP BY purchase_id
) progress
WHERE progress.purchase_id = p.id
  AND p.status IN ('draft','partially_received','received');


ALTER TABLE stock_movements ADD COLUMN IF NOT EXISTS product_unit_id uuid REFERENCES product_units(id);
ALTER TABLE stock_movements ADD COLUMN IF NOT EXISTS unit_quantity_milli bigint;
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'stock_movements_unit_quantity_milli_check') THEN
    ALTER TABLE stock_movements ADD CONSTRAINT stock_movements_unit_quantity_milli_check CHECK (unit_quantity_milli IS NULL OR unit_quantity_milli <> 0);
  END IF;
END $$;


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

-- Sistem gaji fleksibel: bulanan, harian, dan per jam.
ALTER TABLE employees ADD COLUMN IF NOT EXISTS salary_type varchar(16) NOT NULL DEFAULT 'monthly';
ALTER TABLE employees ADD COLUMN IF NOT EXISTS salary_rate bigint NOT NULL DEFAULT 0;
UPDATE employees SET salary_type='monthly' WHERE salary_type IS NULL OR salary_type='';
UPDATE employees SET salary_rate=monthly_salary WHERE salary_rate=0 AND monthly_salary>0;
ALTER TABLE employees DROP CONSTRAINT IF EXISTS employees_salary_type_check;
ALTER TABLE employees ADD CONSTRAINT employees_salary_type_check CHECK(salary_type IN ('monthly','daily','hourly'));
ALTER TABLE employees DROP CONSTRAINT IF EXISTS employees_salary_rate_check;
ALTER TABLE employees ADD CONSTRAINT employees_salary_rate_check CHECK(salary_rate >= 0);

ALTER TABLE employee_salary_payments ADD COLUMN IF NOT EXISTS period_start date;
ALTER TABLE employee_salary_payments ADD COLUMN IF NOT EXISTS period_end date;
ALTER TABLE employee_salary_payments ADD COLUMN IF NOT EXISTS salary_type varchar(16) NOT NULL DEFAULT 'monthly';
ALTER TABLE employee_salary_payments ADD COLUMN IF NOT EXISTS unit_rate bigint NOT NULL DEFAULT 0;
ALTER TABLE employee_salary_payments ADD COLUMN IF NOT EXISTS work_quantity_milli bigint NOT NULL DEFAULT 1000;
UPDATE employee_salary_payments
SET period_start=COALESCE(period_start,period),
    period_end=COALESCE(period_end,(period + INTERVAL '1 month - 1 day')::date),
    salary_type=COALESCE(NULLIF(salary_type,''),'monthly'),
    unit_rate=CASE WHEN unit_rate=0 THEN base_salary ELSE unit_rate END,
    work_quantity_milli=CASE WHEN work_quantity_milli<=0 THEN 1000 ELSE work_quantity_milli END;
ALTER TABLE employee_salary_payments ALTER COLUMN period_start SET NOT NULL;
ALTER TABLE employee_salary_payments ALTER COLUMN period_end SET NOT NULL;
ALTER TABLE employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_employee_id_period_key;
ALTER TABLE employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_salary_type_check;
ALTER TABLE employee_salary_payments ADD CONSTRAINT employee_salary_payments_salary_type_check CHECK(salary_type IN ('monthly','daily','hourly'));
ALTER TABLE employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_unit_rate_check;
ALTER TABLE employee_salary_payments ADD CONSTRAINT employee_salary_payments_unit_rate_check CHECK(unit_rate >= 0);
ALTER TABLE employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_work_quantity_check;
ALTER TABLE employee_salary_payments ADD CONSTRAINT employee_salary_payments_work_quantity_check CHECK(work_quantity_milli > 0);
ALTER TABLE employee_salary_payments DROP CONSTRAINT IF EXISTS employee_salary_payments_period_range_check;
ALTER TABLE employee_salary_payments ADD CONSTRAINT employee_salary_payments_period_range_check CHECK(period_end >= period_start);
CREATE UNIQUE INDEX IF NOT EXISTS employee_salary_monthly_unique
  ON employee_salary_payments(employee_id,period)
  WHERE salary_type='monthly';
CREATE UNIQUE INDEX IF NOT EXISTS employee_salary_work_range_unique
  ON employee_salary_payments(employee_id,salary_type,period_start,period_end)
  WHERE salary_type IN ('daily','hourly');

-- Buku hutang/piutang pemasok, termasuk pencatatan manual.
ALTER TABLE payables ALTER COLUMN purchase_id DROP NOT NULL;
ALTER TABLE payables ADD COLUMN IF NOT EXISTS source varchar(16) NOT NULL DEFAULT 'purchase';
ALTER TABLE payables ADD COLUMN IF NOT EXISTS reference_number varchar(128) NOT NULL DEFAULT '';
ALTER TABLE payables ADD COLUMN IF NOT EXISTS description text NOT NULL DEFAULT '';
ALTER TABLE payables ADD COLUMN IF NOT EXISTS created_by uuid REFERENCES users(id);
UPDATE payables p
SET source=CASE WHEN p.purchase_id IS NULL THEN 'manual' ELSE 'purchase' END,
    reference_number=COALESCE(NULLIF(p.reference_number,''),pu.invoice_number,''),
    description=COALESCE(NULLIF(p.description,''),'Sisa pembayaran pembelian '||pu.number,'Hutang pemasok'),
    created_by=COALESCE(p.created_by,pu.created_by)
FROM purchases pu
WHERE pu.id=p.purchase_id;
ALTER TABLE payables DROP CONSTRAINT IF EXISTS payables_source_check;
ALTER TABLE payables ADD CONSTRAINT payables_source_check CHECK(source IN ('purchase','manual'));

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
ALTER TABLE payments ADD COLUMN IF NOT EXISTS supplier_receivable_id uuid REFERENCES supplier_receivables(id);
CREATE INDEX IF NOT EXISTS payables_supplier_status_due_idx ON payables(store_id,supplier_id,status,due_date,id);
CREATE INDEX IF NOT EXISTS supplier_receivables_store_status_due_idx ON supplier_receivables(store_id,status,due_date,id);
CREATE INDEX IF NOT EXISTS supplier_receivables_supplier_status_idx ON supplier_receivables(store_id,supplier_id,status,id);
CREATE INDEX IF NOT EXISTS payments_supplier_receivable_idx ON payments(supplier_receivable_id,paid_at,id) WHERE supplier_receivable_id IS NOT NULL;



-- Alur akun karyawan: akun dibuat lebih dahulu oleh pemilik pada toko yang sama.
-- Akun pemilik tidak boleh dipakai sebagai identitas karyawan.
UPDATE employees e
SET user_id=NULL
FROM users u
JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
WHERE e.user_id=u.id AND e.store_id=u.store_id AND r.code='owner';

UPDATE employees e
SET full_name=u.full_name
FROM users u
WHERE e.user_id=u.id AND e.store_id=u.store_id;

INSERT INTO employee_code_counters(store_id,last_value)
SELECT store_id,COALESCE(MAX(
  CASE WHEN employee_code ~ '^KK[0-9]{1,18}$' THEN substring(employee_code FROM 3)::bigint ELSE 0 END
),0)
FROM employees
GROUP BY store_id
ON CONFLICT(store_id) DO UPDATE
SET last_value=GREATEST(employee_code_counters.last_value,EXCLUDED.last_value);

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

INSERT INTO schema_migrations(version) VALUES ('001_initial_schema') ON CONFLICT (version) DO NOTHING;

COMMIT;
