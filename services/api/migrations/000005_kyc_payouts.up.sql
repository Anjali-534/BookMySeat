-- Phase 2.0: partner KYC + bank details, payout hold on bank changes, and an
-- email channel in the notifications outbox.
--
-- PAN and bank account numbers are encrypted by the application with
-- AES-256-GCM (KYC_ENC_KEY) before they reach the database; only the last 4
-- characters are stored in clear, and no API ever returns the full values.

ALTER TABLE partner_kyc
    ADD COLUMN legal_name    text CHECK (legal_name IS NULL OR length(legal_name) BETWEEN 2 AND 200),
    ADD COLUMN reject_reason text;

-- GSTIN: 2-digit state code + PAN + entity number + 'Z' + check character.
-- The state code and check character are validated by the application.
ALTER TABLE partner_kyc DROP CONSTRAINT partner_kyc_gstin_check;
ALTER TABLE partner_kyc ADD CONSTRAINT partner_kyc_gstin_check
    CHECK (gstin IS NULL OR gstin ~ '^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$');
ALTER TABLE partner_kyc ADD CONSTRAINT partner_kyc_pan_last4_check
    CHECK (pan_last4 IS NULL OR pan_last4 ~ '^[0-9]{3}[A-Z]$');

ALTER TABLE partner_bank_accounts
    ADD CONSTRAINT partner_bank_last4_check CHECK (account_last4 ~ '^[0-9]{4}$'),
    ADD COLUMN created_by uuid REFERENCES users(id);
CREATE INDEX partner_bank_partner_idx ON partner_bank_accounts(partner_id, created_at DESC);

-- Payout hold. Any change to the partner's bank details (new account, edit,
-- primary switch) puts payouts on hold: no settlements are written and no
-- Route transfers are released until an admin re-verifies the bank details.
ALTER TABLE partners
    ADD COLUMN payout_status      text NOT NULL DEFAULT 'active' CHECK (payout_status IN ('active', 'on_hold')),
    ADD COLUMN payout_hold_reason text,
    ADD COLUMN bank_verified_at   timestamptz,
    ADD COLUMN bank_verified_by   uuid REFERENCES users(id);

-- Notifications: partner-side messages (no booking) and an email channel
-- (dev logger until an email provider is added).
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed'));
ALTER TABLE notifications DROP CONSTRAINT notifications_channel_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_channel_check CHECK (channel IN ('push', 'sms', 'email'));
