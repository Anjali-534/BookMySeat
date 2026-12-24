-- Partner KYC, bank accounts and the payout hold.
--
-- Read queries list their columns and NEVER select pan_enc / account_no_enc:
-- full PAN and account numbers can't reach an API response by accident.

-- name: GetKYC :one
SELECT partner_id, legal_name, pan_last4, gstin, legal_address, status, reject_reason,
       submitted_at, reviewed_at, updated_at
FROM partner_kyc WHERE partner_id = @partner_id;

-- name: UpsertKYC :one
-- Saving submits for review. An edit after approval goes back to 'submitted'.
INSERT INTO partner_kyc (partner_id, legal_name, pan_enc, pan_last4, gstin, legal_address, status, submitted_at, updated_at)
VALUES (@partner_id, @legal_name, @pan_enc, @pan_last4, sqlc.narg('gstin'), @legal_address, 'submitted', now(), now())
ON CONFLICT (partner_id) DO UPDATE SET
    legal_name = EXCLUDED.legal_name, pan_enc = EXCLUDED.pan_enc, pan_last4 = EXCLUDED.pan_last4,
    gstin = EXCLUDED.gstin, legal_address = EXCLUDED.legal_address,
    status = 'submitted', reject_reason = NULL, submitted_at = now(), reviewed_by = NULL, reviewed_at = NULL,
    updated_at = now()
RETURNING partner_id, status;

-- name: ReviewKYC :one
UPDATE partner_kyc SET status = @status, reject_reason = sqlc.narg('reason'), reviewed_by = @reviewed_by,
    reviewed_at = now(), updated_at = now()
WHERE partner_id = @partner_id AND status IN ('submitted', 'verified', 'rejected')
RETURNING partner_id, status, pan_last4;

-- name: KYCVerified :one
SELECT EXISTS (SELECT 1 FROM partner_kyc WHERE partner_id = @partner_id AND status = 'verified');

-- name: GetKYCPanEnc :one
-- Only for re-saving KYC without retyping the PAN (never returned).
SELECT pan_enc, pan_last4 FROM partner_kyc WHERE partner_id = @partner_id;

-- ---------- bank accounts ----------

-- name: ListBankAccounts :many
SELECT id, holder_name, account_last4, ifsc, is_primary, created_at
FROM partner_bank_accounts WHERE partner_id = @partner_id
ORDER BY is_primary DESC, created_at DESC;

-- name: GetBankAccount :one
SELECT id, holder_name, account_last4, ifsc, is_primary
FROM partner_bank_accounts WHERE id = @id AND partner_id = @partner_id
FOR UPDATE;

-- name: InsertBankAccount :one
INSERT INTO partner_bank_accounts (partner_id, holder_name, account_no_enc, account_last4, ifsc, is_primary, created_by)
VALUES (@partner_id, @holder_name, @account_no_enc, @account_last4, @ifsc, @is_primary, @created_by)
RETURNING id, holder_name, account_last4, ifsc, is_primary, created_at;

-- name: UpdateBankAccount :one
UPDATE partner_bank_accounts SET holder_name = @holder_name, ifsc = @ifsc,
    account_no_enc = COALESCE(sqlc.narg('account_no_enc'), account_no_enc),
    account_last4 = COALESCE(sqlc.narg('account_last4'), account_last4)
WHERE id = @id AND partner_id = @partner_id
RETURNING id, holder_name, account_last4, ifsc, is_primary, created_at;

-- name: ClearPrimaryBankAccount :exec
UPDATE partner_bank_accounts SET is_primary = false WHERE partner_id = @partner_id AND is_primary;

-- name: SetPrimaryBankAccount :exec
UPDATE partner_bank_accounts SET is_primary = true WHERE id = @id AND partner_id = @partner_id;

-- name: CountBankAccounts :one
SELECT count(*)::int FROM partner_bank_accounts WHERE partner_id = @partner_id;

-- ---------- payout hold ----------

-- name: LockPartner :one
SELECT id, display_name, contact_email, payout_status FROM partners WHERE id = @id FOR UPDATE;

-- name: HoldPartnerPayouts :exec
UPDATE partners SET payout_status = 'on_hold', payout_hold_reason = @reason, updated_at = now() WHERE id = @id;

-- name: VerifyPartnerBank :one
UPDATE partners SET payout_status = 'active', payout_hold_reason = NULL,
    bank_verified_at = now(), bank_verified_by = @verified_by, updated_at = now()
WHERE id = @id
RETURNING id, payout_status, bank_verified_at;

-- name: GetPartnerPayout :one
SELECT payout_status, payout_hold_reason, bank_verified_at FROM partners WHERE id = @id;

-- name: ListPartnerOwners :many
-- Active owners, for bank-change notifications (SMS to their phone, email to
-- the partner's contact email or the owner's own).
SELECT u.id, u.phone, COALESCE(p.contact_email, u.email, '')::text AS email
FROM partner_users pu
JOIN users u    ON u.id = pu.user_id
JOIN partners p ON p.id = pu.partner_id
WHERE pu.partner_id = @partner_id AND pu.role = 'partner_owner' AND pu.is_active;

-- name: ListUnsettledCompletedTargetsForPartner :many
-- After a bank re-verification: shows and sessions whose settlement was
-- skipped while payouts were on hold.
SELECT s.id, 'movie'::text AS vertical FROM shows s
WHERE s.partner_id = @partner_id::uuid AND s.status = 'completed' AND s.settled_at IS NULL
UNION ALL
SELECT es.id, 'event'::text FROM event_sessions es
WHERE es.partner_id = @partner_id::uuid AND es.status = 'completed' AND es.settled_at IS NULL
UNION ALL
SELECT rs.id, 'restaurant'::text FROM restaurant_slots rs
WHERE rs.partner_id = @partner_id::uuid AND rs.status = 'completed' AND rs.settled_at IS NULL;

-- name: ListUnreleasedRouteSettlementsForPartner :many
SELECT target_id, (CASE WHEN show_id IS NOT NULL THEN 'movie' WHEN event_session_id IS NOT NULL THEN 'event' ELSE 'restaurant' END)::text AS vertical
FROM settlements
WHERE partner_id = @partner_id AND payout_mode = 'route' AND status = 'pending';
