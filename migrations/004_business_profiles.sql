BEGIN;

ALTER TABLE stores DROP CONSTRAINT IF EXISTS stores_business_type_check;
ALTER TABLE stores
  ADD CONSTRAINT stores_business_type_check
  CHECK (business_type IN (
    'grocery',
    'cafe_restaurant',
    'pharmacy',
    'building_materials',
    'furniture',
    'workshop_spareparts'
  ));

-- Lengkapi kategori awal untuk toko yang sudah terdaftar sebelum profil usaha tersedia.
INSERT INTO categories(store_id, name)
SELECT s.id, starter.name
FROM stores s
JOIN (VALUES
  ('grocery', 'Sembako'),
  ('grocery', 'Bumbu & bahan masak'),
  ('grocery', 'Makanan instan'),
  ('grocery', 'Minuman'),
  ('grocery', 'Makanan ringan'),
  ('grocery', 'Rokok'),
  ('grocery', 'Perawatan diri'),
  ('grocery', 'Perawatan rumah'),
  ('grocery', 'Produk bayi'),
  ('grocery', 'Produk rumah tangga'),
  ('cafe_restaurant', 'Menu makanan'),
  ('cafe_restaurant', 'Menu minuman'),
  ('cafe_restaurant', 'Bahan baku'),
  ('cafe_restaurant', 'Topping'),
  ('cafe_restaurant', 'Kemasan'),
  ('cafe_restaurant', 'Makanan siap jual'),
  ('cafe_restaurant', 'Minuman siap jual'),
  ('cafe_restaurant', 'Jasa'),
  ('pharmacy', 'Obat bebas'),
  ('pharmacy', 'Obat resep'),
  ('pharmacy', 'Vitamin & suplemen'),
  ('pharmacy', 'Alat kesehatan'),
  ('pharmacy', 'Perawatan tubuh'),
  ('pharmacy', 'Ibu & anak'),
  ('pharmacy', 'Obat luar'),
  ('pharmacy', 'Produk kebersihan'),
  ('building_materials', 'Semen'),
  ('building_materials', 'Besi & baja'),
  ('building_materials', 'Cat'),
  ('building_materials', 'Kayu & papan'),
  ('building_materials', 'Plumbing'),
  ('building_materials', 'Kelistrikan'),
  ('building_materials', 'Perkakas'),
  ('building_materials', 'Atap & plafon'),
  ('building_materials', 'Keramik & lantai'),
  ('furniture', 'Kursi'),
  ('furniture', 'Meja'),
  ('furniture', 'Lemari'),
  ('furniture', 'Tempat tidur'),
  ('furniture', 'Sofa'),
  ('furniture', 'Rak'),
  ('furniture', 'Aksesori mebel'),
  ('furniture', 'Bahan mebel'),
  ('furniture', 'Jasa perakitan'),
  ('workshop_spareparts', 'Oli & pelumas'),
  ('workshop_spareparts', 'Suku cadang mesin'),
  ('workshop_spareparts', 'Kelistrikan'),
  ('workshop_spareparts', 'Ban & roda'),
  ('workshop_spareparts', 'Aksesori kendaraan'),
  ('workshop_spareparts', 'Perkakas bengkel'),
  ('workshop_spareparts', 'Bahan habis pakai'),
  ('workshop_spareparts', 'Jasa bengkel')
) AS starter(business_type, name)
  ON starter.business_type = s.business_type
ON CONFLICT(store_id, name) DO NOTHING;

-- Lengkapi satuan awal. Kode satuan tetap unik per toko dan aman dijalankan ulang.
INSERT INTO units(store_id, code, name, allows_fraction)
SELECT s.id, starter.code, starter.name, starter.allows_fraction
FROM stores s
JOIN (VALUES
  ('grocery', 'PCS', 'Pcs', false),
  ('grocery', 'BTG', 'Batang', false),
  ('grocery', 'BKS', 'Bungkus', false),
  ('grocery', 'SLOP', 'Slop', false),
  ('grocery', 'BALL', 'Ball', false),
  ('grocery', 'PACK', 'Pak', false),
  ('grocery', 'BOX', 'Dus', false),
  ('grocery', 'BTL', 'Botol', false),
  ('grocery', 'SACHET', 'Sachet', false),
  ('grocery', 'CAN', 'Kaleng', false),
  ('grocery', 'BAG', 'Karung', false),
  ('grocery', 'BUNDLE', 'Ikat', false),
  ('grocery', 'KG', 'Kilogram', true),
  ('grocery', 'GR', 'Gram', true),
  ('grocery', 'L', 'Liter', true),
  ('grocery', 'ML', 'Mililiter', true),
  ('cafe_restaurant', 'PCS', 'Pcs', false),
  ('cafe_restaurant', 'PORTION', 'Porsi', false),
  ('cafe_restaurant', 'CUP', 'Gelas', false),
  ('cafe_restaurant', 'BTL', 'Botol', false),
  ('cafe_restaurant', 'PACK', 'Pak', false),
  ('cafe_restaurant', 'BOX', 'Dus', false),
  ('cafe_restaurant', 'KG', 'Kilogram', true),
  ('cafe_restaurant', 'GR', 'Gram', true),
  ('cafe_restaurant', 'L', 'Liter', true),
  ('cafe_restaurant', 'ML', 'Mililiter', true),
  ('pharmacy', 'PCS', 'Pcs', false),
  ('pharmacy', 'TABLET', 'Tablet', false),
  ('pharmacy', 'CAPSULE', 'Kapsul', false),
  ('pharmacy', 'STRIP', 'Strip', false),
  ('pharmacy', 'BLISTER', 'Blister', false),
  ('pharmacy', 'BTL', 'Botol', false),
  ('pharmacy', 'TUBE', 'Tube', false),
  ('pharmacy', 'BOX', 'Dus', false),
  ('pharmacy', 'ML', 'Mililiter', true),
  ('pharmacy', 'GR', 'Gram', true),
  ('building_materials', 'PCS', 'Pcs', false),
  ('building_materials', 'SACK', 'Sak', false),
  ('building_materials', 'ROD', 'Batang', false),
  ('building_materials', 'SHEET', 'Lembar', false),
  ('building_materials', 'M', 'Meter', true),
  ('building_materials', 'ROLL', 'Rol', false),
  ('building_materials', 'KG', 'Kilogram', true),
  ('building_materials', 'L', 'Liter', true),
  ('building_materials', 'BOX', 'Dus', false),
  ('furniture', 'PCS', 'Pcs', false),
  ('furniture', 'UNIT', 'Unit', false),
  ('furniture', 'SET', 'Set', false),
  ('furniture', 'SHEET', 'Lembar', false),
  ('furniture', 'M', 'Meter', true),
  ('furniture', 'ROLL', 'Rol', false),
  ('furniture', 'BOX', 'Dus', false),
  ('workshop_spareparts', 'PCS', 'Pcs', false),
  ('workshop_spareparts', 'UNIT', 'Unit', false),
  ('workshop_spareparts', 'SET', 'Set', false),
  ('workshop_spareparts', 'PAIR', 'Pasang', false),
  ('workshop_spareparts', 'BTL', 'Botol', false),
  ('workshop_spareparts', 'L', 'Liter', true),
  ('workshop_spareparts', 'ML', 'Mililiter', true),
  ('workshop_spareparts', 'BOX', 'Dus', false),
  ('workshop_spareparts', 'ROLL', 'Rol', false)
) AS starter(business_type, code, name, allows_fraction)
  ON starter.business_type = s.business_type
ON CONFLICT(store_id, code) DO NOTHING;

COMMIT;
