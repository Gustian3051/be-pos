-- Migrasi kedua: tambah tabel resep dan produksi, perluas nilai CHECK.
-- Berkas ini tidak diubah setelah dirilis; perubahan berikutnya masuk berkas baru.

-- Perluas CHECK inventory_mode
ALTER TABLE products
  DROP CONSTRAINT products_inventory_mode_check,
  ADD CONSTRAINT products_inventory_mode_check
    CHECK (inventory_mode IN ('POOL','PACKAGED','RECIPE'));

-- Perluas CHECK source_type di stock_movements
ALTER TABLE stock_movements
  DROP CONSTRAINT stock_movements_source_type_check,
  ADD CONSTRAINT stock_movements_source_type_check
    CHECK (source_type IN ('SALE','PURCHASE','STOCK_OPERATION',
                           'SALE_RETURN','PURCHASE_RETURN',
                           'PURCHASE_CORRECTION','PRODUCTION'));

-- Resep produk (berlaku untuk MTO dan Batch)
CREATE TABLE product_recipe_lines (
    id                         uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id                 uuid          NOT NULL REFERENCES products(id),
    ingredient_product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    qty_per_base_unit          numeric(18,6) NOT NULL CHECK (qty_per_base_unit > 0),
    UNIQUE (product_id, ingredient_product_unit_id)
);
CREATE INDEX product_recipe_lines_product_idx ON product_recipe_lines (product_id);

-- Produksi batch
CREATE TABLE production_orders (
    id              uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    outlet_id       uuid          NOT NULL REFERENCES outlets(id),
    business_id     uuid          NOT NULL REFERENCES businesses(id),
    product_id      uuid          NOT NULL REFERENCES products(id),
    product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    quantity        numeric(18,6) NOT NULL CHECK (quantity > 0),
    cogs_rp         bigint        NOT NULL DEFAULT 0,
    notes           text,
    produced_at     timestamptz   NOT NULL,
    created_by      uuid          NOT NULL REFERENCES users(id),
    created_at      timestamptz   NOT NULL DEFAULT now()
);
CREATE INDEX production_orders_outlet_idx ON production_orders (outlet_id, produced_at DESC);

CREATE TABLE production_order_items (
    id                         uuid          PRIMARY KEY DEFAULT gen_random_uuid(),
    production_order_id        uuid          NOT NULL REFERENCES production_orders(id),
    ingredient_product_unit_id uuid          NOT NULL REFERENCES product_units(id),
    qty                        numeric(18,6) NOT NULL,
    cost_rp                    bigint        NOT NULL
);
CREATE INDEX production_order_items_order_idx ON production_order_items (production_order_id);

-- RLS dan GRANT mengikuti pola tabel outlets-scoped
GRANT SELECT, INSERT ON production_orders, production_order_items TO pos_app;
GRANT SELECT, INSERT ON product_recipe_lines TO pos_app;
