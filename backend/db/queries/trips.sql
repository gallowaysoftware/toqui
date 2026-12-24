-- name: CreateTrip :one
INSERT INTO trips (user_id, title, description, start_date, end_date)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetTripByID :one
SELECT * FROM trips WHERE id = $1 AND user_id = $2;

-- name: GetTripByIDOrCollaborator :one
SELECT t.* FROM trips t
WHERE t.id = $1
  AND (t.user_id = $2 OR EXISTS (
    SELECT 1 FROM trip_collaborators tc
    WHERE tc.trip_id = t.id AND tc.user_id = $2 AND tc.accepted_at IS NOT NULL
  ));

-- name: ListTripsByUser :many
SELECT * FROM trips
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: ListTripsByUserAndStatus :many
SELECT * FROM trips
WHERE user_id = $1 AND status = $2
ORDER BY created_at DESC
LIMIT $3 OFFSET $4;

-- name: CountTripsByUser :one
SELECT COUNT(*) FROM trips WHERE user_id = $1;

-- name: CountTripsByUserAndStatus :one
SELECT COUNT(*) FROM trips WHERE user_id = $1 AND status = $2;

-- name: UpdateTrip :one
UPDATE trips
SET title = COALESCE(NULLIF(sqlc.arg(title)::text, ''), title),
    description = COALESCE(sqlc.arg(description), description),
    status = COALESCE(NULLIF(sqlc.arg(status)::text, ''), status),
    start_date = COALESCE(sqlc.arg(start_date), start_date),
    end_date = COALESCE(sqlc.arg(end_date), end_date),
    budget_cents = COALESCE(sqlc.arg(budget_cents), budget_cents),
    currency = COALESCE(NULLIF(sqlc.arg(currency)::text, ''), currency),
    notes = COALESCE(sqlc.arg(notes), notes),
    cover_image_url = COALESCE(NULLIF(sqlc.arg(cover_image_url)::text, ''), cover_image_url),
    timezone = COALESCE(NULLIF(sqlc.arg(timezone)::text, ''), timezone),
    -- A date a person changes is theirs from then on. One sent back as it
    -- stands is not a change: a client may send both with every save.
    dates_from_bookings = dates_from_bookings
        AND COALESCE(sqlc.arg(start_date), start_date) IS NOT DISTINCT FROM start_date
        AND COALESCE(sqlc.arg(end_date), end_date) IS NOT DISTINCT FROM end_date,
    updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: LockTrip :one
-- The one lock on a trip's plan and dates: held by a plan edit, by a person's
-- change of the start, and by what follows from a booking or from a change in
-- who can edit the trip. No access check of its own: each of them makes one.
-- NO KEY: a plan item being inserted holds a key-share lock on its trip, and
-- an itinerary replace that has deleted the items this transaction goes on
-- to move would otherwise deadlock with it.
SELECT * FROM trips WHERE id = $1 FOR NO KEY UPDATE;

-- name: SetTripDatesFromBookings :one
-- No access check of its own: only under LockTrip.
UPDATE trips
SET start_date = sqlc.arg(start_date), end_date = sqlc.arg(end_date),
    dates_from_bookings = TRUE, updated_at = NOW()
WHERE id = sqlc.arg(id)
RETURNING *;

-- name: ClearTripDatesFromBookings :exec
-- No access check of its own: only under LockTrip.
UPDATE trips
SET start_date = NULL, end_date = NULL, dates_from_bookings = FALSE, updated_at = NOW()
WHERE id = $1;

-- name: UpdateTripDestination :execresult
UPDATE trips
SET destination_country = $2, updated_at = NOW()
WHERE id = $1 AND user_id = $3;

-- name: UpdateTripDestinations :execresult
UPDATE trips
SET destination_countries = sqlc.arg(destination_countries)::text[],
    destination_country = COALESCE(NULLIF(sqlc.arg(primary_country)::text, ''), destination_country),
    updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeleteTrip :exec
DELETE FROM trips WHERE id = $1 AND user_id = $2;

-- name: EnableTripSharing :one
-- A trip already shared keeps its token: asking again must not break the link passed around.
-- Nor is it a change to the trip, whose updated_at is the version of every member's offline copy.
UPDATE trips SET share_token = COALESCE(share_token, sqlc.arg(share_token)),
    updated_at = CASE WHEN share_token IS NULL THEN NOW() ELSE updated_at END
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: DisableTripSharing :execrows
-- A trip with no link is left as it is, for the same reason sharing a shared one is.
UPDATE trips SET share_token = NULL, updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND share_token IS NOT NULL;

-- name: GetTripByShareToken :one
SELECT * FROM trips WHERE share_token = sqlc.arg(share_token);

-- name: CountActiveTrips :one
SELECT COUNT(*) FROM trips WHERE status = 'active';

-- name: IncrementExpertCalls :one
UPDATE trips SET expert_calls = expert_calls + 1, updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING expert_calls;

-- name: GetExpertCalls :one
SELECT expert_calls FROM trips
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: SearchTripsByUser :many
SELECT * FROM trips
WHERE user_id = $1
  AND search_vector @@ plainto_tsquery('english', sqlc.arg(query))
ORDER BY ts_rank(search_vector, plainto_tsquery('english', sqlc.arg(query))) DESC
LIMIT sqlc.arg(max_results);

-- name: SearchTripsByUserILIKE :many
-- Fallback for non-ASCII queries (CJK, Arabic, etc.) where PostgreSQL's
-- tsvector doesn't tokenize correctly. Uses ILIKE for substring matching.
SELECT * FROM trips
WHERE user_id = $1
  AND (title ILIKE '%' || sqlc.arg(query) || '%' OR description ILIKE '%' || sqlc.arg(query) || '%')
ORDER BY created_at DESC
LIMIT sqlc.arg(max_results);

-- name: ListTripTemplates :many
SELECT * FROM trips
WHERE is_template = TRUE
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: CountTripTemplates :one
SELECT COUNT(*) FROM trips WHERE is_template = TRUE;

-- name: SetTripTemplate :execresult
UPDATE trips SET is_template = sqlc.arg(is_template), updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);
