-- Phase 0 foundation. Money is always BIGINT paise; rates are INT basis points
-- (1 bps = 0.01%, so 1800 = 18%).

CREATE TABLE cities (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug        text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]+$'),
    name        text NOT NULL,
    state       text NOT NULL,
    is_active   boolean NOT NULL DEFAULT true,
    sort_order  int NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    phone          text NOT NULL UNIQUE CHECK (phone ~ '^\+[1-9][0-9]{7,14}$'),
    name           text,
    email          text,
    role           text NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    home_city_id   uuid REFERENCES cities(id),
    is_blocked     boolean NOT NULL DEFAULT false,
    last_login_at  timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE user_devices (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform         text NOT NULL CHECK (platform IN ('android', 'ios', 'web')),
    expo_push_token  text NOT NULL UNIQUE,
    app_version      text,
    last_seen_at     timestamptz NOT NULL DEFAULT now(),
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX user_devices_user_idx ON user_devices(user_id);

-- Refresh tokens are stored as SHA-256 hashes only. Each login starts a
-- family; every refresh rotates within the family. Reuse of a rotated token
-- outside the grace window revokes the entire family.
CREATE TABLE refresh_tokens (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id     uuid NOT NULL,
    token_hash    text NOT NULL UNIQUE,
    expires_at    timestamptz NOT NULL,
    revoked_at    timestamptz,
    revoke_reason text CHECK (revoke_reason IN ('rotated', 'logout', 'reuse_detected', 'admin')),
    replaced_by   uuid REFERENCES refresh_tokens(id),
    user_agent    text,
    ip            text,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_family_idx ON refresh_tokens(family_id);
CREATE INDEX refresh_tokens_user_idx ON refresh_tokens(user_id);
CREATE INDEX refresh_tokens_expires_idx ON refresh_tokens(expires_at);

CREATE TABLE partners (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    legal_name             text NOT NULL,
    display_name           text NOT NULL,
    business_type          text NOT NULL DEFAULT 'cinema'
                           CHECK (business_type IN ('cinema', 'event_organiser', 'restaurant', 'other')),
    contact_email          text,
    contact_phone          text,
    status                 text NOT NULL DEFAULT 'pending'
                           CHECK (status IN ('pending', 'approved', 'rejected', 'suspended')),
    status_reason          text,
    convenience_fee_paise  bigint NOT NULL DEFAULT 3000 CHECK (convenience_fee_paise >= 0), -- per ticket
    commission_bps         int NOT NULL DEFAULT 1000 CHECK (commission_bps BETWEEN 0 AND 10000),
    tcs_bps                int NOT NULL DEFAULT 50 CHECK (tcs_bps BETWEEN 0 AND 10000),  -- GST TCS 0.5%
    tds_bps                int NOT NULL DEFAULT 10 CHECK (tds_bps BETWEEN 0 AND 10000),  -- TDS 194-O 0.1%
    razorpay_account_id    text,          -- Route linked account (acc_...)
    created_by             uuid REFERENCES users(id),
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX partners_status_idx ON partners(status);

CREATE TABLE partner_users (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id  uuid NOT NULL REFERENCES partners(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role        text NOT NULL CHECK (role IN ('partner_owner', 'partner_manager', 'gate_staff')),
    is_active   boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (partner_id, user_id)
);
CREATE INDEX partner_users_user_idx ON partner_users(user_id);

-- PAN and bank account numbers are encrypted by the application (AES-GCM)
-- before they reach the database; only the last 4 characters are kept in clear.
CREATE TABLE partner_kyc (
    partner_id     uuid PRIMARY KEY REFERENCES partners(id) ON DELETE CASCADE,
    pan_enc        bytea,
    pan_last4      text,
    gstin          text CHECK (gstin IS NULL OR gstin ~ '^[0-9]{2}[A-Z0-9]{13}$'),
    legal_address  text,
    status         text NOT NULL DEFAULT 'draft'
                   CHECK (status IN ('draft', 'submitted', 'verified', 'rejected')),
    submitted_at   timestamptz,
    reviewed_by    uuid REFERENCES users(id),
    reviewed_at    timestamptz,
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE partner_bank_accounts (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id       uuid NOT NULL REFERENCES partners(id) ON DELETE CASCADE,
    holder_name      text NOT NULL,
    account_no_enc   bytea NOT NULL,
    account_last4    text NOT NULL,
    ifsc             text NOT NULL CHECK (ifsc ~ '^[A-Z]{4}0[A-Z0-9]{6}$'),
    is_primary       boolean NOT NULL DEFAULT false,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX partner_bank_one_primary ON partner_bank_accounts(partner_id) WHERE is_primary;

-- Idempotency-Key storage: one row per (user, key). Replays return the stored
-- response verbatim.
CREATE TABLE idempotency_keys (
    user_id        uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idem_key       text NOT NULL CHECK (length(idem_key) BETWEEN 8 AND 128),
    method         text NOT NULL,
    path           text NOT NULL,
    request_hash   text NOT NULL,
    status         text NOT NULL DEFAULT 'in_progress' CHECK (status IN ('in_progress', 'done')),
    response_code  int,
    response_body  bytea,
    content_type   text,
    locked_until   timestamptz NOT NULL,
    expires_at     timestamptz NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, idem_key)
);
CREATE INDEX idempotency_keys_expires_idx ON idempotency_keys(expires_at);

CREATE TABLE audit_log (
    id             bigserial PRIMARY KEY,
    actor_user_id  uuid REFERENCES users(id),
    action         text NOT NULL,
    entity         text NOT NULL,
    entity_id      text,
    data           jsonb NOT NULL DEFAULT '{}'::jsonb,
    request_id     text,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_entity_idx ON audit_log(entity, entity_id);

-- Minimal durable job queue (workers claim with FOR UPDATE SKIP LOCKED).
CREATE TABLE jobs (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL,
    payload     jsonb NOT NULL DEFAULT '{}'::jsonb,
    dedupe_key  text UNIQUE,
    run_at      timestamptz NOT NULL DEFAULT now(),
    attempts    int NOT NULL DEFAULT 0,
    max_attempts int NOT NULL DEFAULT 10,
    last_error  text,
    locked_at   timestamptz,
    done_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_ready_idx ON jobs(run_at) WHERE done_at IS NULL;
