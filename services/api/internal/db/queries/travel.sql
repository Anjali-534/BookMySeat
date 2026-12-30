-- Travel (Phase 3A: bus). See migrations/000008_travel.up.sql.

-- ---------- fee settings ----------

-- name: GetTravelFee :one
SELECT * FROM travel_fee_settings WHERE vertical = @vertical;

-- name: ListTravelFees :many
SELECT * FROM travel_fee_settings ORDER BY vertical;

-- name: UpdateTravelFee :one
UPDATE travel_fee_settings SET fee_mode = @fee_mode, amount_paise = @amount_paise, updated_by = @updated_by, updated_at = now()
WHERE vertical = @vertical
RETURNING *;

-- ---------- orders ----------

-- name: InsertTravelOrder :one
INSERT INTO travel_orders (vertical, user_id, supplier, trip_id, block_key, block_expires_at, operator_name, operator_entity_type,
    bus_type, origin, destination, departs_at, arrives_at, boarding_point, dropping_point, cancellation_policy,
    fare_paise, gst_rate_bps, gst_paise, gst_liable, fee_mode, fee_paise, fee_gst_paise, supplier_net_paise,
    contact_phone, contact_email)
VALUES (@vertical, @user_id, @supplier, @trip_id, @block_key, @block_expires_at, @operator_name, @operator_entity_type,
    @bus_type, @origin, @destination, @departs_at, @arrives_at, @boarding_point, @dropping_point, @cancellation_policy,
    @fare_paise, @gst_rate_bps, @gst_paise, @gst_liable, @fee_mode, @fee_paise, @fee_gst_paise, @supplier_net_paise,
    sqlc.narg('contact_phone'), sqlc.narg('contact_email'))
RETURNING *;

-- name: InsertTravelPassenger :exec
INSERT INTO travel_passengers (id, order_id, seat_id, seat_label, fare_paise, name, age, gender, is_primary, id_type, id_number_enc, id_last4)
VALUES (@id, @order_id, @seat_id, @seat_label, @fare_paise, @name, @age, @gender, @is_primary,
    sqlc.narg('id_type'), sqlc.narg('id_number_enc'), sqlc.narg('id_last4'));

-- name: GetTravelOrder :one
SELECT * FROM travel_orders WHERE id = @id;

-- name: GetTravelOrderForUpdate :one
SELECT * FROM travel_orders WHERE id = @id FOR UPDATE;

-- name: ListTravelPassengers :many
-- Never selects id_number_enc: the sealed ID number stays in the database.
SELECT id, order_id, seat_id, seat_label, fare_paise, name, age, gender, is_primary, id_type, id_last4
FROM travel_passengers WHERE order_id = @order_id ORDER BY is_primary DESC, seat_label;

-- name: GetBookingByID :one
SELECT * FROM bookings WHERE id = @id;

-- name: GetBookingForTravelOrder :one
SELECT * FROM bookings WHERE travel_order_id = @travel_order_id;

-- name: SetBookingProcessing :execrows
-- Paid: the ticket is being issued. (Also from expired/released: a late
-- payment while the supplier block is still alive.)
UPDATE bookings SET status = 'processing', updated_at = now()
WHERE id = @id AND status IN ('pending_payment', 'expired', 'released');

-- name: SetTravelOrderTicketing :execrows
UPDATE travel_orders SET status = 'ticketing', updated_at = now()
WHERE id = @id AND status IN ('held', 'expired');

-- name: ExpireTravelOrdersForBookings :exec
UPDATE travel_orders o SET status = 'expired', updated_at = now()
FROM bookings b
WHERE b.id = ANY(@booking_ids::uuid[]) AND b.travel_order_id = o.id AND o.status = 'held';

-- name: ClaimConfirmAttempt :one
-- Counts the attempt before calling the supplier (committed first), so a
-- retry after a crash knows to ask Status before confirming again.
UPDATE travel_orders SET confirm_attempts = confirm_attempts + 1, updated_at = now()
WHERE id = @id AND status = 'ticketing'
RETURNING confirm_attempts;

-- name: MarkTravelOrderTicketed :execrows
UPDATE travel_orders SET status = 'confirmed', ticket_ref = @ticket_ref, pnr = sqlc.narg('pnr'), confirmed_at = now(),
    attention_reason = NULL, resolved_by = sqlc.narg('resolved_by'), resolution_note = sqlc.narg('resolution_note'), updated_at = now()
WHERE id = @id AND status IN ('ticketing', 'needs_attention');

-- name: MarkTravelOrderFailed :execrows
UPDATE travel_orders SET status = 'failed', last_error = @last_error, attention_reason = NULL,
    resolved_by = sqlc.narg('resolved_by'), resolution_note = sqlc.narg('resolution_note'), updated_at = now()
WHERE id = @id AND status IN ('held', 'expired', 'ticketing', 'fare_changed', 'needs_attention');

-- name: MarkTravelOrderAttention :execrows
UPDATE travel_orders SET status = 'needs_attention', attention_reason = @reason, updated_at = now()
WHERE id = @id AND status IN ('ticketing', 'needs_attention', 'confirmed');

-- name: NoteTravelOrderError :exec
UPDATE travel_orders SET last_error = @last_error, status_checks = status_checks + sqlc.arg('checks')::int, updated_at = now()
WHERE id = @id;

