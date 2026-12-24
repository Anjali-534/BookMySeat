-- name: ListActiveCities :many
SELECT id, slug, name, state FROM cities
WHERE is_active
ORDER BY sort_order, name;

-- name: CityExists :one
SELECT EXISTS (SELECT 1 FROM cities WHERE id = @id AND is_active);

-- name: UpsertCity :one
INSERT INTO cities (slug, name, state, sort_order)
VALUES (@slug, @name, @state, @sort_order)
ON CONFLICT (slug) DO UPDATE SET name = EXCLUDED.name, state = EXCLUDED.state, sort_order = EXCLUDED.sort_order
RETURNING id;
