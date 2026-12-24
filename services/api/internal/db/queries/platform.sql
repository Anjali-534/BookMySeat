-- ---------- idempotency ----------

-- name: InsertIdempotencyKey :execrows
INSERT INTO idempotency_keys (user_id, idem_key, method, path, request_hash, locked_until, expires_at)
VALUES (@user_id, @idem_key, @method, @path, @request_hash, @locked_until, @expires_at)
ON CONFLICT (user_id, idem_key) DO NOTHING;

-- name: GetIdempotencyKey :one
SELECT method, path, request_hash, status, response_code, response_body, content_type, locked_until, expires_at
FROM idempotency_keys WHERE user_id = @user_id AND idem_key = @idem_key;

-- name: TakeOverIdempotencyKey :execrows
-- Reclaims a key whose previous holder crashed (lock expired) or whose record expired.
UPDATE idempotency_keys SET
    method = @method, path = @path, request_hash = @request_hash,
    status = 'in_progress', response_code = NULL, response_body = NULL, content_type = NULL,
    locked_until = @locked_until, expires_at = @expires_at, created_at = now()
WHERE user_id = @user_id AND idem_key = @idem_key
  AND ((status = 'in_progress' AND locked_until < now()) OR expires_at < now());

-- name: CompleteIdempotencyKey :exec
UPDATE idempotency_keys
SET status = 'done', response_code = @response_code, response_body = @response_body, content_type = @content_type
WHERE user_id = @user_id AND idem_key = @idem_key;

-- name: DeleteIdempotencyKey :exec
DELETE FROM idempotency_keys WHERE user_id = @user_id AND idem_key = @idem_key;

-- name: DeleteExpiredIdempotencyKeys :execrows
DELETE FROM idempotency_keys WHERE expires_at < now();

-- ---------- audit ----------

-- name: InsertAudit :exec
INSERT INTO audit_log (actor_user_id, action, entity, entity_id, data, request_id)
VALUES (@actor_user_id, @action, @entity, @entity_id, @data, @request_id);

-- ---------- jobs ----------

-- name: EnqueueJob :exec
INSERT INTO jobs (kind, payload, dedupe_key, run_at)
VALUES (@kind, @payload, sqlc.narg('dedupe_key'), @run_at)
ON CONFLICT (dedupe_key) DO NOTHING;

-- name: ClaimJobs :many
UPDATE jobs SET locked_at = now(), attempts = attempts + 1
WHERE id IN (
    SELECT id FROM jobs
    WHERE done_at IS NULL AND run_at <= now() AND attempts < max_attempts
      AND (locked_at IS NULL OR locked_at < now() - interval '5 minutes')
    ORDER BY run_at
    LIMIT @lim
    FOR UPDATE SKIP LOCKED
)
RETURNING id, kind, payload, attempts;

-- name: MarkJobDone :exec
UPDATE jobs SET done_at = now(), locked_at = NULL, last_error = NULL WHERE id = @id;

-- name: MarkJobFailed :exec
UPDATE jobs SET locked_at = NULL, last_error = @last_error, run_at = @retry_at WHERE id = @id;
