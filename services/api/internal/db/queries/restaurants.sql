-- Restaurants (table reservations). Partner queries always filter by the
-- partner id resolved by mw.RequirePartner. Public queries read only
-- published restaurants of approved partners (approved content).

-- ---------- cuisines ----------

-- name: ListCuisines :many
SELECT slug, name, sort, active FROM cuisines
WHERE (@active_only::bool = false OR active)
ORDER BY sort, name;

-- name: CountActiveCuisines :one
SELECT count(*)::int FROM cuisines WHERE active AND slug = ANY(@slugs::text[]);

-- name: UpsertCuisine :one
INSERT INTO cuisines (slug, name, sort, active) VALUES (@slug, @name, @sort, @active)
ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, sort = EXCLUDED.sort, active = EXCLUDED.active
RETURNING slug, name, sort, active;

-- ---------- partner: restaurants ----------

-- name: GetPartnerVenueForRestaurant :one
SELECT v.id, v.venue_type, v.status, v.city_id,
       EXISTS (SELECT 1 FROM restaurants r WHERE r.venue_id = v.id) AS has_restaurant
FROM venues v WHERE v.id = @id AND v.partner_id = @partner_id;

-- name: CreateRestaurant :one
INSERT INTO restaurants (partner_id, venue_id, slug, name, description, cuisines, photos, cost_for_two_paise, veg_only,
    amenities, opening_hours, reservation_mode, deposit_per_cover_paise, deposit_gst_rate_bps, cancellation_policy,
    max_party_size, booking_lead_min, dining_duration_min, created_by)
VALUES (@partner_id, @venue_id, @slug, @name, @description, @cuisines, @photos, @cost_for_two_paise, @veg_only,
    @amenities, @opening_hours, @reservation_mode, @deposit_per_cover_paise, @deposit_gst_rate_bps, @cancellation_policy,
    @max_party_size, @booking_lead_min, @dining_duration_min, @created_by)
RETURNING *;

-- name: ListPartnerRestaurants :many
SELECT r.id, r.slug, r.name, r.status, r.review_reason, r.reservation_mode, r.created_at, r.venue_id, v.name AS venue_name,
       EXISTS (SELECT 1 FROM restaurant_revisions rv WHERE rv.restaurant_id = r.id AND rv.status = 'pending') AS has_pending_revision,
       (SELECT count(*) FROM slot_rules sr WHERE sr.restaurant_id = r.id)::int AS rule_count
FROM restaurants r JOIN venues v ON v.id = r.venue_id
WHERE r.partner_id = @partner_id
ORDER BY r.created_at DESC
LIMIT 200;

-- name: GetPartnerRestaurant :one
SELECT * FROM restaurants WHERE id = @id AND partner_id = @partner_id;

-- name: GetPartnerRestaurantForUpdate :one
SELECT * FROM restaurants WHERE id = @id AND partner_id = @partner_id FOR UPDATE;

-- name: UpdateRestaurantContent :exec
-- The reviewed fields (name, description, cuisines, photos).
UPDATE restaurants SET name = @name, description = @description, cuisines = @cuisines, photos = @photos, updated_at = now()
WHERE id = @id;

-- name: UpdateRestaurantSettings :exec
-- Fields that apply at once, even on a published restaurant.
UPDATE restaurants SET cost_for_two_paise = @cost_for_two_paise, veg_only = @veg_only, amenities = @amenities,
    opening_hours = @opening_hours, reservation_mode = @reservation_mode, deposit_per_cover_paise = @deposit_per_cover_paise,
    deposit_gst_rate_bps = @deposit_gst_rate_bps, cancellation_policy = @cancellation_policy, max_party_size = @max_party_size,
    booking_lead_min = @booking_lead_min, dining_duration_min = @dining_duration_min, updated_at = now()
WHERE id = @id;

-- name: SubmitRestaurant :one
UPDATE restaurants SET status = 'pending_review', submitted_at = now(), review_reason = NULL, updated_at = now()
WHERE id = @id AND partner_id = @partner_id AND status IN ('draft', 'rejected')
RETURNING id, status;

