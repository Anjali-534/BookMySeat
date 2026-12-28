-- name: CountOverlappingShows :one
-- Shows on the screen overlapping [new start - gap, new end + gap).
SELECT count(*) FROM shows
WHERE screen_id = @screen_id AND status <> 'cancelled'
  AND starts_at < @window_end AND ends_at > @window_start;

-- name: CreateShow :one
INSERT INTO shows (partner_id, screen_id, movie_id, starts_at, ends_at, language, format, created_by)
VALUES (@partner_id, @screen_id, @movie_id, @starts_at, @ends_at, @language, @format, @created_by)
RETURNING *;

-- name: InsertShowPrice :exec
INSERT INTO show_prices (show_id, category, price_paise) VALUES (@show_id, @category, @price_paise);

-- name: CreateShowSeats :execrows
INSERT INTO show_seats (show_id, seat_id)
SELECT @show_id, id FROM seats WHERE screen_id = @screen_id;

-- name: ListPartnerShows :many
SELECT s.id, s.starts_at, s.ends_at, s.language, s.format, s.status,
       m.title AS movie_title, sc.name AS screen_name, v.name AS venue_name, sc.seat_count,
       (SELECT count(*) FROM show_seats ss WHERE ss.resource_id = s.id AND ss.status = 'booked')::int AS seats_booked,
       (SELECT coalesce(sum(b.ticket_amount_paise), 0) FROM bookings b
          WHERE b.target_id = s.id AND b.status = 'confirmed')::bigint AS ticket_sales_paise
FROM shows s
JOIN movies m   ON m.id = s.movie_id
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id
WHERE s.partner_id = @partner_id AND s.starts_at >= @from_ts
ORDER BY s.starts_at
LIMIT 200;

-- name: GetPartnerShow :one
SELECT * FROM shows WHERE id = @id AND partner_id = @partner_id;

-- name: CancelShow :one
UPDATE shows SET status = 'cancelled', cancel_reason = @reason
WHERE id = @id AND partner_id = @partner_id AND status = 'scheduled' AND starts_at > now()
RETURNING id;

-- name: CompleteEndedShows :many
UPDATE shows SET status = 'completed'
WHERE status = 'scheduled' AND ends_at < now()
RETURNING id;

-- name: ListUnsettledCompletedShows :many
-- Safety net in case a settle_show job was lost. Partners whose payouts are
-- on hold are skipped; re-verifying their bank details queues them.
SELECT s.id FROM shows s JOIN partners p ON p.id = s.partner_id
WHERE s.status = 'completed' AND s.settled_at IS NULL AND s.ends_at < now() - interval '10 minutes'
  AND p.payout_status = 'active'
LIMIT 100;

-- name: MarkShowSettled :exec
UPDATE shows SET settled_at = now() WHERE id = @id;

-- name: ListShowBookingsForPartner :many
SELECT b.id, b.code, b.status, b.seat_count, b.ticket_amount_paise, b.confirmed_at, b.checked_in_at,
       (SELECT string_agg(bi.seat_label, ', ' ORDER BY bi.seat_label) FROM booking_items bi WHERE bi.booking_id = b.id)::text AS seats
FROM bookings b
WHERE b.target_id = @show_id AND b.partner_id = @partner_id::uuid AND b.status IN ('confirmed', 'cancelled')
ORDER BY b.confirmed_at NULLS LAST;

-- name: GetShowForUpdate :one
SELECT * FROM shows WHERE id = @id FOR UPDATE;

-- name: ShowIsOpen :one
SELECT EXISTS (
    SELECT 1 FROM shows s JOIN partners p ON p.id = s.partner_id
    WHERE s.id = @id AND s.status = 'scheduled' AND p.status = 'approved' AND s.starts_at > now() - interval '3 hours'
);
