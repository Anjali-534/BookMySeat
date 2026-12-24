-- Reverts Phase 2B. Restaurant bookings, settlements and transfers are
-- deleted (they can't exist without the restaurant tables).

DROP INDEX IF EXISTS events_title_trgm_idx;
DROP INDEX IF EXISTS events_search_idx;
ALTER TABLE events DROP COLUMN IF EXISTS search_tsv;
DROP INDEX IF EXISTS movies_title_trgm_idx;
DROP INDEX IF EXISTS movies_search_idx;
ALTER TABLE movies DROP COLUMN IF EXISTS search_tsv;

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
LEFT JOIN screens sc ON sc.id = es.screen_id;

DELETE FROM notifications WHERE kind LIKE 'partner_reservation_%'
    OR booking_id IN (SELECT id FROM bookings WHERE vertical = 'restaurant');
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed'));

DELETE FROM route_transfers WHERE restaurant_slot_id IS NOT NULL;
ALTER TABLE route_transfers DROP COLUMN target_id;
ALTER TABLE route_transfers DROP CONSTRAINT route_transfers_one_target;
ALTER TABLE route_transfers DROP COLUMN restaurant_slot_id;
ALTER TABLE route_transfers ADD CONSTRAINT route_transfers_one_target CHECK (num_nonnulls(show_id, event_session_id) = 1);
ALTER TABLE route_transfers ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
CREATE INDEX route_transfers_target_idx ON route_transfers(target_id, status);

DELETE FROM settlements WHERE restaurant_slot_id IS NOT NULL;
ALTER TABLE settlements DROP COLUMN target_id;
ALTER TABLE settlements DROP CONSTRAINT settlements_one_target;
ALTER TABLE settlements DROP COLUMN restaurant_slot_id;
ALTER TABLE settlements ADD CONSTRAINT settlements_one_target CHECK (num_nonnulls(show_id, event_session_id) = 1);
ALTER TABLE settlements ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
ALTER TABLE settlements ADD CONSTRAINT settlements_target_uq UNIQUE (target_id);

DROP TABLE reservation_views;
DROP TABLE reservations;
DELETE FROM refunds WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'restaurant');
DELETE FROM stray_payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'restaurant');
DELETE FROM payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'restaurant');
DELETE FROM bookings WHERE vertical = 'restaurant';

ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL));
ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket'));

ALTER TABLE bookings DROP COLUMN target_id;
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings DROP COLUMN restaurant_slot_id;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND event_session_id IS NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND show_id IS NULL));
ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event'));
ALTER TABLE bookings ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
CREATE INDEX bookings_target_idx ON bookings(target_id, status);

DROP TABLE restaurant_slots;
DROP TABLE slot_overrides;
DROP TABLE slot_rules;
DROP TABLE restaurant_revisions;
DROP TABLE restaurants;
DROP TABLE cuisines;
DROP FUNCTION text_array_words(text[]);
-- pg_trgm is left installed (harmless; other objects may use it).
