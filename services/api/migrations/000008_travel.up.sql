-- Phase 3A: travel foundation + bus.
--
-- * A bus booking is a bookings row (vertical 'bus') pointing at a
--   travel_orders row: the frozen itinerary, the supplier's block / ticket
--   references, the fare breakdown (fare GST and who is liable for it) and
--   what happened (held → ticketing → confirmed, or failed / needs_attention
--   / cancelled / operator_cancelled). Payment, refunds and My Bookings reuse
--   the bookings machinery.
-- * travel_passengers: names exactly as on the ID; ID numbers are AES-256-GCM
--   sealed with TRAVEL_PII_KEY (never returned by the API, only id_last4).
--   PII is purged 90 days after travel.
-- * travel_calls: every supplier call (no passenger data in it).
-- * wallet_ledger: the supplier wallet (top-ups, ticket debits, refunds).
-- * travel_fee_settings: the visible convenience fee per vertical (+18% GST).
-- Money is BIGINT paise; rates are INT basis points.

-- ---------- fee settings ----------

CREATE TABLE travel_fee_settings (
    vertical      text PRIMARY KEY CHECK (vertical IN ('bus', 'flight')),
    fee_mode      text NOT NULL CHECK (fee_mode IN ('per_booking', 'per_pax')),
    amount_paise  bigint NOT NULL CHECK (amount_paise BETWEEN 0 AND 100000),
    updated_by    uuid REFERENCES users(id),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
INSERT INTO travel_fee_settings (vertical, fee_mode, amount_paise) VALUES ('bus', 'per_booking', 4900), ('flight', 'per_pax', 19900);

-- ---------- orders ----------

CREATE TABLE travel_orders (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id                uuid NOT NULL REFERENCES users(id),
    vertical               text NOT NULL DEFAULT 'bus' CHECK (vertical IN ('bus')),
    supplier               text NOT NULL,
    status                 text NOT NULL DEFAULT 'held' CHECK (status IN (
                               'held',               -- blocked at the supplier, waiting for payment
                               'expired',            -- hold lapsed or released before payment
                               'ticketing',          -- paid; confirm job running
                               'confirmed',          -- ticket issued
                               'failed',             -- supplier definitely refused: refunded in full
                               'needs_attention',    -- outcome unknown after every check: admin decides
                               'cancelled',          -- customer cancelled
                               'operator_cancelled'  -- operator cancelled the trip: refunded in full
                           )),
    -- supplier references
    trip_id                text NOT NULL,
    block_key              text NOT NULL,
    block_expires_at       timestamptz NOT NULL,
    ticket_ref             text,           -- supplier ticket number (TIN)
    pnr                    text,           -- operator PNR
    -- frozen itinerary
    operator_name          text NOT NULL,
    operator_entity_type   text NOT NULL DEFAULT 'unknown' CHECK (operator_entity_type IN ('company', 'non_company', 'unknown')),
    bus_type               text NOT NULL,
    origin                 text NOT NULL,
    destination            text NOT NULL,
    departs_at             timestamptz NOT NULL,
    arrives_at             timestamptz NOT NULL,
    boarding_point         jsonb NOT NULL,  -- {id, name, address, landmark, time}
    dropping_point         jsonb NOT NULL,
    cancellation_policy    jsonb NOT NULL,  -- {"tiers": [{"hours_before", "charge_bps"}]} copied at booking
    -- fare breakdown (fare_paise is what the supplier charges, GST-inclusive)
    fare_paise             bigint NOT NULL CHECK (fare_paise > 0),
    -- TODO(CA): bus GST. Computed and stored on every order; shown on the
    -- ticket only once BUS_GST_LIABILITY is configured.
    gst_rate_bps           int NOT NULL,
    gst_paise              bigint NOT NULL,
    gst_liable             text NOT NULL CHECK (gst_liable IN ('operator', 'platform', 'undetermined')),
    fee_mode               text NOT NULL CHECK (fee_mode IN ('per_booking', 'per_pax')),
    fee_paise              bigint NOT NULL,
    fee_gst_paise          bigint NOT NULL,
    supplier_net_paise     bigint NOT NULL,  -- what the supplier wallet is debited
    -- contact (PII, purged with the passengers)
    contact_phone          text,
    contact_email          text,
    -- ticketing / reconciliation
    confirm_attempts       int NOT NULL DEFAULT 0,
    status_checks          int NOT NULL DEFAULT 0,
    attention_reason       text,
    last_error             text,
    resolved_by            uuid REFERENCES users(id),
    resolution_note        text,
    cancellation_charge_paise bigint,
    refund_paise           bigint,
    confirmed_at           timestamptz,
    cancelled_at           timestamptz,
    pii_purged_at          timestamptz,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    UNIQUE (supplier, block_key)
);
CREATE INDEX travel_orders_user_idx ON travel_orders(user_id, created_at DESC);
CREATE INDEX travel_orders_status_idx ON travel_orders(status, updated_at);
CREATE INDEX travel_orders_purge_idx ON travel_orders(arrives_at) WHERE pii_purged_at IS NULL;

CREATE TABLE travel_passengers (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id       uuid NOT NULL REFERENCES travel_orders(id) ON DELETE CASCADE,
    seat_id        text NOT NULL,
    seat_label     text NOT NULL,
    fare_paise     bigint NOT NULL,
    name           text NOT NULL,   -- exactly as on the ID
    age            int NOT NULL CHECK (age BETWEEN 0 AND 120),
    gender         text NOT NULL CHECK (gender IN ('M', 'F')),
    is_primary     boolean NOT NULL DEFAULT false,
    id_type        text CHECK (id_type IN ('aadhaar', 'pan', 'passport', 'driving_licence', 'voter_id')),
    id_number_enc  bytea,           -- sealed with TRAVEL_PII_KEY; never returned
    id_last4       text,
    UNIQUE (order_id, seat_id)
);

-- ---------- supplier call log (no passenger data) ----------

CREATE TABLE travel_calls (
    id           bigserial PRIMARY KEY,
    order_id     uuid REFERENCES travel_orders(id) ON DELETE SET NULL,
    supplier     text NOT NULL,
    op           text NOT NULL,
    ref          text,            -- trip id, block key or ticket ref
    outcome      text NOT NULL,   -- ok | fare_changed | sold_out | rejected | unknown | error
    error        text,
    duration_ms  int NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX travel_calls_order_idx ON travel_calls(order_id, id);
CREATE INDEX travel_calls_created_idx ON travel_calls(created_at DESC);

-- ---------- supplier wallet ----------

CREATE TABLE wallet_ledger (
    id                   bigserial PRIMARY KEY,
    supplier             text NOT NULL,
    kind                 text NOT NULL CHECK (kind IN ('topup', 'ticket', 'refund', 'adjustment')),
    amount_paise         bigint NOT NULL,   -- + credit, - debit
    order_id             uuid REFERENCES travel_orders(id),
    supplier_balance_paise bigint,          -- the supplier's balance after, when known
    note                 text NOT NULL DEFAULT '',
    created_by           uuid REFERENCES users(id),
    created_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX wallet_ledger_supplier_idx ON wallet_ledger(supplier, id DESC);
-- One debit and one refund per order at most (retries can't double-book).
CREATE UNIQUE INDEX wallet_ledger_order_kind_uq ON wallet_ledger(order_id, kind) WHERE order_id IS NOT NULL;

-- ---------- reconciliation runs ----------

CREATE TABLE travel_recon_runs (
    id           bigserial PRIMARY KEY,
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    checked      int NOT NULL DEFAULT 0,
    changed      int NOT NULL DEFAULT 0,
    errors       int NOT NULL DEFAULT 0,
    notes        jsonb NOT NULL DEFAULT '[]'::jsonb  -- [{order_id, code, from, to, detail}]
);

-- ---------- bookings: the bus vertical ----------

ALTER TABLE bookings ADD COLUMN travel_order_id uuid UNIQUE REFERENCES travel_orders(id);
-- A bus booking has no partner (the platform sells the supplier's ticket).
ALTER TABLE bookings ALTER COLUMN partner_id DROP NOT NULL;
ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event', 'restaurant', 'bus'));
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND num_nonnulls(event_session_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND num_nonnulls(show_id, restaurant_slot_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'restaurant' AND restaurant_slot_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, travel_order_id) = 0 AND partner_id IS NOT NULL) OR
    (vertical = 'bus' AND travel_order_id IS NOT NULL AND num_nonnulls(show_id, event_session_id, restaurant_slot_id, partner_id) = 0));
ALTER TABLE bookings DROP COLUMN target_id;  -- drops bookings_target_idx with it
ALTER TABLE bookings ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id, restaurant_slot_id, travel_order_id)) STORED;
CREATE INDEX bookings_target_idx ON bookings(target_id, status);
-- processing: paid, the supplier ticket is being issued (bus).
ALTER TABLE bookings DROP CONSTRAINT bookings_status_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_status_check CHECK (status IN ('pending_payment', 'processing', 'confirmed', 'expired', 'cancelled', 'released'));
ALTER TABLE bookings DROP CONSTRAINT bookings_cancel_reason_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_cancel_reason_check CHECK (cancel_reason IN (
    'user', 'show_cancelled', 'late_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled'));

ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket', 'reservation', 'bus_seat'));
ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR
    (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL) OR
    (item_type IN ('reservation', 'bus_seat') AND seat_id IS NULL AND ticket_type_id IS NULL));

ALTER TABLE refunds DROP CONSTRAINT refunds_reason_check;
ALTER TABLE refunds ADD CONSTRAINT refunds_reason_check CHECK (reason IN (
    'user_cancel', 'show_cancelled', 'late_payment', 'duplicate_payment', 'amount_mismatch', 'admin', 'ticket_failed', 'operator_cancelled'));

-- ---------- what a booking is for (now with bus trips) ----------
-- Bus rows have no partner, venue or city: the nil uuid keeps those columns
-- non-null (it matches no partner, so partner-scoped queries never see them).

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
