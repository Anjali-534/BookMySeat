-- A booking is for a movie show or an event session (its "target").
-- bookings.target_id and show_seats.resource_id are whichever id is set, so
-- the seat queries below serve shows and seated sessions alike.

-- ---------- holds ----------

-- name: LockShowForBooking :one
-- Shared lock: holds can proceed in parallel, but a show cancellation
-- (FOR UPDATE) waits for them and vice versa.
SELECT s.id, s.partner_id, s.status, s.starts_at, p.status AS partner_status, p.convenience_fee_paise,
       m.title
FROM shows s JOIN partners p ON p.id = s.partner_id JOIN movies m ON m.id = s.movie_id
WHERE s.id = @id
FOR SHARE OF s;

-- name: LockSessionForBooking :one
SELECT es.id, es.partner_id, es.status, es.starts_at, es.seating_mode, es.screen_id,
       e.status AS event_status, e.title, p.status AS partner_status, p.convenience_fee_paise
FROM event_sessions es
JOIN events e   ON e.id = es.event_id
JOIN partners p ON p.id = es.partner_id
WHERE es.id = @id
FOR SHARE OF es;

-- name: LockShowSeats :many
-- Row locks in a fixed order (seat_id) so overlapping holds can't deadlock.
SELECT seat_id FROM show_seats
WHERE resource_id = @resource_id AND seat_id = ANY(@seat_ids::uuid[])
ORDER BY seat_id
FOR UPDATE;

-- name: HoldSeats :many
UPDATE show_seats SET status = 'held', booking_id = @booking_id, held_until = @held_until
WHERE resource_id = @resource_id AND seat_id = ANY(@seat_ids::uuid[])
  AND (status = 'available' OR (status = 'held' AND held_until < now()))
RETURNING seat_id;

-- name: GetSeatsWithPrices :many
SELECT st.id, st.row_label, st.seat_number, st.category, sp.price_paise
FROM seats st
JOIN shows s ON s.screen_id = st.screen_id AND s.id = @show_id
JOIN show_prices sp ON sp.show_id = s.id AND sp.category = st.category
WHERE st.id = ANY(@seat_ids::uuid[])
ORDER BY st.row_index, st.col_index;

-- name: GetSessionSeatsWithTypes :many
-- Seats of a seated session, each priced by the ticket type of its category.
SELECT st.id, st.row_label, st.seat_number, st.category,
       tt.id AS ticket_type_id, tt.name AS ticket_type_name, tt.price_paise, tt.gst_rate_bps,
       tt.per_order_max, tt.status AS ticket_type_status,
       (now() >= tt.sale_starts_at AND now() < tt.sale_ends_at)::bool AS on_sale
FROM seats st
JOIN event_sessions es ON es.screen_id = st.screen_id AND es.id = @session_id
JOIN ticket_types tt   ON tt.session_id = es.id AND tt.seat_category = st.category
WHERE st.id = ANY(@seat_ids::uuid[])
ORDER BY st.row_index, st.col_index;

-- name: GetTicketTypesForHold :many
SELECT id, name, price_paise, gst_rate_bps, per_order_max, status, sale_starts_at, sale_ends_at,
       (quota - sold - reserved)::int AS remaining, (screen_id IS NOT NULL)::bool AS seated
FROM ticket_types
WHERE session_id = @session_id AND id = ANY(@ids::uuid[])
ORDER BY id;

-- name: ReserveGATickets :execrows
-- GA hold: atomic, never oversells (the row lock serialises concurrent holds
-- and the WHERE re-checks the quota after the lock).
UPDATE ticket_types SET reserved = reserved + @n::int
WHERE id = @id AND session_id = @session_id AND screen_id IS NULL AND status = 'active'
  AND sold + reserved + @n::int <= quota
  AND now() >= sale_starts_at AND now() < sale_ends_at;

-- name: ConfirmGAReserved :execrows
-- Payment for a live hold: the reservation becomes a sale.
UPDATE ticket_types SET reserved = reserved - @n::int, sold = sold + @n::int
WHERE id = @id AND reserved >= @n::int;

-- name: SellGALate :execrows
-- Payment after the hold lapsed: sell again only if quota is left.
UPDATE ticket_types SET sold = sold + @n::int
WHERE id = @id AND sold + reserved + @n::int <= quota;

