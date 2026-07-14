BEGIN;

WITH new_store AS (
  INSERT INTO stores(name, address, phone)
  VALUES ('WarungKasir Demo', 'Indramayu, Jawa Barat', '081234567890')
  RETURNING id
), role_rows AS (
  INSERT INTO roles(store_id, code, name, permissions)
  SELECT id, 'owner', 'Pemilik', '["*"]'::jsonb FROM new_store
  UNION ALL
  SELECT id, 'cashier', 'Kasir', '["sale.read","sale.create","customer.read","debt.read","debt.pay","shift.manage"]'::jsonb FROM new_store
  UNION ALL
  SELECT id, 'stock_admin', 'Admin Stok', '["product.manage","inventory.manage","purchase.manage","supplier.manage","report.operational"]'::jsonb FROM new_store
  UNION ALL
  SELECT id, 'supervisor', 'Supervisor', '["sale.*","customer.read","debt.*","shift.*","cash.manage","report.operational","report.financial","approval.*"]'::jsonb FROM new_store
  RETURNING id, store_id, code
), unit_rows AS (
  INSERT INTO units(store_id, code, name, allows_fraction)
  SELECT id, 'PCS', 'Pcs', false FROM new_store
  UNION ALL SELECT id, 'PACK', 'Pak', false FROM new_store
  UNION ALL SELECT id, 'BOX', 'Dus', false FROM new_store
  UNION ALL SELECT id, 'KG', 'Kilogram', true FROM new_store
  UNION ALL SELECT id, 'L', 'Liter', true FROM new_store
  RETURNING id
)
INSERT INTO schema_migrations(version) VALUES ('002_seed_development');

-- Akun awal sengaja tidak dibuat oleh SQL agar tidak menyimpan password default.
-- Jalankan endpoint bootstrap satu kali pada lingkungan baru.
COMMIT;
