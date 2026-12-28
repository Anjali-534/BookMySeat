-- Phase 2A: events, sessions, ticket types, review, banners.
-- Partner queries always filter by partner_id; public queries only ever
-- read the events table (the last APPROVED content), never event_revisions.

-- ---------- GST rates & categories ----------

-- name: ListGSTRates :many
SELECT rate_bps, label, active FROM gst_rates ORDER BY rate_bps;

-- name: GSTRateActive :one
SELECT EXISTS (SELECT 1 FROM gst_rates WHERE rate_bps = @rate_bps AND active);

-- name: InsertGSTRate :exec
INSERT INTO gst_rates (rate_bps, label) VALUES (@rate_bps, @label)
ON CONFLICT (rate_bps) DO UPDATE SET label = EXCLUDED.label, active = true;

-- name: SetGSTRateActive :execrows
UPDATE gst_rates SET active = @active WHERE rate_bps = @rate_bps;

-- name: ListEventCategories :many
SELECT slug, name, default_gst_rate_bps, sort, active FROM event_categories
WHERE active OR NOT @active_only::bool
ORDER BY sort, slug;

-- name: GetEventCategory :one
SELECT slug, name, default_gst_rate_bps, sort, active FROM event_categories WHERE slug = @slug;

-- name: UpsertEventCategory :one
INSERT INTO event_categories (slug, name, default_gst_rate_bps, sort, active)
VALUES (@slug, @name, @default_gst_rate_bps, @sort, @active)
ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, default_gst_rate_bps = EXCLUDED.default_gst_rate_bps,
    sort = EXCLUDED.sort, active = EXCLUDED.active
RETURNING slug, name, default_gst_rate_bps, sort, active;

-- ---------- events (partner) ----------

-- name: CreateEvent :one
INSERT INTO events (partner_id, slug, title, category, description, lineup, language, age_limit, duration_min,
                    terms, poster_url, banner_url, created_by)
VALUES (@partner_id, @slug, @title, @category, @description, @lineup, @language, @age_limit, @duration_min,
        @terms, sqlc.narg('poster_url'), sqlc.narg('banner_url'), @created_by)
RETURNING *;

-- name: GetPartnerEvent :one
SELECT * FROM events WHERE id = @id AND partner_id = @partner_id;

-- name: GetPartnerEventForUpdate :one
SELECT * FROM events WHERE id = @id AND partner_id = @partner_id FOR UPDATE;

-- name: UpdateEventContent :one
-- Direct edit: only for events that are not live (draft, rejected, pending_review).
UPDATE events SET title = @title, category = @category, description = @description, lineup = @lineup,
    language = @language, age_limit = @age_limit, duration_min = @duration_min, terms = @terms,
    poster_url = sqlc.narg('poster_url'), banner_url = sqlc.narg('banner_url'), updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ListPartnerEvents :many
SELECT e.id, e.slug, e.title, e.category, e.status, e.review_reason, e.created_at, e.featured_rank,
       (SELECT count(*) FROM event_sessions es WHERE es.event_id = e.id AND es.status <> 'cancelled')::int AS session_count,
       (SELECT min(es.starts_at) FROM event_sessions es WHERE es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now())::timestamptz AS next_session_at,
       EXISTS (SELECT 1 FROM event_revisions r WHERE r.event_id = e.id AND r.status = 'pending') AS has_pending_revision
FROM events e WHERE e.partner_id = @partner_id
ORDER BY e.created_at DESC
LIMIT 200;

-- name: SubmitEvent :one
UPDATE events SET status = 'pending_review', submitted_at = now(), review_reason = NULL, updated_at = now()
WHERE id = @id AND partner_id = @partner_id AND status IN ('draft', 'rejected')
RETURNING id, status;

-- name: ReviewEvent :one
UPDATE events SET status = @status, review_reason = sqlc.narg('reason'), reviewed_by = @reviewed_by, reviewed_at = now(),
    published_at = CASE WHEN @status = 'published' THEN now() ELSE published_at END, updated_at = now()
WHERE id = @id AND status = 'pending_review'
RETURNING id, partner_id, status, title;

-- name: GetEventForReview :one
SELECT id, partner_id, status FROM events WHERE id = @id FOR UPDATE;

