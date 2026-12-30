-- Ops alerts. See migrations/000009_ops_alerts.up.sql.

-- name: RaiseOpsAlert :one
-- occurrences = 1 means it was just opened (admins are told only then).
INSERT INTO ops_alerts (kind, key, title, body, order_id, clear_at_paise)
VALUES (@kind, @key, @title, @body, sqlc.narg('order_id'), sqlc.narg('clear_at_paise'))
ON CONFLICT (kind, key) WHERE resolved_at IS NULL DO UPDATE
    SET occurrences = ops_alerts.occurrences + 1, last_seen_at = now(),
        clear_at_paise = GREATEST(ops_alerts.clear_at_paise, EXCLUDED.clear_at_paise)
RETURNING *;

-- name: OpsAlertExists :one
SELECT EXISTS (SELECT 1 FROM ops_alerts WHERE kind = @kind AND key = @key);

-- name: ResolveOpsAlert :execrows
UPDATE ops_alerts SET resolved_at = now(), resolved_by = sqlc.narg('resolved_by'), resolution_note = sqlc.narg('note')
WHERE kind = @kind AND key = @key AND resolved_at IS NULL;

-- name: ResolveWalletAlert :execrows
UPDATE ops_alerts SET resolved_at = now(), resolution_note = 'Balance recovered'
WHERE kind = 'wallet_low' AND key = @supplier AND resolved_at IS NULL AND clear_at_paise <= @balance_paise::bigint;

-- name: ResolveOpsAlertByID :one
UPDATE ops_alerts SET resolved_at = now(), resolved_by = @resolved_by, resolution_note = @note
WHERE id = @id AND resolved_at IS NULL
RETURNING *;

-- name: GetOpsAlert :one
SELECT * FROM ops_alerts WHERE id = @id;

-- name: ClaimOpsAlertReminders :many
UPDATE ops_alerts SET reminded_at = now()
WHERE id IN (
    SELECT id FROM ops_alerts
    WHERE resolved_at IS NULL AND reminded_at IS NULL AND opened_at <= now() - interval '30 minutes'
    ORDER BY opened_at LIMIT 100
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: ListOpsAlerts :many
SELECT a.*, b.code AS booking_code
FROM ops_alerts a
LEFT JOIN bookings b ON b.travel_order_id = a.order_id
WHERE (@include_resolved::bool OR a.resolved_at IS NULL)
ORDER BY (a.resolved_at IS NULL) DESC, a.opened_at DESC
LIMIT 200;

-- name: CountOpenOpsAlerts :one
SELECT count(*)::int FROM ops_alerts WHERE resolved_at IS NULL;

-- name: ListAdminRecipients :many
SELECT u.id, u.phone, COALESCE(u.email, '')::text AS email,
       EXISTS (SELECT 1 FROM user_devices d WHERE d.user_id = u.id) AS has_device
FROM users u WHERE u.role = 'admin' ORDER BY u.id;
