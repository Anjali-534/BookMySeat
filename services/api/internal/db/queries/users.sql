-- name: UpsertUserOnLogin :one
-- Creates the user on first login; is_new is true only for the insert path.
INSERT INTO users (phone, last_login_at)
VALUES (@phone, now())
ON CONFLICT (phone) DO UPDATE SET last_login_at = now(), updated_at = now()
RETURNING id, phone, name, email, role, home_city_id, is_blocked, created_at, (xmax = 0)::boolean AS is_new;

-- name: GetUser :one
SELECT id, phone, name, email, role, home_city_id, is_blocked, created_at
FROM users WHERE id = @id;

-- name: UpdateUserProfile :one
UPDATE users SET
    name         = COALESCE(sqlc.narg('name'), name),
    email        = COALESCE(sqlc.narg('email'), email),
    home_city_id = COALESCE(sqlc.narg('home_city_id'), home_city_id),
    updated_at   = now()
WHERE id = @id
RETURNING id, phone, name, email, role, home_city_id, is_blocked, created_at;

-- name: UpsertAdminByPhone :one
INSERT INTO users (phone, name, role)
VALUES (@phone, @name, 'admin')
ON CONFLICT (phone) DO UPDATE SET role = 'admin', updated_at = now()
RETURNING id;

-- name: UpsertUserByPhone :one
INSERT INTO users (phone, name)
VALUES (@phone, @name)
ON CONFLICT (phone) DO UPDATE SET updated_at = now()
RETURNING id;

-- name: UpsertUserDevice :one
INSERT INTO user_devices (user_id, platform, expo_push_token, app_version)
VALUES (@user_id, @platform, @expo_push_token, @app_version)
ON CONFLICT (expo_push_token) DO UPDATE SET
    user_id = EXCLUDED.user_id,
    platform = EXCLUDED.platform,
    app_version = EXCLUDED.app_version,
    last_seen_at = now()
RETURNING id, platform, last_seen_at;
