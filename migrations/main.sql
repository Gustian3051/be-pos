-- Skema lengkap WarungKasir. Proyek belum produksi, jadi perubahan skema
-- dilakukan langsung di file ini lalu database dibuat ulang. Setelah ada data
-- yang harus dipertahankan, tambahkan file migrasi baru di folder ini.

BEGIN;

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE FUNCTION enforce_employee_user_same_store() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF NEW.user_id IS NOT NULL AND NOT EXISTS (
    SELECT 1
    FROM users u
    JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
    WHERE u.id=NEW.user_id
      AND u.store_id=NEW.store_id
      AND r.code<>'owner'
  ) THEN
    RAISE EXCEPTION 'employee user must be a non-owner account from the same store' USING ERRCODE='23503';
  END IF;
  RETURN NEW;
END;
$$;

CREATE FUNCTION prevent_cross_product_barcode_collision() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
DECLARE
  target_store_id uuid;
BEGIN
  -- Kunci per (toko, barcode): dua transaksi tidak bisa lolos bersamaan.
  IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' THEN
    IF TG_TABLE_NAME = 'products' THEN
      PERFORM pg_advisory_xact_lock(hashtext(NEW.store_id::text || ':' || NEW.barcode));
    ELSE
      PERFORM pg_advisory_xact_lock(hashtext((SELECT store_id::text FROM products WHERE id = NEW.product_id) || ':' || NEW.barcode));
    END IF;
  END IF;
  IF TG_TABLE_NAME = 'products' THEN
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM product_units pu
      WHERE pu.store_id = NEW.store_id
        AND pu.barcode = NEW.barcode
        AND pu.product_id <> NEW.id
        -- Upsert per SKU: baris milik produk yang sama bukan tabrakan.
        AND NOT EXISTS (SELECT 1 FROM products own WHERE own.id = pu.product_id AND own.store_id = NEW.store_id AND own.sku = NEW.sku)
    ) THEN
      RAISE EXCEPTION 'barcode already used by product unit' USING ERRCODE = '23505';
    END IF;
  ELSIF TG_TABLE_NAME = 'product_units' THEN
    SELECT store_id INTO target_store_id FROM products WHERE id = NEW.product_id;
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM products
      WHERE store_id = target_store_id
        AND barcode = NEW.barcode
        AND id <> NEW.product_id
    ) THEN
      RAISE EXCEPTION 'barcode already used by product' USING ERRCODE = '23505';
    END IF;
    IF NEW.barcode IS NOT NULL AND NEW.barcode <> '' AND EXISTS (
      SELECT 1
      FROM product_units pu
      WHERE pu.store_id = target_store_id
        AND pu.barcode = NEW.barcode
        AND pu.id <> NEW.id
        AND NOT (pu.product_id = NEW.product_id AND pu.unit_id = NEW.unit_id)
    ) THEN
      RAISE EXCEPTION 'barcode already used by another product unit' USING ERRCODE = '23505';
    END IF;
  END IF;
  RETURN NEW;
END;
$$;

CREATE FUNCTION prevent_linked_employee_owner_role() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM roles r
    WHERE r.id=NEW.role_id AND r.store_id=NEW.store_id AND r.code='owner'
  ) AND EXISTS (
    SELECT 1 FROM employees e WHERE e.store_id=NEW.store_id AND e.user_id=NEW.id
  ) THEN
    RAISE EXCEPTION 'linked employee account cannot become owner' USING ERRCODE='23514';
  END IF;
  RETURN NEW;
END;
$$;

CREATE FUNCTION record_sync_tombstone() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  INSERT INTO sync_tombstones(store_id, entity, entity_id) VALUES (OLD.store_id, TG_TABLE_NAME, OLD.id);
  RETURN OLD;
END;
$$;

CREATE FUNCTION touch_updated_at() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN NEW.updated_at = now(); NEW.version = OLD.version + 1; RETURN NEW; END;
$$;

CREATE TABLE audit_logs (
    id bigint NOT NULL,
    store_id uuid,
    actor_id uuid,
    device_id uuid,
    action character varying(80) NOT NULL,
    object_type character varying(64) NOT NULL,
    object_id uuid,
    before_data jsonb,
    after_data jsonb,
    reason text DEFAULT ''::text NOT NULL,
    request_id character varying(64) DEFAULT ''::character varying NOT NULL,
    occurred_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE SEQUENCE audit_logs_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE audit_logs_id_seq OWNED BY audit_logs.id;

CREATE TABLE cash_movements (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    shift_id uuid,
    movement_type character varying(32) NOT NULL,
    direction character varying(8) NOT NULL,
    amount bigint NOT NULL,
    category character varying(80) NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    reference_id uuid,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    fund_source character varying(16) DEFAULT 'cashier'::character varying NOT NULL,
    CONSTRAINT cash_movements_amount_check CHECK ((amount > 0)),
    CONSTRAINT cash_movements_direction_check CHECK (((direction)::text = ANY ((ARRAY['in'::character varying, 'out'::character varying])::text[]))),
    CONSTRAINT cash_movements_fund_source_check CHECK (((fund_source)::text = ANY ((ARRAY['cashier'::character varying, 'owner'::character varying])::text[]))),
    CONSTRAINT cash_movements_movement_type_check CHECK (((movement_type)::text = ANY ((ARRAY['income'::character varying, 'expense'::character varying, 'capital'::character varying, 'owner_draw'::character varying, 'correction'::character varying])::text[])))
);

CREATE TABLE cash_shifts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    device_id uuid NOT NULL,
    opened_by uuid NOT NULL,
    closed_by uuid,
    opening_amount bigint NOT NULL,
    expected_amount bigint,
    actual_amount bigint,
    difference_amount bigint,
    status character varying(16) DEFAULT 'open'::character varying NOT NULL,
    opened_at timestamp with time zone DEFAULT now() NOT NULL,
    closed_at timestamp with time zone,
    CONSTRAINT cash_shifts_opening_amount_check CHECK ((opening_amount >= 0)),
    CONSTRAINT cash_shifts_status_check CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'closed'::character varying])::text[])))
);

CREATE TABLE categories (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    name character varying(120) NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT categories_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying])::text[])))
);

CREATE TABLE customers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    code character varying(32) NOT NULL,
    name character varying(150) NOT NULL,
    phone character varying(32) DEFAULT ''::character varying NOT NULL,
    address text DEFAULT ''::text NOT NULL,
    credit_limit bigint DEFAULT 0 NOT NULL,
    blocked boolean DEFAULT false NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT customers_credit_limit_check CHECK ((credit_limit >= 0)),
    CONSTRAINT customers_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying])::text[])))
);

CREATE TABLE devices (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    code character varying(64) NOT NULL,
    name character varying(120) NOT NULL,
    fingerprint_hash text NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    last_sequence bigint DEFAULT 0 NOT NULL,
    last_sync_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT devices_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'revoked'::character varying, 'pending'::character varying])::text[])))
);

CREATE TABLE employee_code_counters (
    store_id uuid NOT NULL,
    last_value bigint DEFAULT 0 NOT NULL,
    CONSTRAINT employee_code_counters_last_value_check CHECK ((last_value >= 0))
);

