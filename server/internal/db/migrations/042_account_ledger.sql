-- Account Ledger: shop operating expenses, independent of documents/payments.
-- Idempotent so a partial run can be safely re-applied.

CREATE TABLE IF NOT EXISTS expense_categories (
  id          bigserial PRIMARY KEY,
  company_id  uuid REFERENCES companies(id) ON DELETE CASCADE, -- NULL = built-in default
  name        text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),
  created_by  text NOT NULL DEFAULT 'system',
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS expense_categories_name
  ON expense_categories (coalesce(company_id::text, ''), lower(btrim(name)));

INSERT INTO expense_categories (company_id, name)
SELECT NULL, n FROM unnest(ARRAY[
  'Rent/Lease', 'Utilities', 'Electricity', 'Water', 'Internet/Phone',
  'Employee Payroll', 'Technician Payments', 'Shop Supplies', 'Tools & Equipment',
  'Equipment Maintenance', 'Parts & Inventory', 'Insurance', 'Marketing & Advertising',
  'Software & Subscriptions', 'Vehicle Expenses', 'Office Expenses', 'Bank Fees',
  'Taxes & Licenses', 'Miscellaneous'
]) AS n
ON CONFLICT DO NOTHING;

-- Per-company counter so expense numbers are gap-tolerant but never reused.
CREATE TABLE IF NOT EXISTS expense_counters (
  company_id uuid PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
  last_no    bigint NOT NULL
);

CREATE TABLE IF NOT EXISTS expenses (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  company_id      uuid NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
  expense_number  text NOT NULL,
  expense_date    date NOT NULL,
  category_id     bigint NOT NULL REFERENCES expense_categories(id),
  description     text NOT NULL CHECK (length(btrim(description)) > 0),
  vendor          text NOT NULL CHECK (length(btrim(vendor)) > 0),
  reference_no    text NOT NULL DEFAULT '',
  payment_method  text NOT NULL CHECK (payment_method IN ('cash','credit_card','debit_card','bank_transfer','check','other')),
  amount          numeric(12,2) NOT NULL CHECK (amount > 0),
  tax             numeric(12,2) NOT NULL DEFAULT 0 CHECK (tax >= 0),
  total           numeric(12,2) GENERATED ALWAYS AS (amount + tax) STORED,
  notes           text NOT NULL DEFAULT '',
  receipt_path    text,           -- relative path under UPLOAD_DIR, never file bytes
  receipt_name    text,
  receipt_mime    text,
  receipt_size    integer,
  created_by      text NOT NULL,
  updated_by      text NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT expenses_company_number UNIQUE (company_id, expense_number)
);
CREATE INDEX IF NOT EXISTS expenses_company_date ON expenses (company_id, expense_date);
CREATE INDEX IF NOT EXISTS expenses_category ON expenses (category_id);
