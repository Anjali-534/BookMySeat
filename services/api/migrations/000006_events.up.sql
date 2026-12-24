-- Phase 2A: events & shows (concerts, comedy, theatre, workshops, sports).
--
-- * Seat layouts (screens) define their own seat categories.
-- * events → event_sessions → ticket_types. GA sessions sell from atomic
--   counters on ticket_types; seated sessions reuse the seat hold engine.
-- * show_seats, bookings, booking_items (was booking_seats), settlements and
--   route_transfers each point at either a movie show or an event session.
-- Money is BIGINT paise; rates are INT basis points.

-- ---------- venues ----------

ALTER TABLE venues
    ADD COLUMN venue_type text NOT NULL DEFAULT 'cinema'
        CHECK (venue_type IN ('cinema', 'event_venue', 'restaurant', 'other')),
    ADD COLUMN capacity int CHECK (capacity IS NULL OR capacity BETWEEN 1 AND 200000),
    ADD COLUMN lat double precision CHECK (lat IS NULL OR lat BETWEEN -90 AND 90),
    ADD COLUMN lng double precision CHECK (lng IS NULL OR lng BETWEEN -180 AND 180);

-- ---------- seat layout categories ----------

-- Each layout (screen) has 1-8 categories. The 8-per-layout limit is checked
-- by the application (inventory.BuildLayout / the categories endpoint).
CREATE TABLE layout_categories (
    screen_id  uuid NOT NULL REFERENCES screens(id) ON DELETE CASCADE,
    id         text NOT NULL CHECK (id ~ '^[a-z0-9][a-z0-9_-]{0,23}$'),
    name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 40),
    colour     text NOT NULL CHECK (colour ~ '^#[0-9a-f]{6}$'),
    sort       int  NOT NULL DEFAULT 0,
    PRIMARY KEY (screen_id, id)
);

-- Existing layouts get the three categories they used, with the same ids.
INSERT INTO layout_categories (screen_id, id, name, colour, sort)
SELECT sc.id, c.id, c.name, c.colour, c.sort
FROM screens sc
CROSS JOIN (VALUES ('classic', 'Classic', '#16a34a', 0),
                   ('premium', 'Premium', '#2563eb', 1),
                   ('recliner', 'Recliner', '#d97706', 2)) AS c(id, name, colour, sort);

-- A seat's category must be one of its layout's categories (DB-enforced).
ALTER TABLE seats DROP CONSTRAINT seats_category_check;
ALTER TABLE seats ADD CONSTRAINT seats_category_fkey
    FOREIGN KEY (screen_id, category) REFERENCES layout_categories(screen_id, id);
-- show_prices has no screen_id; the show-creation endpoint checks that every
-- price is for one of the screen's categories (service layer).
ALTER TABLE show_prices DROP CONSTRAINT show_prices_category_check;
ALTER TABLE show_prices ADD CONSTRAINT show_prices_category_format CHECK (category ~ '^[a-z0-9][a-z0-9_-]{0,23}$');

-- ---------- GST rates & event categories (admin-managed) ----------

