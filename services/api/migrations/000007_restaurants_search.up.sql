-- Phase 2B: restaurants (table reservations) and search.
--
-- * restaurants → slot_rules / slot_overrides → restaurant_slots (materialised
--   14 days ahead by the worker). A slot's availability is three counters,
--   like GA ticket types: covers_total / covers_reserved / covers_booked.
-- * A reservation is a booking (vertical 'restaurant') for a slot, with one
--   booking_items row (item_type 'reservation', one QR) and one reservations
--   row (party size, mode, arrived / seated / no-show).
-- * Search: tsvector columns (+ GIN) and trigram indexes on movies, events
--   and restaurants. The events and restaurants rows hold APPROVED content
--   only (pending edits live in *_revisions), so the index never contains a
--   pending revision, and approving one re-indexes it (generated columns).
-- Money is BIGINT paise; rates are INT basis points; times of day are
-- minutes after midnight IST (0-1440).

CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- array_to_string is only STABLE; generated columns need IMMUTABLE. Safe for
-- text[] (no locale- or setting-dependent output).
CREATE FUNCTION text_array_words(a text[]) RETURNS text
    LANGUAGE sql IMMUTABLE PARALLEL SAFE
    AS $$ SELECT coalesce(array_to_string(a, ' '), '') $$;

-- ---------- cuisines (admin-managed, for consistent filters) ----------

CREATE TABLE cuisines (
    slug        text PRIMARY KEY CHECK (slug ~ '^[a-z0-9-]+$'),
    name        text NOT NULL CHECK (length(name) BETWEEN 2 AND 40),
    sort        int  NOT NULL DEFAULT 0,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
INSERT INTO cuisines (slug, name, sort) VALUES
    ('north-indian', 'North Indian', 0), ('south-indian', 'South Indian', 1), ('mughlai', 'Mughlai', 2),
    ('chinese', 'Chinese', 3), ('pan-asian', 'Pan-Asian', 4), ('italian', 'Italian', 5),
    ('continental', 'Continental', 6), ('cafe', 'Cafe', 7), ('street-food', 'Street Food', 8),
    ('biryani', 'Biryani', 9), ('desserts', 'Desserts', 10), ('bakery', 'Bakery', 11),
    ('healthy', 'Healthy', 12), ('mexican', 'Mexican', 13), ('japanese', 'Japanese', 14), ('thai', 'Thai', 15);

-- ---------- restaurants ----------

-- The name/description/cuisines/photos columns hold the APPROVED content: the
-- public API and the search index read only these. Edits to a published
-- restaurant's content wait in restaurant_revisions until approved; the other
-- settings (hours, price, reservation mode, deposit, policy) apply at once.
CREATE TABLE restaurants (
    id                       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id               uuid NOT NULL REFERENCES partners(id),
    venue_id                 uuid NOT NULL UNIQUE REFERENCES venues(id),
    slug                     text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]+$'),
    name                     text NOT NULL CHECK (length(name) BETWEEN 2 AND 120),
    description              text NOT NULL DEFAULT '',
    cuisines                 text[] NOT NULL DEFAULT '{}' CHECK (cardinality(cuisines) <= 8),
    photos                   text[] NOT NULL DEFAULT '{}' CHECK (cardinality(photos) <= 8),  -- https URLs; empty: placeholder
    cost_for_two_paise       bigint NOT NULL CHECK (cost_for_two_paise BETWEEN 10000 AND 10000000),
    veg_only                 boolean NOT NULL DEFAULT false,
    amenities                text[] NOT NULL DEFAULT '{}' CHECK (cardinality(amenities) <= 20),
    -- {"mon": [{"open": 720, "close": 930}, ...], ...}: minutes after midnight, same day.
    opening_hours            jsonb NOT NULL DEFAULT '{}'::jsonb,
    reservation_mode         text NOT NULL DEFAULT 'free' CHECK (reservation_mode IN ('free', 'deposit')),
    deposit_per_cover_paise  bigint NOT NULL DEFAULT 0 CHECK (deposit_per_cover_paise BETWEEN 0 AND 1000000),
    -- TODO(CA): GST treatment of reservation deposits must be confirmed with a
    -- chartered accountant. Default 0%; the rate is picked from gst_rates.
    deposit_gst_rate_bps     int NOT NULL DEFAULT 0 REFERENCES gst_rates(rate_bps),
    -- Deposit refunds, same shape as event sessions; copied onto each reservation.
    cancellation_policy      jsonb NOT NULL DEFAULT '{"tiers": []}'::jsonb,
    max_party_size           int NOT NULL DEFAULT 20 CHECK (max_party_size BETWEEN 1 AND 20),
    booking_lead_min         int NOT NULL DEFAULT 30 CHECK (booking_lead_min BETWEEN 0 AND 1440),
    dining_duration_min      int NOT NULL DEFAULT 90 CHECK (dining_duration_min BETWEEN 15 AND 480),
    status                   text NOT NULL DEFAULT 'draft'
                             CHECK (status IN ('draft', 'pending_review', 'published', 'rejected', 'suspended')),
    review_reason            text,
    submitted_at             timestamptz,
    reviewed_by              uuid REFERENCES users(id),
    reviewed_at              timestamptz,
    published_at             timestamptz,
    created_by               uuid REFERENCES users(id),
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now(),
    search_tsv               tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('simple', name), 'A') ||
        setweight(to_tsvector('simple', replace(text_array_words(cuisines), '-', ' ')), 'B') ||
        setweight(to_tsvector('simple', description), 'C')) STORED,
    CHECK (reservation_mode = 'free' OR deposit_per_cover_paise >= 100)
);
CREATE INDEX restaurants_partner_idx ON restaurants(partner_id, created_at DESC);
CREATE INDEX restaurants_status_idx ON restaurants(status);
CREATE INDEX restaurants_search_idx ON restaurants USING gin (search_tsv);
CREATE INDEX restaurants_name_trgm_idx ON restaurants USING gin (lower(name) gin_trgm_ops);