-- name: UpsertPendingRestaurantRevision :one
INSERT INTO restaurant_revisions (restaurant_id, partner_id, content, submitted_by)
VALUES (@restaurant_id, @partner_id, @content, @submitted_by)
ON CONFLICT (restaurant_id) WHERE status = 'pending' DO UPDATE SET content = EXCLUDED.content,
    submitted_by = EXCLUDED.submitted_by, created_at = now()
RETURNING id, status, created_at;

-- name: GetLatestRestaurantRevision :one
SELECT id, content, status, reason, created_at, reviewed_at FROM restaurant_revisions
WHERE restaurant_id = @restaurant_id ORDER BY created_at DESC LIMIT 1;

-- ---------- slot rules & overrides ----------

-- name: ListSlotRules :many
SELECT id, weekday, start_min, end_min, interval_min, covers_per_slot, offer_text
FROM slot_rules WHERE restaurant_id = @restaurant_id
ORDER BY weekday, start_min;

-- name: DeleteSlotRules :exec
DELETE FROM slot_rules WHERE restaurant_id = @restaurant_id;

-- name: InsertSlotRule :exec
INSERT INTO slot_rules (restaurant_id, weekday, start_min, end_min, interval_min, covers_per_slot, offer_text)
VALUES (@restaurant_id, @weekday, @start_min, @end_min, @interval_min, @covers_per_slot, sqlc.narg('offer_text'));

-- name: ListSlotOverrides :many
SELECT date, closed, covers_per_slot, note FROM slot_overrides
WHERE restaurant_id = @restaurant_id AND date >= @from_date
ORDER BY date;

-- name: UpsertSlotOverride :exec
INSERT INTO slot_overrides (restaurant_id, date, closed, covers_per_slot, note)
VALUES (@restaurant_id, @date, @closed, sqlc.narg('covers_per_slot'), @note)
ON CONFLICT (restaurant_id, date) DO UPDATE SET closed = EXCLUDED.closed, covers_per_slot = EXCLUDED.covers_per_slot,
    note = EXCLUDED.note;

-- name: DeleteSlotOverride :execrows
DELETE FROM slot_overrides WHERE restaurant_id = @restaurant_id AND date = @date;

-- ---------- materialiser ----------

-- name: ListRestaurantsToMaterialise :many
SELECT id FROM restaurants WHERE status IN ('draft', 'pending_review', 'published', 'rejected') ORDER BY id;

-- name: LockMaterialise :exec
-- One materialiser per restaurant at a time (transaction-scoped).
SELECT pg_advisory_xact_lock(hashtextextended('materialise:' || @restaurant_key::text, 0));

-- name: GetRestaurantForMaterialise :one
SELECT id, partner_id, status, opening_hours, dining_duration_min FROM restaurants WHERE id = @id;

-- name: UpsertSlots :execrows
-- Creates the slots the rules call for. An existing slot keeps its
-- reservations: covers_total never drops below reserved + booked, an offer
-- the partner set by hand is kept, and nothing is written when nothing
-- changed (so a second run is a no-op).
INSERT INTO restaurant_slots (restaurant_id, partner_id, starts_at, ends_at, covers_total, offer_text)
SELECT @restaurant_id, @partner_id, t.s, t.e, t.c, NULLIF(t.o, '')
FROM (SELECT unnest(@starts::timestamptz[]) AS s, unnest(@ends::timestamptz[]) AS e,
             unnest(@covers::int[]) AS c, unnest(@offers::text[]) AS o) AS t
ON CONFLICT (restaurant_id, starts_at) DO UPDATE SET
    ends_at = EXCLUDED.ends_at,
    covers_total = GREATEST(EXCLUDED.covers_total, restaurant_slots.covers_reserved + restaurant_slots.covers_booked),
    offer_text = CASE WHEN restaurant_slots.offer_manual THEN restaurant_slots.offer_text ELSE EXCLUDED.offer_text END,
    retired = false,
    updated_at = now()
