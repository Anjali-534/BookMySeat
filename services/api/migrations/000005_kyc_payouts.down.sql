DELETE FROM notifications WHERE kind = 'bank_details_changed' OR channel = 'email';
ALTER TABLE notifications DROP CONSTRAINT notifications_channel_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_channel_check CHECK (channel IN ('push', 'sms'));
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder'));

ALTER TABLE partners
    DROP COLUMN bank_verified_by,
    DROP COLUMN bank_verified_at,
    DROP COLUMN payout_hold_reason,
    DROP COLUMN payout_status;

DROP INDEX partner_bank_partner_idx;
ALTER TABLE partner_bank_accounts DROP COLUMN created_by, DROP CONSTRAINT partner_bank_last4_check;

ALTER TABLE partner_kyc DROP CONSTRAINT partner_kyc_pan_last4_check;
ALTER TABLE partner_kyc DROP CONSTRAINT partner_kyc_gstin_check;
ALTER TABLE partner_kyc ADD CONSTRAINT partner_kyc_gstin_check CHECK (gstin IS NULL OR gstin ~ '^[0-9]{2}[A-Z0-9]{13}$');
ALTER TABLE partner_kyc DROP COLUMN reject_reason, DROP COLUMN legal_name;
