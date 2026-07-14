BEGIN;

UPDATE roles
SET permissions = CASE code
  WHEN 'owner' THEN '["*"]'::jsonb
  WHEN 'cashier' THEN '["sale.read","sale.create","customer.read","debt.read","debt.pay","shift.manage"]'::jsonb
  WHEN 'stock_admin' THEN '["product.manage","inventory.manage","purchase.manage","supplier.manage","report.operational"]'::jsonb
  WHEN 'supervisor' THEN '["sale.*","customer.read","debt.*","shift.*","cash.manage","report.operational","report.financial","approval.*"]'::jsonb
  ELSE permissions
END
WHERE code IN ('owner','cashier','stock_admin','supervisor');

INSERT INTO schema_migrations(version)
VALUES ('004_role_permissions')
ON CONFLICT (version) DO NOTHING;

COMMIT;