WHERE restaurant_slots.status = 'scheduled'
  AND (restaurant_slots.ends_at, restaurant_slots.retired,
       restaurant_slots.covers_total,
       CASE WHEN restaurant_slots.offer_manual THEN restaurant_slots.offer_text ELSE EXCLUDED.offer_text END)
      IS DISTINCT FROM
      (EXCLUDED.ends_at, false,
       GREATEST(EXCLUDED.covers_total, restaurant_slots.covers_reserved + restaurant_slots.covers_booked),
       restaurant_slots.offer_text);

-- name: DeleteUnusedSlots :execrows
-- Future slots the rules no longer make and no booking ever pointed at.
DELETE FROM restaurant_slots rs
WHERE rs.restaurant_id = @restaurant_id AND rs.status = 'scheduled'
  AND rs.starts_at > now() AND rs.starts_at < @until
  AND NOT (rs.starts_at = ANY(@keep::timestamptz[]))
  AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.restaurant_slot_id = rs.id)
  AND NOT EXISTS (SELECT 1 FROM reservations r WHERE r.slot_id = rs.id);

-- name: RetireUsedSlots :execrows
-- Future slots the rules no longer make that have bookings: kept, not
-- bookable, still listed for the partner with their reservations.
UPDATE restaurant_slots rs SET retired = true, updated_at = now()
WHERE rs.restaurant_id = @restaurant_id AND rs.status = 'scheduled' AND NOT rs.retired
  AND rs.starts_at > now() AND rs.starts_at < @until
  AND NOT (rs.starts_at = ANY(@keep::timestamptz[]));

-- ---------- partner: slots & reservations ----------

-- name: ListPartnerSlotsForDay :many
SELECT id, starts_at, ends_at, covers_total, covers_reserved, covers_booked, offer_text, offer_manual,
       blocked, retired, status, cancel_reason
FROM restaurant_slots
WHERE restaurant_id = @restaurant_id AND partner_id = @partner_id AND starts_at >= @from_ts AND starts_at < @to_ts
ORDER BY starts_at;

-- name: GetPartnerSlotForUpdate :one
SELECT rs.*, r.name AS restaurant_name FROM restaurant_slots rs JOIN restaurants r ON r.id = rs.restaurant_id
WHERE rs.id = @id AND rs.partner_id = @partner_id
FOR UPDATE OF rs;

-- name: SetSlotBlocked :exec
UPDATE restaurant_slots SET blocked = @blocked, blocked_by = CASE WHEN @blocked::bool THEN @by::uuid END,
    blocked_at = CASE WHEN @blocked::bool THEN now() END, updated_at = now()
WHERE id = @id;

-- name: SetSlotOffer :exec
UPDATE restaurant_slots SET offer_text = sqlc.narg('offer_text'), offer_manual = @offer_manual, updated_at = now()
WHERE id = @id;

-- name: CancelSlot :one
UPDATE restaurant_slots SET status = 'cancelled', cancel_reason = @reason, updated_at = now()
WHERE id = @id AND partner_id = @partner_id AND status = 'scheduled' AND starts_at > now()
RETURNING id;

-- name: ListRestaurantReservationsForDay :many
-- The partner's "Today" view: every confirmed or cancelled reservation of
-- the day with the money lines (deposit paid, what the partner receives).
SELECT b.id AS booking_id, b.code, b.status AS booking_status, b.cancel_reason, b.created_at, b.confirmed_at, b.cancelled_at,
       b.ticket_amount_paise, b.commission_paise, b.commission_gst_paise, b.tcs_paise, b.tds_paise, b.partner_net_paise,
       rs.id AS slot_id, rs.starts_at,
       r.party_size, r.mode, r.status, r.special_request, r.arrived_at, r.seated_at, r.no_show_at,
       COALESCE(u.name, '')::text AS guest_name, u.phone AS guest_phone
FROM reservations r
JOIN bookings b          ON b.id = r.booking_id
JOIN restaurant_slots rs ON rs.id = r.slot_id
JOIN users u             ON u.id = b.user_id
WHERE r.restaurant_id = @restaurant_id AND b.partner_id = @partner_id::uuid
  AND b.status IN ('confirmed', 'cancelled')
  AND rs.starts_at >= @from_ts AND rs.starts_at < @to_ts
