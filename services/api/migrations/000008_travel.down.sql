-- Reverts Phase 3A. Bus bookings, their payments, refunds and notifications
-- are deleted (they can't exist without travel_orders).

DROP VIEW booking_targets;
CREATE VIEW booking_targets AS
SELECT s.id AS target_id, 'movie'::text AS vertical, s.partner_id, s.starts_at, s.ends_at, s.status,
       m.title, m.slug, m.poster_url, m.certificate AS rating, s.language, s.format,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address, v.city_id,
       sc.name AS hall_name
FROM shows s
JOIN movies m   ON m.id = s.movie_id
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id
UNION ALL
SELECT es.id, 'event'::text, es.partner_id, es.starts_at, es.ends_at, es.status,
       e.title, e.slug, e.poster_url,
       (CASE WHEN e.age_limit > 0 THEN e.age_limit::text || '+' ELSE 'All ages' END)::text,
       e.language, (CASE es.seating_mode WHEN 'ga' THEN 'General admission' ELSE 'Seated' END)::text,
       v.id, v.name, v.address, v.city_id,
       COALESCE(sc.name, v.name)
FROM event_sessions es
JOIN events e        ON e.id = es.event_id
JOIN venues v        ON v.id = es.venue_id
LEFT JOIN screens sc ON sc.id = es.screen_id
UNION ALL
SELECT rs.id, 'restaurant'::text, rs.partner_id, rs.starts_at, rs.ends_at, rs.status,
       r.name, r.slug, r.photos[1],
       (CASE WHEN r.veg_only THEN 'Pure veg' ELSE '' END)::text,
       ''::text, 'Table reservation'::text,
       v.id, v.name, v.address, v.city_id,
       'Table reservation'::text
FROM restaurant_slots rs
JOIN restaurants r ON r.id = rs.restaurant_id
JOIN venues v      ON v.id = r.venue_id;

DELETE FROM notifications WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'bus');
DELETE FROM refunds WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'bus');
DELETE FROM stray_payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'bus');
DELETE FROM payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'bus');
DELETE FROM booking_items WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'bus');
DELETE FROM bookings WHERE vertical = 'bus';

ALTER TABLE refunds DROP CONSTRAINT refunds_reason_check;
ALTER TABLE refunds ADD CONSTRAINT refunds_reason_check CHECK (reason IN (
    'user_cancel', 'show_cancelled', 'late_payment', 'duplicate_payment', 'amount_mismatch', 'admin'));

ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR
    (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL) OR
    (item_type = 'reservation' AND seat_id IS NULL AND ticket_type_id IS NULL));
ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket', 'reservation'));

UPDATE bookings SET status = 'confirmed' WHERE status = 'processing';
ALTER TABLE bookings DROP CONSTRAINT bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check CHECK (status IN ('pending_payment', 'confirmed', 'expired', 'cancelled', 'released'));
UPDATE bookings SET cancel_reason = 'admin' WHERE cancel_reason IN ('ticket_failed', 'operator_cancelled');
ALTER TABLE bookings DROP CONSTRAINT bookings_cancel_reason_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_cancel_reason_check CHECK (cancel_reason IN ('user', 'show_cancelled', 'late_payment', 'amount_mismatch', 'admin'));

ALTER TABLE bookings DROP COLUMN target_id;
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings DROP COLUMN travel_order_id;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND event_session_id IS NULL AND restaurant_slot_id IS NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND show_id IS NULL AND restaurant_slot_id IS NULL) OR
    (vertical = 'restaurant' AND restaurant_slot_id IS NOT NULL AND show_id IS NULL AND event_session_id IS NULL));
ALTER TABLE bookings ALTER COLUMN partner_id SET NOT NULL;
ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event', 'restaurant'));
ALTER TABLE bookings ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id, restaurant_slot_id)) STORED;
CREATE INDEX bookings_target_idx ON bookings(target_id, status);

DROP TABLE travel_recon_runs;
DROP TABLE wallet_ledger;
DROP TABLE travel_calls;
DROP TABLE travel_passengers;
DROP TABLE travel_orders;
DROP TABLE travel_fee_settings;
