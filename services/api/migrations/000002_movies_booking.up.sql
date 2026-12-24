-- Phase 1: movie catalogue, venues/screens/seats, shows, seat holds, bookings,
-- payments, refunds, Razorpay Route transfers and per-show settlements.
-- Money is BIGINT paise; rates are INT basis points.

-- ---------- catalogue (admin-managed) ----------

CREATE TABLE movies (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug          text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]+$'),
    title         text NOT NULL,
    synopsis      text NOT NULL DEFAULT '',
    duration_min  int  NOT NULL CHECK (duration_min BETWEEN 30 AND 400),
    certificate   text NOT NULL DEFAULT 'UA' CHECK (certificate IN ('U', 'UA', 'UA7+', 'UA13+', 'UA16+', 'A', 'S')),
    languages     text[] NOT NULL DEFAULT '{}',
    genres        text[] NOT NULL DEFAULT '{}',
    release_date  date NOT NULL,
    poster_url    text,
    banner_url    text,
    status        text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- ---------- partner inventory ----------

CREATE TABLE venues (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id  uuid NOT NULL REFERENCES partners(id) ON DELETE RESTRICT,
    city_id     uuid NOT NULL REFERENCES cities(id),
    name        text NOT NULL,
    address     text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (partner_id, name)
);
CREATE INDEX venues_city_idx ON venues(city_id) WHERE status = 'active';

CREATE TABLE screens (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    venue_id    uuid NOT NULL REFERENCES venues(id) ON DELETE RESTRICT,
    partner_id  uuid NOT NULL REFERENCES partners(id), -- denormalised for partner scoping
    name        text NOT NULL,
    seat_count  int NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (venue_id, name)
);

CREATE TABLE seats (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    screen_id    uuid NOT NULL REFERENCES screens(id) ON DELETE CASCADE,
    row_label    text NOT NULL CHECK (row_label ~ '^[A-Z]{1,2}$'),
    seat_number  int NOT NULL CHECK (seat_number BETWEEN 1 AND 99),
    row_index    int NOT NULL,  -- 0 = nearest the screen
    col_index    int NOT NULL,  -- grid position, including aisle gaps
    category     text NOT NULL CHECK (category IN ('classic', 'premium', 'recliner')),
    UNIQUE (screen_id, row_label, seat_number),
    UNIQUE (screen_id, row_index, col_index)
);

CREATE TABLE shows (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    partner_id    uuid NOT NULL REFERENCES partners(id),
    screen_id     uuid NOT NULL REFERENCES screens(id),
    movie_id      uuid NOT NULL REFERENCES movies(id),
    starts_at     timestamptz NOT NULL,
    ends_at       timestamptz NOT NULL CHECK (ends_at > starts_at),
    language      text NOT NULL,
    format        text NOT NULL DEFAULT '2D' CHECK (format IN ('2D', '3D', 'IMAX 2D', 'IMAX 3D', '4DX')),
    status        text NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'cancelled', 'completed')),
    cancel_reason text,
    settled_at    timestamptz,
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX shows_screen_time_idx ON shows(screen_id, starts_at) WHERE status <> 'cancelled';
CREATE INDEX shows_movie_time_idx ON shows(movie_id, starts_at) WHERE status = 'scheduled';
CREATE INDEX shows_partner_time_idx ON shows(partner_id, starts_at);

-- Price per seat category, GST-inclusive (what the customer sees per seat).
CREATE TABLE show_prices (
    show_id      uuid NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
    category     text NOT NULL CHECK (category IN ('classic', 'premium', 'recliner')),
    price_paise  bigint NOT NULL CHECK (price_paise BETWEEN 100 AND 10000000),
    PRIMARY KEY (show_id, category)
);

-- ---------- bookings ----------