-- Pending edits to a published restaurant's name/description/cuisines/photos.
CREATE TABLE restaurant_revisions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id  uuid NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    partner_id     uuid NOT NULL REFERENCES partners(id),
    content        jsonb NOT NULL,
    status         text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    reason         text,
    submitted_by   uuid REFERENCES users(id),
    reviewed_by    uuid REFERENCES users(id),
    reviewed_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX restaurant_revisions_one_pending ON restaurant_revisions(restaurant_id) WHERE status = 'pending';
CREATE INDEX restaurant_revisions_restaurant_idx ON restaurant_revisions(restaurant_id, created_at DESC);

-- Weekly rules. Slots start at start_min, every interval_min, while the start
-- is before end_min. A rule must sit inside one of that weekday's opening
-- periods (checked by the API, and again by the materialiser).
CREATE TABLE slot_rules (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id    uuid NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    weekday          smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),  -- 0 = Sunday
    start_min        int NOT NULL CHECK (start_min BETWEEN 0 AND 1439),
    end_min          int NOT NULL CHECK (end_min BETWEEN 1 AND 1440),
    interval_min     int NOT NULL CHECK (interval_min IN (15, 30, 45, 60, 90, 120)),
    covers_per_slot  int NOT NULL CHECK (covers_per_slot BETWEEN 1 AND 500),
    offer_text       text CHECK (offer_text IS NULL OR length(offer_text) BETWEEN 1 AND 80),
    created_at       timestamptz NOT NULL DEFAULT now(),
    CHECK (end_min > start_min)
);
CREATE INDEX slot_rules_restaurant_idx ON slot_rules(restaurant_id, weekday, start_min);

-- One date: closed, or a different capacity for every slot that day. An
-- override never adds slots (so never outside opening hours).
CREATE TABLE slot_overrides (
    restaurant_id    uuid NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    date             date NOT NULL,
    closed           boolean NOT NULL DEFAULT false,
    covers_per_slot  int CHECK (covers_per_slot IS NULL OR covers_per_slot BETWEEN 0 AND 500),
    note             text NOT NULL DEFAULT '' CHECK (length(note) <= 120),
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (restaurant_id, date),
    CHECK (closed OR covers_per_slot IS NOT NULL)
);

