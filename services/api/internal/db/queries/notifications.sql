-- name: InsertNotification :exec
INSERT INTO notifications (user_id, booking_id, kind, channel, title, body, data, dedupe_key, send_after)
VALUES (@user_id, @booking_id, @kind, @channel, @title, @body, @data, @dedupe_key, @send_after)
ON CONFLICT (dedupe_key) DO NOTHING;

-- name: ClaimDueNotifications :many
-- A crashed sender's claim is retaken after 2 minutes.
UPDATE notifications SET locked_at = now(), attempts = attempts + 1
WHERE id IN (
    SELECT id FROM notifications
    WHERE status = 'pending' AND send_after <= now()
      AND (locked_at IS NULL OR locked_at < now() - interval '2 minutes')
    ORDER BY send_after
    LIMIT @lim
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: FinishNotification :exec
UPDATE notifications SET status = @status, last_error = sqlc.narg('last_error'), locked_at = NULL,
    sent_at = CASE WHEN @status = 'sent' THEN now() ELSE sent_at END
WHERE id = @id;

-- name: RetryNotification :exec
UPDATE notifications SET locked_at = NULL, last_error = @last_error, send_after = @send_after WHERE id = @id;

-- name: SkipPendingReminders :exec
UPDATE notifications SET status = 'skipped', last_error = 'booking no longer valid'
WHERE booking_id = @booking_id AND kind = 'show_reminder' AND status = 'pending';

-- name: ListNotificationsForBooking :many
SELECT kind, channel, status, send_after, sent_at FROM notifications WHERE booking_id = @booking_id ORDER BY id;

-- name: ListUserPushTokens :many
SELECT expo_push_token FROM user_devices WHERE user_id = @user_id ORDER BY last_seen_at DESC LIMIT 10;

-- name: DeleteDeviceByToken :exec
DELETE FROM user_devices WHERE expo_push_token = @expo_push_token;

-- name: DeleteUserDevice :execrows
DELETE FROM user_devices WHERE user_id = @user_id AND expo_push_token = @expo_push_token;

-- name: UpdatePartnerTerms :one
UPDATE partners SET
    commission_bps = COALESCE(sqlc.narg('commission_bps'), commission_bps),
    convenience_fee_paise = COALESCE(sqlc.narg('convenience_fee_paise'), convenience_fee_paise),
    updated_at = now()
WHERE id = @id
RETURNING id, commission_bps, convenience_fee_paise;