-- TODO(CA): GST on event admissions must be confirmed with a chartered
-- accountant. Nothing in code assumes a rate: ticket types pick one of these.
CREATE TABLE gst_rates (
    rate_bps    int PRIMARY KEY CHECK (rate_bps BETWEEN 0 AND 10000),
    label       text NOT NULL,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO gst_rates (rate_bps, label) VALUES (0, 'Exempt (0%)'), (1800, '18%'), (4000, '40%');

CREATE TABLE event_categories (
    slug                  text PRIMARY KEY CHECK (slug ~ '^[a-z0-9-]+$'),
    name                  text NOT NULL,
    default_gst_rate_bps  int NOT NULL REFERENCES gst_rates(rate_bps),
    sort                  int NOT NULL DEFAULT 0,
    active                boolean NOT NULL DEFAULT true,
    created_at            timestamptz NOT NULL DEFAULT now()
);
INSERT INTO event_categories (slug, name, default_gst_rate_bps, sort) VALUES
    ('concert', 'Concerts', 1800, 0),
    ('comedy', 'Comedy', 1800, 1),
    ('theatre', 'Theatre', 1800, 2),
    ('workshop', 'Workshops', 1800, 3),
    ('sports', 'Sports', 1800, 4);

-- ---------- events ----------

-- The columns hold the APPROVED content: the public API reads only these.
-- Edits to a published event are stored in event_revisions until approved.
CREATE TABLE events (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id    uuid NOT NULL REFERENCES partners(id),
    slug          text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]+$'),
    title         text NOT NULL CHECK (length(title) BETWEEN 2 AND 140),
    category      text NOT NULL REFERENCES event_categories(slug),
    description   text NOT NULL DEFAULT '',
    lineup        jsonb NOT NULL DEFAULT '[]'::jsonb,  -- [{"name": "...", "role": "..."}]
    language      text NOT NULL DEFAULT '',
    age_limit     int  NOT NULL DEFAULT 0 CHECK (age_limit BETWEEN 0 AND 21),
    duration_min  int  NOT NULL CHECK (duration_min BETWEEN 15 AND 1440),
    terms         text NOT NULL DEFAULT '',
    poster_url    text,   -- empty: the apps draw a placeholder poster
    banner_url    text,
    status        text NOT NULL DEFAULT 'draft'
                  CHECK (status IN ('draft', 'pending_review', 'published', 'rejected', 'cancelled')),
    review_reason text,
    submitted_at  timestamptz,
    reviewed_by   uuid REFERENCES users(id),
    reviewed_at   timestamptz,
    published_at  timestamptz,
    featured_rank int CHECK (featured_rank IS NULL OR featured_rank BETWEEN 1 AND 100),
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX events_partner_idx ON events(partner_id, created_at DESC);
CREATE INDEX events_status_idx ON events(status);

-- Pending edits to a published event. At most one pending revision per event.
CREATE TABLE event_revisions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id      uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    partner_id    uuid NOT NULL REFERENCES partners(id),
    content       jsonb NOT NULL,
    status        text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reason        text,
    submitted_by  uuid REFERENCES users(id),
    reviewed_by   uuid REFERENCES users(id),
    reviewed_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX event_revisions_one_pending ON event_revisions(event_id) WHERE status = 'pending';
CREATE INDEX event_revisions_event_idx ON event_revisions(event_id, created_at DESC);

CREATE TABLE event_sessions (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id             uuid NOT NULL REFERENCES events(id),
    partner_id           uuid NOT NULL REFERENCES partners(id),  -- denormalised for partner scoping
    venue_id             uuid NOT NULL REFERENCES venues(id),
    screen_id            uuid REFERENCES screens(id),            -- the seat layout (seated only)
    starts_at            timestamptz NOT NULL,
    ends_at              timestamptz NOT NULL CHECK (ends_at > starts_at),
    seating_mode         text NOT NULL CHECK (seating_mode IN ('ga', 'seated')),
    status               text NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'cancelled', 'completed')),
    cancel_reason        text,
    -- {"tiers": [{"hours_before": 48, "refund_bps": 10000}, ...]}; no tiers = non-refundable
    cancellation_policy  jsonb NOT NULL DEFAULT '{"tiers": []}'::jsonb,
    settled_at           timestamptz,
    created_by           uuid REFERENCES users(id),
    created_at           timestamptz NOT NULL DEFAULT now(),
    CHECK ((seating_mode = 'seated') = (screen_id IS NOT NULL)),
    UNIQUE (id, screen_id)
);
CREATE INDEX event_sessions_event_idx ON event_sessions(event_id, starts_at);
CREATE INDEX event_sessions_partner_idx ON event_sessions(partner_id, starts_at);
CREATE INDEX event_sessions_screen_idx ON event_sessions(screen_id, starts_at) WHERE screen_id IS NOT NULL AND status <> 'cancelled';

-- GA availability is three counters on the row, never a row per ticket:
--   hold:    reserved += n  WHERE sold + reserved + n <= quota AND in the sale window
--   confirm: reserved -= n, sold += n   (same transaction as the booking)
--   expire:  reserved -= n              (expiry worker)
-- For seated sessions the type prices one layout category and availability
-- comes from show_seats; its counters stay 0.
-- price_paise / gst_rate_bps apply to new holds only: each booked ticket keeps
-- the values copied into booking_items.
CREATE TABLE ticket_types (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id      uuid NOT NULL REFERENCES event_sessions(id) ON DELETE CASCADE,
    partner_id      uuid NOT NULL REFERENCES partners(id),
    screen_id       uuid,
    seat_category   text,
    name            text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    description     text NOT NULL DEFAULT '',
    price_paise     bigint NOT NULL CHECK (price_paise BETWEEN 100 AND 10000000),  -- GST-inclusive
    gst_rate_bps    int NOT NULL REFERENCES gst_rates(rate_bps),
    quota           int NOT NULL CHECK (quota BETWEEN 1 AND 200000),
    reserved        int NOT NULL DEFAULT 0,
    sold            int NOT NULL DEFAULT 0,
    per_order_max   int NOT NULL DEFAULT 10 CHECK (per_order_max BETWEEN 1 AND 10),
    sale_starts_at  timestamptz NOT NULL,
    sale_ends_at    timestamptz NOT NULL,
    sort            int NOT NULL DEFAULT 0,
    status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'hidden')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (sale_ends_at > sale_starts_at),
    CHECK (reserved >= 0 AND sold >= 0 AND sold + reserved <= quota),
    CHECK ((screen_id IS NULL) = (seat_category IS NULL)),
    -- A seated type's layout is its session's layout, and its category is one
    -- of that layout's categories (both DB-enforced).
    FOREIGN KEY (session_id, screen_id) REFERENCES event_sessions(id, screen_id),
    FOREIGN KEY (screen_id, seat_category) REFERENCES layout_categories(screen_id, id),
    UNIQUE (session_id, name)
);
CREATE UNIQUE INDEX ticket_types_one_per_category ON ticket_types(session_id, seat_category) WHERE seat_category IS NOT NULL;
CREATE INDEX ticket_types_session_idx ON ticket_types(session_id, sort);