CREATE TABLE employee_salary_payments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    employee_id uuid NOT NULL,
    period date NOT NULL,
    base_salary bigint NOT NULL,
    bonus bigint DEFAULT 0 NOT NULL,
    deductions bigint DEFAULT 0 NOT NULL,
    net_salary bigint NOT NULL,
    paid_on date NOT NULL,
    payment_method character varying(16) NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    period_start date NOT NULL,
    period_end date NOT NULL,
    salary_type character varying(16) DEFAULT 'monthly'::character varying NOT NULL,
    unit_rate bigint DEFAULT 0 NOT NULL,
    work_quantity_milli bigint DEFAULT 1000 NOT NULL,
    CONSTRAINT employee_salary_payments_base_salary_check CHECK ((base_salary >= 0)),
    CONSTRAINT employee_salary_payments_bonus_check CHECK ((bonus >= 0)),
    CONSTRAINT employee_salary_payments_check CHECK (((net_salary >= 0) AND (net_salary = ((base_salary + bonus) - deductions)))),
    CONSTRAINT employee_salary_payments_deductions_check CHECK ((deductions >= 0)),
    CONSTRAINT employee_salary_payments_payment_method_check CHECK (((payment_method)::text = ANY ((ARRAY['cash'::character varying, 'transfer'::character varying, 'other'::character varying])::text[]))),
    CONSTRAINT employee_salary_payments_period_check CHECK ((period = (date_trunc('month'::text, (period)::timestamp with time zone))::date)),
    CONSTRAINT employee_salary_payments_period_range_check CHECK ((period_end >= period_start)),
    CONSTRAINT employee_salary_payments_salary_type_check CHECK (((salary_type)::text = ANY ((ARRAY['monthly'::character varying, 'daily'::character varying, 'hourly'::character varying])::text[]))),
    CONSTRAINT employee_salary_payments_unit_rate_check CHECK ((unit_rate >= 0)),
    CONSTRAINT employee_salary_payments_work_quantity_check CHECK ((work_quantity_milli > 0))
);

CREATE TABLE employees (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    user_id uuid,
    employee_code character varying(32) NOT NULL,
    full_name character varying(150) NOT NULL,
    "position" character varying(100) NOT NULL,
    phone character varying(32) DEFAULT ''::character varying NOT NULL,
    hire_date date NOT NULL,
    monthly_salary bigint DEFAULT 0 NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    salary_type character varying(16) DEFAULT 'monthly'::character varying NOT NULL,
    salary_rate bigint DEFAULT 0 NOT NULL,
    CONSTRAINT employees_monthly_salary_check CHECK ((monthly_salary >= 0)),
    CONSTRAINT employees_salary_rate_check CHECK ((salary_rate >= 0)),
    CONSTRAINT employees_salary_type_check CHECK (((salary_type)::text = ANY ((ARRAY['monthly'::character varying, 'daily'::character varying, 'hourly'::character varying])::text[]))),
    CONSTRAINT employees_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying])::text[])))
);

CREATE TABLE idempotency_keys (
    store_id uuid NOT NULL,
    key character varying(128) NOT NULL,
    request_hash character varying(64) NOT NULL,
    status_code integer,
    response bytea,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE payables (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    supplier_id uuid NOT NULL,
    purchase_id uuid,
    original_amount bigint NOT NULL,
    paid_amount bigint DEFAULT 0 NOT NULL,
    balance bigint NOT NULL,
    due_date date,
    status character varying(16) DEFAULT 'open'::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    source character varying(16) DEFAULT 'purchase'::character varying NOT NULL,
    reference_number character varying(128) DEFAULT ''::character varying NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_by uuid,
    CONSTRAINT payables_balance_check CHECK ((balance >= 0)),
    CONSTRAINT payables_original_amount_check CHECK ((original_amount > 0)),
    CONSTRAINT payables_paid_amount_check CHECK ((paid_amount >= 0)),
    CONSTRAINT payables_source_check CHECK (((source)::text = ANY ((ARRAY['purchase'::character varying, 'manual'::character varying])::text[]))),
    CONSTRAINT payables_status_check CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'paid'::character varying, 'cancelled'::character varying])::text[])))
);

CREATE TABLE payments (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    sale_id uuid,
    receivable_id uuid,
    payable_id uuid,
    shift_id uuid,
    method character varying(16) NOT NULL,
    amount bigint NOT NULL,
    tendered_amount bigint DEFAULT 0 NOT NULL,
    change_amount bigint DEFAULT 0 NOT NULL,
    reference character varying(128) DEFAULT ''::character varying NOT NULL,
    direction character varying(8) NOT NULL,
    received_by uuid,
    paid_at timestamp with time zone DEFAULT now() NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    purchase_id uuid,
    fund_source character varying(16) DEFAULT 'cashier'::character varying NOT NULL,
    supplier_receivable_id uuid,
    CONSTRAINT payments_amount_check CHECK ((amount > 0)),
    CONSTRAINT payments_change_amount_check CHECK ((change_amount >= 0)),
    CONSTRAINT payments_direction_check CHECK (((direction)::text = ANY ((ARRAY['in'::character varying, 'out'::character varying])::text[]))),
    CONSTRAINT payments_method_check CHECK (((method)::text = ANY ((ARRAY['cash'::character varying, 'transfer'::character varying, 'qris'::character varying, 'debt'::character varying, 'other'::character varying])::text[]))),
    CONSTRAINT payments_tendered_amount_check CHECK ((tendered_amount >= 0))
);

CREATE TABLE price_rules (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    product_unit_id uuid NOT NULL,
    minimum_quantity_milli bigint NOT NULL,
    price bigint NOT NULL,
    effective_from timestamp with time zone DEFAULT now() NOT NULL,
    effective_until timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT price_rules_check CHECK (((effective_until IS NULL) OR (effective_until > effective_from))),
    CONSTRAINT price_rules_minimum_quantity_milli_check CHECK ((minimum_quantity_milli > 0)),
    CONSTRAINT price_rules_price_check CHECK ((price >= 0))
);

CREATE TABLE product_costs (
    product_id uuid NOT NULL,
    last_cost_per_base_milli bigint DEFAULT 0 NOT NULL,
    average_cost_per_base_milli bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE product_recipe_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    recipe_product_id uuid NOT NULL,
    ingredient_product_id uuid NOT NULL,
    quantity_milli bigint NOT NULL,
    CONSTRAINT product_recipe_items_check CHECK ((recipe_product_id <> ingredient_product_id)),
    CONSTRAINT product_recipe_items_quantity_milli_check CHECK ((quantity_milli > 0))
);

CREATE TABLE product_recipes (
    product_id uuid NOT NULL,
    yield_quantity_milli bigint DEFAULT 1000 NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT product_recipes_yield_quantity_milli_check CHECK ((yield_quantity_milli > 0))
);

CREATE TABLE product_units (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    product_id uuid NOT NULL,
    unit_id uuid NOT NULL,
    conversion_factor_milli bigint NOT NULL,
    sale_price bigint NOT NULL,
    purchase_price bigint DEFAULT 0 NOT NULL,
    is_default_sale boolean DEFAULT false NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    sale_price_general bigint DEFAULT 0 NOT NULL,
    sale_price_reseller bigint DEFAULT 0 NOT NULL,
    sale_price_agent bigint DEFAULT 0 NOT NULL,
    store_id uuid NOT NULL,
    barcode character varying(128),
    CONSTRAINT product_units_conversion_factor_milli_check CHECK ((conversion_factor_milli > 0)),
    CONSTRAINT product_units_purchase_price_check CHECK ((purchase_price >= 0)),
    CONSTRAINT product_units_sale_price_agent_check CHECK ((sale_price_agent >= 0)),
    CONSTRAINT product_units_sale_price_check CHECK ((sale_price >= 0)),
    CONSTRAINT product_units_sale_price_general_check CHECK ((sale_price_general >= 0)),
    CONSTRAINT product_units_sale_price_reseller_check CHECK ((sale_price_reseller >= 0))
);

