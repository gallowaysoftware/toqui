-- name: CreateRefreshToken :one
INSERT INTO refresh_tokens (user_id, jti, family, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: GetRefreshTokenByJTI :one
SELECT * FROM refresh_tokens
WHERE jti = $1;

-- name: LockRefreshTokenFamily :exec
-- Held to the end of the transaction, and taken before any row lock. The row
-- lock alone would let a family be revoked while another of its tokens is
-- being exchanged, and the successor inserted meanwhile would outlive it.
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(family)::uuid::text, 0));

-- name: GetRefreshTokenByJTIForUpdate :one
-- Row-locks the refresh_tokens row for the duration of the enclosing
-- transaction so concurrent RefreshToken RPCs serialize on rotation.
-- Must be used inside a transaction; closes the TOCTOU window where two
-- parallel refreshes with the same JTI could both observe revoked=false.
SELECT sqlc.embed(refresh_tokens),
    COALESCE(rotated_at > now() - make_interval(secs => sqlc.arg(window_seconds)::float8), false)::boolean AS recently_rotated
FROM refresh_tokens
WHERE jti = sqlc.arg(jti)
FOR UPDATE;

-- name: GetLiveRefreshTokenInFamily :one
-- A family has at most one, kept so by LockRefreshTokenFamily.
SELECT * FROM refresh_tokens
WHERE family = $1 AND NOT revoked;

-- name: RotateRefreshToken :exec
-- Only a live token: a second exchange must not move rotated_at forward.
UPDATE refresh_tokens
SET revoked = true, rotated_at = now()
WHERE jti = $1 AND NOT revoked;

-- name: RevokeRefreshTokenFamily :exec
-- Clearing rotated_at closes the reuse window of every token in the family.
UPDATE refresh_tokens
SET revoked = true, rotated_at = NULL
WHERE family = $1;

-- name: DeleteExpiredRefreshTokens :exec
DELETE FROM refresh_tokens
WHERE expires_at < now();
