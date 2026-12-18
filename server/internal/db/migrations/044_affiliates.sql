-- Affiliate program (www.fixoraerp.com/affiliates).
-- Partners apply, the SaaS owner approves them, and each gets a tracking id
-- (fx_...). Links go through /r/{tracking_id}, which sets a 60-day cookie on
-- .fixoraerp.com. Signups made with that cookie are bound to the affiliate,
-- and the shop's first paid invoice creates a one-time commission that is held
-- 30 days for refunds before it can be paid.

CREATE TABLE IF NOT EXISTS affiliates (
    id                bigserial PRIMARY KEY,
    name              text NOT NULL,
    email             text NOT NULL UNIQUE,
    company           text NOT NULL DEFAULT '',
    website           text NOT NULL DEFAULT '',
    promotion         text NOT NULL DEFAULT '',
    tracking_id       text NOT NULL UNIQUE,
    commission_cents  integer NOT NULL DEFAULT 10000 CHECK (commission_cents >= 0),
    payout_method     text NOT NULL DEFAULT '',
    payout_email      text NOT NULL DEFAULT '',
    status            text NOT NULL DEFAULT 'pending', -- pending, active, suspended, rejected
    source_ip         text NOT NULL DEFAULT '',
    approved_at       timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS affiliate_clicks (
    id           bigserial PRIMARY KEY,
    tracking_id  text NOT NULL REFERENCES affiliates(tracking_id),
    target_path  text NOT NULL,
    ip_hash      text NOT NULL,
    referrer     text NOT NULL DEFAULT '',
    user_agent   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS affiliate_clicks_tracking_created_idx ON affiliate_clicks (tracking_id, created_at DESC);

-- One commission per referred shop (company_id UNIQUE); invoice_id UNIQUE makes
-- webhook replays harmless.
CREATE TABLE IF NOT EXISTS affiliate_conversions (
    id                bigserial PRIMARY KEY,
    tracking_id       text NOT NULL REFERENCES affiliates(tracking_id),
    company_id        uuid NOT NULL UNIQUE,
    invoice_id        text NOT NULL UNIQUE,
    stripe_customer   text NOT NULL DEFAULT '',
    amount_cents      integer NOT NULL,
    commission_cents  integer NOT NULL,
    currency          text NOT NULL DEFAULT 'usd',
    status            text NOT NULL DEFAULT 'pending', -- pending, approved, paid, voided
    mature_at         timestamptz NOT NULL,
    paid_at           timestamptz,
    note              text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS affiliate_conversions_tracking_status_idx ON affiliate_conversions (tracking_id, status);

-- Magic-link login tokens and portal sessions. Only SHA-256 hashes are stored.
CREATE TABLE IF NOT EXISTS affiliate_tokens (
    token_hash    text PRIMARY KEY,
    affiliate_id  bigint NOT NULL REFERENCES affiliates(id) ON DELETE CASCADE,
    kind          text NOT NULL, -- login, session
    expires_at    timestamptz NOT NULL,
    used_at       timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS affiliate_tokens_expires_idx ON affiliate_tokens (expires_at);

ALTER TABLE companies     ADD COLUMN IF NOT EXISTS referred_by_tracking_id text REFERENCES affiliates(tracking_id);
ALTER TABLE demo_requests ADD COLUMN IF NOT EXISTS affiliate_tracking_id   text NOT NULL DEFAULT '';