-- A booking starts as a seat hold (pending_payment) and becomes confirmed
-- when the payment is verified (client signature or webhook, whichever first).
CREATE TABLE bookings (
    id                          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code                        text NOT NULL UNIQUE,
    user_id                     uuid NOT NULL REFERENCES users(id),
    show_id                     uuid NOT NULL REFERENCES shows(id),
    partner_id                  uuid NOT NULL REFERENCES partners(id),
    status                      text NOT NULL DEFAULT 'pending_payment'
                                CHECK (status IN ('pending_payment', 'confirmed', 'expired', 'cancelled', 'released')),
    seat_count                  int NOT NULL CHECK (seat_count BETWEEN 1 AND 10),
    -- customer amounts
    ticket_amount_paise         bigint NOT NULL,  -- sum of seat prices (GST-inclusive)
    ticket_gst_paise            bigint NOT NULL,  -- GST inside ticket_amount (partner's GST)
    fee_paise                   bigint NOT NULL,  -- convenience fee before GST (platform)
    fee_gst_paise               bigint NOT NULL,  -- 18% GST on the fee
    total_paise                 bigint NOT NULL CHECK (total_paise = ticket_amount_paise + fee_paise + fee_gst_paise),
    -- partner settlement lines, fixed at confirmation (see internal/pricing)
    commission_paise            bigint NOT NULL DEFAULT 0,
    commission_gst_paise        bigint NOT NULL DEFAULT 0,
    tcs_paise                   bigint NOT NULL DEFAULT 0,
    tds_paise                   bigint NOT NULL DEFAULT 0,
    partner_net_paise           bigint NOT NULL DEFAULT 0,
    hold_expires_at             timestamptz NOT NULL,
    confirmed_at                timestamptz,
    cancelled_at                timestamptz,
    cancel_reason               text CHECK (cancel_reason IN ('user', 'show_cancelled', 'late_payment', 'amount_mismatch', 'admin')),
    checked_in_at               timestamptz,
    checked_in_by               uuid REFERENCES users(id),
    created_at                  timestamptz NOT NULL DEFAULT now(),
    updated_at                  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX bookings_user_idx ON bookings(user_id, created_at DESC);
CREATE INDEX bookings_show_idx ON bookings(show_id, status);
CREATE INDEX bookings_pending_idx ON bookings(hold_expires_at) WHERE status = 'pending_payment';

-- Immutable record of what was booked (survives seat release).
CREATE TABLE booking_seats (
    booking_id   uuid NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    seat_id      uuid NOT NULL REFERENCES seats(id),
    seat_label   text NOT NULL,
    category     text NOT NULL,
    price_paise  bigint NOT NULL,
    PRIMARY KEY (booking_id, seat_id)
);

-- Live seat state per show. One row per (show, seat), created with the show.
-- A seat is taken by updating this row; the WHERE clause makes the update
-- atomic, so two customers can never hold or book the same seat.
CREATE TABLE show_seats (
    show_id     uuid NOT NULL REFERENCES shows(id) ON DELETE CASCADE,
    seat_id     uuid NOT NULL REFERENCES seats(id),
    status      text NOT NULL DEFAULT 'available' CHECK (status IN ('available', 'held', 'booked')),
    booking_id  uuid REFERENCES bookings(id),
    held_until  timestamptz,
    PRIMARY KEY (show_id, seat_id),
    CHECK ((status = 'available') = (booking_id IS NULL))
);
CREATE INDEX show_seats_booking_idx ON show_seats(booking_id) WHERE booking_id IS NOT NULL;

-- ---------- payments ----------

CREATE TABLE payments (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id           uuid NOT NULL REFERENCES bookings(id),
    provider             text NOT NULL DEFAULT 'razorpay',
    provider_order_id    text NOT NULL UNIQUE,
    provider_payment_id  text UNIQUE,
    amount_paise         bigint NOT NULL,
    status               text NOT NULL DEFAULT 'created' CHECK (status IN ('created', 'captured', 'failed')),
    method               text,
    captured_at          timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX payments_booking_idx ON payments(booking_id);

-- Payments captured for an order we no longer want (a second payment on the
-- same order, or a payment after the booking was given up). Each is refunded.
CREATE TABLE stray_payments (
    provider_payment_id  text PRIMARY KEY,
    provider_order_id    text NOT NULL,
    booking_id           uuid REFERENCES bookings(id),
    amount_paise         bigint NOT NULL,
    reason               text NOT NULL,
    created_at           timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE refunds (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id           uuid NOT NULL REFERENCES bookings(id),
    provider_payment_id  text NOT NULL,
    provider_refund_id   text UNIQUE,
    amount_paise         bigint NOT NULL CHECK (amount_paise > 0),
    reason               text NOT NULL CHECK (reason IN ('user_cancel', 'show_cancelled', 'late_payment', 'duplicate_payment', 'amount_mismatch', 'admin')),
    status               text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'processed', 'failed')),
    last_error           text,
    created_at           timestamptz NOT NULL DEFAULT now(),
    processed_at         timestamptz,
    updated_at           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider_payment_id, reason)
);
CREATE INDEX refunds_booking_idx ON refunds(booking_id);

-- Razorpay webhook events, deduplicated by x-razorpay-event-id.
CREATE TABLE webhook_events (
    event_id      text PRIMARY KEY,
    event         text NOT NULL,
    payload       jsonb NOT NULL,
    received_at   timestamptz NOT NULL DEFAULT now(),
    processed_at  timestamptz,
    last_error    text
);

-- ---------- Route (delayed partner payouts) ----------

-- Only used when RAZORPAY_ROUTE_ENABLED=true and the partner has a linked
-- account. One transfer per confirmed booking, created on hold and released
-- after the show; reversed if the booking is refunded before release.
CREATE TABLE route_transfers (
    booking_id            uuid PRIMARY KEY REFERENCES bookings(id),
    partner_id            uuid NOT NULL REFERENCES partners(id),
    show_id               uuid NOT NULL REFERENCES shows(id),
    linked_account_id     text NOT NULL,
    provider_transfer_id  text UNIQUE,
    amount_paise          bigint NOT NULL CHECK (amount_paise > 0),
    status                text NOT NULL DEFAULT 'pending'
                          CHECK (status IN ('pending', 'on_hold', 'released', 'reversed', 'failed')),
    last_error            text,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX route_transfers_show_idx ON route_transfers(show_id, status);

-- ---------- settlements ----------

-- One row per completed show: sum of the confirmed bookings' fixed lines.
CREATE TABLE settlements (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    show_id               uuid NOT NULL UNIQUE REFERENCES shows(id),
    partner_id            uuid NOT NULL REFERENCES partners(id),
    booking_count         int NOT NULL,
    seat_count            int NOT NULL,
    ticket_gross_paise    bigint NOT NULL,  -- GST-inclusive ticket value
    ticket_gst_paise      bigint NOT NULL,
    taxable_value_paise   bigint NOT NULL,  -- ticket value excluding GST (TCS base)
    commission_paise      bigint NOT NULL,
    commission_gst_paise  bigint NOT NULL,
    tcs_paise             bigint NOT NULL,
    tds_paise             bigint NOT NULL,
    net_payable_paise     bigint NOT NULL,
    payout_mode           text NOT NULL CHECK (payout_mode IN ('route', 'manual')),
    status                text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'released', 'paid')),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX settlements_partner_idx ON settlements(partner_id, created_at DESC);