-- Home page banners per vertical (admin-managed).
CREATE TABLE banners (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    vertical    text NOT NULL CHECK (vertical IN ('movies', 'events', 'restaurants')),
    city_id     uuid REFERENCES cities(id),   -- NULL = every city
    title       text NOT NULL CHECK (length(title) BETWEEN 2 AND 80),
    subtitle    text NOT NULL DEFAULT '',
    image_url   text,                         -- empty: the apps draw a gradient
    link_url    text NOT NULL DEFAULT '',
    starts_at   timestamptz NOT NULL DEFAULT now(),
    ends_at     timestamptz,
    sort        int NOT NULL DEFAULT 0,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX banners_vertical_idx ON banners(vertical, sort) WHERE active;

-- ---------- live seat state: shows and seated sessions ----------

-- One row per (show or seated session, seat). resource_id is whichever is
-- set, so every hold/expiry/release query and the SSE channel work on it
-- unchanged, while both foreign keys (and their cascades) stay real.
ALTER TABLE show_seats DROP CONSTRAINT show_seats_pkey;
ALTER TABLE show_seats ALTER COLUMN show_id DROP NOT NULL;
ALTER TABLE show_seats ADD COLUMN session_id uuid REFERENCES event_sessions(id) ON DELETE CASCADE;
ALTER TABLE show_seats ADD COLUMN resource_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, session_id)) STORED;
ALTER TABLE show_seats ADD CONSTRAINT show_seats_one_owner CHECK (num_nonnulls(show_id, session_id) = 1);
ALTER TABLE show_seats ADD PRIMARY KEY (resource_id, seat_id);

-- ---------- bookings ----------

ALTER TABLE bookings ALTER COLUMN show_id DROP NOT NULL;
ALTER TABLE bookings
    ADD COLUMN vertical text NOT NULL DEFAULT 'movie' CHECK (vertical IN ('movie', 'event')),
    ADD COLUMN event_session_id uuid REFERENCES event_sessions(id);
ALTER TABLE bookings ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND event_session_id IS NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND show_id IS NULL));
DROP INDEX bookings_show_idx;
CREATE INDEX bookings_target_idx ON bookings(target_id, status);

-- booking_seats becomes booking_items: one row per admitted person, either a
-- seat or a GA ticket. Each row is a ticket with its own QR and check-in.
ALTER TABLE booking_seats RENAME TO booking_items;
ALTER TABLE booking_items DROP CONSTRAINT booking_seats_pkey;
ALTER TABLE booking_items DROP CONSTRAINT booking_seats_id_key;
ALTER TABLE booking_items ADD PRIMARY KEY (id);
ALTER TABLE booking_items ALTER COLUMN seat_id DROP NOT NULL;
ALTER TABLE booking_items
    ADD COLUMN item_type      text NOT NULL DEFAULT 'seat' CHECK (item_type IN ('seat', 'ga_ticket')),
    ADD COLUMN ticket_type_id uuid REFERENCES ticket_types(id),
    -- Copied at hold time. NULL on movie seats booked before Phase 2 (their
    -- GST is derived from the price with the movie slab).
    ADD COLUMN gst_rate_bps   int,
    ADD COLUMN gst_paise      bigint;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL));
CREATE UNIQUE INDEX booking_items_seat_uq ON booking_items(booking_id, seat_id) WHERE seat_id IS NOT NULL;
CREATE INDEX booking_items_booking_idx ON booking_items(booking_id);
CREATE INDEX booking_items_ticket_type_idx ON booking_items(ticket_type_id) WHERE ticket_type_id IS NOT NULL;

-- ---------- settlements & Route transfers ----------

ALTER TABLE settlements ALTER COLUMN show_id DROP NOT NULL;
ALTER TABLE settlements ADD COLUMN event_session_id uuid UNIQUE REFERENCES event_sessions(id);
ALTER TABLE settlements ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
ALTER TABLE settlements ADD CONSTRAINT settlements_target_uq UNIQUE (target_id);
ALTER TABLE settlements ADD CONSTRAINT settlements_one_target CHECK (num_nonnulls(show_id, event_session_id) = 1);

ALTER TABLE route_transfers ALTER COLUMN show_id DROP NOT NULL;
ALTER TABLE route_transfers ADD COLUMN event_session_id uuid REFERENCES event_sessions(id);
ALTER TABLE route_transfers ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id)) STORED;
ALTER TABLE route_transfers ADD CONSTRAINT route_transfers_one_target CHECK (num_nonnulls(show_id, event_session_id) = 1);
DROP INDEX route_transfers_show_idx;
CREATE INDEX route_transfers_target_idx ON route_transfers(target_id, status);

-- ---------- what a booking is for ----------

-- One row per movie show or event session with the fields every booking
-- screen, ticket, notification and gate check needs. Event text comes from
-- the events table, i.e. the last APPROVED version.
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
