-- Removes Phase 2A. Event bookings, payments and tickets are deleted.
DROP VIEW booking_targets;

DELETE FROM route_transfers WHERE event_session_id IS NOT NULL;
DROP INDEX route_transfers_target_idx;
ALTER TABLE route_transfers DROP CONSTRAINT route_transfers_one_target, DROP COLUMN target_id, DROP COLUMN event_session_id;
ALTER TABLE route_transfers ALTER COLUMN show_id SET NOT NULL;
CREATE INDEX route_transfers_show_idx ON route_transfers(show_id, status);

DELETE FROM settlements WHERE event_session_id IS NOT NULL;
ALTER TABLE settlements DROP CONSTRAINT settlements_one_target, DROP CONSTRAINT settlements_target_uq,
    DROP COLUMN target_id, DROP COLUMN event_session_id;
ALTER TABLE settlements ALTER COLUMN show_id SET NOT NULL;

DELETE FROM notifications WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
DELETE FROM refunds WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
DELETE FROM stray_payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
DELETE FROM payments WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
UPDATE show_seats SET booking_id = NULL, status = 'available', held_until = NULL
WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
DELETE FROM booking_items WHERE booking_id IN (SELECT id FROM bookings WHERE vertical = 'event');
DELETE FROM bookings WHERE vertical = 'event';

DROP INDEX booking_items_ticket_type_idx;
DROP INDEX booking_items_booking_idx;
DROP INDEX booking_items_seat_uq;
ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check,
    DROP COLUMN gst_paise, DROP COLUMN gst_rate_bps, DROP COLUMN ticket_type_id, DROP COLUMN item_type;
ALTER TABLE booking_items ALTER COLUMN seat_id SET NOT NULL;
ALTER TABLE booking_items DROP CONSTRAINT booking_items_pkey;
ALTER TABLE booking_items ADD CONSTRAINT booking_seats_pkey PRIMARY KEY (booking_id, seat_id);
ALTER TABLE booking_items ADD CONSTRAINT booking_seats_id_key UNIQUE (id);
ALTER TABLE booking_items RENAME TO booking_seats;

DROP INDEX bookings_target_idx;
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check, DROP COLUMN target_id,
    DROP COLUMN event_session_id, DROP COLUMN vertical;
ALTER TABLE bookings ALTER COLUMN show_id SET NOT NULL;
CREATE INDEX bookings_show_idx ON bookings(show_id, status);

DELETE FROM show_seats WHERE session_id IS NOT NULL;
ALTER TABLE show_seats DROP CONSTRAINT show_seats_pkey;
ALTER TABLE show_seats DROP CONSTRAINT show_seats_one_owner, DROP COLUMN resource_id, DROP COLUMN session_id;
ALTER TABLE show_seats ALTER COLUMN show_id SET NOT NULL;
ALTER TABLE show_seats ADD PRIMARY KEY (show_id, seat_id);

DROP TABLE banners;
DROP TABLE ticket_types;
DROP TABLE event_sessions;
DROP TABLE event_revisions;
DROP TABLE events;
DROP TABLE event_categories;
DROP TABLE gst_rates;

ALTER TABLE show_prices DROP CONSTRAINT show_prices_category_format;
ALTER TABLE show_prices ADD CONSTRAINT show_prices_category_check CHECK (category IN ('classic', 'premium', 'recliner'));
ALTER TABLE seats DROP CONSTRAINT seats_category_fkey;
ALTER TABLE seats ADD CONSTRAINT seats_category_check CHECK (category IN ('classic', 'premium', 'recliner'));
DROP TABLE layout_categories;

ALTER TABLE venues DROP COLUMN lng, DROP COLUMN lat, DROP COLUMN capacity, DROP COLUMN venue_type;