-- name: SetEventFeatured :execrows
UPDATE events SET featured_rank = sqlc.narg('featured_rank'), updated_at = now() WHERE id = @id;

-- ---------- revisions (edits to a published event) ----------

-- name: UpsertPendingRevision :one
INSERT INTO event_revisions (event_id, partner_id, content, submitted_by)
VALUES (@event_id, @partner_id, @content, @submitted_by)
ON CONFLICT (event_id) WHERE status = 'pending' DO UPDATE SET content = EXCLUDED.content,
    submitted_by = EXCLUDED.submitted_by, created_at = now()
RETURNING id, status, created_at;

-- name: GetLatestRevision :one
SELECT id, content, status, reason, created_at, reviewed_at FROM event_revisions
WHERE event_id = @event_id ORDER BY created_at DESC LIMIT 1;

-- name: GetRevisionForUpdate :one
SELECT r.id, r.event_id, r.partner_id, r.content, r.status FROM event_revisions r WHERE r.id = @id FOR UPDATE;

-- name: ReviewRevision :exec
UPDATE event_revisions SET status = @status, reason = sqlc.narg('reason'), reviewed_by = @reviewed_by, reviewed_at = now()
WHERE id = @id;

-- name: ListReviewQueue :many
-- New events waiting for approval, and pending edits to published events.
SELECT 'event'::text AS kind, e.id AS ref_id, e.id AS event_id, e.title, e.category, p.display_name AS partner_name,
       e.partner_id, COALESCE(e.submitted_at, e.created_at)::timestamptz AS submitted_at
FROM events e JOIN partners p ON p.id = e.partner_id
WHERE e.status = 'pending_review'
UNION ALL
SELECT 'revision'::text, r.id, e.id, e.title, e.category, p.display_name, e.partner_id, r.created_at
FROM event_revisions r JOIN events e ON e.id = r.event_id JOIN partners p ON p.id = e.partner_id
WHERE r.status = 'pending'
ORDER BY submitted_at;

-- name: GetEventAdmin :one
SELECT e.*, p.display_name AS partner_name FROM events e JOIN partners p ON p.id = e.partner_id WHERE e.id = @id;

-- name: ListEventsAdmin :many
SELECT e.id, e.slug, e.title, e.category, e.status, e.featured_rank, p.display_name AS partner_name,
       (SELECT min(es.starts_at) FROM event_sessions es WHERE es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now())::timestamptz AS next_session_at
FROM events e JOIN partners p ON p.id = e.partner_id
WHERE (sqlc.narg('status')::text IS NULL OR e.status = sqlc.narg('status')::text)
ORDER BY e.created_at DESC
LIMIT 200;

-- ---------- sessions ----------

-- name: CreateSession :one
INSERT INTO event_sessions (event_id, partner_id, venue_id, screen_id, starts_at, ends_at, seating_mode,
                            cancellation_policy, created_by)
VALUES (@event_id, @partner_id, @venue_id, sqlc.narg('screen_id'), @starts_at, @ends_at, @seating_mode,
        @cancellation_policy, @created_by)
RETURNING *;

-- name: CreateSessionSeats :execrows
INSERT INTO show_seats (session_id, seat_id)
SELECT @session_id, id FROM seats WHERE screen_id = @screen_id;

-- name: CountOverlappingOnScreen :one
-- Movie shows and seated sessions on the screen overlapping the window.
SELECT ((SELECT count(*) FROM shows s WHERE s.screen_id = @screen_id::uuid AND s.status <> 'cancelled'
           AND s.starts_at < @window_end::timestamptz AND s.ends_at > @window_start::timestamptz)
      + (SELECT count(*) FROM event_sessions es WHERE es.screen_id = @screen_id::uuid AND es.status <> 'cancelled'
           AND es.starts_at < @window_end::timestamptz AND es.ends_at > @window_start::timestamptz))::int AS n;

-- name: GetPartnerSession :one
SELECT es.*, e.status AS event_status, e.title AS event_title, e.category AS event_category,
       v.name AS venue_name, v.capacity AS venue_capacity, sc.name AS screen_name
FROM event_sessions es
JOIN events e ON e.id = es.event_id
JOIN venues v ON v.id = es.venue_id
LEFT JOIN screens sc ON sc.id = es.screen_id
WHERE es.id = @id AND es.partner_id = @partner_id;