-- Materialised slots. Availability is three counters on the row:
--   free reservation: covers_booked += n   WHERE reserved + booked + n <= total
--   deposit hold:     covers_reserved += n (same WHERE); confirm moves it to booked
--   expiry/release:   covers_reserved -= n; cancel: covers_booked -= n
-- The materialiser never lowers covers_total below reserved + booked, and
-- never deletes a slot a booking points at (it marks it retired instead).
CREATE TABLE restaurant_slots (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    restaurant_id    uuid NOT NULL REFERENCES restaurants(id),
    partner_id       uuid NOT NULL REFERENCES partners(id),  -- denormalised for partner scoping
    starts_at        timestamptz NOT NULL,
    ends_at          timestamptz NOT NULL CHECK (ends_at > starts_at),
    covers_total     int NOT NULL CHECK (covers_total BETWEEN 0 AND 500),
    covers_reserved  int NOT NULL DEFAULT 0,
    covers_booked    int NOT NULL DEFAULT 0,
    offer_text       text CHECK (offer_text IS NULL OR length(offer_text) BETWEEN 1 AND 80),
    offer_manual     boolean NOT NULL DEFAULT false,  -- partner set it: the materialiser leaves it alone
    blocked          boolean NOT NULL DEFAULT false,  -- partner blocked it: no new reservations
    blocked_by       uuid REFERENCES users(id),
    blocked_at       timestamptz,
    retired          boolean NOT NULL DEFAULT false,  -- the rules no longer make it; kept for its reservations
    status           text NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'cancelled', 'completed')),
    cancel_reason    text,
    settled_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (restaurant_id, starts_at),
    CHECK (covers_reserved >= 0 AND covers_booked >= 0 AND covers_reserved + covers_booked <= covers_total)
);
CREATE INDEX restaurant_slots_partner_idx ON restaurant_slots(partner_id, starts_at);
CREATE INDEX restaurant_slots_open_idx ON restaurant_slots(starts_at) WHERE status = 'scheduled';

-- ---------- bookings: the restaurant vertical ----------

ALTER TABLE bookings ADD COLUMN restaurant_slot_id uuid REFERENCES restaurant_slots(id);
ALTER TABLE bookings DROP CONSTRAINT bookings_vertical_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_vertical_check CHECK (vertical IN ('movie', 'event', 'restaurant'));
ALTER TABLE bookings DROP CONSTRAINT bookings_target_check;
ALTER TABLE bookings ADD CONSTRAINT bookings_target_check CHECK (
    (vertical = 'movie' AND show_id IS NOT NULL AND event_session_id IS NULL AND restaurant_slot_id IS NULL) OR
    (vertical = 'event' AND event_session_id IS NOT NULL AND show_id IS NULL AND restaurant_slot_id IS NULL) OR
    (vertical = 'restaurant' AND restaurant_slot_id IS NOT NULL AND show_id IS NULL AND event_session_id IS NULL));
ALTER TABLE bookings DROP COLUMN target_id;  -- drops bookings_target_idx with it
ALTER TABLE bookings ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id, restaurant_slot_id)) STORED;
CREATE INDEX bookings_target_idx ON bookings(target_id, status);

ALTER TABLE booking_items DROP CONSTRAINT booking_items_item_type_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_item_type_check CHECK (item_type IN ('seat', 'ga_ticket', 'reservation'));
ALTER TABLE booking_items DROP CONSTRAINT booking_items_kind_check;
ALTER TABLE booking_items ADD CONSTRAINT booking_items_kind_check CHECK (
    (item_type = 'seat' AND seat_id IS NOT NULL) OR
    (item_type = 'ga_ticket' AND seat_id IS NULL AND ticket_type_id IS NOT NULL) OR
    (item_type = 'reservation' AND seat_id IS NULL AND ticket_type_id IS NULL));

