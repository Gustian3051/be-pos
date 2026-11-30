-- Struktur awal. Setelah dirilis berkas ini tidak diubah lagi: perubahan
-- ditambahkan sebagai berkas bernomor berikutnya. Tabel schema_migrations
-- dibuat oleh migrator. Penanda usaha, kunci gabungan dan Row Level Security
-- dipasang oleh blok "Pemisahan antar usaha" di akhir berkas.

-- ---------------------------------------------------------------- Usaha

-- Satu usaha = satu pelanggan. Baris dibuat dan statusnya diubah operator.
CREATE TABLE businesses (
  id         uuid PRIMARY KEY,
  code       text NOT NULL CONSTRAINT businesses_code_key UNIQUE CHECK (code ~ '^[A-HJ-NP-Z2-9]{6}$'),
  name       text NOT NULL,
  status     text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','SUSPENDED')),
  created_at timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------- Auth & audit

CREATE TABLE users (
  id            uuid PRIMARY KEY,
  username      text NOT NULL CONSTRAINT users_username_key UNIQUE CHECK (username = lower(btrim(username))),
  display_name  text NOT NULL,
  password_hash text NOT NULL,
  -- Hanya akun pemilik utama; diisi operator, tidak lewat layar toko.
  email         text,
  is_active     boolean NOT NULL DEFAULT true,
  version       bigint NOT NULL DEFAULT 1,
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now()
);

-- Satu-satunya kolom teks yang unik lintas usaha: dipakai untuk masuk.
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

CREATE TABLE roles (
  id   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code text NOT NULL UNIQUE,
  name text NOT NULL
);

CREATE TABLE permissions (
  id   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code text NOT NULL UNIQUE
);

CREATE TABLE user_roles (
  user_id uuid NOT NULL REFERENCES users(id),
  role_id uuid NOT NULL REFERENCES roles(id),
  PRIMARY KEY (user_id, role_id)
);

CREATE TABLE role_permissions (
  role_id       uuid NOT NULL REFERENCES roles(id),
  permission_id uuid NOT NULL REFERENCES permissions(id),
  PRIMARY KEY (role_id, permission_id)
);

-- Token CSRF diturunkan dari token sesi, jadi tidak disimpan.
CREATE TABLE auth_sessions (
  id           uuid PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES users(id),
  token_hash   bytea NOT NULL UNIQUE,
  created_at   timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  expires_at   timestamptz NOT NULL,
  revoked_at   timestamptz
);
CREATE INDEX auth_sessions_user_idx ON auth_sessions(user_id) WHERE revoked_at IS NULL;
CREATE INDEX auth_sessions_expiry_idx ON auth_sessions(expires_at);

CREATE TABLE audit_logs (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  actor_id    uuid REFERENCES users(id),
  action      text NOT NULL,
  entity_type text NOT NULL,
  entity_id   uuid,
  request_id  text NOT NULL,
  before_data jsonb,
  after_data  jsonb,
  reason      text,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_entity_idx ON audit_logs(entity_type, entity_id, created_at);
CREATE INDEX audit_logs_created_idx ON audit_logs(created_at, id);

INSERT INTO roles(code, name) VALUES
  ('OWNER', 'Pemilik'), ('ADMIN', 'Admin'), ('CASHIER', 'Kasir'), ('PRICING', 'Pengatur Harga'),
  ('RETUR', 'Retur Penjualan'), ('KAS', 'Pencatat Kas'), ('KOREKSI', 'Koreksi Pembelian');

INSERT INTO permissions(code) SELECT unnest(ARRAY[
  'catalog.read','catalog.write','pricing.write',
  'inventory.read','inventory.opening','inventory.adjust','inventory.unpack',
  'suppliers.read','suppliers.write','purchasing.read','purchasing.post',
  'cashier.open','cashier.close','cashier.emergency_close',
  'sales.post','sales.read.own','sales.read.all',
  'reports.sales','reports.cost','reports.stock',
  'users.write','settings.read','settings.write','registers.write','compliance.write','audit.read',
  'sales.return','cash.record','purchasing.correct']);

-- Matriks default BR-14.
INSERT INTO role_permissions(role_id, permission_id)
SELECT r.id, p.id FROM roles r JOIN permissions p ON
     r.code = 'OWNER'
  OR (r.code = 'ADMIN' AND p.code = ANY(ARRAY['catalog.read','catalog.write','inventory.read',
        'inventory.opening','inventory.adjust','inventory.unpack','suppliers.read','suppliers.write',
        'purchasing.read','purchasing.post','reports.stock']))
  OR (r.code = 'CASHIER' AND p.code = ANY(ARRAY['catalog.read','inventory.read','inventory.unpack',
        'cashier.open','cashier.close','sales.post','sales.read.own']))
  OR (r.code = 'PRICING' AND p.code = 'pricing.write')
  OR (r.code = 'RETUR' AND p.code = ANY(ARRAY['sales.return','sales.read.all']))
  OR (r.code = 'KAS' AND p.code = 'cash.record')
  OR (r.code = 'KOREKSI' AND p.code = 'purchasing.correct');

-- ------------------------------------------------- Idempotency, toko, register

-- Klaim dan respons ditulis di transaksi bisnisnya, jadi baris yang terlihat
-- selalu punya respons. Respons disimpan sebagai teks agar replay sama persis.
CREATE TABLE idempotency_keys (
  actor_id        uuid NOT NULL REFERENCES users(id),
  operation       text NOT NULL,
  key             text NOT NULL,
  request_hash    bytea NOT NULL,
  response_status int,
  response_body   text,
  resource_id     uuid,
  created_at      timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (actor_id, operation, key)
);

-- Cabang. Diluncurkan satu cabang per usaha; kelayakan barang terbatas
-- melekat pada cabang karena aturannya menurut lokasi.
CREATE TABLE outlets (
  id                        uuid PRIMARY KEY,
  name                      text NOT NULL,
  address                   text NOT NULL DEFAULT '',
  timezone                  text NOT NULL,
  restricted_sales_eligible boolean NOT NULL DEFAULT false,
  policy_version            bigint NOT NULL DEFAULT 1,
  policy_reviewed_at        timestamptz,
  version                   bigint NOT NULL DEFAULT 1
);

CREATE TABLE registers (
  id        uuid PRIMARY KEY,
  code      text NOT NULL CONSTRAINT registers_code_key UNIQUE,
  name      text NOT NULL,
  is_active boolean NOT NULL DEFAULT true,
  version   bigint NOT NULL DEFAULT 1
);

-- ---------------------------------------------------------------- Katalog

CREATE TABLE categories (
  id               uuid PRIMARY KEY,
  name             text NOT NULL,
  regulatory_class text NOT NULL CHECK (regulatory_class IN ('GENERAL','TOBACCO','CIGAR','E_CIGARETTE')),
  is_active        boolean NOT NULL DEFAULT true,
  version          bigint NOT NULL DEFAULT 1
);

CREATE TABLE brands (
  id        uuid PRIMARY KEY,
  name      text NOT NULL,
  is_active boolean NOT NULL DEFAULT true,
  version   bigint NOT NULL DEFAULT 1
);

CREATE TABLE units (
  id        uuid PRIMARY KEY,
  name      text NOT NULL,
  symbol    text NOT NULL,
  dimension text NOT NULL CHECK (dimension IN ('COUNT','MASS','VOLUME')),
  is_active boolean NOT NULL DEFAULT true,
  version   bigint NOT NULL DEFAULT 1
);

CREATE TABLE products (
  id               uuid PRIMARY KEY,
  sku              text NOT NULL,
  name             text NOT NULL,
  category_id      uuid NOT NULL REFERENCES categories(id),
  brand_id         uuid REFERENCES brands(id),
  base_unit_id     uuid NOT NULL REFERENCES units(id),
  inventory_mode   text NOT NULL CHECK (inventory_mode IN ('POOL','PACKAGED')),
  minimum_base_qty numeric(20,6) NOT NULL DEFAULT 0 CHECK (minimum_base_qty >= 0),
  is_active        boolean NOT NULL DEFAULT true,
  version          bigint NOT NULL DEFAULT 1,
  created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX products_category_idx ON products (category_id);
CREATE INDEX products_brand_idx ON products (brand_id);

CREATE TABLE product_units (
  id                        uuid PRIMARY KEY,
  product_id                uuid NOT NULL REFERENCES products(id),
  unit_id                   uuid NOT NULL REFERENCES units(id),
  factor                    numeric(20,6) NOT NULL CHECK (factor > 0),
  quantity_step             numeric(20,6) NOT NULL CHECK (quantity_step > 0),
  selling_price_rp          bigint CHECK (selling_price_rp > 0),
  price_version             bigint NOT NULL DEFAULT 0,
  is_sellable               boolean NOT NULL DEFAULT false,
  restricted_packaging_code text,
  is_purchasable            boolean NOT NULL DEFAULT false,
  is_active                 boolean NOT NULL DEFAULT true,
  version                   bigint NOT NULL DEFAULT 1,
  UNIQUE (product_id, unit_id),
  UNIQUE (product_id, id),
  CHECK (NOT is_sellable OR selling_price_rp IS NOT NULL)
);
CREATE INDEX product_units_unit_idx ON product_units (unit_id);

CREATE TABLE packaging_edges (
  parent_product_unit_id uuid PRIMARY KEY,
  product_id             uuid NOT NULL REFERENCES products(id),
  child_product_unit_id  uuid NOT NULL,
  child_count            bigint NOT NULL CHECK (child_count > 1),
  CHECK (parent_product_unit_id <> child_product_unit_id),
  FOREIGN KEY (product_id, parent_product_unit_id) REFERENCES product_units (product_id, id),
  FOREIGN KEY (product_id, child_product_unit_id) REFERENCES product_units (product_id, id)
);
CREATE INDEX packaging_edges_product_idx ON packaging_edges (product_id);

CREATE TABLE product_barcodes (
  id              uuid PRIMARY KEY,
  product_unit_id uuid NOT NULL REFERENCES product_units(id),
  barcode         text NOT NULL CONSTRAINT product_barcodes_barcode_key UNIQUE,
  is_active       boolean NOT NULL DEFAULT true
);
CREATE INDEX product_barcodes_unit_idx ON product_barcodes (product_unit_id);

CREATE TABLE product_price_history (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_unit_id uuid NOT NULL REFERENCES product_units(id),
  price_version   bigint NOT NULL,
  old_price_rp    bigint,
  new_price_rp    bigint,
  changed_by      uuid NOT NULL REFERENCES users(id),
  changed_at      timestamptz NOT NULL,
  reason          text NOT NULL,
  UNIQUE (product_unit_id, price_version)
);

CREATE TABLE inventories (
  outlet_id  uuid NOT NULL,
  product_id uuid NOT NULL REFERENCES products(id),
  base_qty   numeric(20,6) NOT NULL DEFAULT 0 CHECK (base_qty >= 0),
  value_rp   bigint NOT NULL DEFAULT 0 CHECK (value_rp >= 0),
  version    bigint NOT NULL DEFAULT 1 CHECK (version > 0),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (base_qty <> 0 OR value_rp = 0),
  -- Barang di depan: saldo dicari menurut barang tanpa menyebut cabang.
  PRIMARY KEY (product_id, outlet_id)
);

CREATE TABLE inventory_buckets (
  outlet_id       uuid NOT NULL,
  product_unit_id uuid NOT NULL,
  product_id      uuid NOT NULL,
  quantity        bigint NOT NULL CHECK (quantity >= 0),
  PRIMARY KEY (product_unit_id, outlet_id),
  FOREIGN KEY (outlet_id, product_id) REFERENCES inventories (outlet_id, product_id),
  FOREIGN KEY (product_id, product_unit_id) REFERENCES product_units (product_id, id)
);
CREATE INDEX inventory_buckets_product_idx ON inventory_buckets (product_id);

-- Tepat satu unit dasar berfaktor 1 per produk, diperiksa saat commit.
CREATE FUNCTION assert_one_base_unit() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  pid uuid;
  n   int;
BEGIN
  IF TG_TABLE_NAME = 'products' THEN
    pid := NEW.id;
  ELSIF TG_OP = 'DELETE' THEN
    pid := OLD.product_id;
  ELSE
    pid := NEW.product_id;
  END IF;
  IF EXISTS (SELECT 1 FROM products WHERE id = pid) THEN
    SELECT count(*) INTO n FROM product_units pu
      JOIN products p ON p.id = pu.product_id AND p.base_unit_id = pu.unit_id
      WHERE p.id = pid AND pu.factor = 1;
    IF n <> 1 THEN
      RAISE EXCEPTION 'produk % harus punya tepat satu unit dasar', pid USING ERRCODE = '23514';
    END IF;
  END IF;
  RETURN NULL;
END
$fn$;

CREATE CONSTRAINT TRIGGER products_base_unit AFTER INSERT OR UPDATE ON products
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION assert_one_base_unit();
CREATE CONSTRAINT TRIGGER product_units_base_unit AFTER INSERT OR UPDATE OR DELETE ON product_units
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION assert_one_base_unit();

-- ------------------------------------------------------------- Ledger stok

CREATE TABLE stock_operations (
  id        uuid PRIMARY KEY,
  type      text NOT NULL CHECK (type IN ('OPENING','ADJUSTMENT','UNPACK')),
  status    text NOT NULL DEFAULT 'POSTED' CHECK (status = 'POSTED'),
  actor_id  uuid NOT NULL REFERENCES users(id),
  reason    text NOT NULL,
  posted_at timestamptz NOT NULL
);

CREATE TABLE stock_operation_items (
  id                   uuid PRIMARY KEY,
  operation_id         uuid NOT NULL REFERENCES stock_operations(id),
  product_id           uuid NOT NULL,
  product_unit_id      uuid NOT NULL,
  quantity             numeric(20,6) NOT NULL CHECK (quantity > 0),
  direction            text NOT NULL CHECK (direction IN ('IN','OUT','UNPACK')),
  factor_snapshot      numeric(20,6) NOT NULL,
  value_rp             bigint,
  child_unit_id        uuid,
  child_count_snapshot bigint,
  FOREIGN KEY (product_id, product_unit_id) REFERENCES product_units (product_id, id)
);
CREATE INDEX stock_operation_items_operation_idx ON stock_operation_items (operation_id);

CREATE TABLE stock_movements (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  product_id      uuid NOT NULL,
  product_unit_id uuid NOT NULL,
  source_type     text NOT NULL CHECK (source_type IN ('SALE','PURCHASE','STOCK_OPERATION','SALE_RETURN','PURCHASE_RETURN','PURCHASE_CORRECTION')),
  source_id       uuid NOT NULL,
  source_item_id  uuid NOT NULL,
  movement_kind   text NOT NULL,
  base_delta      numeric(20,6) NOT NULL,
  bucket_delta    bigint,
  value_delta_rp  bigint NOT NULL,
  qty_after       numeric(20,6) NOT NULL CHECK (qty_after >= 0),
  value_after_rp  bigint NOT NULL CHECK (value_after_rp >= 0),
  created_at      timestamptz NOT NULL DEFAULT now(),
  sequence_no     bigint NOT NULL,
  UNIQUE (product_id, sequence_no),
  UNIQUE (source_type, source_item_id, movement_kind, product_unit_id),
  FOREIGN KEY (product_id, product_unit_id) REFERENCES product_units (product_id, id)
);
CREATE INDEX stock_movements_source_idx ON stock_movements (source_type, source_id);

-- Produk PACKAGED: jumlah isi bucket harus sama dengan saldo dasar saat commit.
CREATE FUNCTION assert_buckets_match() RETURNS trigger LANGUAGE plpgsql AS $fn$
DECLARE
  pid uuid;
  oid uuid;
BEGIN
  IF TG_OP = 'DELETE' THEN
    pid := OLD.product_id; oid := OLD.outlet_id;
  ELSE
    pid := NEW.product_id; oid := NEW.outlet_id;
  END IF;
  IF EXISTS (
    SELECT 1 FROM inventories i JOIN products p ON p.id = i.product_id
    WHERE i.product_id = pid AND i.outlet_id = oid AND p.inventory_mode = 'PACKAGED'
      AND i.base_qty <> (SELECT coalesce(sum(b.quantity * pu.factor), 0)
                         FROM inventory_buckets b JOIN product_units pu ON pu.id = b.product_unit_id
                         WHERE b.product_id = pid AND b.outlet_id = oid)
  ) THEN
    RAISE EXCEPTION 'bucket produk % tidak sama dengan saldo', pid USING ERRCODE = '23514';
  END IF;
  RETURN NULL;
END
$fn$;

CREATE CONSTRAINT TRIGGER inventories_buckets_match AFTER INSERT OR UPDATE ON inventories
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION assert_buckets_match();
CREATE CONSTRAINT TRIGGER inventory_buckets_match AFTER INSERT OR UPDATE OR DELETE ON inventory_buckets
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION assert_buckets_match();

-- ------------------------------------------------- Supplier, shift dan kas

CREATE TABLE suppliers (
  id        uuid PRIMARY KEY,
  name      text NOT NULL,
  phone     text NOT NULL DEFAULT '',
  address   text NOT NULL DEFAULT '',
  is_active boolean NOT NULL DEFAULT true,
  version   bigint NOT NULL DEFAULT 1
);
CREATE INDEX suppliers_name_idx ON suppliers (lower(name), id);

CREATE TABLE cashier_sessions (
  id               uuid PRIMARY KEY,
  register_id      uuid NOT NULL REFERENCES registers(id),
  user_id          uuid NOT NULL REFERENCES users(id),
  status           text NOT NULL CHECK (status IN ('OPEN','CLOSED')),
  opened_at        timestamptz NOT NULL,
  opening_cash_rp  bigint NOT NULL CHECK (opening_cash_rp >= 0),
  closed_at        timestamptz,
  expected_cash_rp bigint,
  actual_cash_rp   bigint CHECK (actual_cash_rp >= 0),
  variance_rp      bigint,
  close_note       text,
  version          bigint NOT NULL DEFAULT 1,
  CHECK (status = 'OPEN' OR (closed_at IS NOT NULL AND expected_cash_rp IS NOT NULL
         AND actual_cash_rp IS NOT NULL AND variance_rp = actual_cash_rp - expected_cash_rp))
);
CREATE UNIQUE INDEX one_open_register ON cashier_sessions (register_id) WHERE status = 'OPEN';
CREATE UNIQUE INDEX one_open_cashier ON cashier_sessions (user_id) WHERE status = 'OPEN';
CREATE INDEX cashier_sessions_opened_idx ON cashier_sessions (opened_at, id);

CREATE TABLE cash_movements (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  cashier_session_id uuid NOT NULL REFERENCES cashier_sessions(id),
  direction          text NOT NULL CHECK (direction IN ('IN','OUT')),
  amount_rp          bigint NOT NULL CHECK (amount_rp > 0),
  source_type        text NOT NULL CHECK (source_type IN ('SALE_PAYMENT','PURCHASE_PAYMENT','CASH_ENTRY','SALE_RETURN','PURCHASE_RETURN','PURCHASE_CORRECTION')),
  source_id          uuid NOT NULL,
  actor_id           uuid NOT NULL REFERENCES users(id),
  created_at         timestamptz NOT NULL DEFAULT now(),
  UNIQUE (source_type, source_id)
);
CREATE INDEX cash_movements_session_idx ON cash_movements (cashier_session_id, created_at);

-- --------------------------------------------------------------- Pembelian


CREATE TABLE purchases (
  id                     uuid PRIMARY KEY,
  number                 text NOT NULL UNIQUE,
  supplier_id            uuid NOT NULL REFERENCES suppliers(id),
  supplier_name_snapshot text NOT NULL,
  actor_id               uuid NOT NULL REFERENCES users(id),
  cashier_session_id     uuid REFERENCES cashier_sessions(id),
  supplier_invoice       text,
  status                 text NOT NULL CHECK (status = 'POSTED'),
  total_rp               bigint NOT NULL CHECK (total_rp > 0),
  posted_at              timestamptz NOT NULL
);
CREATE INDEX purchases_posted_idx ON purchases (posted_at, id);
CREATE INDEX purchases_supplier_idx ON purchases (supplier_id, posted_at);

CREATE TABLE purchase_items (
  id                    uuid PRIMARY KEY,
  purchase_id           uuid NOT NULL REFERENCES purchases(id),
  line_no               int NOT NULL,
  product_id            uuid NOT NULL,
  product_unit_id       uuid NOT NULL,
  sku_snapshot          text NOT NULL,
  product_name_snapshot text NOT NULL,
  unit_name_snapshot    text NOT NULL,
  quantity              numeric(20,6) NOT NULL CHECK (quantity > 0),
  factor_snapshot       numeric(20,6) NOT NULL,
  base_qty              numeric(20,6) NOT NULL CHECK (base_qty > 0),
  acquisition_cost_rp   bigint NOT NULL CHECK (acquisition_cost_rp >= 0),
  UNIQUE (purchase_id, line_no),
  FOREIGN KEY (product_id, product_unit_id) REFERENCES product_units (product_id, id)
);

CREATE TABLE purchase_payments (
  id                 uuid PRIMARY KEY,
  purchase_id        uuid NOT NULL REFERENCES purchases(id),
  method             text NOT NULL CHECK (method IN ('CASH','QRIS','TRANSFER')),
  amount_rp          bigint NOT NULL CHECK (amount_rp > 0),
  cash_source        text CHECK (cash_source IN ('REGISTER','EXTERNAL')),
  external_reference text,
  recorded_at        timestamptz NOT NULL,
  CHECK ((method = 'CASH') = (cash_source IS NOT NULL))
);
CREATE INDEX purchase_payments_purchase_idx ON purchase_payments (purchase_id);

-- --------------------------------------------------------------- Penjualan


CREATE TABLE sales (
  id                     uuid PRIMARY KEY,
  number                 text NOT NULL UNIQUE,
  cashier_session_id     uuid NOT NULL REFERENCES cashier_sessions(id),
  cashier_id             uuid NOT NULL REFERENCES users(id),
  store_name_snapshot    text NOT NULL,
  store_address_snapshot text NOT NULL,
  cashier_name_snapshot  text NOT NULL,
  status                 text NOT NULL CHECK (status = 'POSTED'),
  total_rp               bigint NOT NULL CHECK (total_rp > 0),
  cogs_rp                bigint NOT NULL CHECK (cogs_rp >= 0),
  posted_at              timestamptz NOT NULL,
  policy_version         bigint NOT NULL,
  eligibility_confirmed  boolean,
  currency               text NOT NULL DEFAULT 'IDR' CHECK (currency = 'IDR')
);
CREATE INDEX sales_posted_idx ON sales (posted_at, id);
CREATE INDEX sales_session_idx ON sales (cashier_session_id, posted_at);
CREATE INDEX sales_cashier_idx ON sales (cashier_id, posted_at, id);

CREATE TABLE sale_items (
  id                    uuid PRIMARY KEY,
  sale_id               uuid NOT NULL REFERENCES sales(id),
  line_no               int NOT NULL,
  product_id            uuid NOT NULL,
  product_unit_id       uuid NOT NULL,
  sku_snapshot          text NOT NULL,
  product_name_snapshot text NOT NULL,
  unit_name_snapshot    text NOT NULL,
  factor_snapshot       numeric(20,6) NOT NULL,
  quantity              numeric(20,6) NOT NULL CHECK (quantity > 0),
  base_qty              numeric(20,6) NOT NULL CHECK (base_qty > 0),
  unit_price_rp         bigint NOT NULL CHECK (unit_price_rp > 0),
  price_version         bigint NOT NULL,
  line_total_rp         bigint NOT NULL CHECK (line_total_rp > 0),
  cogs_rp               bigint NOT NULL CHECK (cogs_rp >= 0),
  UNIQUE (sale_id, line_no),
  FOREIGN KEY (product_id, product_unit_id) REFERENCES product_units (product_id, id)
);
CREATE INDEX sale_items_product_idx ON sale_items (product_id);

CREATE TABLE sale_payments (
  id                 uuid PRIMARY KEY,
  sale_id            uuid NOT NULL REFERENCES sales(id),
  method             text NOT NULL CHECK (method IN ('CASH','QRIS','TRANSFER')),
  amount_rp          bigint NOT NULL CHECK (amount_rp > 0),
  tendered_rp        bigint,
  change_rp          bigint,
  external_reference text,
  verification       text NOT NULL CHECK (verification = 'MANUAL'),
  recorded_at        timestamptz NOT NULL,
  CHECK ((method = 'CASH' AND tendered_rp = amount_rp + change_rp AND change_rp >= 0)
      OR (method <> 'CASH' AND tendered_rp IS NULL AND change_rp IS NULL))
);
CREATE INDEX sale_payments_sale_idx ON sale_payments (sale_id);
CREATE UNIQUE INDEX sale_payments_one_cash ON sale_payments (sale_id) WHERE method = 'CASH';

-- ------------------------------------------------ Kas manual, retur, koreksi
-- Semua dokumen di bawah hanya ditambah, tidak pernah diubah. Dokumen asal
-- (sales, purchases) juga tidak disentuh.

CREATE TABLE cash_entries (
  id                  uuid PRIMARY KEY,
  number              text NOT NULL UNIQUE,
  cashier_session_id  uuid NOT NULL REFERENCES cashier_sessions(id),
  kind                text NOT NULL CHECK (kind IN ('EXPENSE','BANK_DEPOSIT','OWNER_DRAW','CAPITAL_IN')),
  direction           text NOT NULL CHECK (direction IN ('IN','OUT')),
  amount_rp           bigint NOT NULL CHECK (amount_rp > 0),
  note                text NOT NULL,
  actor_id            uuid NOT NULL REFERENCES users(id),
  actor_name_snapshot text NOT NULL,
  posted_at           timestamptz NOT NULL,
  reverses_id         uuid UNIQUE REFERENCES cash_entries(id)
);
CREATE INDEX cash_entries_session_idx ON cash_entries (cashier_session_id, posted_at);
CREATE INDEX cash_entries_posted_idx ON cash_entries (posted_at);

CREATE TABLE sale_returns (
  id                  uuid PRIMARY KEY,
  number              text NOT NULL UNIQUE,
  sale_id             uuid NOT NULL REFERENCES sales(id),
  cashier_session_id  uuid REFERENCES cashier_sessions(id),
  actor_id            uuid NOT NULL REFERENCES users(id),
  actor_name_snapshot text NOT NULL,
  reason              text NOT NULL,
  total_rp            bigint NOT NULL CHECK (total_rp > 0),
  cogs_rp             bigint NOT NULL CHECK (cogs_rp >= 0),
  loss_rp             bigint NOT NULL CHECK (loss_rp >= 0 AND loss_rp <= cogs_rp),
  posted_at           timestamptz NOT NULL
);
CREATE INDEX sale_returns_sale_idx ON sale_returns (sale_id);
CREATE INDEX sale_returns_posted_idx ON sale_returns (posted_at);
CREATE TABLE sale_return_items (
  id           uuid PRIMARY KEY,
  return_id    uuid NOT NULL REFERENCES sale_returns(id),
  line_no      int NOT NULL,
  sale_item_id uuid NOT NULL REFERENCES sale_items(id),
  quantity     numeric(20,6) NOT NULL CHECK (quantity > 0),
  condition    text NOT NULL CHECK (condition IN ('SELLABLE','DAMAGED')),
  refund_rp    bigint NOT NULL CHECK (refund_rp >= 0),
  cogs_rp      bigint NOT NULL CHECK (cogs_rp >= 0),
  UNIQUE (return_id, line_no)
);
CREATE INDEX sale_return_items_sale_item_idx ON sale_return_items (sale_item_id);
CREATE TABLE sale_return_payments (
  id                 uuid PRIMARY KEY,
  return_id          uuid NOT NULL REFERENCES sale_returns(id),
  method             text NOT NULL CHECK (method IN ('CASH','QRIS','TRANSFER')),
  amount_rp          bigint NOT NULL CHECK (amount_rp > 0),
  external_reference text,
  recorded_at        timestamptz NOT NULL
);
CREATE INDEX sale_return_payments_return_idx ON sale_return_payments (return_id);

CREATE TABLE purchase_returns (
  id                  uuid PRIMARY KEY,
  number              text NOT NULL UNIQUE,
  purchase_id         uuid NOT NULL REFERENCES purchases(id),
  cashier_session_id  uuid REFERENCES cashier_sessions(id),
  actor_id            uuid NOT NULL REFERENCES users(id),
  actor_name_snapshot text NOT NULL,
  reason              text NOT NULL,
  refund_rp           bigint NOT NULL CHECK (refund_rp >= 0),
  stock_value_rp      bigint NOT NULL CHECK (stock_value_rp >= 0),
  posted_at           timestamptz NOT NULL
);
CREATE INDEX purchase_returns_purchase_idx ON purchase_returns (purchase_id);
CREATE INDEX purchase_returns_posted_idx ON purchase_returns (posted_at);
CREATE TABLE purchase_return_items (
  id               uuid PRIMARY KEY,
  return_id        uuid NOT NULL REFERENCES purchase_returns(id),
  line_no          int NOT NULL,
  purchase_item_id uuid NOT NULL REFERENCES purchase_items(id),
  quantity         numeric(20,6) NOT NULL CHECK (quantity > 0),
  refund_rp        bigint NOT NULL CHECK (refund_rp >= 0),
  stock_value_rp   bigint NOT NULL CHECK (stock_value_rp >= 0),
  UNIQUE (return_id, line_no)
);
CREATE INDEX purchase_return_items_item_idx ON purchase_return_items (purchase_item_id);
CREATE TABLE purchase_return_payments (
  id                 uuid PRIMARY KEY,
  return_id          uuid NOT NULL REFERENCES purchase_returns(id),
  method             text NOT NULL CHECK (method IN ('CASH','QRIS','TRANSFER')),
  amount_rp          bigint NOT NULL CHECK (amount_rp > 0),
  cash_source        text CHECK (cash_source IN ('REGISTER','EXTERNAL')),
  external_reference text,
  recorded_at        timestamptz NOT NULL,
  CHECK ((method = 'CASH') = (cash_source IS NOT NULL))
);
CREATE INDEX purchase_return_payments_return_idx ON purchase_return_payments (return_id);

CREATE TABLE purchase_corrections (
  id                  uuid PRIMARY KEY,
  number              text NOT NULL UNIQUE,
  purchase_id         uuid NOT NULL REFERENCES purchases(id),
  cashier_session_id  uuid REFERENCES cashier_sessions(id),
  actor_id            uuid NOT NULL REFERENCES users(id),
  actor_name_snapshot text NOT NULL,
  reason              text NOT NULL,
  settlement          text NOT NULL CHECK (settlement IN ('REGISTER','EXTERNAL')),
  -- delta_rp positif berarti harga beli naik; selisih = delta - bagian persediaan.
  delta_rp            bigint NOT NULL,
  inventory_delta_rp  bigint NOT NULL,
  posted_at           timestamptz NOT NULL,
  CHECK ((settlement = 'REGISTER') = (cashier_session_id IS NOT NULL))
);
CREATE INDEX purchase_corrections_purchase_idx ON purchase_corrections (purchase_id);
CREATE INDEX purchase_corrections_posted_idx ON purchase_corrections (posted_at);
CREATE TABLE purchase_correction_items (
  id                 uuid PRIMARY KEY,
  correction_id      uuid NOT NULL REFERENCES purchase_corrections(id),
  line_no            int NOT NULL,
  purchase_item_id   uuid NOT NULL REFERENCES purchase_items(id),
  old_cost_rp        bigint NOT NULL CHECK (old_cost_rp >= 0),
  new_cost_rp        bigint NOT NULL CHECK (new_cost_rp >= 0),
  inventory_delta_rp bigint NOT NULL,
  -- Urutan koreksi satu baris; mencegah dua koreksi berangkat dari harga sama.
  revision           int NOT NULL CHECK (revision > 0),
  UNIQUE (correction_id, line_no),
  UNIQUE (purchase_item_id, revision),
  CHECK (new_cost_rp <> old_cost_rp)
);

-- ------------------------------------------------------- Pemisahan antar usaha
-- Aplikasi menyetel app.business_id dan app.outlet_id pada setiap koneksi.
-- Kosong berarti belum ditetapkan: tidak ada baris yang terlihat atau tertulis.
-- RLS sengaja tidak dipaksakan atas pemilik skema, agar migrasi, perintah
-- operator dan cadangan melihat semua usaha. Role runtime bukan pemilik.

CREATE FUNCTION app_business_id() RETURNS uuid LANGUAGE sql STABLE AS
  $fn$ SELECT NULLIF(current_setting('app.business_id', true), '')::uuid $fn$;
CREATE FUNCTION app_outlet_id() RETURNS uuid LANGUAGE sql STABLE AS
  $fn$ SELECT NULLIF(current_setting('app.outlet_id', true), '')::uuid $fn$;

-- Nomor dokumen per usaha. Baris penghitung terkunci sampai commit, jadi
-- dipanggil selambat mungkin dalam transaksi.
CREATE TABLE number_counters (
  kind  text NOT NULL,
  value bigint NOT NULL
);

DO $tenancy$
DECLARE
  -- Semua tabel di luar daftar ini milik usaha.
  system_tables CONSTANT text[] := ARRAY['businesses','roles','permissions','role_permissions','schema_migrations'];
  outlet_tables CONSTANT text[] := ARRAY['registers','inventories','inventory_buckets','stock_operations',
    'stock_operation_items','stock_movements','cashier_sessions','cash_movements','cash_entries',
    'purchases','purchase_items','purchase_payments','sales','sale_items','sale_payments',
    'sale_returns','sale_return_items','sale_return_payments',
    'purchase_returns','purchase_return_items','purchase_return_payments',
    'purchase_corrections','purchase_correction_items'];
  t record;
  f record;
  cols text;
  refcols text;
  wanted smallint[];
BEGIN
  FOR t IN SELECT tablename AS name FROM pg_tables WHERE schemaname = 'public' AND NOT tablename = ANY(system_tables) LOOP
    EXECUTE format('ALTER TABLE %I ADD COLUMN business_id uuid NOT NULL DEFAULT app_business_id() REFERENCES businesses(id)', t.name);
    IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=t.name AND column_name='id') THEN
      EXECUTE format('ALTER TABLE %I ADD UNIQUE (business_id, id)', t.name);
    END IF;
    EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t.name);
    EXECUTE format('CREATE POLICY business_isolation ON %I USING (business_id = app_business_id()) WITH CHECK (business_id = app_business_id())', t.name);
  END LOOP;

  FOR t IN SELECT unnest(outlet_tables) AS name LOOP
    IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name=t.name AND column_name='outlet_id') THEN
      EXECUTE format('ALTER TABLE %I ADD COLUMN outlet_id uuid NOT NULL DEFAULT app_outlet_id()', t.name);
    ELSE
      EXECUTE format('ALTER TABLE %I ALTER COLUMN outlet_id SET DEFAULT app_outlet_id()', t.name);
    END IF;
    EXECUTE format('ALTER TABLE %I ADD FOREIGN KEY (business_id, outlet_id) REFERENCES outlets (business_id, id)', t.name);
  END LOOP;

  -- Pemeriksaan foreign key tidak tunduk pada RLS, jadi setiap rujukan antar
  -- tabel usaha menyertakan business_id.
  FOR f IN
    SELECT c.conname, r.relname AS source, p.relname AS target, c.conrelid, c.confrelid, c.conkey, c.confkey,
           c.condeferrable, c.condeferred
    FROM pg_constraint c
    JOIN pg_class r ON r.oid = c.conrelid
    JOIN pg_class p ON p.oid = c.confrelid
    WHERE c.contype = 'f' AND r.relnamespace = 'public'::regnamespace
      AND NOT r.relname = ANY(system_tables) AND NOT p.relname = ANY(system_tables)
      AND NOT EXISTS (SELECT 1 FROM unnest(c.conkey) k JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k WHERE a.attname='business_id')
  LOOP
    SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY k.ord) INTO cols
      FROM unnest(f.conkey) WITH ORDINALITY k(num, ord) JOIN pg_attribute a ON a.attrelid=f.conrelid AND a.attnum=k.num;
    SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY k.ord) INTO refcols
      FROM unnest(f.confkey) WITH ORDINALITY k(num, ord) JOIN pg_attribute a ON a.attrelid=f.confrelid AND a.attnum=k.num;
    SELECT array_agg(a.attnum) || f.confkey INTO wanted
      FROM pg_attribute a WHERE a.attrelid = f.confrelid AND a.attname = 'business_id';
    IF NOT EXISTS (SELECT 1 FROM pg_constraint u WHERE u.conrelid = f.confrelid AND u.contype IN ('u','p')
                   AND u.conkey @> wanted AND u.conkey <@ wanted) THEN
      EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I UNIQUE (business_id, %s)', f.target,
        left(f.target || '_ref_' || md5(refcols), 60), refcols);
    END IF;
    EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', f.source, f.conname);
    EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I FOREIGN KEY (business_id, %s) REFERENCES %I (business_id, %s)%s',
      f.source, f.conname, cols, f.target, refcols,
      CASE WHEN f.condeferred THEN ' DEFERRABLE INITIALLY DEFERRED' WHEN f.condeferrable THEN ' DEFERRABLE' ELSE '' END);
  END LOOP;

  -- Nilai teks pilihan pengguna unik per usaha, bukan lintas usaha: kalau
  -- tidak, galat "sudah dipakai" membocorkan data usaha lain.
  FOR f IN
    SELECT c.conname, r.relname AS source,
      (SELECT string_agg(quote_ident(a.attname), ', ' ORDER BY k.ord) FROM unnest(c.conkey) WITH ORDINALITY k(num, ord)
         JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k.num) AS cols
    FROM pg_constraint c JOIN pg_class r ON r.oid = c.conrelid
    WHERE c.contype = 'u' AND r.relnamespace = 'public'::regnamespace AND NOT r.relname = ANY(system_tables)
      AND r.relname <> 'auth_sessions'
      AND EXISTS (SELECT 1 FROM unnest(c.conkey) k JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k
                  WHERE a.atttypid = 'text'::regtype)
      AND NOT EXISTS (SELECT 1 FROM unnest(c.conkey) k JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k
                      WHERE a.atttypid = 'uuid'::regtype)
  LOOP
    EXECUTE format('ALTER TABLE %I DROP CONSTRAINT %I', f.source, f.conname);
    EXECUTE format('ALTER TABLE %I ADD CONSTRAINT %I UNIQUE (business_id, %s)', f.source, f.conname, f.cols);
  END LOOP;