ORDER BY rs.starts_at, b.created_at;

-- name: GetReservationViewSeenAt :one
SELECT seen_at FROM reservation_views WHERE restaurant_id = @restaurant_id AND user_id = @user_id;

-- name: MarkReservationsSeen :one
INSERT INTO reservation_views (restaurant_id, user_id, seen_at) VALUES (@restaurant_id, @user_id, now())
ON CONFLICT (restaurant_id, user_id) DO UPDATE SET seen_at = now()
RETURNING seen_at;

-- name: CountNewReservations :one
-- Confirmed reservations created after the user last looked (any date).
SELECT count(*)::int FROM reservations r JOIN bookings b ON b.id = r.booking_id
WHERE r.restaurant_id = @restaurant_id AND b.status = 'confirmed' AND b.confirmed_at > @since;

-- name: GetPartnerReservationForUpdate :one
SELECT r.*, b.status AS booking_status, b.ticket_status, b.code, rs.starts_at, rs.ends_at
FROM reservations r
JOIN bookings b          ON b.id = r.booking_id
JOIN restaurant_slots rs ON rs.id = r.slot_id
WHERE r.booking_id = @booking_id AND b.partner_id = @partner_id::uuid
FOR UPDATE OF r;

-- name: SetReservationStatus :exec
UPDATE reservations SET status = @status,
    arrived_at = CASE WHEN @status::text IN ('arrived', 'seated') THEN COALESCE(arrived_at, now()) WHEN @status::text = 'booked' THEN NULL ELSE arrived_at END,
    seated_at  = CASE WHEN @status::text = 'seated' THEN COALESCE(seated_at, now()) WHEN @status::text IN ('booked', 'arrived') THEN NULL ELSE seated_at END,
    no_show_at = CASE WHEN @status::text = 'no_show' THEN now() ELSE NULL END,
    marked_by = @by
WHERE booking_id = @booking_id;

-- name: MarkReservationArrivedByCheckin :exec
-- A QR scan or typed-code admission at the door: the guest has arrived
-- (also clears a no-show if they turn up late).
UPDATE reservations SET status = 'arrived', arrived_at = COALESCE(arrived_at, now()), no_show_at = NULL, marked_by = @by
WHERE booking_id = @booking_id AND status IN ('booked', 'no_show');

-- name: CheckInReservationTicket :one
-- Arrived / Seated from the partner's list: the reservation's ticket is
-- used, like a scan at the door.
WITH t AS (
    UPDATE booking_items SET ticket_status = 'used', checked_in_at = now(), checked_in_by = @by
    WHERE booking_id = @booking_id AND item_type = 'reservation' AND ticket_status = 'valid'
    RETURNING checked_in_at
)
UPDATE bookings SET checked_in_at = COALESCE(bookings.checked_in_at, now()), checked_in_by = COALESCE(bookings.checked_in_by, @by),
    updated_at = now()
WHERE bookings.id = @booking_id
RETURNING checked_in_at;

-- name: GetReservationForBooking :one
SELECT r.party_size, r.mode, r.status, r.special_request, r.deposit_per_cover_paise, r.cancellation_policy,
       r.arrived_at, r.seated_at, r.no_show_at, r.restaurant_id, r.slot_id
FROM reservations r WHERE r.booking_id = @booking_id;

-- ---------- customer: reserving ----------

-- name: LockSlotForBooking :one
-- Locks the slot row for the reservation. The covers counters live on this
-- row, so a shared lock would deadlock two reservations upgrading it for the
-- counter UPDATE; NO KEY UPDATE queues them instead (each is a short
-- transaction) and still lets bookings reference the slot by foreign key.
SELECT rs.id, rs.restaurant_id, rs.partner_id, rs.starts_at, rs.ends_at, rs.status, rs.blocked, rs.retired,
       rs.covers_total, rs.covers_reserved, rs.covers_booked,
       r.name, r.status AS restaurant_status, r.reservation_mode, r.deposit_per_cover_paise, r.deposit_gst_rate_bps,
       r.cancellation_policy, r.max_party_size, r.booking_lead_min,
       p.status AS partner_status, p.convenience_fee_paise
