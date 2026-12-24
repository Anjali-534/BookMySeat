-- name: CreatePartner :one
INSERT INTO partners (legal_name, display_name, business_type, contact_email, contact_phone, created_by)
VALUES (@legal_name, @display_name, @business_type, @contact_email, @contact_phone, @created_by)
RETURNING id, legal_name, display_name, business_type, status, created_at;

-- name: AddPartnerUser :exec
INSERT INTO partner_users (partner_id, user_id, role)
VALUES (@partner_id, @user_id, @role)
ON CONFLICT (partner_id, user_id) DO UPDATE SET role = EXCLUDED.role, is_active = true;

-- name: GetMembership :one
-- Used by the partner-access middleware. Inactive memberships are filtered out.
SELECT pu.role, p.status AS partner_status
FROM partner_users pu
JOIN partners p ON p.id = pu.partner_id
WHERE pu.partner_id = @partner_id AND pu.user_id = @user_id AND pu.is_active;

-- name: ListMembershipsForUser :many
SELECT p.id, p.display_name, p.business_type, p.status, pu.role
FROM partner_users pu
JOIN partners p ON p.id = pu.partner_id
WHERE pu.user_id = @user_id AND pu.is_active
ORDER BY p.display_name;

-- name: GetPartner :one
SELECT id, legal_name, display_name, business_type, contact_email, contact_phone, status,
       status_reason, convenience_fee_paise, commission_bps, created_at, payout_status,
       COALESCE((SELECT k.status FROM partner_kyc k WHERE k.partner_id = partners.id), 'draft')::text AS kyc_status
FROM partners WHERE id = @id;

-- name: CountPartnersCreatedBy :one
SELECT count(*) FROM partners WHERE created_by = @user_id;

-- name: ListPartners :many
SELECT id, legal_name, display_name, business_type, status, created_at, commission_bps, convenience_fee_paise,
       payout_status, COALESCE((SELECT k.status FROM partner_kyc k WHERE k.partner_id = partners.id), 'draft')::text AS kyc_status
FROM partners
WHERE sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status')::text
ORDER BY created_at DESC
LIMIT @lim OFFSET @off;

-- name: FindPartnerByLegalName :one
SELECT id FROM partners WHERE legal_name = @legal_name;

-- name: SetPartnerStatus :exec
UPDATE partners SET status = @status, updated_at = now() WHERE id = @id;