CREATE TABLE products (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    category_id uuid,
    primary_supplier_id uuid,
    base_unit_id uuid NOT NULL,
    sku character varying(64) NOT NULL,
    barcode character varying(128),
    name character varying(180) NOT NULL,
    brand character varying(100) DEFAULT ''::character varying NOT NULL,
    minimum_stock_milli bigint DEFAULT 0 NOT NULL,
    track_batch boolean DEFAULT false NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    -- Nama objek foto di storage; kosong berarti tanpa foto.
    image_key character varying(255) DEFAULT ''::character varying NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    product_kind character varying(24) DEFAULT 'stock'::character varying NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT products_minimum_stock_milli_check CHECK ((minimum_stock_milli >= 0)),
    CONSTRAINT products_product_kind_check CHECK (((product_kind)::text = ANY ((ARRAY['stock'::character varying, 'ingredient'::character varying, 'menu'::character varying, 'medicine'::character varying, 'material'::character varying, 'service'::character varying])::text[]))),
    CONSTRAINT products_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying])::text[])))
);

CREATE TABLE purchase_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    purchase_id uuid NOT NULL,
    product_id uuid NOT NULL,
    product_unit_id uuid NOT NULL,
    quantity_milli bigint NOT NULL,
    base_quantity_milli bigint NOT NULL,
    unit_cost bigint NOT NULL,
    discount bigint DEFAULT 0 NOT NULL,
    line_total bigint NOT NULL,
    batch_number character varying(128) DEFAULT ''::character varying NOT NULL,
    expires_on date,
    received_quantity_milli bigint DEFAULT 0 NOT NULL,
    CONSTRAINT purchase_items_base_quantity_milli_check CHECK ((base_quantity_milli > 0)),
    CONSTRAINT purchase_items_discount_check CHECK ((discount >= 0)),
    CONSTRAINT purchase_items_line_total_check CHECK ((line_total >= 0)),
    CONSTRAINT purchase_items_quantity_milli_check CHECK ((quantity_milli > 0)),
    CONSTRAINT purchase_items_received_quantity_check CHECK (((received_quantity_milli >= 0) AND (received_quantity_milli <= quantity_milli))),
    CONSTRAINT purchase_items_unit_cost_check CHECK ((unit_cost >= 0))
);

CREATE TABLE purchase_receipt_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    receipt_id uuid NOT NULL,
    purchase_item_id uuid NOT NULL,
    product_id uuid NOT NULL,
    quantity_milli bigint NOT NULL,
    base_quantity_milli bigint NOT NULL,
    cost_total bigint DEFAULT 0 NOT NULL,
    CONSTRAINT purchase_receipt_items_base_quantity_milli_check CHECK ((base_quantity_milli > 0)),
    CONSTRAINT purchase_receipt_items_cost_total_check CHECK ((cost_total >= 0)),
    CONSTRAINT purchase_receipt_items_quantity_milli_check CHECK ((quantity_milli > 0))
);

CREATE TABLE purchase_receipts (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    purchase_id uuid NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    received_by uuid NOT NULL,
    received_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE purchases (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    supplier_id uuid NOT NULL,
    number character varying(64) NOT NULL,
    invoice_number character varying(128) DEFAULT ''::character varying NOT NULL,
    subtotal bigint NOT NULL,
    discount bigint DEFAULT 0 NOT NULL,
    additional_cost bigint DEFAULT 0 NOT NULL,
    total bigint NOT NULL,
    paid_amount bigint DEFAULT 0 NOT NULL,
    status character varying(32) DEFAULT 'draft'::character varying NOT NULL,
    purchased_at timestamp with time zone NOT NULL,
    received_at timestamp with time zone,
    due_date date,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT purchases_additional_cost_check CHECK ((additional_cost >= 0)),
    CONSTRAINT purchases_discount_check CHECK ((discount >= 0)),
    CONSTRAINT purchases_paid_amount_check CHECK ((paid_amount >= 0)),
    CONSTRAINT purchases_status_check CHECK (((status)::text = ANY ((ARRAY['draft'::character varying, 'partially_received'::character varying, 'received'::character varying, 'cancelled'::character varying, 'returned'::character varying])::text[]))),
    CONSTRAINT purchases_subtotal_check CHECK ((subtotal >= 0)),
    CONSTRAINT purchases_total_check CHECK ((total >= 0))
);

CREATE TABLE receivables (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    customer_id uuid NOT NULL,
    sale_id uuid NOT NULL,
    original_amount bigint NOT NULL,
    paid_amount bigint DEFAULT 0 NOT NULL,
    balance bigint NOT NULL,
    due_date date,
    status character varying(16) DEFAULT 'open'::character varying NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT receivables_balance_check CHECK ((balance >= 0)),
    CONSTRAINT receivables_original_amount_check CHECK ((original_amount > 0)),
    CONSTRAINT receivables_paid_amount_check CHECK ((paid_amount >= 0)),
    CONSTRAINT receivables_status_check CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'paid'::character varying, 'cancelled'::character varying])::text[])))
);

CREATE TABLE refresh_tokens (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    user_id uuid NOT NULL,
    device_id uuid,
    token_hash character(64) NOT NULL,
    -- Terisi hanya bila dicabut karena dirotasi.
    rotated_at timestamp with time zone,
    expires_at timestamp with time zone NOT NULL,
    revoked_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE return_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    return_id uuid NOT NULL,
    source_item_id uuid NOT NULL,
    product_id uuid NOT NULL,
    quantity_milli bigint NOT NULL,
    base_quantity_milli bigint NOT NULL,
    amount bigint NOT NULL,
    CONSTRAINT return_items_amount_check CHECK ((amount >= 0)),
    CONSTRAINT return_items_base_quantity_milli_check CHECK ((base_quantity_milli > 0)),
    CONSTRAINT return_items_quantity_milli_check CHECK ((quantity_milli > 0))
);

CREATE TABLE return_transactions (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    return_type character varying(16) NOT NULL,
    source_id uuid NOT NULL,
    total bigint NOT NULL,
    reason text NOT NULL,
    created_by uuid NOT NULL,
    approved_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT return_transactions_return_type_check CHECK (((return_type)::text = ANY ((ARRAY['sale'::character varying, 'purchase'::character varying])::text[]))),
    CONSTRAINT return_transactions_total_check CHECK ((total >= 0))
);

CREATE TABLE roles (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    code character varying(32) NOT NULL,
    name character varying(80) NOT NULL,
    permissions jsonb DEFAULT '[]'::jsonb NOT NULL
);

CREATE TABLE sale_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    sale_id uuid NOT NULL,
    product_id uuid NOT NULL,
    product_unit_id uuid NOT NULL,
    product_name character varying(180) NOT NULL,
    unit_name character varying(80) NOT NULL,
    quantity_milli bigint NOT NULL,
    base_quantity_milli bigint NOT NULL,
    unit_price bigint NOT NULL,
    discount bigint DEFAULT 0 NOT NULL,
    line_total bigint NOT NULL,
    cost_total bigint DEFAULT 0 NOT NULL,
    CONSTRAINT sale_items_base_quantity_milli_check CHECK ((base_quantity_milli > 0)),
    CONSTRAINT sale_items_cost_total_check CHECK ((cost_total >= 0)),
    CONSTRAINT sale_items_discount_check CHECK ((discount >= 0)),
    CONSTRAINT sale_items_line_total_check CHECK ((line_total >= 0)),
    CONSTRAINT sale_items_quantity_milli_check CHECK ((quantity_milli > 0)),
    CONSTRAINT sale_items_unit_price_check CHECK ((unit_price >= 0))
);