-- name: ListEventSessionsForPartner :many
SELECT es.id, es.venue_id, es.screen_id, es.starts_at, es.ends_at, es.seating_mode, es.status, es.cancel_reason,
       es.cancellation_policy, v.name AS venue_name, sc.name AS screen_name,
       (SELECT count(*) FROM booking_items bi JOIN bookings b ON b.id = bi.booking_id
          WHERE b.target_id = es.id AND b.status = 'confirmed')::int AS tickets_sold,
       (SELECT coalesce(sum(b.ticket_amount_paise), 0) FROM bookings b
          WHERE b.target_id = es.id AND b.status = 'confirmed')::bigint AS ticket_sales_paise
FROM event_sessions es
JOIN venues v ON v.id = es.venue_id
LEFT JOIN screens sc ON sc.id = es.screen_id
WHERE es.event_id = @event_id AND es.partner_id = @partner_id
ORDER BY es.starts_at;

-- name: CancelSession :one
UPDATE event_sessions SET status = 'cancelled', cancel_reason = @reason
WHERE id = @id AND partner_id = @partner_id AND status = 'scheduled' AND starts_at > now()
RETURNING id;

-- name: CompleteEndedSessions :many
UPDATE event_sessions SET status = 'completed'
WHERE status = 'scheduled' AND ends_at < now()
RETURNING id;

-- name: ListUnsettledCompletedSessions :many
SELECT es.id FROM event_sessions es JOIN partners p ON p.id = es.partner_id
WHERE es.status = 'completed' AND es.settled_at IS NULL AND es.ends_at < now() - interval '10 minutes'
  AND p.payout_status = 'active'
LIMIT 100;

-- name: GetSessionForUpdate :one
SELECT * FROM event_sessions WHERE id = @id FOR UPDATE;

-- name: MarkSessionSettled :exec
UPDATE event_sessions SET settled_at = now() WHERE id = @id;

-- name: SeatsOpen :one
-- Seat map / seat stream availability for a show or a seated session.
SELECT (EXISTS (
    SELECT 1 FROM shows s JOIN partners p ON p.id = s.partner_id
    WHERE s.id = @id::uuid AND s.status = 'scheduled' AND p.status = 'approved' AND s.starts_at > now() - interval '3 hours'
) OR EXISTS (
    SELECT 1 FROM event_sessions es JOIN events e ON e.id = es.event_id JOIN partners p ON p.id = es.partner_id
    WHERE es.id = @id::uuid AND es.seating_mode = 'seated' AND es.status = 'scheduled' AND e.status = 'published'
      AND p.status = 'approved' AND es.starts_at > now() - interval '3 hours'
))::bool AS open;

-- ---------- ticket types ----------

-- name: CreateTicketType :one
INSERT INTO ticket_types (session_id, partner_id, screen_id, seat_category, name, description, price_paise,
                          gst_rate_bps, quota, per_order_max, sale_starts_at, sale_ends_at, sort)
VALUES (@session_id, @partner_id, sqlc.narg('screen_id'), sqlc.narg('seat_category'), @name, @description, @price_paise,
        @gst_rate_bps, @quota, @per_order_max, @sale_starts_at, @sale_ends_at, @sort)
RETURNING *;

-- name: GetPartnerTicketTypeForUpdate :one
SELECT * FROM ticket_types WHERE id = @id AND partner_id = @partner_id FOR UPDATE;

-- name: UpdateTicketType :one
-- Price and GST rate changes apply to new holds only: every booked ticket
-- keeps the values copied into booking_items when it was held.
UPDATE ticket_types SET name = @name, description = @description, price_paise = @price_paise,
    gst_rate_bps = @gst_rate_bps, quota = @quota, per_order_max = @per_order_max,
    sale_starts_at = @sale_starts_at, sale_ends_at = @sale_ends_at, sort = @sort, status = @status,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ListSessionTicketTypes :many
SELECT tt.*,
       (SELECT count(*) FROM booking_items bi JOIN bookings b ON b.id = bi.booking_id
          WHERE bi.ticket_type_id = tt.id AND b.status = 'confirmed')::int AS tickets_sold,
       (SELECT coalesce(sum(bi.price_paise), 0) FROM booking_items bi JOIN bookings b ON b.id = bi.booking_id
          WHERE bi.ticket_type_id = tt.id AND b.status = 'confirmed')::bigint AS revenue_paise