END
$tenancy$;

ALTER TABLE number_counters ADD PRIMARY KEY (business_id, kind);

ALTER TABLE businesses ENABLE ROW LEVEL SECURITY;
CREATE POLICY own_business ON businesses USING (id = app_business_id()) WITH CHECK (id = app_business_id());

CREATE UNIQUE INDEX categories_name_key ON categories (business_id, lower(name));
CREATE UNIQUE INDEX brands_name_key ON brands (business_id, lower(name));
CREATE UNIQUE INDEX units_symbol_key ON units (business_id, lower(symbol));
CREATE UNIQUE INDEX products_sku_key ON products (business_id, lower(sku));
CREATE INDEX products_name_idx ON products (business_id, lower(name), id);
CREATE INDEX audit_logs_business_idx ON audit_logs (business_id, created_at, id);
CREATE INDEX sales_business_posted_idx ON sales (business_id, posted_at, id);
CREATE INDEX purchases_business_posted_idx ON purchases (business_id, posted_at, id);

CREATE FUNCTION next_number(p_kind text) RETURNS bigint LANGUAGE sql AS $fn$
  INSERT INTO number_counters (kind, value) VALUES (p_kind, 1)
  ON CONFLICT (business_id, kind) DO UPDATE SET value = number_counters.value + 1
  RETURNING value