CREATE TABLE sales (
    id uuid NOT NULL,
    store_id uuid NOT NULL,
    device_id uuid NOT NULL,
    shift_id uuid,
    cashier_id uuid NOT NULL,
    customer_id uuid,
    number character varying(64) NOT NULL,
    device_sequence bigint NOT NULL,
    subtotal bigint NOT NULL,
    item_discount bigint DEFAULT 0 NOT NULL,
    transaction_discount bigint DEFAULT 0 NOT NULL,
    rounding bigint DEFAULT 0 NOT NULL,
    total bigint NOT NULL,
    cost_total bigint DEFAULT 0 NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    status character varying(16) DEFAULT 'completed'::character varying NOT NULL,
    business_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    synced_at timestamp with time zone DEFAULT now() NOT NULL,
    request_hash character varying(64) DEFAULT ''::character varying NOT NULL,
    CONSTRAINT sales_cost_total_check CHECK ((cost_total >= 0)),
    CONSTRAINT sales_item_discount_check CHECK ((item_discount >= 0)),
    CONSTRAINT sales_status_check CHECK (((status)::text = ANY ((ARRAY['held'::character varying, 'completed'::character varying, 'voided'::character varying, 'returned'::character varying])::text[]))),
    CONSTRAINT sales_subtotal_check CHECK ((subtotal >= 0)),
    CONSTRAINT sales_total_check CHECK ((total >= 0)),
    CONSTRAINT sales_transaction_discount_check CHECK ((transaction_discount >= 0))
);

CREATE TABLE stock_batches (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    product_id uuid NOT NULL,
    batch_number character varying(128) NOT NULL,
    expires_on date,
    quantity_milli bigint DEFAULT 0 NOT NULL
);

CREATE TABLE stock_movements (
    id uuid NOT NULL,
    store_id uuid NOT NULL,
    product_id uuid NOT NULL,
    product_unit_id uuid,
    unit_quantity_milli bigint,
    batch_id uuid,
    device_id uuid,
    movement_type character varying(32) NOT NULL,
    quantity_milli bigint NOT NULL,
    balance_after_milli bigint NOT NULL,
    reference_type character varying(32) NOT NULL,
    reference_id uuid,
    reason text DEFAULT ''::text NOT NULL,
    occurred_at timestamp with time zone NOT NULL,
    created_by uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    seq bigint NOT NULL,
    -- HPP saat mutasi terjadi agar laporan periode lampau tidak berubah.
    cost_per_base_milli bigint,
    CONSTRAINT stock_movements_movement_type_check CHECK (((movement_type)::text = ANY ((ARRAY['opening'::character varying, 'sale'::character varying, 'sale_return'::character varying, 'purchase'::character varying, 'purchase_return'::character varying, 'adjustment'::character varying, 'damage'::character varying, 'loss'::character varying, 'personal_use'::character varying, 'opname'::character varying])::text[]))),
    CONSTRAINT stock_movements_quantity_milli_check CHECK ((quantity_milli <> 0)),
    CONSTRAINT stock_movements_unit_quantity_milli_check CHECK (((unit_quantity_milli IS NULL) OR (unit_quantity_milli <> 0)))
);

CREATE SEQUENCE stock_movements_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;

ALTER SEQUENCE stock_movements_seq OWNED BY stock_movements.seq;

CREATE TABLE stock_opname_items (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    opname_id uuid NOT NULL,
    product_id uuid NOT NULL,
    system_quantity_milli bigint NOT NULL,
    physical_quantity_milli bigint NOT NULL,
    difference_milli bigint NOT NULL,
    counted_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE stock_opnames (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    status character varying(16) DEFAULT 'draft'::character varying NOT NULL,
    notes text DEFAULT ''::text NOT NULL,
    created_by uuid NOT NULL,
    confirmed_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    confirmed_at timestamp with time zone,
    CONSTRAINT stock_opnames_status_check CHECK (((status)::text = ANY ((ARRAY['draft'::character varying, 'confirmed'::character varying, 'cancelled'::character varying])::text[])))
);

CREATE TABLE stores (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    name character varying(150) NOT NULL,
    address text DEFAULT ''::text NOT NULL,
    phone character varying(32) DEFAULT ''::character varying NOT NULL,
    timezone character varying(64) DEFAULT 'Asia/Jakarta'::character varying NOT NULL,
    receipt_footer text DEFAULT 'Terima kasih'::text NOT NULL,
    allow_negative_stock boolean DEFAULT false NOT NULL,
    require_debt_approval boolean DEFAULT true NOT NULL,
    discount_approval_threshold_bps integer DEFAULT 1000 NOT NULL,
    debt_approval_threshold bigint DEFAULT 0 NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    logo_key character varying(255) DEFAULT ''::character varying NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    business_type character varying(32) DEFAULT 'grocery'::character varying NOT NULL,
    CONSTRAINT stores_business_type_check CHECK (((business_type)::text = ANY ((ARRAY['grocery'::character varying, 'cafe_restaurant'::character varying, 'pharmacy'::character varying, 'building_materials'::character varying, 'furniture'::character varying, 'workshop_spareparts'::character varying])::text[]))),
    CONSTRAINT stores_debt_approval_threshold_check CHECK ((debt_approval_threshold >= 0)),
    CONSTRAINT stores_discount_approval_threshold_bps_check CHECK (((discount_approval_threshold_bps >= 0) AND (discount_approval_threshold_bps <= 10000)))
);

CREATE TABLE supplier_receivables (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    supplier_id uuid NOT NULL,
    original_amount bigint NOT NULL,
    paid_amount bigint DEFAULT 0 NOT NULL,
    balance bigint NOT NULL,
    due_date date,
    status character varying(16) DEFAULT 'open'::character varying NOT NULL,
    reference_number character varying(128) DEFAULT ''::character varying NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    created_by uuid,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT supplier_receivables_balance_check CHECK ((balance >= 0)),
    CONSTRAINT supplier_receivables_original_amount_check CHECK ((original_amount > 0)),
    CONSTRAINT supplier_receivables_paid_amount_check CHECK ((paid_amount >= 0)),
    CONSTRAINT supplier_receivables_status_check CHECK (((status)::text = ANY ((ARRAY['open'::character varying, 'paid'::character varying, 'cancelled'::character varying])::text[])))
);

CREATE TABLE suppliers (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    code character varying(32) NOT NULL,
    name character varying(150) NOT NULL,
    phone character varying(32) DEFAULT ''::character varying NOT NULL,
    address text DEFAULT ''::text NOT NULL,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT suppliers_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying])::text[])))
);

CREATE TABLE sync_operations (
    id uuid NOT NULL,
    store_id uuid NOT NULL,
    device_id uuid NOT NULL,
    device_sequence bigint NOT NULL,
    operation character varying(64) NOT NULL,
    entity_id uuid,
    payload jsonb NOT NULL,
    payload_hash character(64) NOT NULL,
    result jsonb,
    status character varying(16) NOT NULL,
    error_code character varying(64),
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    processed_at timestamp with time zone,
    CONSTRAINT sync_operations_status_check CHECK (((status)::text = ANY ((ARRAY['processing'::character varying, 'succeeded'::character varying, 'failed'::character varying, 'conflict'::character varying])::text[])))
);

CREATE TABLE sync_tombstones (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    entity character varying(32) NOT NULL,
    entity_id uuid NOT NULL,
    deleted_at timestamp with time zone DEFAULT now() NOT NULL
);

CREATE TABLE units (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    code character varying(24) NOT NULL,
    name character varying(80) NOT NULL,
    allows_fraction boolean DEFAULT false NOT NULL
);

