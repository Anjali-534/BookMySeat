-- Phase 3B: flights (one-way, domestic).
--
-- * A flight booking is a bookings row (vertical 'flight') on a travel_orders
--   row, like a bus booking, so payment, ticketing, refunds, alerts and
--   reconciliation are shared. flight_orders holds what only flights have.
--   In travel_orders a flight uses: trip_id = the offer, block_key = the
--   airline hold (or our own reference when the fare can't be held),
--   bus_type = "cabin, fare name", boarding/dropping_point = the airports,
--   cancellation_policy = the fare rules.
-- * fare_changed: paid, but the fare rose before ticketing. The customer has
--   10 minutes to pay the difference (a second payments row,
--   flight_orders.topup_order_id), otherwise everything is refunded.
-- * flight_passengers: names as on the ID. Only children and infants give a
--   date of birth, sealed with TRAVEL_PII_KEY. Purged 90 days after travel.
-- * flight_schedule_changes: every change the airline made, however small.

ALTER TABLE travel_orders DROP CONSTRAINT travel_orders_vertical_check;
ALTER TABLE travel_orders ADD CONSTRAINT travel_orders_vertical_check CHECK (vertical IN ('bus', 'flight'));
ALTER TABLE travel_orders DROP CONSTRAINT travel_orders_status_check;
ALTER TABLE travel_orders ADD CONSTRAINT travel_orders_status_check CHECK (status IN (
    'held', 'expired', 'ticketing', 'fare_changed', 'confirmed', 'failed', 'needs_attention', 'cancelled', 'operator_cancelled'));

CREATE TABLE flight_orders (
    order_id           uuid PRIMARY KEY REFERENCES travel_orders(id) ON DELETE CASCADE,
    instant            boolean NOT NULL,        -- the fare couldn't be held: booked at ticketing
    cabin              text NOT NULL CHECK (cabin IN ('economy', 'premium_economy', 'business')),
    fare_name          text NOT NULL,
    carrier_code       text NOT NULL,
    from_code          text NOT NULL,
    to_code            text NOT NULL,
    adults             int NOT NULL CHECK (adults BETWEEN 1 AND 9),
    children           int NOT NULL CHECK (children BETWEEN 0 AND 8),
    infants            int NOT NULL CHECK (infants BETWEEN 0 AND 9),
    segments           jsonb NOT NULL,          -- the itinerary as booked
    legs               jsonb NOT NULL,          -- current times, one per segment
    baggage            jsonb NOT NULL,
    fares              jsonb NOT NULL,          -- one per passenger, as bought
    -- ticketing. refused_attempts: the last attempt the airline definitely
    -- refused, so the next one may go ahead without asking Status first.
    refused_attempts   int NOT NULL DEFAULT 0,
    reprices           int NOT NULL DEFAULT 0,
    -- the fare rose after payment
    topup_order_id     text UNIQUE,             -- payments.provider_order_id
    topup_paise        bigint,
    topup_expires_at   timestamptz,
    requote            jsonb,                   -- the new offer
    -- after ticketing
    free_cancel        boolean NOT NULL DEFAULT false,  -- schedule change: full refund on offer
    refund_breakdown   jsonb,
    no_show_at         timestamptz,
    CHECK (infants <= adults AND adults + children <= 9)
);

CREATE TABLE flight_passengers (
    id             uuid PRIMARY KEY,
    order_id       uuid NOT NULL REFERENCES travel_orders(id) ON DELETE CASCADE,
    position       int NOT NULL,
    pax_type       text NOT NULL CHECK (pax_type IN ('adult', 'child', 'infant')),
    title          text NOT NULL CHECK (title IN ('Mr', 'Mrs', 'Ms', 'Mstr', 'Miss')),
    first_name     text NOT NULL,
    last_name      text NOT NULL,
    dob_enc        bytea,          -- children and infants; never returned
    fare_paise     bigint NOT NULL,
    ticket_number  text,
    UNIQUE (order_id, position)
);

CREATE TABLE flight_schedule_changes (
    id             bigserial PRIMARY KEY,
    order_id       uuid NOT NULL REFERENCES travel_orders(id) ON DELETE CASCADE,
    old_legs       jsonb NOT NULL,
    new_legs       jsonb NOT NULL,
    free_cancel    boolean NOT NULL,   -- a full refund was offered with it
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX flight_schedule_changes_order_idx ON flight_schedule_changes(order_id, id);

-- ---------- bookings, refunds, notifications, alerts ----------

ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event', 'restaurant', 'bus', 'flight'));
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND num_nonnulls(event_session_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND num_nonnulls(show_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'restaurant' AND restaurant_slot_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical IN ('bus', 'flight') AND travel_order_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, restaurant_slot_id, partner_id) = 0));
ALTER TABLE bookings DROP CONSTRAINT bookings_cancel_reason_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_cancel_reason_check CHECK (cancel_reason IN (
    'user', 'show_cancelled', 'late_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled',
    'fare_changed', 'schedule_change'));

ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket', 'reservation', 'bus_seat', 'flight_pax'));
ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR
    (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL) OR
    (item_type IN ('reservation', 'bus_seat', 'flight_pax') AND seat_id IS NULL AND ticket_type_id IS NULL));

-- fare_drop: the fare fell before ticketing. no_show: airport fees and taxes
-- of passengers who didn't board.
ALTER TABLE refunds DROP CONSTRAINT refunds_reason_check;
ALTER TABLE refunds ADD CONSTRAINT refunds_reason_check CHECK (reason IN (
    'user_cancel', 'show_cancelled', 'late_payment', 'duplicate_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled',
    'fare_changed', 'schedule_change', 'fare_drop', 'no_show'));

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed',
    'partner_reservation_new', 'partner_reservation_cancelled', 'partner_reservation_refunded', 'ops_alert',
    'flight_fare_changed', 'flight_schedule_changed'));

ALTER TABLE ops_alerts DROP CONSTRAINT ops_alerts_kind_check;
ALTER TABLE ops_alerts ADD CONSTRAINT ops_alerts_kind_check CHECK (kind IN ('needs_attention', 'wallet_low', 'recon_mismatch', 'refund_overdue'));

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
SELECT o.id, o.vertical, '00000000-0000-0000-0000-000000000000'::uuid, o.departs_at, o.arrives_at,
       (CASE WHEN o.status IN ('cancelled', 'operator_cancelled', 'failed', 'expired') THEN 'cancelled'
             WHEN o.arrives_at < now() THEN 'completed' ELSE 'scheduled' END)::text,
       (o.origin || ' → ' || o.destination)::text, ''::text, NULL::text,
       o.operator_name, ''::text, o.bus_type,
       '00000000-0000-0000-0000-000000000000'::uuid, (o.boarding_point->>'name')::text, (o.boarding_point->>'address')::text,
       '00000000-0000-0000-0000-000000000000'::uuid,
       o.operator_name
FROM travel_orders o;
