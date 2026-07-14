BEGIN;

CREATE TABLE employees (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  user_id uuid REFERENCES users(id),
  employee_code varchar(32) NOT NULL,
  full_name varchar(150) NOT NULL,
  position varchar(100) NOT NULL,
  phone varchar(32) NOT NULL DEFAULT '',
  hire_date date NOT NULL,
  monthly_salary bigint NOT NULL DEFAULT 0 CHECK(monthly_salary >= 0),
  status varchar(16) NOT NULL DEFAULT 'active' CHECK(status IN ('active','inactive')),
  version bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(store_id, employee_code),
  UNIQUE(store_id, user_id)
);

CREATE TABLE employee_salary_payments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id uuid NOT NULL REFERENCES stores(id),
  employee_id uuid NOT NULL REFERENCES employees(id),
  period date NOT NULL CHECK(period = date_trunc('month', period)::date),
  base_salary bigint NOT NULL CHECK(base_salary >= 0),
  bonus bigint NOT NULL DEFAULT 0 CHECK(bonus >= 0),
  deductions bigint NOT NULL DEFAULT 0 CHECK(deductions >= 0),
  net_salary bigint NOT NULL CHECK(net_salary >= 0 AND net_salary = base_salary + bonus - deductions),
  paid_on date NOT NULL,
  payment_method varchar(16) NOT NULL CHECK(payment_method IN ('cash','transfer','other')),
  notes text NOT NULL DEFAULT '',
  created_by uuid NOT NULL REFERENCES users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(employee_id, period)
);

CREATE INDEX employees_store_status_idx ON employees(store_id, status, full_name);
CREATE INDEX employee_salary_store_period_idx ON employee_salary_payments(store_id, period DESC);

CREATE TRIGGER employees_touch
BEFORE UPDATE ON employees
FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

INSERT INTO schema_migrations(version)
VALUES ('005_employees_payroll')
ON CONFLICT (version) DO NOTHING;

COMMIT;
