-- ---------- movies (admin) ----------

-- name: CreateMovie :one
INSERT INTO movies (slug, title, synopsis, duration_min, certificate, languages, genres, release_date, poster_url, banner_url)
VALUES (@slug, @title, @synopsis, @duration_min, @certificate, @languages, @genres, @release_date, @poster_url, @banner_url)
RETURNING *;

-- name: UpsertMovieBySlug :one
INSERT INTO movies (slug, title, synopsis, duration_min, certificate, languages, genres, release_date, poster_url, banner_url)
VALUES (@slug, @title, @synopsis, @duration_min, @certificate, @languages, @genres, @release_date, @poster_url, @banner_url)
ON CONFLICT (slug) DO UPDATE SET
    title = EXCLUDED.title, synopsis = EXCLUDED.synopsis, duration_min = EXCLUDED.duration_min,
    certificate = EXCLUDED.certificate, languages = EXCLUDED.languages, genres = EXCLUDED.genres,
    release_date = EXCLUDED.release_date, poster_url = EXCLUDED.poster_url, banner_url = EXCLUDED.banner_url,
    updated_at = now()
RETURNING *;

-- name: UpdateMovieStatus :one
UPDATE movies SET status = @status, updated_at = now() WHERE id = @id RETURNING *;

-- name: ListMoviesAdmin :many
SELECT * FROM movies ORDER BY release_date DESC, title LIMIT @lim OFFSET @off;

-- name: ListActiveMovies :many
SELECT * FROM movies WHERE status = 'active' ORDER BY release_date DESC, title;

-- name: GetMovie :one
SELECT * FROM movies WHERE id = @id;

-- name: GetMovieBySlug :one
SELECT * FROM movies WHERE slug = @slug AND status = 'active';

-- ---------- public listings ----------

-- name: GetCityBySlug :one
SELECT id, slug, name, state FROM cities WHERE slug = @slug AND is_active;

-- name: ListNowShowingInCity :many
-- Movies with at least one bookable future show in the city.
SELECT m.id, m.slug, m.title, m.duration_min, m.certificate, m.languages, m.genres,
       m.release_date, m.poster_url, m.banner_url,
       min(s.starts_at)::timestamptz AS next_show_at
FROM movies m
JOIN shows s    ON s.movie_id = m.id AND s.status = 'scheduled' AND s.starts_at > now()
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id AND v.status = 'active' AND v.city_id = @city_id
JOIN partners p ON p.id = s.partner_id AND p.status = 'approved'
WHERE m.status = 'active'
GROUP BY m.id
ORDER BY m.release_date DESC, m.title;

-- name: ListComingSoon :many
SELECT id, slug, title, duration_min, certificate, languages, genres, release_date, poster_url, banner_url
FROM movies
WHERE status = 'active' AND release_date > current_date
ORDER BY release_date, title
LIMIT 20;

-- name: ListShowsForMovieInCity :many
SELECT s.id, s.starts_at, s.language, s.format,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address,
       sc.name AS screen_name, sc.seat_count,
       (SELECT min(sp.price_paise) FROM show_prices sp WHERE sp.show_id = s.id)::bigint AS min_price_paise,
       (SELECT count(*) FROM show_seats ss WHERE ss.resource_id = s.id
          AND (ss.status = 'available' OR (ss.status = 'held' AND ss.held_until < now())))::int AS seats_available
FROM shows s
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id AND v.status = 'active'
JOIN partners p ON p.id = s.partner_id AND p.status = 'approved'
WHERE s.movie_id = @movie_id AND v.city_id = @city_id AND s.status = 'scheduled'
  AND s.starts_at >= @from_ts AND s.starts_at < @to_ts AND s.starts_at > now()
ORDER BY v.name, s.starts_at;

-- name: ListShowDatesForMovieInCity :many
-- Distinct IST dates with bookable shows (for the date strip).
SELECT DISTINCT (s.starts_at AT TIME ZONE 'Asia/Kolkata')::date AS show_date
FROM shows s
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id AND v.status = 'active'
JOIN partners p ON p.id = s.partner_id AND p.status = 'approved'
WHERE s.movie_id = @movie_id AND v.city_id = @city_id AND s.status = 'scheduled' AND s.starts_at > now()
ORDER BY show_date
LIMIT 14;

-- name: GetShowDetail :one
SELECT s.id, s.partner_id, s.screen_id, s.movie_id, s.starts_at, s.ends_at, s.language, s.format, s.status,
       m.title AS movie_title, m.slug AS movie_slug, m.certificate, m.duration_min, m.poster_url,
       v.id AS venue_id, v.name AS venue_name, v.address AS venue_address,
       sc.name AS screen_name, c.slug AS city_slug, c.name AS city_name,
       p.status AS partner_status, p.convenience_fee_paise
FROM shows s
JOIN movies m   ON m.id = s.movie_id
JOIN screens sc ON sc.id = s.screen_id
JOIN venues v   ON v.id = sc.venue_id
JOIN cities c   ON c.id = v.city_id
JOIN partners p ON p.id = s.partner_id
WHERE s.id = @id;

-- name: ListShowPrices :many
SELECT category, price_paise FROM show_prices WHERE show_id = @show_id ORDER BY price_paise;

-- name: ListShowSeatMap :many
-- Seat map of a show or seated session. An expired hold is reported as
-- available (the expiry job may not have run yet).
SELECT st.id AS seat_id, st.row_label, st.seat_number, st.row_index, st.col_index, st.category,
       (CASE WHEN ss.status = 'held' AND ss.held_until < now() THEN 'available' ELSE ss.status END)::text AS status
FROM show_seats ss
JOIN seats st ON st.id = ss.seat_id
WHERE ss.resource_id = @resource_id
ORDER BY st.row_index, st.col_index;

-- name: ListResourceCategories :many
-- The seat categories of the layout a show or seated session uses.
SELECT lc.id, lc.name, lc.colour, lc.sort
FROM layout_categories lc
WHERE lc.screen_id = (
    SELECT screen_id FROM shows WHERE shows.id = @resource_id
    UNION ALL
    SELECT screen_id FROM event_sessions WHERE event_sessions.id = @resource_id AND screen_id IS NOT NULL
    LIMIT 1)
ORDER BY lc.sort, lc.id;
