BEGIN;

-- Compatibility repair for databases whose 001_initial_schema migration was
-- recorded before fund_source and the expanded cash movement rules existed.

ALTER TABLE cash_movements
  ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';

UPDATE cash_movements
SET fund_source='cashier'
WHERE fund_source IS NULL OR fund_source='';

ALTER TABLE cash_movements
  ALTER COLUMN fund_source SET DEFAULT 'cashier',
  ALTER COLUMN fund_source SET NOT NULL;

ALTER TABLE cash_movements
  DROP CONSTRAINT IF EXISTS cash_movements_fund_source_check;
ALTER TABLE cash_movements
  ADD CONSTRAINT cash_movements_fund_source_check
  CHECK (fund_source IN ('cashier','owner'));

ALTER TABLE cash_movements
  DROP CONSTRAINT IF EXISTS cash_movements_movement_type_check;
ALTER TABLE cash_movements
  ADD CONSTRAINT cash_movements_movement_type_check
  CHECK (movement_type IN ('income','expense','capital','owner_draw','correction'));

ALTER TABLE cash_movements
  DROP CONSTRAINT IF EXISTS cash_movements_direction_check;
ALTER TABLE cash_movements
  ADD CONSTRAINT cash_movements_direction_check
  CHECK (direction IN ('in','out'));

ALTER TABLE cash_movements
  ALTER COLUMN id SET DEFAULT gen_random_uuid();

ALTER TABLE payments
  ADD COLUMN IF NOT EXISTS fund_source varchar(16) NOT NULL DEFAULT 'cashier';

UPDATE payments
SET fund_source='cashier'
WHERE fund_source IS NULL OR fund_source='';

ALTER TABLE payments
  ALTER COLUMN fund_source SET DEFAULT 'cashier',
  ALTER COLUMN fund_source SET NOT NULL;

CREATE INDEX IF NOT EXISTS cash_movements_shift_source_time_idx
  ON cash_movements(store_id,shift_id,fund_source,created_at DESC,id)
  WHERE shift_id IS NOT NULL;

INSERT INTO schema_migrations(version)
VALUES ('003_cash_movement_compatibility')
ON CONFLICT (version) DO NOTHING;

COMMIT;