FROM restaurant_slots rs
JOIN restaurants r ON r.id = rs.restaurant_id
JOIN partners p    ON p.id = rs.partner_id
WHERE rs.id = @id
FOR NO KEY UPDATE OF rs;

-- name: BookCovers :execrows
-- FREE reservation: confirmed at once. Never over capacity.
UPDATE restaurant_slots SET covers_booked = covers_booked + @n::int
WHERE id = @id AND status = 'scheduled' AND NOT blocked AND NOT retired
  AND covers_reserved + covers_booked + @n::int <= covers_total;

-- name: ReserveCovers :execrows
-- DEPOSIT hold: like a GA hold.
UPDATE restaurant_slots SET covers_reserved = covers_reserved + @n::int
WHERE id = @id AND status = 'scheduled' AND NOT blocked AND NOT retired
  AND covers_reserved + covers_booked + @n::int <= covers_total;

-- name: ConfirmCoversReserved :execrows
UPDATE restaurant_slots SET covers_reserved = covers_reserved - @n::int, covers_booked = covers_booked + @n::int
WHERE id = @id AND covers_reserved >= @n::int;

-- name: BookCoversLate :execrows
-- Payment after the hold lapsed: book again only if the slot still takes it.
UPDATE restaurant_slots SET covers_booked = covers_booked + @n::int
WHERE id = @id AND status = 'scheduled' AND NOT blocked AND NOT retired AND starts_at > now()
  AND covers_reserved + covers_booked + @n::int <= covers_total;

-- name: ReleaseCoversReserved :exec
UPDATE restaurant_slots SET covers_reserved = covers_reserved - @n::int WHERE id = @id;

-- name: ReturnCoversBooked :exec
UPDATE restaurant_slots SET covers_booked = covers_booked - @n::int WHERE id = @id;

-- name: CountCovers :many
-- Party sizes per slot across bookings, in slot id order (the order every
-- counter update takes its row locks in).
SELECT slot_id, sum(party_size)::int AS n
FROM reservations
WHERE booking_id = ANY(@booking_ids::uuid[])
GROUP BY slot_id
ORDER BY slot_id;

-- name: InsertReservation :exec
INSERT INTO reservations (booking_id, restaurant_id, slot_id, user_id, party_size, mode, deposit_per_cover_paise,
    cancellation_policy, special_request)
VALUES (@booking_id, @restaurant_id, @slot_id, @user_id, @party_size, @mode, @deposit_per_cover_paise,
    @cancellation_policy, @special_request);

-- name: LockUserReservations :exec
-- Serialises one user's reservations (the free-reservation limit).
SELECT pg_advisory_xact_lock(hashtextextended('reservations:' || @user_key::text, 0));

-- name: CountUpcomingFreeReservations :one
SELECT count(*)::int FROM reservations r
JOIN bookings b          ON b.id = r.booking_id
JOIN restaurant_slots rs ON rs.id = r.slot_id
WHERE r.user_id = @user_id AND r.mode = 'free' AND r.status = 'booked'
  AND b.status = 'confirmed' AND rs.starts_at > now();

-- name: CountRecentNoShows :one
SELECT count(*)::int FROM reservations
WHERE user_id = @user_id AND status = 'no_show' AND no_show_at > now() - make_interval(days => @days::int);

-- name: GetSlotState :one
SELECT status, starts_at FROM restaurant_slots WHERE id = @id;

-- ---------- completion & settlement ----------

-- name: CompleteEndedSlots :many
-- Ended slots are completed. Only slots with paid (deposit) bookings need a
-- settlement; the rest are marked settled at once.
UPDATE restaurant_slots rs SET status = 'completed', updated_at = now(),
    settled_at = CASE WHEN EXISTS (SELECT 1 FROM bookings b WHERE b.restaurant_slot_id = rs.id
                                   AND b.status = 'confirmed' AND b.total_paise > 0) THEN NULL ELSE now() END
