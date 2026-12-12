-- account_ledger becomes a plan / add-on controlled feature (catalog
-- defaultOn = false). Nobody loses access on upgrade:
--   1. every existing plan includes it (owner can untick it per plan),
--   2. every existing shop gets an explicit "on" flag unless one is set,
--   3. an UNPUBLISHED add-on row exists so the owner can price & publish it.
-- Idempotent.

UPDATE signup_plans
   SET features = features || ARRAY['account_ledger']
 WHERE NOT ('account_ledger' = ANY(features));

INSERT INTO company_features (company_id, features)
SELECT id, '{"account_ledger": true}'::jsonb FROM companies
ON CONFLICT (company_id) DO UPDATE
   SET features = company_features.features || '{"account_ledger": true}'::jsonb, updated_at = now()
 WHERE NOT (company_features.features ? 'account_ledger');

INSERT INTO addon_catalog (feature_key, name, description, monthly_price, trial_days, published)
VALUES ('account_ledger', 'Account Ledger',
        'Track shop operating expenses with categories, receipts, and an expense summary on your reports.',
        15.00, 7, false)
ON CONFLICT (feature_key) DO NOTHING;
