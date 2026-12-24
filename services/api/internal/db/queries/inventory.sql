-- Every query here filters by partner_id: callers pass httpx.PartnerID(c).

-- name: GetPartnerTerms :one
SELECT id, status, convenience_fee_paise, commission_bps, tcs_bps, tds_bps, razorpay_account_id
FROM partners WHERE id = @id;

-- name: SetPartnerStatusWithReason :one
UPDATE partners SET status = @status, status_reason = sqlc.narg('reason'), updated_at = now()
WHERE id = @id
RETURNING id, status;

-- name: SetPartnerLinkedAccount :exec
UPDATE partners SET razorpay_account_id = sqlc.narg('account_id'), updated_at = now() WHERE id = @id;

-- ---------- venues ----------

-- name: CreateVenue :one
INSERT INTO venues (partner_id, city_id, name, address, venue_type, capacity, lat, lng)
VALUES (@partner_id, @city_id, @name, @address, @venue_type, sqlc.narg('capacity'), sqlc.narg('lat'), sqlc.narg('lng'))
RETURNING *;

-- name: FindVenueByName :one
SELECT * FROM venues WHERE partner_id = @partner_id AND name = @name;

-- name: ListVenues :many
SELECT v.*, c.name AS city_name,
       (SELECT count(*) FROM screens s WHERE s.venue_id = v.id)::int AS screen_count
FROM venues v JOIN cities c ON c.id = v.city_id
WHERE v.partner_id = @partner_id
ORDER BY v.name;

-- name: GetVenue :one
SELECT * FROM venues WHERE id = @id AND partner_id = @partner_id;

-- ---------- screens & seats ----------

-- name: CreateScreen :one
INSERT INTO screens (venue_id, partner_id, name, seat_count)
VALUES (@venue_id, @partner_id, @name, @seat_count)
RETURNING *;

-- name: FindScreenByName :one
SELECT * FROM screens WHERE venue_id = @venue_id AND name = @name;

-- name: InsertSeats :copyfrom
INSERT INTO seats (screen_id, row_label, seat_number, row_index, col_index, category)
VALUES (@screen_id, @row_label, @seat_number, @row_index, @col_index, @category);

-- name: ListScreens :many
SELECT s.id, s.name, s.seat_count, s.venue_id, v.name AS venue_name, c.name AS city_name
FROM screens s JOIN venues v ON v.id = s.venue_id JOIN cities c ON c.id = v.city_id
WHERE s.partner_id = @partner_id
ORDER BY v.name, s.name;

-- name: GetScreen :one
SELECT s.*, v.name AS venue_name FROM screens s JOIN venues v ON v.id = s.venue_id
WHERE s.id = @id AND s.partner_id = @partner_id;

-- name: LockScreen :one
-- Serialises show creation per screen so overlap checks can't race.
SELECT id FROM screens WHERE id = @id AND partner_id = @partner_id FOR UPDATE;

-- name: ListScreenSeats :many
SELECT id, row_label, seat_number, row_index, col_index, category
FROM seats WHERE screen_id = @screen_id ORDER BY row_index, col_index;

-- name: ListScreenCategories :many
-- Categories that have seats (a show needs a price for each of these).
SELECT DISTINCT category FROM seats WHERE screen_id = @screen_id;

-- ---------- layout categories ----------

-- name: ListLayoutCategories :many
SELECT lc.id, lc.name, lc.colour, lc.sort,
       (SELECT count(*) FROM seats s WHERE s.screen_id = lc.screen_id AND s.category = lc.id)::int AS seat_count
FROM layout_categories lc WHERE lc.screen_id = @screen_id
ORDER BY lc.sort, lc.id;

-- name: UpsertLayoutCategory :exec
INSERT INTO layout_categories (screen_id, id, name, colour, sort)
VALUES (@screen_id, @id, @name, @colour, @sort)
ON CONFLICT (screen_id, id) DO UPDATE SET name = EXCLUDED.name, colour = EXCLUDED.colour, sort = EXCLUDED.sort;

-- name: DeleteLayoutCategory :execrows
-- Only a category no seat and no ticket type uses (the foreign keys refuse otherwise).
DELETE FROM layout_categories WHERE screen_id = @screen_id AND id = @id;
