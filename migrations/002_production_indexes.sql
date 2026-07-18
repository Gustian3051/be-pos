BEGIN;

-- Search indexes for catalog and master data. pg_trgm keeps ILIKE searches
-- responsive after the store grows beyond thousands of rows.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE INDEX IF NOT EXISTS products_store_status_name_idx
  ON products(store_id, status, name, id);
CREATE INDEX IF NOT EXISTS products_store_updated_idx
  ON products(store_id, updated_at, id);
CREATE INDEX IF NOT EXISTS products_name_trgm_idx
  ON products USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS products_sku_trgm_idx
  ON products USING gin (sku gin_trgm_ops);
CREATE INDEX IF NOT EXISTS products_barcode_trgm_idx
  ON products USING gin (barcode gin_trgm_ops)
  WHERE barcode IS NOT NULL AND barcode <> '';

CREATE INDEX IF NOT EXISTS product_units_store_updated_idx
  ON product_units(store_id, updated_at, id);
CREATE INDEX IF NOT EXISTS product_units_product_conversion_idx
  ON product_units(product_id, conversion_factor_milli, id);

CREATE INDEX IF NOT EXISTS customers_store_status_name_idx
  ON customers(store_id, status, name, id);
CREATE INDEX IF NOT EXISTS customers_store_updated_idx
  ON customers(store_id, updated_at, id);
CREATE INDEX IF NOT EXISTS customers_name_trgm_idx
  ON customers USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS customers_code_trgm_idx
  ON customers USING gin (code gin_trgm_ops);
CREATE INDEX IF NOT EXISTS customers_phone_trgm_idx
  ON customers USING gin (phone gin_trgm_ops);

CREATE INDEX IF NOT EXISTS suppliers_store_status_name_idx
  ON suppliers(store_id, status, name, id);
CREATE INDEX IF NOT EXISTS suppliers_name_trgm_idx
  ON suppliers USING gin (name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS suppliers_code_trgm_idx
  ON suppliers USING gin (code gin_trgm_ops);

CREATE INDEX IF NOT EXISTS users_store_status_name_idx
  ON users(store_id, status, full_name, id);
CREATE INDEX IF NOT EXISTS users_name_trgm_idx
  ON users USING gin (full_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS users_username_trgm_idx
  ON users USING gin (username gin_trgm_ops);

CREATE INDEX IF NOT EXISTS employees_name_trgm_idx
  ON employees USING gin (full_name gin_trgm_ops);
CREATE INDEX IF NOT EXISTS employees_code_trgm_idx
  ON employees USING gin (employee_code gin_trgm_ops);
CREATE INDEX IF NOT EXISTS employees_position_trgm_idx
  ON employees USING gin (position gin_trgm_ops);

CREATE INDEX IF NOT EXISTS sales_store_business_time_idx
  ON sales(store_id, business_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS sales_number_trgm_idx
  ON sales USING gin (number gin_trgm_ops);
CREATE INDEX IF NOT EXISTS sales_customer_time_idx
  ON sales(store_id, customer_id, business_at DESC)
  WHERE customer_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS purchases_store_time_idx
  ON purchases(store_id, purchased_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS purchases_store_status_time_idx
  ON purchases(store_id, status, purchased_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS receivables_store_status_due_idx
  ON receivables(store_id, status, due_date, id);
CREATE INDEX IF NOT EXISTS receivables_customer_status_idx
  ON receivables(store_id, customer_id, status, id);
CREATE INDEX IF NOT EXISTS payables_store_status_due_idx
  ON payables(store_id, status, due_date, id);

CREATE INDEX IF NOT EXISTS stock_movements_store_time_idx
  ON stock_movements(store_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS stock_movements_store_product_time_desc_idx
  ON stock_movements(store_id, product_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS stock_movements_product_created_desc_idx
  ON stock_movements(product_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS payments_store_shift_time_idx
  ON payments(store_id, shift_id, paid_at DESC, id)
  WHERE shift_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS payments_sale_idx
  ON payments(sale_id, paid_at, id)
  WHERE sale_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS audit_logs_store_time_desc_idx
  ON audit_logs(store_id, occurred_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS devices_store_status_idx
  ON devices(store_id, status, name, id);
CREATE INDEX IF NOT EXISTS sync_operations_device_sequence_idx
  ON sync_operations(device_id, device_sequence);
CREATE INDEX IF NOT EXISTS sync_operations_store_created_idx
  ON sync_operations(store_id, created_at DESC, id);

INSERT INTO schema_migrations(version)
VALUES ('002_production_indexes')
ON CONFLICT (version) DO NOTHING;

COMMIT;