-- One per restaurant booking: the table, the party and what happened at the door.
CREATE TABLE reservations (
    booking_id               uuid PRIMARY KEY REFERENCES bookings(id) ON DELETE CASCADE,
    restaurant_id            uuid NOT NULL REFERENCES restaurants(id),
    slot_id                  uuid NOT NULL REFERENCES restaurant_slots(id),
    user_id                  uuid NOT NULL REFERENCES users(id),
    party_size               int NOT NULL CHECK (party_size BETWEEN 1 AND 20),
    mode                     text NOT NULL CHECK (mode IN ('free', 'deposit')),
    deposit_per_cover_paise  bigint NOT NULL DEFAULT 0,
    cancellation_policy      jsonb NOT NULL DEFAULT '{"tiers": []}'::jsonb,  -- copied at booking time
    special_request          text NOT NULL DEFAULT '' CHECK (length(special_request) <= 200),
    status                   text NOT NULL DEFAULT 'booked' CHECK (status IN ('booked', 'arrived', 'seated', 'no_show')),
    arrived_at               timestamptz,
    seated_at                timestamptz,
    no_show_at               timestamptz,
    marked_by                uuid REFERENCES users(id),
    created_at               timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reservations_user_idx ON reservations(user_id, created_at DESC);
CREATE INDEX reservations_slot_idx ON reservations(slot_id);
CREATE INDEX reservations_no_show_idx ON reservations(user_id, no_show_at) WHERE status = 'no_show';

-- When each partner user last looked at a restaurant's reservations (the
-- "new since last viewed" badge).
CREATE TABLE reservation_views (
    restaurant_id  uuid NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    seen_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (restaurant_id, user_id)
);

-- ---------- settlements & Route transfers: slots as targets ----------

ALTER TABLE settlements ADD COLUMN restaurant_slot_id uuid UNIQUE REFERENCES restaurant_slots(id);
ALTER TABLE settlements DROP CONSTRAINT settlements_one_target;
ALTER TABLE settlements ADD CONSTRAINT settlements_one_target CHECK (num_nonnulls(show_id, event_session_id, restaurant_slot_id) = 1);
ALTER TABLE settlements DROP COLUMN target_id;  -- drops settlements_target_uq with it
ALTER TABLE settlements ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id, restaurant_slot_id)) STORED;
ALTER TABLE settlements ADD CONSTRAINT settlements_target_uq UNIQUE (target_id);

ALTER TABLE route_transfers ADD COLUMN restaurant_slot_id uuid REFERENCES restaurant_slots(id);
ALTER TABLE route_transfers DROP CONSTRAINT route_transfers_one_target;
ALTER TABLE route_transfers ADD CONSTRAINT route_transfers_one_target CHECK (num_nonnulls(show_id, event_session_id, restaurant_slot_id) = 1);
ALTER TABLE route_transfers DROP COLUMN target_id;  -- drops route_transfers_target_idx with it
ALTER TABLE route_transfers ADD COLUMN target_id uuid NOT NULL GENERATED ALWAYS AS (COALESCE(show_id, event_session_id, restaurant_slot_id)) STORED;
CREATE INDEX route_transfers_target_idx ON route_transfers(target_id, status);

-- ---------- notifications: restaurant alerts to partner users ----------

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed',
    'partner_reservation_new', 'partner_reservation_cancelled', 'partner_reservation_refunded'));

-- ---------- what a booking is for (now with restaurant slots) ----------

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

-- ---------- search (movies and events; restaurants above) ----------

ALTER TABLE movies ADD COLUMN search_tsv tsvector GENERATED ALWAYS AS (
    setweight(to_tsvector('simple', title), 'A') ||
    setweight(to_tsvector('simple', text_array_words(genres) || ' ' || text_array_words(languages)), 'B') ||
    setweight(to_tsvector('simple', synopsis), 'C')) STORED;
CREATE INDEX movies_search_idx ON movies USING gin (search_tsv);
CREATE INDEX movies_title_trgm_idx ON movies USING gin (lower(title) gin_trgm_ops);

-- Built from the events row (approved content); lineup names come from the
-- JSON string values.
ALTER TABLE events ADD COLUMN search_tsv tsvector GENERATED ALWAYS AS (
    setweight(to_tsvector('simple', title), 'A') ||
    setweight(jsonb_to_tsvector('simple', lineup, '["string"]') || to_tsvector('simple', category || ' ' || language), 'B') ||
    setweight(to_tsvector('simple', description), 'C')) STORED;
CREATE INDEX events_search_idx ON events USING gin (search_tsv);
CREATE INDEX events_title_trgm_idx ON events USING gin (lower(title) gin_trgm_ops);
