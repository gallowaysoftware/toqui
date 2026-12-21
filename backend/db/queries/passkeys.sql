-- name: CreatePasskey :one
INSERT INTO webauthn_credentials (user_id, credential_id, credential, name)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: ListPasskeysByUser :many
SELECT * FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at, id;

-- name: CountPasskeysByUser :one
SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = $1;

-- name: UpdatePasskeyAfterLogin :exec
UPDATE webauthn_credentials
SET credential = $3, last_used_at = NOW()
WHERE user_id = $1 AND credential_id = $2;

-- name: DeletePasskey :execrows
DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2;

-- name: CreateWebauthnChallenge :one
INSERT INTO webauthn_challenges (purpose, user_id, session, pending_email, pending_name, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id;

-- name: ConsumeWebauthnChallenge :one
DELETE FROM webauthn_challenges
WHERE id = $1 AND purpose = $2 AND expires_at > NOW()
RETURNING *;

-- name: DeleteExpiredWebauthnChallenges :exec
DELETE FROM webauthn_challenges WHERE expires_at < NOW();

-- name: CreateUserWithID :one
INSERT INTO users (id, email, name)
VALUES ($1, $2, $3)
RETURNING *;

-- name: LockUserForPasskeys :one
SELECT id, (password_hash IS NOT NULL)::boolean AS has_password, (google_id IS NOT NULL)::boolean AS has_google
FROM users WHERE id = $1 FOR UPDATE;

-- name: ConsumeWebauthnChallengeForUser :one
DELETE FROM webauthn_challenges
WHERE id = $1 AND purpose = $2 AND user_id = $3 AND expires_at > NOW()
RETURNING *;
