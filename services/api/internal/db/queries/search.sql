-- One search across movies, events and restaurants in a city (GET /search).
-- @tsq is a prefix tsquery built by the API ("laugh:* & track:*"); @q is the
-- raw text (lower-cased) for the exact/prefix/trigram checks.
-- Ranking: exact title, then title prefix, then full-text rank, then trigram
-- similarity. Typo (trigram) matches are only included when @fuzzy is true:
-- the API first searches full text only, and retries with @fuzzy only when
-- that finds nothing in any group (so "chai" doesn't also return "chaat").
-- Events and restaurants are searched on their rows, i.e. approved content
-- only (pending revisions live elsewhere).

-- Movies: bookable in the city (upcoming shows there) or coming soon (release
-- date ahead, no shows here yet). Coming-soon movies are flagged so the apps
-- label them and show no booking button. Bookable ones rank first.
-- name: SearchMovies :many
WITH hits AS (
    SELECT m.id, m.slug, m.title, m.poster_url, m.certificate, m.genres, m.languages, m.release_date, m.search_tsv,
           EXISTS (SELECT 1 FROM shows s
                   JOIN screens sc ON sc.id = s.screen_id
                   JOIN venues v   ON v.id = sc.venue_id AND v.city_id = @city_id AND v.status = 'active'
                   JOIN partners p ON p.id = s.partner_id AND p.status = 'approved'
                   WHERE s.movie_id = m.id AND s.status = 'scheduled' AND s.starts_at > now()) AS bookable
    FROM movies m
    WHERE m.status = 'active'
      AND (m.search_tsv @@ to_tsquery('simple', @tsq::text) OR (@fuzzy::bool AND @q::text <% lower(m.title)))
)
SELECT h.id, h.slug, h.title, h.poster_url, h.certificate, h.genres, h.languages,
       to_char(h.release_date, 'YYYY-MM-DD')::text AS release_date,
       (lower(h.title) = @q::text)::bool AS exact,
       (NOT h.bookable)::bool AS coming_soon
FROM hits h
WHERE h.bookable OR h.release_date > current_date
ORDER BY (lower(h.title) = @q::text) DESC,
         h.bookable DESC,
         (lower(h.title) LIKE @q::text || '%') DESC,
         ts_rank(h.search_tsv, to_tsquery('simple', @tsq::text)) DESC,
         word_similarity(@q::text, lower(h.title)) DESC,
         h.title
LIMIT @lim::int;

-- name: SearchEvents :many
SELECT e.id, e.slug, e.title, e.category, e.poster_url,
       (SELECT min(es.starts_at) FROM event_sessions es JOIN venues v ON v.id = es.venue_id AND v.city_id = @city_id
         WHERE es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now())::timestamptz AS next_session_at,
       (lower(e.title) = @q::text)::bool AS exact
FROM events e
JOIN partners p ON p.id = e.partner_id AND p.status = 'approved'
WHERE e.status = 'published'
  AND (e.search_tsv @@ to_tsquery('simple', @tsq::text) OR (@fuzzy::bool AND @q::text <% lower(e.title)))
  AND EXISTS (SELECT 1 FROM event_sessions es
              JOIN venues v ON v.id = es.venue_id AND v.city_id = @city_id AND v.status = 'active'
              WHERE es.event_id = e.id AND es.status = 'scheduled' AND es.starts_at > now())
ORDER BY (lower(e.title) = @q::text) DESC,
         (lower(e.title) LIKE @q::text || '%') DESC,
         ts_rank(e.search_tsv, to_tsquery('simple', @tsq::text)) DESC,
         word_similarity(@q::text, lower(e.title)) DESC,
         e.title
LIMIT @lim::int;

-- name: SearchRestaurants :many
SELECT r.id, r.slug, r.name AS title, r.cuisines, r.cost_for_two_paise, r.veg_only, r.photos, v.name AS venue_name,
       (lower(r.name) = @q::text)::bool AS exact
FROM restaurants r
JOIN partners p ON p.id = r.partner_id AND p.status = 'approved'
JOIN venues v   ON v.id = r.venue_id AND v.city_id = @city_id AND v.status = 'active'
WHERE r.status = 'published'
  AND (r.search_tsv @@ to_tsquery('simple', @tsq::text) OR (@fuzzy::bool AND @q::text <% lower(r.name)))
ORDER BY (lower(r.name) = @q::text) DESC,
         (lower(r.name) LIKE @q::text || '%') DESC,
         ts_rank(r.search_tsv, to_tsquery('simple', @tsq::text)) DESC,
         word_similarity(@q::text, lower(r.name)) DESC,
         r.name
LIMIT @lim::int;