-- name: ReleaseGAReserved :exec
UPDATE ticket_types SET reserved = reserved - @n::int WHERE id = @id;

-- name: ReturnGASold :exec
UPDATE ticket_types SET sold = sold - @n::int WHERE id = @id;

-- name: CountGAItems :many
-- GA tickets per ticket type across bookings, in id order (the order every
-- counter update takes its row locks in, so two transactions can't deadlock).
SELECT ticket_type_id, count(*)::int AS n
FROM booking_items
WHERE booking_id = ANY(@booking_ids::uuid[]) AND item_type = 'ga_ticket'
GROUP BY ticket_type_id
ORDER BY ticket_type_id;

-- name: InsertBooking :one
INSERT INTO bookings (code, user_id, vertical, show_id, event_session_id, restaurant_slot_id, travel_order_id, partner_id, seat_count,
                      ticket_amount_paise, ticket_gst_paise, fee_paise, fee_gst_paise, total_paise, hold_expires_at)
VALUES (@code, @user_id, @vertical, sqlc.narg('show_id'), sqlc.narg('event_session_id'), sqlc.narg('restaurant_slot_id'), sqlc.narg('travel_order_id'), sqlc.narg('partner_id'), @seat_count,
        @ticket_amount_paise, @ticket_gst_paise, @fee_paise, @fee_gst_paise, @total_paise, @hold_expires_at)
RETURNING *;

-- name: InsertBookingItem :exec
INSERT INTO booking_items (booking_id, item_type, seat_id, ticket_type_id, seat_label, category,
                           price_paise, gst_rate_bps, gst_paise)
VALUES (@booking_id, @item_type, sqlc.narg('seat_id'), sqlc.narg('ticket_type_id'), @seat_label, @category,
        @price_paise, @gst_rate_bps, @gst_paise);

-- name: ListOtherPendingBookings :many
-- A user keeps at most one hold per show/session: older ones are released.
SELECT id FROM bookings
WHERE user_id = @user_id AND target_id = @target_id AND status = 'pending_payment' AND id <> @keep_id
ORDER BY id
FOR UPDATE;

-- name: FreeBookingSeats :many
-- Releases every seat still pointing at the booking (held or booked).
UPDATE show_seats SET status = 'available', booking_id = NULL, held_until = NULL
WHERE booking_id = @booking_id
RETURNING resource_id, seat_id;

-- name: SetBookingReleased :exec
UPDATE bookings SET status = 'released', updated_at = now()
WHERE id = @id AND status = 'pending_payment';

-- name: ExpireDueHolds :many
UPDATE bookings SET status = 'expired', updated_at = now()
WHERE id IN (
    SELECT id FROM bookings
    WHERE status = 'pending_payment' AND hold_expires_at < now()
    ORDER BY hold_expires_at
    LIMIT 500
    FOR UPDATE SKIP LOCKED
)
RETURNING id;

-- name: FreeSeatsForBookings :many
UPDATE show_seats SET status = 'available', booking_id = NULL, held_until = NULL
WHERE booking_id = ANY(@booking_ids::uuid[]) AND status = 'held'
RETURNING resource_id, seat_id;

-- ---------- confirmation ----------

-- name: GetBookingForUpdate :one
SELECT * FROM bookings WHERE id = @id FOR UPDATE;

-- name: ReacquireSeats :many
-- Takes the booking's seats as booked: its own live hold, or (late payment)
-- the same seats if they are free again.
UPDATE show_seats ss SET status = 'booked', booking_id = @booking_id, held_until = NULL
FROM booking_items bi
WHERE bi.booking_id = @booking_id AND bi.seat_id IS NOT NULL
  AND ss.resource_id = @resource_id AND ss.seat_id = bi.seat_id
  AND (ss.status = 'available' OR (ss.status = 'held' AND ss.held_until < now()) OR ss.booking_id = @booking_id)
RETURNING ss.seat_id;

-- name: ConfirmBooking :one
-- Every ticket becomes valid in the same statement.
WITH item_tickets AS (
    UPDATE booking_items SET ticket_status = 'valid' WHERE booking_id = @id AND ticket_status = 'none'
)
UPDATE bookings SET status = 'confirmed', ticket_status = 'valid', confirmed_at = now(), updated_at = now(),
    commission_paise = @commission_paise, commission_gst_paise = @commission_gst_paise,
    tcs_paise = @tcs_paise, tds_paise = @tds_paise, partner_net_paise = @partner_net_paise
WHERE bookings.id = @id
RETURNING *;

-- name: CancelBooking :one
-- Tickets not yet scanned are voided in the same statement.
WITH item_tickets AS (
    UPDATE booking_items SET ticket_status = 'void' WHERE booking_id = @id AND ticket_status IN ('none', 'valid')
)
UPDATE bookings SET status = 'cancelled', ticket_status = CASE WHEN bookings.ticket_status = 'none' THEN 'none' ELSE 'void' END,
    cancelled_at = now(), cancel_reason = @reason, updated_at = now()
WHERE bookings.id = @id
RETURNING *;

-- ---------- reads ----------

-- name: GetBookingForUser :one
SELECT b.*, t.starts_at, t.ends_at, t.language, t.format, t.status AS target_status,
       t.title, t.slug, t.poster_url, t.rating,
       t.venue_id, t.venue_name, t.venue_address, t.hall_name
FROM bookings b
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE b.id = @id AND b.user_id = @user_id;

-- name: GetSessionPolicy :one
SELECT cancellation_policy FROM event_sessions WHERE id = @id;

-- name: ListUserBookings :many
-- Every vertical together (movies, events, restaurant tables, bus), newest first.
SELECT b.id, b.code, b.vertical, b.status, b.seat_count, b.total_paise, b.created_at, b.hold_expires_at,
       t.starts_at, t.title, t.title AS movie_title, t.poster_url, t.venue_name, t.hall_name,
       (SELECT string_agg(bi.seat_label, ', ' ORDER BY bi.seat_label) FROM booking_items bi WHERE bi.booking_id = b.id)::text AS seats
FROM bookings b
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE b.user_id = @user_id AND b.status IN ('confirmed', 'cancelled', 'pending_payment', 'processing')
ORDER BY b.created_at DESC
LIMIT 100;

-- name: ListBookingItems :many
SELECT id, item_type, seat_id, ticket_type_id, seat_label, category, price_paise, gst_rate_bps, gst_paise,
       ticket_status, checked_in_at
FROM booking_items WHERE booking_id = @booking_id ORDER BY seat_label;

-- name: ListBookingIDsForTarget :many
SELECT id FROM bookings WHERE target_id = @target_id AND status IN ('confirmed', 'pending_payment') ORDER BY created_at;

-- ---------- check-in ----------

-- name: GetBookingForCheckin :one
-- Looked up by code (typed), always within the partner.
SELECT b.id, b.code, b.vertical, b.status, b.ticket_status, b.seat_count, b.checked_in_at, t.starts_at, t.ends_at,
       t.title, t.hall_name, t.venue_id, t.venue_name,
       (SELECT string_agg(bi.seat_label, ', ' ORDER BY bi.seat_label) FROM booking_items bi WHERE bi.booking_id = b.id)::text AS seats
FROM bookings b
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE b.partner_id = @partner_id::uuid
  AND (b.id = sqlc.narg('id')::uuid OR b.code = sqlc.narg('code')::text);

-- name: GetTicketForCheckin :one
-- One ticket from a verified QR, joined to its booking, show/session and
-- venue. Not filtered by partner, so the gate can answer "wrong venue".
SELECT bi.id AS ticket_id, bi.item_type, bi.seat_label, bi.ticket_status, bi.checked_in_at,
       b.id AS booking_id, b.code, b.vertical, b.status AS booking_status, b.partner_id, t.starts_at, t.ends_at,
       t.title, t.hall_name, t.venue_id, t.venue_name
FROM booking_items bi
JOIN bookings b ON b.id = bi.booking_id
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE bi.id = @id;

-- name: CheckInTicket :one
-- Atomic: only one scan can move a ticket from valid to used. The booking
-- keeps the time of its first scan (it blocks cancellation).
WITH t AS (
    UPDATE booking_items bi SET ticket_status = 'used', checked_in_at = now(), checked_in_by = @by
    FROM bookings b
    WHERE bi.id = @id AND bi.ticket_status = 'valid' AND b.id = bi.booking_id AND b.partner_id = @partner_id::uuid
    RETURNING bi.booking_id, bi.checked_in_at
), bk AS (
    UPDATE bookings SET checked_in_at = COALESCE(bookings.checked_in_at, t.checked_in_at),
        checked_in_by = COALESCE(bookings.checked_in_by, @by), updated_at = now()
    FROM t WHERE bookings.id = t.booking_id
    RETURNING bookings.id
)
SELECT t.checked_in_at FROM t;

-- name: ListValidTicketsForBooking :many
-- Typed booking code, step 1: the tickets that a confirm would admit.
SELECT id, seat_label FROM booking_items
WHERE booking_id = @booking_id AND ticket_status = 'valid'
ORDER BY seat_label;

-- name: CheckInBookingSeats :many
-- Typed booking code, step 2 (gate staff tapped Confirm): admit exactly the
-- listed tickets of this booking, each atomically. A ticket scanned in
-- between is no longer 'valid', so it is skipped, never admitted twice.
WITH t AS (
    UPDATE booking_items bi SET ticket_status = 'used', checked_in_at = now(), checked_in_by = @by
    FROM bookings b
    WHERE bi.booking_id = @booking_id AND bi.id = ANY(@ticket_ids::uuid[]) AND bi.ticket_status = 'valid'
      AND b.id = bi.booking_id AND b.partner_id = @partner_id::uuid
    RETURNING bi.seat_label, bi.checked_in_at
), bk AS (
    UPDATE bookings SET checked_in_at = COALESCE(checked_in_at, now()), checked_in_by = COALESCE(checked_in_by, @by), updated_at = now()
    WHERE id = @booking_id AND EXISTS (SELECT 1 FROM t)
    RETURNING id
)
SELECT seat_label, checked_in_at FROM t ORDER BY seat_label;

-- name: AdmissionCounts :many
-- Gate counter: admitted / total tickets for each of today's shows and
-- sessions at one venue (IST day).
SELECT t.target_id, t.vertical, t.title, t.hall_name, t.starts_at,
       count(bi.id) FILTER (WHERE bi.ticket_status = 'used')::int AS admitted,
       count(bi.id) FILTER (WHERE bi.ticket_status IN ('valid', 'used'))::int AS total
FROM booking_targets t
LEFT JOIN bookings b ON b.target_id = t.target_id AND b.vertical = t.vertical AND b.status = 'confirmed'
LEFT JOIN booking_items bi ON bi.booking_id = b.id
WHERE t.partner_id = @partner_id AND t.venue_id = @venue_id AND t.status <> 'cancelled'
  AND (t.starts_at AT TIME ZONE 'Asia/Kolkata')::date = (now() AT TIME ZONE 'Asia/Kolkata')::date
GROUP BY t.target_id, t.vertical, t.title, t.hall_name, t.starts_at
-- Restaurant slots only when someone booked them (a day has many slots).
HAVING t.vertical <> 'restaurant' OR count(bi.id) > 0
ORDER BY t.starts_at;

-- name: GetVenueName :one
SELECT name FROM venues WHERE id = @id;

-- name: GetBookingNotifyInfo :one
SELECT b.id, b.code, b.vertical, b.user_id, b.status, b.ticket_status, b.seat_count, b.travel_order_id, t.starts_at, t.ends_at,
       t.title, t.venue_name, t.venue_address, t.hall_name, u.phone AS user_phone,
       (SELECT string_agg(bi.seat_label, ', ' ORDER BY bi.seat_label) FROM booking_items bi WHERE bi.booking_id = b.id)::text AS seats
FROM bookings b
JOIN users u ON u.id = b.user_id
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE b.id = @id;

-- name: GetBookingByCodeAdmin :one
SELECT b.*, u.phone AS user_phone, t.title AS movie_title, t.starts_at, t.venue_name
FROM bookings b
JOIN users u ON u.id = b.user_id
JOIN booking_targets t ON t.target_id = b.target_id AND t.vertical = b.vertical
WHERE b.code = @code;
