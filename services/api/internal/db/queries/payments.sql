-- ---------- payments ----------

-- name: InsertPayment :one
INSERT INTO payments (booking_id, provider, provider_order_id, amount_paise)
VALUES (@booking_id, @provider, @provider_order_id, @amount_paise)
RETURNING *;

-- name: GetPaymentByOrderForUpdate :one
SELECT * FROM payments WHERE provider_order_id = @provider_order_id FOR UPDATE;

-- name: GetLatestPaymentForBooking :one
SELECT * FROM payments WHERE booking_id = @booking_id ORDER BY created_at DESC LIMIT 1;

-- name: GetCapturedPaymentForBooking :one
SELECT * FROM payments WHERE booking_id = @booking_id AND status = 'captured' LIMIT 1;

-- name: MarkPaymentCaptured :exec
UPDATE payments SET status = 'captured', provider_payment_id = @provider_payment_id, method = @method,
    captured_at = now(), updated_at = now()
WHERE id = @id;

-- name: MarkPaymentFailed :exec
UPDATE payments SET status = 'failed', updated_at = now() WHERE id = @id AND status = 'created';

-- name: InsertStrayPayment :execrows
INSERT INTO stray_payments (provider_payment_id, provider_order_id, booking_id, amount_paise, reason)
VALUES (@provider_payment_id, @provider_order_id, @booking_id, @amount_paise, @reason)
ON CONFLICT (provider_payment_id) DO NOTHING;

-- ---------- refunds ----------

-- name: InsertRefund :one
-- At most one refund per (payment, reason); a repeat returns no row.
INSERT INTO refunds (booking_id, provider_payment_id, amount_paise, reason)
VALUES (@booking_id, @provider_payment_id, @amount_paise, @reason)
ON CONFLICT (provider_payment_id, reason) DO NOTHING
RETURNING id;

-- name: GetRefundForUpdate :one
SELECT * FROM refunds WHERE id = @id FOR UPDATE;

-- name: SetRefundResult :exec
UPDATE refunds SET status = @status, provider_refund_id = COALESCE(sqlc.narg('provider_refund_id'), provider_refund_id),
    last_error = sqlc.narg('last_error'),
    processed_at = CASE WHEN @status = 'processed' THEN now() ELSE processed_at END,
    updated_at = now()
WHERE id = @id;

-- name: SetRefundStatusByProviderID :one
UPDATE refunds SET status = @status,
    processed_at = CASE WHEN @status = 'processed' THEN now() ELSE processed_at END,
    updated_at = now()
WHERE provider_refund_id = @provider_refund_id AND status <> 'processed'
RETURNING id, booking_id, amount_paise, status;

-- name: ListRefundsForBooking :many
SELECT id, amount_paise, reason, status, created_at, processed_at FROM refunds
WHERE booking_id = @booking_id ORDER BY created_at;

-- ---------- webhooks ----------

-- name: InsertWebhookEvent :execrows
INSERT INTO webhook_events (event_id, event, payload) VALUES (@event_id, @event, @payload)
ON CONFLICT (event_id) DO NOTHING;

-- name: GetWebhookEvent :one
SELECT event_id, processed_at FROM webhook_events WHERE event_id = @event_id;

-- name: MarkWebhookProcessed :exec
UPDATE webhook_events SET processed_at = now(), last_error = NULL WHERE event_id = @event_id;

-- name: MarkWebhookError :exec
UPDATE webhook_events SET last_error = @last_error WHERE event_id = @event_id;

-- ---------- Route transfers ----------

-- name: InsertRouteTransfer :execrows
INSERT INTO route_transfers (booking_id, partner_id, show_id, event_session_id, restaurant_slot_id, linked_account_id, amount_paise)
VALUES (@booking_id, @partner_id, sqlc.narg('show_id'), sqlc.narg('event_session_id'), sqlc.narg('restaurant_slot_id'), @linked_account_id, @amount_paise)
ON CONFLICT (booking_id) DO NOTHING;

-- name: GetRouteTransferForUpdate :one
SELECT * FROM route_transfers WHERE booking_id = @booking_id FOR UPDATE;

-- name: SetRouteTransferState :exec
UPDATE route_transfers SET status = @status,
    provider_transfer_id = COALESCE(sqlc.narg('provider_transfer_id'), provider_transfer_id),
    last_error = sqlc.narg('last_error'), updated_at = now()
WHERE booking_id = @booking_id;

-- name: ListRouteTransfersForTarget :many
SELECT booking_id, status FROM route_transfers WHERE target_id = @target_id;

-- ---------- settlements ----------

-- name: SumConfirmedBookingsForTarget :one
SELECT count(*)::int AS booking_count,
       coalesce(sum(seat_count), 0)::int AS seat_count,
       coalesce(sum(ticket_amount_paise), 0)::bigint AS ticket_gross_paise,
       coalesce(sum(ticket_gst_paise), 0)::bigint AS ticket_gst_paise,
       coalesce(sum(commission_paise), 0)::bigint AS commission_paise,
       coalesce(sum(commission_gst_paise), 0)::bigint AS commission_gst_paise,
       coalesce(sum(tcs_paise), 0)::bigint AS tcs_paise,
       coalesce(sum(tds_paise), 0)::bigint AS tds_paise,
       coalesce(sum(partner_net_paise), 0)::bigint AS net_payable_paise
FROM bookings WHERE target_id = @target_id AND status = 'confirmed';

-- name: InsertSettlement :exec
INSERT INTO settlements (show_id, event_session_id, restaurant_slot_id, partner_id, booking_count, seat_count, ticket_gross_paise, ticket_gst_paise,
    taxable_value_paise, commission_paise, commission_gst_paise, tcs_paise, tds_paise, net_payable_paise,
    payout_mode, status)
VALUES (sqlc.narg('show_id'), sqlc.narg('event_session_id'), sqlc.narg('restaurant_slot_id'), @partner_id, @booking_count, @seat_count, @ticket_gross_paise, @ticket_gst_paise,
    @taxable_value_paise, @commission_paise, @commission_gst_paise, @tcs_paise, @tds_paise, @net_payable_paise,
    @payout_mode, @status)
ON CONFLICT (target_id) DO NOTHING;

-- name: SetSettlementStatus :exec
UPDATE settlements SET status = @status, updated_at = now() WHERE target_id = @target_id;

-- name: ListPartnerSettlements :many
SELECT st.*, t.vertical, t.starts_at, t.title AS movie_title, t.hall_name AS screen_name
FROM settlements st
JOIN booking_targets t ON t.target_id = st.target_id
WHERE st.partner_id = @partner_id
ORDER BY t.starts_at DESC
LIMIT 200;

-- name: ListAllSettlements :many
SELECT st.*, t.vertical, t.starts_at, t.title AS movie_title, p.display_name AS partner_name, p.payout_status
FROM settlements st
JOIN booking_targets t ON t.target_id = st.target_id
JOIN partners p ON p.id = st.partner_id
ORDER BY st.created_at DESC
LIMIT @lim OFFSET @off;

-- name: ListRefundsForBookingWithProvider :many
SELECT id, provider_payment_id, provider_refund_id, amount_paise, status FROM refunds
WHERE booking_id = @booking_id AND provider_refund_id IS NOT NULL ORDER BY created_at;
