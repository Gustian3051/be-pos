-- Migrasi kelima: tambahkan business_id, RLS, dan perbaiki FK pada tabel
-- resep dan detail produksi yang dibuat di 0002 tanpa pemisahan antar usaha.

-- ---------------------------------------------------------------- product_recipe_lines

-- Tambah kolom business_id; ambil nilai dari tabel produk induk.
ALTER TABLE product_recipe_lines ADD COLUMN business_id uuid REFERENCES businesses(id);
UPDATE product_recipe_lines r
   SET business_id = (SELECT p.business_id FROM products p WHERE p.id = r.product_id);
ALTER TABLE product_recipe_lines ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE product_recipe_lines ALTER COLUMN business_id SET DEFAULT app_business_id();

-- Tambah UNIQUE(business_id, id) agar dapat dijadikan target FK gabungan.
ALTER TABLE product_recipe_lines ADD UNIQUE (business_id, id);

-- Aktifkan RLS dan pasang kebijakan baku.
ALTER TABLE product_recipe_lines ENABLE ROW LEVEL SECURITY;
CREATE POLICY business_isolation ON product_recipe_lines
  USING (business_id = app_business_id())
  WITH CHECK (business_id = app_business_id());

-- Tulis ulang FK agar menyertakan business_id.
ALTER TABLE product_recipe_lines
  DROP CONSTRAINT product_recipe_lines_product_id_fkey;
ALTER TABLE product_recipe_lines
  ADD CONSTRAINT product_recipe_lines_product_id_fkey
  FOREIGN KEY (business_id, product_id) REFERENCES products (business_id, id);

ALTER TABLE product_recipe_lines
  DROP CONSTRAINT product_recipe_lines_ingredient_product_unit_id_fkey;
ALTER TABLE product_recipe_lines
  ADD CONSTRAINT product_recipe_lines_ingredient_product_unit_id_fkey
  FOREIGN KEY (business_id, ingredient_product_unit_id) REFERENCES product_units (business_id, id);

-- ---------------------------------------------------------------- production_orders

-- Tambah UNIQUE(business_id, id) agar dapat dijadikan target FK gabungan dari
-- production_order_items.
ALTER TABLE production_orders ADD UNIQUE (business_id, id);

-- Tulis ulang FK production_orders agar menyertakan business_id.
ALTER TABLE production_orders
  DROP CONSTRAINT production_orders_outlet_id_fkey;
ALTER TABLE production_orders
  ADD CONSTRAINT production_orders_outlet_id_fkey
  FOREIGN KEY (business_id, outlet_id) REFERENCES outlets (business_id, id);

ALTER TABLE production_orders
  DROP CONSTRAINT production_orders_product_id_fkey;
ALTER TABLE production_orders
  ADD CONSTRAINT production_orders_product_id_fkey
  FOREIGN KEY (business_id, product_id) REFERENCES products (business_id, id);

ALTER TABLE production_orders
  DROP CONSTRAINT production_orders_product_unit_id_fkey;
ALTER TABLE production_orders
  ADD CONSTRAINT production_orders_product_unit_id_fkey
  FOREIGN KEY (business_id, product_unit_id) REFERENCES product_units (business_id, id);

ALTER TABLE production_orders
  DROP CONSTRAINT production_orders_created_by_fkey;
ALTER TABLE production_orders
  ADD CONSTRAINT production_orders_created_by_fkey
  FOREIGN KEY (business_id, created_by) REFERENCES users (business_id, id);

-- ---------------------------------------------------------------- production_order_items

-- Tambah kolom business_id; ambil nilai dari tabel pesanan produksi induk.
ALTER TABLE production_order_items ADD COLUMN business_id uuid REFERENCES businesses(id);
UPDATE production_order_items i
   SET business_id = (SELECT o.business_id FROM production_orders o WHERE o.id = i.production_order_id);
ALTER TABLE production_order_items ALTER COLUMN business_id SET NOT NULL;
ALTER TABLE production_order_items ALTER COLUMN business_id SET DEFAULT app_business_id();

-- Tambah UNIQUE(business_id, id) agar dapat dijadikan target FK gabungan.
ALTER TABLE production_order_items ADD UNIQUE (business_id, id);

-- Aktifkan RLS dan pasang kebijakan baku.
ALTER TABLE production_order_items ENABLE ROW LEVEL SECURITY;
CREATE POLICY business_isolation ON production_order_items
  USING (business_id = app_business_id())
  WITH CHECK (business_id = app_business_id());

-- Tulis ulang FK agar menyertakan business_id.
ALTER TABLE production_order_items
  DROP CONSTRAINT production_order_items_production_order_id_fkey;
ALTER TABLE production_order_items
  ADD CONSTRAINT production_order_items_production_order_id_fkey
  FOREIGN KEY (business_id, production_order_id) REFERENCES production_orders (business_id, id);

ALTER TABLE production_order_items
  DROP CONSTRAINT production_order_items_ingredient_product_unit_id_fkey;
ALTER TABLE production_order_items
  ADD CONSTRAINT production_order_items_ingredient_product_unit_id_fkey
  FOREIGN KEY (business_id, ingredient_product_unit_id) REFERENCES product_units (business_id, id);
