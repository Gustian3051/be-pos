BEGIN;

ALTER TABLE stores
  ADD COLUMN business_type varchar(32) NOT NULL DEFAULT 'grocery'
  CHECK (business_type IN ('grocery','cafe_restaurant','pharmacy','building_materials'));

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

INSERT INTO schema_migrations(version)
VALUES ('006_multi_business_hpp')
ON CONFLICT (version) DO NOTHING;

COMMIT;