CREATE TABLE users (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    store_id uuid NOT NULL,
    role_id uuid NOT NULL,
    username character varying(80) NOT NULL,
    full_name character varying(150) NOT NULL,
    password_hash text NOT NULL,
    pin_hash text,
    status character varying(16) DEFAULT 'active'::character varying NOT NULL,
    failed_login_count integer DEFAULT 0 NOT NULL,
    locked_until timestamp with time zone,
    last_login_at timestamp with time zone,
    -- Dinaikkan saat kata sandi direset: token lama ditolak.
    session_version integer DEFAULT 0 NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT users_status_check CHECK (((status)::text = ANY ((ARRAY['active'::character varying, 'inactive'::character varying, 'locked'::character varying])::text[])))
);

ALTER TABLE ONLY audit_logs ALTER COLUMN id SET DEFAULT nextval('audit_logs_id_seq'::regclass);

ALTER TABLE ONLY stock_movements ALTER COLUMN seq SET DEFAULT nextval('stock_movements_seq'::regclass);

ALTER TABLE ONLY audit_logs
    ADD CONSTRAINT audit_logs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY cash_movements
    ADD CONSTRAINT cash_movements_pkey PRIMARY KEY (id);

ALTER TABLE ONLY cash_shifts
    ADD CONSTRAINT cash_shifts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY categories
    ADD CONSTRAINT categories_pkey PRIMARY KEY (id);

ALTER TABLE ONLY categories
    ADD CONSTRAINT categories_store_id_name_key UNIQUE (store_id, name);

ALTER TABLE ONLY customers
    ADD CONSTRAINT customers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY customers
    ADD CONSTRAINT customers_store_id_code_key UNIQUE (store_id, code);

ALTER TABLE ONLY devices
    ADD CONSTRAINT devices_pkey PRIMARY KEY (id);

ALTER TABLE ONLY devices
    ADD CONSTRAINT devices_store_id_code_key UNIQUE (store_id, code);

ALTER TABLE ONLY employee_code_counters
    ADD CONSTRAINT employee_code_counters_pkey PRIMARY KEY (store_id);

ALTER TABLE ONLY employee_salary_payments
    ADD CONSTRAINT employee_salary_payments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY employees
    ADD CONSTRAINT employees_pkey PRIMARY KEY (id);

ALTER TABLE ONLY employees
    ADD CONSTRAINT employees_store_id_employee_code_key UNIQUE (store_id, employee_code);

ALTER TABLE ONLY employees
    ADD CONSTRAINT employees_store_id_user_id_key UNIQUE (store_id, user_id);

ALTER TABLE ONLY idempotency_keys
    ADD CONSTRAINT idempotency_keys_pkey PRIMARY KEY (store_id, key);

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_pkey PRIMARY KEY (id);

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_purchase_id_key UNIQUE (purchase_id);

ALTER TABLE payments
    ADD CONSTRAINT payments_fund_source_check CHECK (((fund_source)::text = ANY ((ARRAY['cashier'::character varying, 'owner'::character varying])::text[])));

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_pkey PRIMARY KEY (id);

ALTER TABLE ONLY price_rules
    ADD CONSTRAINT price_rules_pkey PRIMARY KEY (id);

ALTER TABLE product_costs
    ADD CONSTRAINT product_costs_nonnegative_check CHECK (((last_cost_per_base_milli >= 0) AND (average_cost_per_base_milli >= 0)));

ALTER TABLE ONLY product_costs
    ADD CONSTRAINT product_costs_pkey PRIMARY KEY (product_id);

ALTER TABLE ONLY product_recipe_items
    ADD CONSTRAINT product_recipe_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY product_recipe_items
    ADD CONSTRAINT product_recipe_items_recipe_product_id_ingredient_product_i_key UNIQUE (recipe_product_id, ingredient_product_id);

ALTER TABLE ONLY product_recipes
    ADD CONSTRAINT product_recipes_pkey PRIMARY KEY (product_id);

ALTER TABLE ONLY product_units
    ADD CONSTRAINT product_units_pkey PRIMARY KEY (id);