-- name: MarkTravelOrderCancelled :execrows
UPDATE travel_orders SET status = @status, cancellation_charge_paise = @charge_paise, refund_paise = @refund_paise,
    cancelled_at = now(), attention_reason = NULL, updated_at = now()
WHERE id = @id AND status IN ('confirmed', 'needs_attention');

-- ---------- supplier calls & wallet ----------

-- name: InsertTravelCall :exec
INSERT INTO travel_calls (order_id, supplier, op, ref, outcome, error, duration_ms)
VALUES (sqlc.narg('order_id'), @supplier, @op, sqlc.narg('ref'), @outcome, sqlc.narg('error'), @duration_ms);

-- name: ListTravelCalls :many
SELECT * FROM travel_calls WHERE order_id = @order_id ORDER BY id;

-- name: ListRecentTravelCalls :many
SELECT * FROM travel_calls ORDER BY id DESC LIMIT @lim::int;

-- name: InsertWalletEntry :execrows
-- One ticket debit and one refund credit per order: a retry is a no-op.
INSERT INTO wallet_ledger (supplier, kind, amount_paise, order_id, supplier_balance_paise, note, created_by)
VALUES (@supplier, @kind, @amount_paise, sqlc.narg('order_id'), sqlc.narg('supplier_balance_paise'), @note, sqlc.narg('created_by'))
ON CONFLICT (order_id, kind) WHERE order_id IS NOT NULL DO NOTHING;

-- name: ListWalletLedger :many
SELECT * FROM wallet_ledger WHERE supplier = @supplier ORDER BY id DESC LIMIT @lim::int;

-- ---------- admin ----------

-- name: ListTravelOrdersAdmin :many
SELECT o.id, o.vertical, o.status, o.supplier, o.operator_name, o.origin, o.destination, o.departs_at, o.fare_paise, o.pnr, o.ticket_ref,
       o.attention_reason, o.confirm_attempts, o.status_checks, o.created_at, o.updated_at,
       b.id AS booking_id, b.code, b.status AS booking_status, b.total_paise, b.seat_count
FROM travel_orders o
JOIN bookings b ON b.travel_order_id = o.id
WHERE (sqlc.narg('status')::text IS NULL OR o.status = sqlc.narg('status')::text)
  AND (sqlc.narg('code')::text IS NULL OR b.code = sqlc.narg('code')::text)
  AND (sqlc.narg('vertical')::text IS NULL OR o.vertical = sqlc.narg('vertical')::text)
ORDER BY o.created_at DESC
LIMIT 200;

-- name: CountTravelOrdersByStatus :many
SELECT status, count(*)::int AS n FROM travel_orders GROUP BY status ORDER BY status;

-- ---------- reconciliation & purge ----------

-- name: ListOrdersToReconcile :many
-- Tickets still ahead (operator cancellations, schedule changes; flights a
-- little longer, for no-shows), and orders stuck between payment and ticket
-- for more than 10 minutes.
SELECT o.id FROM travel_orders o
WHERE (o.status = 'confirmed' AND o.departs_at > now() - CASE o.vertical WHEN 'flight' THEN interval '3 days' ELSE interval '1 day' END)
   OR (o.status IN ('ticketing', 'needs_attention') AND o.updated_at < now() - interval '10 minutes')
ORDER BY o.departs_at
LIMIT 500;

-- name: InsertReconRun :one
INSERT INTO travel_recon_runs DEFAULT VALUES RETURNING id;

-- name: FinishReconRun :exec
UPDATE travel_recon_runs SET finished_at = now(), checked = @checked, changed = @changed, errors = @errors, notes = @notes
WHERE id = @id;

-- name: ListReconRuns :many
SELECT * FROM travel_recon_runs ORDER BY id DESC LIMIT 20;

-- name: PurgeTravelPII :many
-- 90 days after travel: names, ID numbers and contact details are removed.
WITH due AS (
    SELECT o.id FROM travel_orders o
    WHERE o.arrives_at < @before::timestamptz AND o.pii_purged_at IS NULL
    ORDER BY o.arrives_at
    LIMIT 500
    FOR UPDATE SKIP LOCKED
), p AS (
    UPDATE travel_passengers SET name = 'Removed', id_type = NULL, id_number_enc = NULL, id_last4 = NULL
    WHERE order_id IN (SELECT id FROM due)
), fp AS (
    UPDATE flight_passengers SET first_name = 'Removed', last_name = 'Removed', dob_enc = NULL
    WHERE order_id IN (SELECT id FROM due)
)
UPDATE travel_orders SET contact_phone = NULL, contact_email = NULL, pii_purged_at = now(), updated_at = now()
WHERE id IN (SELECT id FROM due)
RETURNING id;

-- name: ListSettledOrdersToVerify :many
-- Orders we refunded in the last 2 days whose trip is still ahead: the
-- supplier must not have a live ticket for them.
SELECT o.id FROM travel_orders o
WHERE o.status IN ('failed', 'cancelled') AND o.confirm_attempts > 0
  AND o.departs_at > now() AND o.updated_at > now() - interval '2 days'
ORDER BY o.departs_at
LIMIT 500;