$fn$;

-- Satu-satunya akses sebelum usaha diketahui: fungsi sempit milik pemilik skema.
CREATE FUNCTION auth_lookup_login(p_code text, p_username text)
RETURNS TABLE (business_id uuid, outlet_id uuid, user_id uuid, password_hash text, usable boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $fn$
  SELECT b.id, (SELECT o.id FROM outlets o WHERE o.business_id = b.id ORDER BY o.id LIMIT 1),
         u.id, u.password_hash, u.is_active AND b.status = 'ACTIVE'
  FROM businesses b JOIN users u ON u.business_id = b.id
  WHERE b.code = upper(p_code) AND u.username = p_username
$fn$;

CREATE FUNCTION auth_lookup_email(p_email text)
RETURNS TABLE (business_id uuid, outlet_id uuid, user_id uuid, password_hash text, usable boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $fn$
  SELECT b.id, (SELECT o.id FROM outlets o WHERE o.business_id = b.id ORDER BY o.id LIMIT 1),
         u.id, u.password_hash, u.is_active AND b.status = 'ACTIVE'
  FROM users u JOIN businesses b ON b.id = u.business_id
  WHERE lower(u.email) = lower(p_email)
$fn$;

CREATE FUNCTION auth_lookup_session(p_token_hash bytea)
RETURNS TABLE (business_id uuid, outlet_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $fn$
  SELECT b.id, (SELECT o.id FROM outlets o WHERE o.business_id = b.id ORDER BY o.id LIMIT 1)
  FROM auth_sessions s JOIN businesses b ON b.id = s.business_id
  WHERE s.token_hash = p_token_hash AND s.revoked_at IS NULL AND b.status = 'ACTIVE'
$fn$;

CREATE FUNCTION auth_revoke_token(p_token_hash bytea, p_at timestamptz) RETURNS void
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, public, pg_temp AS $fn$
  UPDATE auth_sessions SET revoked_at = p_at WHERE token_hash = p_token_hash AND revoked_at IS NULL
$fn$;

REVOKE ALL ON FUNCTION auth_lookup_login(text, text), auth_lookup_email(text),
  auth_lookup_session(bytea), auth_revoke_token(bytea, timestamptz) FROM PUBLIC;

-- Hak role runtime. Blok ini harus tetap berada di akhir file.
DO $grants$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pos_app') THEN
    GRANT USAGE ON SCHEMA public TO pos_app;
    GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO pos_app;
    GRANT EXECUTE ON FUNCTION auth_lookup_login(text, text), auth_lookup_email(text),
      auth_lookup_session(bytea), auth_revoke_token(bytea, timestamptz) TO pos_app;
    -- Status dan kode usaha hanya diubah operator. Hak ubah nama dibutuhkan
    -- juga untuk mengunci baris usaha (SELECT ... FOR UPDATE).
    REVOKE INSERT, UPDATE, DELETE ON businesses FROM pos_app;
    GRANT UPDATE (name) ON businesses TO pos_app;
    REVOKE INSERT, DELETE ON outlets FROM pos_app;
    -- Email (dipakai masuk, unik lintas usaha) hanya ditulis operator.
    REVOKE INSERT, UPDATE ON users FROM pos_app;
    GRANT INSERT (id, business_id, username, display_name, password_hash, is_active) ON users TO pos_app;
    GRANT UPDATE (display_name, password_hash, is_active, version, updated_at) ON users TO pos_app;
    REVOKE DELETE ON number_counters FROM pos_app;
    REVOKE INSERT, UPDATE, DELETE ON schema_migrations FROM pos_app;
    REVOKE INSERT, UPDATE, DELETE ON roles, permissions, role_permissions FROM pos_app;
    REVOKE UPDATE, DELETE ON audit_logs FROM pos_app;
    REVOKE DELETE ON idempotency_keys FROM pos_app;
    REVOKE UPDATE, DELETE ON stock_operations, stock_operation_items, stock_movements FROM pos_app;
    REVOKE UPDATE, DELETE ON cash_movements FROM pos_app;
    REVOKE UPDATE, DELETE ON purchases, purchase_items, purchase_payments FROM pos_app;
    REVOKE UPDATE, DELETE ON sales, sale_items, sale_payments FROM pos_app;
    REVOKE DELETE ON cashier_sessions FROM pos_app;
    REVOKE UPDATE, DELETE ON cash_entries, sale_returns, sale_return_items, sale_return_payments FROM pos_app;
    REVOKE UPDATE, DELETE ON purchase_returns, purchase_return_items, purchase_return_payments FROM pos_app;
    REVOKE UPDATE, DELETE ON purchase_corrections, purchase_correction_items FROM pos_app;
  END IF;
END
$grants$;