WHERE rs.status = 'scheduled' AND rs.ends_at < now()
RETURNING rs.id, (rs.settled_at IS NULL)::bool AS needs_settlement;

-- name: ListUnsettledCompletedSlots :many
SELECT rs.id FROM restaurant_slots rs JOIN partners p ON p.id = rs.partner_id
WHERE rs.status = 'completed' AND rs.settled_at IS NULL AND rs.ends_at < now() - interval '10 minutes'
  AND p.payout_status = 'active'
LIMIT 100;

-- name: GetSlotForUpdate :one
SELECT * FROM restaurant_slots WHERE id = @id FOR UPDATE;

-- name: MarkSlotSettled :exec
UPDATE restaurant_slots SET settled_at = now() WHERE id = @id;

-- ---------- notifications ----------

-- name: ListPartnerAlertRecipients :many
-- Owners and managers of the partner (restaurant alerts): push to their
-- devices, SMS to their phone, email to their own address or the partner's.
SELECT u.id, u.phone, COALESCE(u.email, p.contact_email, '')::text AS email
FROM partner_users pu
JOIN users u    ON u.id = pu.user_id
JOIN partners p ON p.id = pu.partner_id
WHERE pu.partner_id = @partner_id AND pu.role IN ('partner_owner', 'partner_manager') AND pu.is_active
ORDER BY u.id;

-- name: GetReservationNotifyInfo :one
SELECT b.id, b.code, b.partner_id, b.status, b.ticket_amount_paise, b.partner_net_paise,
       r.party_size, r.mode, r.special_request, rs.starts_at, rt.name AS restaurant_name, rt.id AS restaurant_id,
       COALESCE(u.name, '')::text AS guest_name
FROM bookings b
JOIN reservations r      ON r.booking_id = b.id
JOIN restaurant_slots rs ON rs.id = r.slot_id
JOIN restaurants rt      ON rt.id = r.restaurant_id
JOIN users u             ON u.id = b.user_id
WHERE b.id = @id;

-- ---------- public ----------

-- name: ListCityRestaurants :many
-- Published restaurants in the city. "tonight": a bookable slot for the
-- party today from 17:00 IST (or now, if later) until midnight.
SELECT r.id, r.slug, r.name, r.cuisines, r.cost_for_two_paise, r.veg_only, r.photos, r.reservation_mode,
       r.deposit_per_cover_paise, v.name AS venue_name, v.address AS venue_address,
       COALESCE((SELECT rs.offer_text FROM restaurant_slots rs
         WHERE rs.restaurant_id = r.id AND rs.status = 'scheduled' AND rs.offer_text IS NOT NULL
           AND NOT rs.blocked AND NOT rs.retired AND rs.starts_at > now()
         ORDER BY rs.starts_at LIMIT 1), '')::text AS next_offer
FROM restaurants r
JOIN partners p ON p.id = r.partner_id AND p.status = 'approved'
JOIN venues v   ON v.id = r.venue_id AND v.status = 'active' AND v.city_id = @city_id
WHERE r.status = 'published'
  AND (sqlc.narg('cuisine')::text IS NULL OR sqlc.narg('cuisine')::text = ANY(r.cuisines))
  AND (@veg_only::bool = false OR r.veg_only)
  AND (sqlc.narg('cost_max')::bigint IS NULL OR r.cost_for_two_paise <= sqlc.narg('cost_max')::bigint)
  AND (@tonight::bool = false OR EXISTS (
        SELECT 1 FROM restaurant_slots rs
        WHERE rs.restaurant_id = r.id AND rs.status = 'scheduled' AND NOT rs.blocked AND NOT rs.retired
          AND rs.starts_at > now() + make_interval(mins => r.booking_lead_min)
          AND rs.starts_at >= @tonight_from AND rs.starts_at < @tonight_to
          AND rs.covers_total - rs.covers_reserved - rs.covers_booked >= @party::int))
ORDER BY r.name
LIMIT 100;

