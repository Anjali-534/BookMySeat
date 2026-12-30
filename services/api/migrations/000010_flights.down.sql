-- Reverts Phase 3B. Flight bookings, their payments, refunds and
-- notifications are deleted (they can't exist without flight_orders).

DELETE FROM notifications WHERE kind IN ('flight_fare_changed', 'flight_schedule_changed') OR booking_id IN (SELECT id FROM bookings WHERE vertical = 'flight');
DELETE FROM refunds WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'flight');
DELETE FROM stray_payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'flight');
DELETE FROM payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'flight');
DELETE FROM booking_items WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'flight');
DELETE FROM bookings WHERE vertical = 'flight';
DELETE FROM ops_alerts WHERE kind = 'refund_overdue';
DELETE FROM wallet_ledger WHERE order_id IN (SELECT id FROM travel_orders WHERE vertical = 'flight');
DROP TABLE flight_schedule_changes;
DROP TABLE flight_passengers;
DROP TABLE flight_orders;
DELETE FROM travel_orders WHERE vertical = 'flight';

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
JOIN venues v      ON v.id = r.venue_id
UNION ALL
SELECT o.id, 'bus'::text, '00000000-0000-0000-0000-000000000000'::uuid, o.departs_at, o.arrives_at,
       (CASE WHEN o.status IN ('cancelled', 'operator_cancelled', 'failed', 'expired') THEN 'cancelled'
             WHEN o.arrives_at < now() THEN 'completed' ELSE 'scheduled' END)::text,
       (o.origin || ' → ' || o.destination)::text, ''::text, NULL::text,
       o.operator_name, ''::text, o.bus_type,
       '00000000-0000-0000-0000-000000000000'::uuid, (o.boarding_point->>'name')::text, (o.boarding_point->>'address')::text,
       '00000000-0000-0000-0000-000000000000'::uuid,
       o.operator_name
FROM travel_orders o;

ALTER TABLE ops_alerts DROP CONSTRAINT ops_alerts_kind_check;
ALTER TABLE ops_alerts ADD CONSTRAINT ops_alerts_kind_check CHECK (kind IN ('needs_attention', 'wallet_low', 'recon_mismatch'));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed',
    'partner_reservation_new', 'partner_reservation_cancelled', 'partner_reservation_refunded', 'ops_alert'));

ALTER TABLE refunds DROP CONSTRAINT refunds_reason_check;
ALTER TABLE refunds ADD CONSTRAINT refunds_reason_check CHECK (reason IN (
    'user_cancel', 'show_cancelled', 'late_payment', 'duplicate_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled'));

ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR
    (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL) OR
    (item_type IN ('reservation', 'bus_seat') AND seat_id IS NULL AND ticket_type_id IS NULL));

ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket', 'reservation', 'bus_seat'));

ALTER TABLE bookings DROP CONSTRAINT bookings_cancel_reason_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_cancel_reason_check CHECK (cancel_reason IN (
    'user', 'show_cancelled', 'late_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled'));

ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND num_nonnulls(event_session_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND num_nonnulls(show_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'restaurant' AND restaurant_slot_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'bus' AND travel_order_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, restaurant_slot_id, partner_id) = 0));

ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event', 'restaurant', 'bus'));

ALTER TABLE travel_orders DROP CONSTRAINT travel_orders_status_check;
ALTER TABLE travel_orders ADD CONSTRAINT travel_orders_status_check CHECK (status IN (
    'held', 'expired', 'ticketing', 'confirmed', 'failed', 'needs_attention', 'cancelled', 'operator_cancelled'));
ALTER TABLE travel_orders DROP CONSTRAINT travel_orders_vertical_check;
ALTER TABLE travel_orders ADD CONSTRAINT travel_orders_vertical_check CHECK (vertical IN ('bus'));