ALTER TABLE ONLY product_units
    ADD CONSTRAINT product_units_product_id_unit_id_key UNIQUE (product_id, unit_id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_pkey PRIMARY KEY (id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_store_id_barcode_key UNIQUE (store_id, barcode);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_store_id_sku_key UNIQUE (store_id, sku);

ALTER TABLE ONLY purchase_items
    ADD CONSTRAINT purchase_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY purchase_receipt_items
    ADD CONSTRAINT purchase_receipt_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY purchase_receipts
    ADD CONSTRAINT purchase_receipts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY purchases
    ADD CONSTRAINT purchases_pkey PRIMARY KEY (id);

ALTER TABLE ONLY purchases
    ADD CONSTRAINT purchases_store_id_number_key UNIQUE (store_id, number);

ALTER TABLE ONLY receivables
    ADD CONSTRAINT receivables_pkey PRIMARY KEY (id);

ALTER TABLE ONLY receivables
    ADD CONSTRAINT receivables_sale_id_key UNIQUE (sale_id);

ALTER TABLE ONLY refresh_tokens
    ADD CONSTRAINT refresh_tokens_pkey PRIMARY KEY (id);

ALTER TABLE ONLY refresh_tokens
    ADD CONSTRAINT refresh_tokens_token_hash_key UNIQUE (token_hash);

ALTER TABLE ONLY return_items
    ADD CONSTRAINT return_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY return_transactions
    ADD CONSTRAINT return_transactions_pkey PRIMARY KEY (id);

ALTER TABLE ONLY roles
    ADD CONSTRAINT roles_pkey PRIMARY KEY (id);

ALTER TABLE ONLY roles
    ADD CONSTRAINT roles_store_id_code_key UNIQUE (store_id, code);

ALTER TABLE ONLY sale_items
    ADD CONSTRAINT sale_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_device_id_device_sequence_key UNIQUE (device_id, device_sequence);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_store_id_number_key UNIQUE (store_id, number);

ALTER TABLE ONLY stock_batches
    ADD CONSTRAINT stock_batches_pkey PRIMARY KEY (id);

ALTER TABLE stock_batches
    ADD CONSTRAINT stock_batches_quantity_check CHECK ((quantity_milli >= 0));

ALTER TABLE ONLY stock_batches
    ADD CONSTRAINT stock_batches_store_id_product_id_batch_number_key UNIQUE (store_id, product_id, batch_number);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_pkey PRIMARY KEY (id);

ALTER TABLE ONLY stock_opname_items
    ADD CONSTRAINT stock_opname_items_opname_id_product_id_key UNIQUE (opname_id, product_id);

ALTER TABLE stock_opname_items
    ADD CONSTRAINT stock_opname_items_physical_check CHECK ((physical_quantity_milli >= 0));

ALTER TABLE ONLY stock_opname_items
    ADD CONSTRAINT stock_opname_items_pkey PRIMARY KEY (id);

ALTER TABLE ONLY stock_opnames
    ADD CONSTRAINT stock_opnames_pkey PRIMARY KEY (id);

ALTER TABLE ONLY stores
    ADD CONSTRAINT stores_pkey PRIMARY KEY (id);

ALTER TABLE ONLY supplier_receivables
    ADD CONSTRAINT supplier_receivables_pkey PRIMARY KEY (id);

ALTER TABLE ONLY suppliers
    ADD CONSTRAINT suppliers_pkey PRIMARY KEY (id);

ALTER TABLE ONLY suppliers
    ADD CONSTRAINT suppliers_store_id_code_key UNIQUE (store_id, code);

ALTER TABLE ONLY sync_operations
    ADD CONSTRAINT sync_operations_device_id_device_sequence_key UNIQUE (device_id, device_sequence);

ALTER TABLE ONLY sync_operations
    ADD CONSTRAINT sync_operations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY sync_tombstones
    ADD CONSTRAINT sync_tombstones_pkey PRIMARY KEY (id);

ALTER TABLE ONLY units
    ADD CONSTRAINT units_pkey PRIMARY KEY (id);

ALTER TABLE ONLY units
    ADD CONSTRAINT units_store_id_code_key UNIQUE (store_id, code);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_store_id_username_key UNIQUE (store_id, username);

CREATE INDEX audit_logs_lookup_idx ON audit_logs USING btree (store_id, object_type, object_id, occurred_at);

CREATE INDEX audit_logs_store_time_desc_idx ON audit_logs USING btree (store_id, occurred_at DESC, id DESC);

CREATE INDEX cash_movements_shift_source_time_idx ON cash_movements USING btree (store_id, shift_id, fund_source, created_at DESC, id) WHERE (shift_id IS NOT NULL);

CREATE INDEX customers_code_trgm_idx ON customers USING gin (code gin_trgm_ops);

CREATE INDEX customers_name_trgm_idx ON customers USING gin (name gin_trgm_ops);

CREATE INDEX customers_phone_trgm_idx ON customers USING gin (phone gin_trgm_ops);

CREATE INDEX customers_store_status_name_idx ON customers USING btree (store_id, status, name, id);

CREATE INDEX customers_store_updated_idx ON customers USING btree (store_id, updated_at, id);

CREATE INDEX devices_store_status_idx ON devices USING btree (store_id, status, name, id);

CREATE UNIQUE INDEX employee_salary_monthly_unique ON employee_salary_payments USING btree (employee_id, period) WHERE ((salary_type)::text = 'monthly'::text);

CREATE INDEX employee_salary_store_period_idx ON employee_salary_payments USING btree (store_id, period DESC);

CREATE UNIQUE INDEX employee_salary_work_range_unique ON employee_salary_payments USING btree (employee_id, salary_type, period_start, period_end) WHERE ((salary_type)::text = ANY ((ARRAY['daily'::character varying, 'hourly'::character varying])::text[]));

CREATE INDEX employees_code_trgm_idx ON employees USING gin (employee_code gin_trgm_ops);

CREATE INDEX employees_name_trgm_idx ON employees USING gin (full_name gin_trgm_ops);

CREATE INDEX employees_position_trgm_idx ON employees USING gin ("position" gin_trgm_ops);

CREATE INDEX employees_store_status_idx ON employees USING btree (store_id, status, full_name);

CREATE UNIQUE INDEX one_open_shift_per_device ON cash_shifts USING btree (device_id) WHERE ((status)::text = 'open'::text);

CREATE INDEX payables_store_status_due_idx ON payables USING btree (store_id, status, due_date, id);

CREATE INDEX payables_supplier_status_due_idx ON payables USING btree (store_id, supplier_id, status, due_date, id);

CREATE INDEX payments_payable_idx ON payments USING btree (payable_id) WHERE (payable_id IS NOT NULL);

CREATE INDEX payments_purchase_idx ON payments USING btree (purchase_id) WHERE (purchase_id IS NOT NULL);

CREATE INDEX payments_receivable_idx ON payments USING btree (receivable_id) WHERE (receivable_id IS NOT NULL);

CREATE INDEX payments_sale_idx ON payments USING btree (sale_id, paid_at, id) WHERE (sale_id IS NOT NULL);

CREATE INDEX payments_shift_idx ON payments USING btree (shift_id) WHERE (shift_id IS NOT NULL);

CREATE INDEX payments_store_shift_time_idx ON payments USING btree (store_id, shift_id, paid_at DESC, id) WHERE (shift_id IS NOT NULL);

CREATE INDEX payments_supplier_receivable_idx ON payments USING btree (supplier_receivable_id, paid_at, id) WHERE (supplier_receivable_id IS NOT NULL);

CREATE INDEX price_rules_unit_idx ON price_rules USING btree (product_unit_id);

CREATE INDEX product_recipe_items_ingredient_idx ON product_recipe_items USING btree (ingredient_product_id);

CREATE INDEX product_units_product_conversion_idx ON product_units USING btree (product_id, conversion_factor_milli, id);

CREATE UNIQUE INDEX product_units_store_barcode_unique ON product_units USING btree (store_id, barcode) WHERE ((barcode IS NOT NULL) AND ((barcode)::text <> ''::text));

CREATE INDEX product_units_store_updated_idx ON product_units USING btree (store_id, updated_at, id);

CREATE INDEX products_barcode_trgm_idx ON products USING gin (barcode gin_trgm_ops) WHERE ((barcode IS NOT NULL) AND ((barcode)::text <> ''::text));

CREATE INDEX products_name_trgm_idx ON products USING gin (name gin_trgm_ops);

CREATE INDEX products_sku_trgm_idx ON products USING gin (sku gin_trgm_ops);

CREATE INDEX products_store_status_name_idx ON products USING btree (store_id, status, name, id);

CREATE INDEX products_store_updated_idx ON products USING btree (store_id, updated_at, id);

CREATE INDEX purchase_items_purchase_idx ON purchase_items USING btree (purchase_id);

CREATE INDEX purchase_receipt_items_purchase_item_idx ON purchase_receipt_items USING btree (purchase_item_id);

CREATE INDEX purchase_receipt_items_receipt_idx ON purchase_receipt_items USING btree (receipt_id);

CREATE INDEX purchase_receipts_purchase_time_idx ON purchase_receipts USING btree (purchase_id, received_at DESC);

CREATE INDEX purchase_receipts_store_purchase_idx ON purchase_receipts USING btree (store_id, purchase_id);

CREATE INDEX purchases_store_status_time_idx ON purchases USING btree (store_id, status, purchased_at DESC, id DESC);

CREATE INDEX purchases_store_time_idx ON purchases USING btree (store_id, purchased_at DESC, id DESC);

CREATE INDEX receivables_customer_status_idx ON receivables USING btree (store_id, customer_id, status, id);

CREATE INDEX receivables_store_status_due_idx ON receivables USING btree (store_id, status, due_date, id);

CREATE INDEX refresh_tokens_device_idx ON refresh_tokens USING btree (device_id);

CREATE INDEX refresh_tokens_user_idx ON refresh_tokens USING btree (user_id);

CREATE INDEX return_items_return_idx ON return_items USING btree (return_id);

CREATE INDEX return_items_source_item_idx ON return_items USING btree (source_item_id);

CREATE INDEX return_transactions_source_idx ON return_transactions USING btree (source_id);

CREATE INDEX sale_items_product_idx ON sale_items USING btree (product_id);

CREATE INDEX sale_items_sale_idx ON sale_items USING btree (sale_id);

CREATE INDEX sales_customer_time_idx ON sales USING btree (store_id, customer_id, business_at DESC) WHERE (customer_id IS NOT NULL);

CREATE INDEX sales_number_trgm_idx ON sales USING gin (number gin_trgm_ops);

CREATE INDEX sales_store_business_time_idx ON sales USING btree (store_id, business_at DESC, id DESC);

CREATE UNIQUE INDEX stock_movements_product_seq_idx ON stock_movements USING btree (product_id, seq DESC);

CREATE INDEX stock_movements_product_time_idx ON stock_movements USING btree (store_id, product_id, occurred_at, created_at);

CREATE INDEX stock_movements_reference_idx ON stock_movements USING btree (reference_id) WHERE (reference_id IS NOT NULL);

CREATE INDEX stock_movements_store_product_time_desc_idx ON stock_movements USING btree (store_id, product_id, occurred_at DESC, id DESC);

CREATE INDEX stock_movements_store_time_idx ON stock_movements USING btree (store_id, occurred_at DESC, id DESC);

CREATE INDEX supplier_receivables_store_status_due_idx ON supplier_receivables USING btree (store_id, status, due_date, id);

CREATE INDEX supplier_receivables_supplier_status_idx ON supplier_receivables USING btree (store_id, supplier_id, status, id);

CREATE INDEX suppliers_code_trgm_idx ON suppliers USING gin (code gin_trgm_ops);

CREATE INDEX suppliers_name_trgm_idx ON suppliers USING gin (name gin_trgm_ops);

CREATE INDEX suppliers_store_status_name_idx ON suppliers USING btree (store_id, status, name, id);

CREATE INDEX sync_operations_store_created_idx ON sync_operations USING btree (store_id, created_at DESC, id);

CREATE INDEX sync_tombstones_store_time_idx ON sync_tombstones USING btree (store_id, deleted_at, id);

CREATE INDEX users_name_trgm_idx ON users USING gin (full_name gin_trgm_ops);

CREATE INDEX users_store_status_name_idx ON users USING btree (store_id, status, full_name, id);

CREATE UNIQUE INDEX users_username_global_ci_unique ON users USING btree (lower((username)::text));

CREATE INDEX users_username_trgm_idx ON users USING gin (username gin_trgm_ops);

CREATE TRIGGER categories_tombstone AFTER DELETE ON categories FOR EACH ROW EXECUTE FUNCTION record_sync_tombstone();

CREATE TRIGGER categories_touch BEFORE UPDATE ON categories FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER customers_tombstone AFTER DELETE ON customers FOR EACH ROW EXECUTE FUNCTION record_sync_tombstone();

CREATE TRIGGER customers_touch BEFORE UPDATE ON customers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER employees_touch BEFORE UPDATE ON employees FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER product_recipes_touch BEFORE UPDATE ON product_recipes FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER product_units_tombstone AFTER DELETE ON product_units FOR EACH ROW EXECUTE FUNCTION record_sync_tombstone();

CREATE TRIGGER product_units_touch BEFORE UPDATE ON product_units FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER products_tombstone AFTER DELETE ON products FOR EACH ROW EXECUTE FUNCTION record_sync_tombstone();

CREATE TRIGGER products_touch BEFORE UPDATE ON products FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER stores_touch BEFORE UPDATE ON stores FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER suppliers_touch BEFORE UPDATE ON suppliers FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

CREATE TRIGGER trg_employee_user_same_store BEFORE INSERT OR UPDATE OF user_id, store_id ON employees FOR EACH ROW EXECUTE FUNCTION enforce_employee_user_same_store();

CREATE TRIGGER trg_prevent_linked_employee_owner_role BEFORE UPDATE OF role_id ON users FOR EACH ROW EXECUTE FUNCTION prevent_linked_employee_owner_role();

CREATE TRIGGER trg_product_units_barcode_cross_check BEFORE INSERT OR UPDATE OF barcode, product_id ON product_units FOR EACH ROW EXECUTE FUNCTION prevent_cross_product_barcode_collision();

CREATE TRIGGER trg_products_barcode_cross_check BEFORE INSERT OR UPDATE OF barcode, store_id ON products FOR EACH ROW EXECUTE FUNCTION prevent_cross_product_barcode_collision();

CREATE TRIGGER units_tombstone AFTER DELETE ON units FOR EACH ROW EXECUTE FUNCTION record_sync_tombstone();

-- Kolom jejak login tidak menaikkan version agar edit admin tidak bentrok.
CREATE TRIGGER users_touch BEFORE UPDATE ON users FOR EACH ROW
    WHEN ((OLD.role_id, OLD.username, OLD.full_name, OLD.password_hash, OLD.pin_hash, OLD.status) IS DISTINCT FROM
          (NEW.role_id, NEW.username, NEW.full_name, NEW.password_hash, NEW.pin_hash, NEW.status))
    EXECUTE FUNCTION touch_updated_at();

ALTER TABLE ONLY audit_logs
    ADD CONSTRAINT audit_logs_actor_id_fkey FOREIGN KEY (actor_id) REFERENCES users(id);

ALTER TABLE ONLY audit_logs
    ADD CONSTRAINT audit_logs_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY audit_logs
    ADD CONSTRAINT audit_logs_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY cash_movements
    ADD CONSTRAINT cash_movements_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY cash_movements
    ADD CONSTRAINT cash_movements_shift_id_fkey FOREIGN KEY (shift_id) REFERENCES cash_shifts(id);

ALTER TABLE ONLY cash_movements
    ADD CONSTRAINT cash_movements_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY cash_shifts
    ADD CONSTRAINT cash_shifts_closed_by_fkey FOREIGN KEY (closed_by) REFERENCES users(id);

ALTER TABLE ONLY cash_shifts
    ADD CONSTRAINT cash_shifts_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY cash_shifts
    ADD CONSTRAINT cash_shifts_opened_by_fkey FOREIGN KEY (opened_by) REFERENCES users(id);

ALTER TABLE ONLY cash_shifts
    ADD CONSTRAINT cash_shifts_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY categories
    ADD CONSTRAINT categories_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY customers
    ADD CONSTRAINT customers_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY devices
    ADD CONSTRAINT devices_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY employee_code_counters
    ADD CONSTRAINT employee_code_counters_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id) ON DELETE CASCADE;

ALTER TABLE ONLY employee_salary_payments
    ADD CONSTRAINT employee_salary_payments_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY employee_salary_payments
    ADD CONSTRAINT employee_salary_payments_employee_id_fkey FOREIGN KEY (employee_id) REFERENCES employees(id);

ALTER TABLE ONLY employee_salary_payments
    ADD CONSTRAINT employee_salary_payments_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY employees
    ADD CONSTRAINT employees_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY employees
    ADD CONSTRAINT employees_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY idempotency_keys
    ADD CONSTRAINT idempotency_keys_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id) ON DELETE CASCADE;

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_purchase_id_fkey FOREIGN KEY (purchase_id) REFERENCES purchases(id);

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY payables
    ADD CONSTRAINT payables_supplier_id_fkey FOREIGN KEY (supplier_id) REFERENCES suppliers(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_payable_fk FOREIGN KEY (payable_id) REFERENCES payables(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_purchase_id_fkey FOREIGN KEY (purchase_id) REFERENCES purchases(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_receivable_fk FOREIGN KEY (receivable_id) REFERENCES receivables(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_received_by_fkey FOREIGN KEY (received_by) REFERENCES users(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_sale_id_fkey FOREIGN KEY (sale_id) REFERENCES sales(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_shift_id_fkey FOREIGN KEY (shift_id) REFERENCES cash_shifts(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY payments
    ADD CONSTRAINT payments_supplier_receivable_id_fkey FOREIGN KEY (supplier_receivable_id) REFERENCES supplier_receivables(id);

ALTER TABLE ONLY price_rules
    ADD CONSTRAINT price_rules_product_unit_id_fkey FOREIGN KEY (product_unit_id) REFERENCES product_units(id);

ALTER TABLE ONLY product_costs
    ADD CONSTRAINT product_costs_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY product_recipe_items
    ADD CONSTRAINT product_recipe_items_ingredient_product_id_fkey FOREIGN KEY (ingredient_product_id) REFERENCES products(id);

ALTER TABLE ONLY product_recipe_items
    ADD CONSTRAINT product_recipe_items_recipe_product_id_fkey FOREIGN KEY (recipe_product_id) REFERENCES product_recipes(product_id) ON DELETE CASCADE;

ALTER TABLE ONLY product_recipes
    ADD CONSTRAINT product_recipes_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id) ON DELETE CASCADE;

ALTER TABLE ONLY product_units
    ADD CONSTRAINT product_units_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY product_units
    ADD CONSTRAINT product_units_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY product_units
    ADD CONSTRAINT product_units_unit_id_fkey FOREIGN KEY (unit_id) REFERENCES units(id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_base_unit_id_fkey FOREIGN KEY (base_unit_id) REFERENCES units(id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_category_id_fkey FOREIGN KEY (category_id) REFERENCES categories(id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_primary_supplier_id_fkey FOREIGN KEY (primary_supplier_id) REFERENCES suppliers(id);

ALTER TABLE ONLY products
    ADD CONSTRAINT products_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY purchase_items
    ADD CONSTRAINT purchase_items_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY purchase_items
    ADD CONSTRAINT purchase_items_product_unit_id_fkey FOREIGN KEY (product_unit_id) REFERENCES product_units(id);

ALTER TABLE ONLY purchase_items
    ADD CONSTRAINT purchase_items_purchase_id_fkey FOREIGN KEY (purchase_id) REFERENCES purchases(id);

ALTER TABLE ONLY purchase_receipt_items
    ADD CONSTRAINT purchase_receipt_items_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY purchase_receipt_items
    ADD CONSTRAINT purchase_receipt_items_purchase_item_id_fkey FOREIGN KEY (purchase_item_id) REFERENCES purchase_items(id);

ALTER TABLE ONLY purchase_receipt_items
    ADD CONSTRAINT purchase_receipt_items_receipt_id_fkey FOREIGN KEY (receipt_id) REFERENCES purchase_receipts(id) ON DELETE CASCADE;

ALTER TABLE ONLY purchase_receipts
    ADD CONSTRAINT purchase_receipts_purchase_id_fkey FOREIGN KEY (purchase_id) REFERENCES purchases(id);

ALTER TABLE ONLY purchase_receipts
    ADD CONSTRAINT purchase_receipts_received_by_fkey FOREIGN KEY (received_by) REFERENCES users(id);

ALTER TABLE ONLY purchase_receipts
    ADD CONSTRAINT purchase_receipts_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY purchases
    ADD CONSTRAINT purchases_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY purchases
    ADD CONSTRAINT purchases_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY purchases
    ADD CONSTRAINT purchases_supplier_id_fkey FOREIGN KEY (supplier_id) REFERENCES suppliers(id);

ALTER TABLE ONLY receivables
    ADD CONSTRAINT receivables_customer_id_fkey FOREIGN KEY (customer_id) REFERENCES customers(id);

ALTER TABLE ONLY receivables
    ADD CONSTRAINT receivables_sale_id_fkey FOREIGN KEY (sale_id) REFERENCES sales(id);

ALTER TABLE ONLY receivables
    ADD CONSTRAINT receivables_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY refresh_tokens
    ADD CONSTRAINT refresh_tokens_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY refresh_tokens
    ADD CONSTRAINT refresh_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(id);

ALTER TABLE ONLY return_items
    ADD CONSTRAINT return_items_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY return_items
    ADD CONSTRAINT return_items_return_id_fkey FOREIGN KEY (return_id) REFERENCES return_transactions(id);

ALTER TABLE ONLY return_transactions
    ADD CONSTRAINT return_transactions_approved_by_fkey FOREIGN KEY (approved_by) REFERENCES users(id);

ALTER TABLE ONLY return_transactions
    ADD CONSTRAINT return_transactions_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY return_transactions
    ADD CONSTRAINT return_transactions_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY roles
    ADD CONSTRAINT roles_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY sale_items
    ADD CONSTRAINT sale_items_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY sale_items
    ADD CONSTRAINT sale_items_product_unit_id_fkey FOREIGN KEY (product_unit_id) REFERENCES product_units(id);

ALTER TABLE ONLY sale_items
    ADD CONSTRAINT sale_items_sale_id_fkey FOREIGN KEY (sale_id) REFERENCES sales(id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_cashier_id_fkey FOREIGN KEY (cashier_id) REFERENCES users(id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_customer_id_fkey FOREIGN KEY (customer_id) REFERENCES customers(id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_shift_id_fkey FOREIGN KEY (shift_id) REFERENCES cash_shifts(id);

ALTER TABLE ONLY sales
    ADD CONSTRAINT sales_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY stock_batches
    ADD CONSTRAINT stock_batches_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY stock_batches
    ADD CONSTRAINT stock_batches_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_batch_id_fkey FOREIGN KEY (batch_id) REFERENCES stock_batches(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_product_unit_id_fkey FOREIGN KEY (product_unit_id) REFERENCES product_units(id);

ALTER TABLE ONLY stock_movements
    ADD CONSTRAINT stock_movements_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY stock_opname_items
    ADD CONSTRAINT stock_opname_items_opname_id_fkey FOREIGN KEY (opname_id) REFERENCES stock_opnames(id);

ALTER TABLE ONLY stock_opname_items
    ADD CONSTRAINT stock_opname_items_product_id_fkey FOREIGN KEY (product_id) REFERENCES products(id);

ALTER TABLE ONLY stock_opnames
    ADD CONSTRAINT stock_opnames_confirmed_by_fkey FOREIGN KEY (confirmed_by) REFERENCES users(id);

ALTER TABLE ONLY stock_opnames
    ADD CONSTRAINT stock_opnames_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY stock_opnames
    ADD CONSTRAINT stock_opnames_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY supplier_receivables
    ADD CONSTRAINT supplier_receivables_created_by_fkey FOREIGN KEY (created_by) REFERENCES users(id);

ALTER TABLE ONLY supplier_receivables
    ADD CONSTRAINT supplier_receivables_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY supplier_receivables
    ADD CONSTRAINT supplier_receivables_supplier_id_fkey FOREIGN KEY (supplier_id) REFERENCES suppliers(id);

ALTER TABLE ONLY suppliers
    ADD CONSTRAINT suppliers_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY sync_operations
    ADD CONSTRAINT sync_operations_device_id_fkey FOREIGN KEY (device_id) REFERENCES devices(id);

ALTER TABLE ONLY sync_operations
    ADD CONSTRAINT sync_operations_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY sync_tombstones
    ADD CONSTRAINT sync_tombstones_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id) ON DELETE CASCADE;

ALTER TABLE ONLY units
    ADD CONSTRAINT units_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_role_id_fkey FOREIGN KEY (role_id) REFERENCES roles(id);

ALTER TABLE ONLY users
    ADD CONSTRAINT users_store_id_fkey FOREIGN KEY (store_id) REFERENCES stores(id);

CREATE FUNCTION set_movement_cost() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  IF NEW.cost_per_base_milli IS NULL THEN
    SELECT COALESCE(NULLIF(average_cost_per_base_milli, 0), last_cost_per_base_milli, 0)
      INTO NEW.cost_per_base_milli FROM product_costs WHERE product_id = NEW.product_id;
    NEW.cost_per_base_milli := COALESCE(NEW.cost_per_base_milli, 0);
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER stock_movements_cost BEFORE INSERT ON stock_movements FOR EACH ROW EXECUTE FUNCTION set_movement_cost();

INSERT INTO schema_migrations(version) VALUES ('main') ON CONFLICT (version) DO NOTHING;

COMMIT;