-- name: GetPublishedRestaurantBySlug :one
SELECT r.id, r.slug, r.name, r.description, r.cuisines, r.photos, r.cost_for_two_paise, r.veg_only, r.amenities,
       r.opening_hours, r.reservation_mode, r.deposit_per_cover_paise, r.deposit_gst_rate_bps, r.cancellation_policy,
       r.max_party_size, r.booking_lead_min, r.dining_duration_min,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address, v.lat, v.lng,
       c.slug AS city_slug, c.name AS city_name, p.convenience_fee_paise
FROM restaurants r
JOIN partners p ON p.id = r.partner_id AND p.status = 'approved'
JOIN venues v   ON v.id = r.venue_id AND v.status = 'active'
JOIN cities c   ON c.id = v.city_id
WHERE r.slug = @slug AND r.status = 'published';

-- name: ListPublicSlots :many
SELECT rs.id, rs.starts_at, rs.ends_at, rs.offer_text,
       (rs.covers_total - rs.covers_reserved - rs.covers_booked)::int AS covers_left
FROM restaurant_slots rs
WHERE rs.restaurant_id = @restaurant_id AND rs.status = 'scheduled' AND NOT rs.blocked AND NOT rs.retired
  AND rs.starts_at >= @from_ts AND rs.starts_at < @to_ts
  AND rs.starts_at > now() + make_interval(mins => @lead_min::int)
ORDER BY rs.starts_at;

-- ---------- admin ----------

-- name: ListRestaurantReviewQueue :many
SELECT 'restaurant'::text AS kind, r.id AS ref_id, r.id AS restaurant_id, r.name, p.display_name AS partner_name,
       r.partner_id, COALESCE(r.submitted_at, r.created_at)::timestamptz AS submitted_at
FROM restaurants r JOIN partners p ON p.id = r.partner_id
WHERE r.status = 'pending_review'
UNION ALL
SELECT 'revision'::text, rv.id, r.id, r.name, p.display_name, r.partner_id, rv.created_at
FROM restaurant_revisions rv JOIN restaurants r ON r.id = rv.restaurant_id JOIN partners p ON p.id = r.partner_id
WHERE rv.status = 'pending'
ORDER BY submitted_at;

-- name: ListRestaurantsAdmin :many
SELECT r.id, r.slug, r.name, r.status, r.reservation_mode, r.created_at, p.display_name AS partner_name,
       v.name AS venue_name, c.name AS city_name
FROM restaurants r
JOIN partners p ON p.id = r.partner_id
JOIN venues v   ON v.id = r.venue_id
JOIN cities c   ON c.id = v.city_id
WHERE (sqlc.narg('status')::text IS NULL OR r.status = sqlc.narg('status')::text)
ORDER BY r.created_at DESC
LIMIT 200;

-- name: GetRestaurantAdmin :one
SELECT r.*, p.display_name AS partner_name FROM restaurants r JOIN partners p ON p.id = r.partner_id WHERE r.id = @id;

-- name: GetRestaurantForUpdate :one
SELECT * FROM restaurants WHERE id = @id FOR UPDATE;

-- name: ReviewRestaurant :one
UPDATE restaurants SET status = @status, review_reason = sqlc.narg('reason'), reviewed_by = @reviewed_by, reviewed_at = now(),
    published_at = CASE WHEN @status::text = 'published' THEN COALESCE(published_at, now()) ELSE published_at END,
    updated_at = now()
WHERE id = @id
RETURNING id, status;

-- name: GetRestaurantRevisionForUpdate :one
SELECT id, restaurant_id, partner_id, content, status FROM restaurant_revisions WHERE id = @id FOR UPDATE;

-- name: ReviewRestaurantRevision :exec
UPDATE restaurant_revisions SET status = @status, reason = sqlc.narg('reason'), reviewed_by = @reviewed_by, reviewed_at = now()
WHERE id = @id;

-- ---------- seed ----------

-- name: FindRestaurantByVenue :one
SELECT id, status FROM restaurants WHERE venue_id = @venue_id;
