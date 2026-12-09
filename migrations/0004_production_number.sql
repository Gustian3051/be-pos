-- Migrasi keempat: izin modul produksi, nomor urut pesanan, dan RLS production_orders.

-- Daftarkan izin modul produksi (tabel permissions bersifat global).
INSERT INTO permissions(code) VALUES ('production.read'), ('production.post')
  ON CONFLICT (code) DO NOTHING;

-- Berikan ke peran OWNER yang mendapat semua izin secara default.
INSERT INTO role_permissions(role_id, permission_id)
SELECT r.id, p.id
  FROM roles r
  JOIN permissions p ON p.code IN ('production.read','production.post')
 WHERE r.code = 'OWNER'
ON CONFLICT DO NOTHING;

-- Tambahkan kolom nomor urut ke production_orders.
ALTER TABLE production_orders ADD COLUMN number text NOT NULL DEFAULT '';
ALTER TABLE production_orders ADD CONSTRAINT production_orders_number_key UNIQUE (business_id, number);

-- Aktifkan Row Level Security untuk production_orders (business_id sudah ada secara eksplisit di tabel).
ALTER TABLE production_orders ENABLE ROW LEVEL SECURITY;
CREATE POLICY business_isolation ON production_orders
  USING (business_id = app_business_id())
  WITH CHECK (business_id = app_business_id());