FROM ticket_types tt WHERE tt.session_id = @session_id
ORDER BY tt.sort, tt.name;

-- name: SumGAQuota :one
SELECT coalesce(sum(quota), 0)::int FROM ticket_types
WHERE session_id = @session_id AND screen_id IS NULL AND id <> @exclude_id;

-- name: CountSeatsInCategory :one
SELECT count(*)::int FROM seats WHERE screen_id = @screen_id AND category = @category;

-- ---------- public ----------

-- name: ListCityEvents :many
-- Published events with at least one bookable session in the city starting
-- in [from_ts, to_ts).
SELECT e.id, e.slug, e.title, e.category, e.language, e.age_limit, e.duration_min, e.poster_url, e.banner_url,
       min(es.starts_at)::timestamptz AS next_session_at,
       count(DISTINCT es.id)::int AS session_count,
       min(v.name)::text AS venue_name,
       (SELECT min(tt.price_paise) FROM ticket_types tt JOIN event_sessions s2 ON s2.id = tt.session_id
          WHERE s2.event_id = e.id AND tt.status = 'active')::bigint AS min_price_paise
FROM events e
JOIN partners p        ON p.id = e.partner_id AND p.status = 'approved'
JOIN event_sessions es ON es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now()
                      AND es.starts_at >= @from_ts AND es.starts_at < @to_ts
JOIN venues v          ON v.id = es.venue_id AND v.status = 'active' AND v.city_id = @city_id
WHERE e.status = 'published'
  AND (sqlc.narg('category')::text IS NULL OR e.category = sqlc.narg('category')::text)
GROUP BY e.id
ORDER BY min(es.starts_at), e.title
LIMIT 100;

-- name: GetPublishedEventBySlug :one
SELECT e.id, e.slug, e.title, e.category, e.description, e.lineup, e.language, e.age_limit, e.duration_min,
       e.terms, e.poster_url, e.banner_url, c.name AS category_name
FROM events e
JOIN partners p ON p.id = e.partner_id AND p.status = 'approved'
JOIN event_categories c ON c.slug = e.category
WHERE e.slug = @slug AND e.status = 'published';

-- name: ListPublicSessions :many
SELECT es.id, es.starts_at, es.ends_at, es.seating_mode, es.cancellation_policy,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address, v.lat, v.lng,
       c.slug AS city_slug, c.name AS city_name, sc.name AS screen_name,
       (SELECT min(tt.price_paise) FROM ticket_types tt WHERE tt.session_id = es.id AND tt.status = 'active')::bigint AS min_price_paise,
       (CASE WHEN es.seating_mode = 'ga' THEN
            (SELECT coalesce(sum(tt.quota - tt.sold - tt.reserved), 0) FROM ticket_types tt
              WHERE tt.session_id = es.id AND tt.status = 'active')
        ELSE (SELECT count(*) FROM show_seats ss WHERE ss.resource_id = es.id
              AND (ss.status = 'available' OR (ss.status = 'held' AND ss.held_until < now())))
        END)::int AS remaining
FROM event_sessions es
JOIN venues v ON v.id = es.venue_id AND v.status = 'active'
JOIN cities c ON c.id = v.city_id
LEFT JOIN screens sc ON sc.id = es.screen_id
WHERE es.event_id = @event_id AND es.status = 'scheduled' AND es.starts_at > now()
  AND (sqlc.narg('city_id')::uuid IS NULL OR v.city_id = sqlc.narg('city_id')::uuid)
ORDER BY es.starts_at
LIMIT 200;

-- name: GetSessionDetail :one
SELECT es.id, es.event_id, es.partner_id, es.starts_at, es.ends_at, es.seating_mode, es.status, es.screen_id,
       es.cancellation_policy,
       e.slug AS event_slug, e.title AS event_title, e.category, e.age_limit, e.language, e.poster_url,
       e.status AS event_status, e.terms,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address, v.lat, v.lng,
       c.slug AS city_slug, c.name AS city_name, sc.name AS screen_name,
       p.status AS partner_status, p.convenience_fee_paise
