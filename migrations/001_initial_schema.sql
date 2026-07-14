BEGIN;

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
  status varchar(16) NOT NULL DEFAULT 'draft' CHECK(status IN ('draft','received','cancelled','returned')),
  purchased_at timestamptz NOT NULL,
  received_at timestamptz,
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

INSERT INTO schema_migrations(version) VALUES ('001_initial_schema');
COMMIT;
