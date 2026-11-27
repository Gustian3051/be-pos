-- Hanya membaca. Mencari produk yang saldo terakhirnya tidak sama dengan jumlah
-- seluruh mutasi. Pemeriksaan integritas stok.
-- Perbaiki dengan stok opname setelah menghitung fisik; jangan ubah riwayat.
--   psql "$DATABASE_URL" -f scripts/check-stock-balance.sql
SELECT s.name AS toko, p.sku, p.name AS produk,
       latest.balance_after_milli AS saldo_tercatat_milli,
       totals.total_milli AS jumlah_mutasi_milli,
       latest.balance_after_milli - totals.total_milli AS selisih_milli
FROM (
  SELECT product_id, sum(quantity_milli)::bigint AS total_milli
  FROM stock_movements GROUP BY product_id
) totals
JOIN LATERAL (
  SELECT balance_after_milli FROM stock_movements
  WHERE product_id = totals.product_id ORDER BY seq DESC LIMIT 1
) latest ON true
JOIN products p ON p.id = totals.product_id
JOIN stores s ON s.id = p.store_id
WHERE latest.balance_after_milli <> totals.total_milli
ORDER BY s.name, p.name;