FROM event_sessions es
JOIN events e   ON e.id = es.event_id
JOIN venues v   ON v.id = es.venue_id
JOIN cities c   ON c.id = v.city_id
JOIN partners p ON p.id = es.partner_id
LEFT JOIN screens sc ON sc.id = es.screen_id
WHERE es.id = @id;

-- name: ListPublicTicketTypes :many
SELECT tt.id, tt.name, tt.description, tt.price_paise, tt.gst_rate_bps, tt.per_order_max, tt.seat_category,
       tt.sale_starts_at, tt.sale_ends_at,
       (now() >= tt.sale_starts_at AND now() < tt.sale_ends_at)::bool AS on_sale,
       (CASE WHEN tt.screen_id IS NULL THEN tt.quota - tt.sold - tt.reserved
        ELSE (SELECT count(*) FROM show_seats ss JOIN seats st ON st.id = ss.seat_id
              WHERE ss.resource_id = tt.session_id AND st.category = tt.seat_category
                AND (ss.status = 'available' OR (ss.status = 'held' AND ss.held_until < now())))
        END)::int AS remaining
FROM ticket_types tt
WHERE tt.session_id = @session_id AND tt.status = 'active'
ORDER BY tt.sort, tt.price_paise;

-- name: ListFeaturedEvents :many
SELECT e.id, e.slug, e.title, e.category, e.poster_url, e.banner_url, e.featured_rank,
       min(es.starts_at)::timestamptz AS next_session_at
FROM events e
JOIN partners p        ON p.id = e.partner_id AND p.status = 'approved'
JOIN event_sessions es ON es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now()
JOIN venues v          ON v.id = es.venue_id AND v.status = 'active' AND v.city_id = @city_id
WHERE e.status = 'published' AND e.featured_rank IS NOT NULL
GROUP BY e.id
ORDER BY e.featured_rank, min(es.starts_at)
LIMIT 12;

-- ---------- partner reports ----------

-- name: ListSessionAttendees :many
-- For the attendee CSV (names and phones are masked by the handler).
SELECT b.code, bi.seat_label, bi.item_type, COALESCE(tt.name, bi.category)::text AS ticket_type,
       bi.ticket_status, bi.checked_in_at, COALESCE(u.name, '')::text AS name, u.phone
FROM booking_items bi
JOIN bookings b ON b.id = bi.booking_id
JOIN users u    ON u.id = b.user_id
LEFT JOIN ticket_types tt ON tt.id = bi.ticket_type_id
WHERE b.target_id = @session_id AND b.partner_id = @partner_id::uuid AND b.status = 'confirmed'
ORDER BY b.code, bi.seat_label;

-- ---------- banners ----------

-- name: ListActiveBanners :many
SELECT id, vertical, title, subtitle, image_url, link_url, sort FROM banners
WHERE active AND starts_at <= now() AND (ends_at IS NULL OR ends_at > now())
  AND (city_id IS NULL OR city_id = @city_id)
ORDER BY vertical, sort, created_at;

-- name: ListBannersAdmin :many
SELECT b.*, c.name AS city_name FROM banners b LEFT JOIN cities c ON c.id = b.city_id
ORDER BY b.vertical, b.sort, b.created_at;

-- name: CreateBanner :one
INSERT INTO banners (vertical, city_id, title, subtitle, image_url, link_url, starts_at, ends_at, sort, active)
VALUES (@vertical, sqlc.narg('city_id'), @title, @subtitle, sqlc.narg('image_url'), @link_url,
        @starts_at, sqlc.narg('ends_at'), @sort, @active)
RETURNING *;

-- name: UpdateBanner :one
UPDATE banners SET vertical = @vertical, city_id = sqlc.narg('city_id'), title = @title, subtitle = @subtitle,
    image_url = sqlc.narg('image_url'), link_url = @link_url, starts_at = @starts_at, ends_at = sqlc.narg('ends_at'),
    sort = @sort, active = @active
WHERE id = @id
RETURNING *;

-- name: DeleteBanner :execrows
DELETE FROM banners WHERE id = @id;

-- name: FindEventBySlug :one
SELECT * FROM events WHERE slug = @slug;

-- name: SetEventStatusForSeed :exec
UPDATE events SET status = @status, published_at = now(), updated_at = now() WHERE id = @id;
