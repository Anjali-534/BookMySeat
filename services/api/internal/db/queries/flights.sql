-- Flights (Phase 3B). See migrations/000010_flights.up.sql. The order itself
-- is a travel_orders row: see travel.sql.

-- name: InsertFlightOrder :exec
INSERT INTO flight_orders (order_id, instant, cabin, fare_name, carrier_code, from_code, to_code, adults, children, infants,
    segments, legs, baggage, fares)
VALUES (@order_id, @instant, @cabin, @fare_name, @carrier_code, @from_code, @to_code, @adults, @children, @infants,
    @segments, @legs, @baggage, @fares);

-- name: InsertFlightPassenger :exec
INSERT INTO flight_passengers (id, order_id, position, pax_type, title, first_name, last_name, dob_enc, fare_paise)
VALUES (@id, @order_id, @position, @pax_type, @title, @first_name, @last_name, sqlc.narg('dob_enc'), @fare_paise);

-- name: GetFlightOrder :one
-- Changed only under the travel_orders row lock.
SELECT * FROM flight_orders WHERE order_id = @order_id;

-- name: ListFlightPassengers :many
-- For the customer and admins: never the sealed date of birth.
SELECT position, pax_type, title, first_name, last_name, fare_paise, ticket_number
FROM flight_passengers WHERE order_id = @order_id ORDER BY position;

-- name: ListFlightPassengersForTicketing :many
SELECT id, pax_type, title, first_name, last_name, dob_enc
FROM flight_passengers WHERE order_id = @order_id ORDER BY position;

-- name: NoteFlightRefusal :exec
-- The airline definitely booked nothing: the next attempt may go ahead.
UPDATE flight_orders f SET refused_attempts = o.confirm_attempts
FROM travel_orders o WHERE o.id = f.order_id AND f.order_id = @order_id;

-- name: SetFlightFare :exec
UPDATE flight_orders SET fares = @fares, reprices = reprices + 1 WHERE order_id = @order_id;

-- name: SetTravelOrderFare :exec
UPDATE travel_orders SET fare_paise = @fare_paise, gst_rate_bps = @gst_rate_bps, gst_paise = @gst_paise,
    supplier_net_paise = @supplier_net_paise, cancellation_policy = @cancellation_policy, updated_at = now()
WHERE id = @id;

-- name: SetFlightPassengerFare :exec
UPDATE flight_passengers SET fare_paise = @fare_paise WHERE order_id = @order_id AND position = @position;

-- name: SetFlightItemFare :exec
UPDATE booking_items SET price_paise = @price_paise, gst_rate_bps = @gst_rate_bps, gst_paise = @gst_paise
WHERE booking_id = @booking_id AND item_type = 'flight_pax' AND seat_label = @label;

-- name: SetBookingFare :exec
UPDATE bookings SET ticket_amount_paise = n.fare, ticket_gst_paise = @ticket_gst_paise,
    total_paise = n.fare + fee_paise + fee_gst_paise, updated_at = now()
FROM (SELECT @ticket_amount_paise::bigint AS fare) n
WHERE id = @id;

-- name: SetTravelOrderNet :exec
UPDATE travel_orders SET supplier_net_paise = @supplier_net_paise WHERE id = @id;

-- name: SetTravelOrderPNR :exec
UPDATE travel_orders SET pnr = sqlc.narg('pnr') WHERE id = @id;

-- name: AskFlightTopUp :execrows
WITH o AS (
    UPDATE travel_orders SET status = 'fare_changed', updated_at = now()
    WHERE id = @order_id AND status = 'ticketing'
    RETURNING id
)
UPDATE flight_orders SET topup_order_id = @topup_order_id, topup_paise = @topup_paise, topup_expires_at = @topup_expires_at, requote = @requote
WHERE order_id IN (SELECT id FROM o);

-- name: ResumeFlightTicketing :execrows
UPDATE travel_orders SET status = 'ticketing', updated_at = now() WHERE id = @id AND status = 'fare_changed';

-- name: SetFlightTicketNumber :exec
UPDATE flight_passengers SET ticket_number = @ticket_number WHERE order_id = @order_id AND position = @position;

-- name: SetFlightRefund :exec
UPDATE flight_orders SET refund_breakdown = @refund_breakdown WHERE order_id = @order_id;

-- name: SetFlightSchedule :exec
WITH o AS (
    UPDATE travel_orders SET departs_at = @departs_at, arrives_at = @arrives_at, updated_at = now() WHERE id = @order_id
)
UPDATE flight_orders SET legs = @legs, free_cancel = @free_cancel WHERE order_id = @order_id;

-- name: InsertFlightScheduleChange :one
INSERT INTO flight_schedule_changes (order_id, old_legs, new_legs, free_cancel)
VALUES (@order_id, @old_legs, @new_legs, @free_cancel)
RETURNING id;

-- name: ListFlightScheduleChanges :many
SELECT * FROM flight_schedule_changes WHERE order_id = @order_id ORDER BY id;

-- name: MarkFlightNoShow :execrows
UPDATE flight_orders SET no_show_at = now() WHERE order_id = @order_id AND no_show_at IS NULL;

-- ---------- refunds across several payments ----------

-- name: ListRefundablePayments :many
-- What is left to refund on each captured payment, newest first. Payments
-- already sent back whole (late, wrong amount) are not counted.
SELECT p.provider_payment_id::text AS provider_payment_id,
       (p.amount_paise - COALESCE((SELECT sum(r.amount_paise) FROM refunds r WHERE r.provider_payment_id = p.provider_payment_id), 0))::bigint AS left_paise
FROM payments p
WHERE p.booking_id = @booking_id AND p.status = 'captured' AND p.provider_payment_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM refunds r WHERE r.provider_payment_id = p.provider_payment_id AND r.reason IN ('late_payment', 'amount_mismatch'))
ORDER BY p.created_at DESC;

-- name: GetPaymentByOrder :one
SELECT * FROM payments WHERE provider_order_id = @provider_order_id;

-- name: ListUnpaidFlightRefunds :many
-- Not with the customer yet: refused by the gateway, or old enough that the
-- deadline may be near (10 working days are at least 12 calendar days).
SELECT r.id, r.amount_paise, r.reason, r.status, r.last_error, r.created_at, b.code, b.travel_order_id
FROM refunds r
JOIN bookings b ON b.id = r.booking_id
WHERE b.vertical = 'flight' AND r.status <> 'processed'
  AND (r.status = 'failed' OR r.created_at < @before::timestamptz)
ORDER BY r.created_at
LIMIT 500;

-- name: CloseProcessedRefundAlerts :execrows
UPDATE ops_alerts a SET resolved_at = now(), resolution_note = 'The refund was processed'
FROM refunds r
WHERE a.kind = 'refund_overdue' AND a.resolved_at IS NULL AND r.id::text = a.key AND r.status = 'processed';
