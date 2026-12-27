-- name: CreateBooking :one
INSERT INTO bookings (user_id, trip_id, type, confirmation_code, provider, title, start_time, end_time, location, address, details_json, raw_source, source, departure_location, arrival_location, num_guests, price_cents, currency, timezone)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
RETURNING *;

-- name: CreateBookingForOwnerOrEditor :one
-- Authz-gated booking insert used by IngestBooking (#361 P1 fix).
-- When trip_id is non-NULL, the WHERE clause re-checks that
-- user_id = $1 can edit the target trip — either owns it or is an
-- accepted editor-role collaborator. A malicious client passing
-- another user's trip_id misses the predicate, INSERT returns zero
-- rows, pgx returns ErrNoRows, the service maps that to
-- trip.ErrNotOwnerOrEditor.
--
-- When trip_id is NULL (unattached booking) the OR branch lets the
-- insert through unchanged — unattached bookings are self-scoped
-- and no trip-level check applies.
--
-- AUTHZ PREDICATE: semantic duplicate of the four other
-- *ForOwnerOrEditor queries across bookings.sql + itinerary.sql.
-- Keep in lockstep (#353 drift warning).
INSERT INTO bookings (user_id, trip_id, type, confirmation_code, provider, title, start_time, end_time, location, address, details_json, raw_source, source, departure_location, arrival_location, num_guests, price_cents, currency, timezone, apart_key, mail_issued_at, zone_guessed)
SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, sqlc.arg(apart_key), sqlc.arg(mail_issued_at), sqlc.arg(zone_guessed)
WHERE $2::uuid IS NULL
   OR EXISTS (
     SELECT 1 FROM trips t
     WHERE t.id = $2::uuid
       AND (
         t.user_id = $1
         OR EXISTS (
           SELECT 1 FROM trip_collaborators tc
           WHERE tc.trip_id = t.id
             AND tc.user_id = $1
             AND tc.accepted_at IS NOT NULL
             AND tc.role = 'editor'
         )
       )
   )
RETURNING *;

-- name: UpdateBooking :one
-- Only for a person's own edit. cleared are the fields they emptied, edited
-- those that later mails leave alone from now on, and closes is set where
-- those mails are to change nothing at all. apart_key goes with a new code.
UPDATE bookings SET
  title = COALESCE(NULLIF(sqlc.arg(title), ''), title),
  type = COALESCE(NULLIF(sqlc.arg(type), ''), type),
  confirmation_code = CASE WHEN 'confirmation_code' = ANY (sqlc.arg(cleared)::text[]) THEN NULL ELSE COALESCE(NULLIF(sqlc.arg(confirmation_code), ''), confirmation_code) END,
  apart_key = COALESCE(sqlc.narg(apart_key), apart_key),
  provider = COALESCE(NULLIF(sqlc.arg(provider), ''), provider),
  start_time = COALESCE(sqlc.arg(start_time), start_time),
  end_time = CASE WHEN 'end_time' = ANY (sqlc.arg(cleared)::text[]) THEN NULL ELSE COALESCE(sqlc.arg(end_time), end_time) END,
  address = CASE WHEN 'address' = ANY (sqlc.arg(cleared)::text[]) THEN NULL ELSE COALESCE(NULLIF(sqlc.arg(address), ''), address) END,
  departure_location = COALESCE(NULLIF(sqlc.arg(departure_location), ''), departure_location),
  arrival_location = COALESCE(NULLIF(sqlc.arg(arrival_location), ''), arrival_location),
  num_guests = COALESCE(sqlc.arg(num_guests), num_guests),
  price_cents = CASE WHEN 'price' = ANY (sqlc.arg(cleared)::text[]) THEN NULL ELSE COALESCE(sqlc.arg(price_cents), price_cents) END,
  currency = COALESCE(NULLIF(sqlc.arg(currency), ''), currency),
  timezone = COALESCE(NULLIF(sqlc.arg(timezone), ''), timezone),
  zone_guessed = zone_guessed AND COALESCE(NULLIF(sqlc.arg(timezone), ''), timezone) = timezone,
  details_json = COALESCE(sqlc.narg(details_json)::jsonb, details_json),
  edited_fields = ARRAY(SELECT DISTINCT unnest(edited_fields || sqlc.arg(edited)::text[]) ORDER BY 1),
  edited_by_person = edited_by_person OR sqlc.arg(closes)::boolean,
  updated_at = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: GetBookingByID :one
SELECT * FROM bookings WHERE id = $1 AND user_id = $2;

-- name: LockBooking :one
-- A mail is merged without the lock on the trip, so a person's edit takes the
-- booking's own: the merge comes before it, or finds updated_at moved.
SELECT * FROM bookings WHERE id = $1 AND user_id = $2 FOR UPDATE;

-- name: ListBookingsByTrip :many
-- One person's own, which is what a new mail of theirs is compared with.
SELECT * FROM bookings
WHERE trip_id = $1 AND user_id = $2
ORDER BY start_time;

-- name: ListBookingsForMember :many
-- Every booking on a trip, for anyone on it: its owner or an accepted
-- collaborator of any role. A booking whose person is on the trip no longer
-- is left out. Read it through booking.ForMember, which holds back the mails
-- and gives each reservation once.
SELECT b.* FROM bookings b
JOIN trips t ON t.id = b.trip_id
WHERE b.trip_id = sqlc.arg(trip_id)
  AND (
    t.user_id = sqlc.arg(reader_id)::uuid
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id AND tc.user_id = sqlc.arg(reader_id)::uuid AND tc.accepted_at IS NOT NULL
    )
  )
  AND (
    b.user_id = t.user_id
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id AND tc.user_id = b.user_id AND tc.accepted_at IS NOT NULL
    )
  )
ORDER BY b.start_time, b.created_at;

-- name: ListBookingTimesOfTrip :many
-- The bookings a trip takes its dates from: those of the people who can edit
-- it now, its owner and each accepted editor. Only what says when. A copy of
-- a reservation counts where the booking that shows it does not.
SELECT b.type, b.start_time, b.end_time, b.timezone, b.details_json
FROM bookings b
JOIN trips t ON t.id = b.trip_id
WHERE b.trip_id = $1
  AND (
    b.user_id = t.user_id
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id
        AND tc.user_id = b.user_id
        AND tc.accepted_at IS NOT NULL
        AND tc.role = 'editor'
    )
  )
  AND NOT EXISTS (
    SELECT 1 FROM bookings s
    WHERE s.id = b.same_as
      AND s.trip_id = b.trip_id
      AND (
        s.user_id = t.user_id
        OR EXISTS (
          SELECT 1 FROM trip_collaborators tc
          WHERE tc.trip_id = t.id
            AND tc.user_id = s.user_id
            AND tc.accepted_at IS NOT NULL
            AND tc.role = 'editor'
        )
      )
  );

-- name: ListBookingsOfMembers :many
-- Every booking on a trip of someone who is on it.
-- No access check of its own: for settleCopies, under a lock on the trip.
SELECT b.* FROM bookings b
JOIN trips t ON t.id = b.trip_id
WHERE b.trip_id = sqlc.arg(trip_id)
  AND (
    b.user_id = t.user_id
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id AND tc.user_id = b.user_id AND tc.accepted_at IS NOT NULL
    )
  )
ORDER BY b.created_at, b.id;

-- name: SetBookingCopy :exec
-- updated_at stays: what the booking says has not changed.
-- No access check of its own: for settleCopies, under a lock on the trip.
UPDATE bookings SET same_as = sqlc.narg(same_as), outdated = sqlc.arg(outdated)
WHERE id = sqlc.arg(id) AND trip_id = sqlc.arg(trip_id);

-- name: ListConfirmationCodesByTrip :many
-- Every member's bookings, not one person's: the public view of a trip must name none of them.
SELECT confirmation_code::text FROM bookings
WHERE trip_id = $1 AND confirmation_code IS NOT NULL AND confirmation_code <> '';

-- name: ListBookingsByUser :many
SELECT * FROM bookings
WHERE user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: LinkBookingToTrip :one
UPDATE bookings SET trip_id = $2
WHERE id = $1 AND user_id = $3
RETURNING *;

-- name: LinkBookingToTripForOwnerOrEditor :one
-- Authz-gated re-link of a booking to a trip (#361 P1 fix).
-- The plain LinkBookingToTrip above only gated on booking.user_id
-- so a user could re-associate their own booking with a victim's
-- trip. Here the UPDATE requires both booking ownership AND edit
-- rights on the target trip. Predicate miss → pgx.ErrNoRows →
-- trip.ErrNotOwnerOrEditor.
UPDATE bookings b SET trip_id = $2
WHERE b.id = $1
  AND b.user_id = $3
  AND EXISTS (
    SELECT 1 FROM trips t
    WHERE t.id = $2
      AND (
        t.user_id = $3
        OR EXISTS (
          SELECT 1 FROM trip_collaborators tc
          WHERE tc.trip_id = t.id
            AND tc.user_id = $3
            AND tc.accepted_at IS NOT NULL
            AND tc.role = 'editor'
        )
      )
  )
RETURNING b.*;

-- name: UnlinkLeaverBookings :exec
-- A collaborator taken off a trip keeps their bookings, on no trip. Never
-- the owner's, should the owner have been a collaborator too.
-- No access check of its own: only in the removal, under LockTrip.
UPDATE bookings b SET trip_id = NULL, same_as = NULL, outdated = FALSE
FROM trips t
WHERE t.id = sqlc.arg(trip_id)::uuid
  AND b.trip_id = t.id
  AND b.user_id = sqlc.arg(user_id)::uuid
  AND b.user_id <> t.user_id;

-- name: FindBookingByConfirmationCode :many
-- Of its own type: an agency's or a package's code is on a flight, a hotel and
-- more, and none of them is another.
SELECT * FROM bookings
WHERE user_id = sqlc.arg(user_id) AND trip_id = sqlc.arg(trip_id)
  AND confirmation_code = sqlc.arg(confirmation_code)
  AND confirmation_code != ''
  AND type = sqlc.arg(type)
ORDER BY apart_key, created_at;

-- name: FindBookingFuzzy :many
-- Fuzzy duplicate detection: same user + trip + type + start_time within 7 days.
-- Used as a fallback when confirmation_code is absent or didn't match.
-- Nearest first.
SELECT * FROM bookings
WHERE user_id = sqlc.arg(user_id)
  AND trip_id = sqlc.arg(trip_id)
  AND type = sqlc.arg(type)
  AND start_time IS NOT NULL
  AND ABS(EXTRACT(EPOCH FROM (start_time - sqlc.arg(start_time)))) <= 7 * 86400
ORDER BY ABS(EXTRACT(EPOCH FROM (start_time - sqlc.arg(start_time))));

-- name: MergeBooking :one
-- Merge a re-imported booking into an existing record. All non-empty/non-null
-- values from the new import overwrite the stored values; existing data is
-- preserved when the new import omits a field (COALESCE pattern). new_times is
-- for a flight that leaves at another time now: the start and end it had are
-- not its, even where the import has none. So it is for a train, bus or ferry
-- (endsNoMore). It is also for a transfer, whose
-- import comes with the times it is to have. apart_key goes with the code.
--
-- The WHERE clause locks the merge to five invariants:
--   id + user_id  — base ownership check;
--   trip_id       — defense-in-depth so a future caller cannot merge a
--                   booking from one trip into a booking on another even
--                   if the SELECT phase is bypassed;
--   NOT edited_by_person — times a person set (UpdateBooking) are never
--                   overwritten: the merge no-ops and the service returns
--                   the existing record unchanged. Mails may merge any
--                   number of times until then, around what edited_fields
--                   names;
--   updated_at = seen  — the import was compared with the booking as it
--                   was then; one changed since is compared again.
--
-- Predicate miss → pgx.ErrNoRows. Callers must distinguish "user-edited
-- or trip mismatch" (preserve existing) from "changed since it was read".
--
-- `type` is deliberately NOT COALESCE'd. The AI parser can reclassify
-- the same confirmation as "hotel" one run and "vacation_rental" the
-- next, and silently mutating it would break the frontend's type-keyed
-- details renderer for that booking (the oneof in proto's Booking
-- message would point to a payload that doesn't match the new type).
-- Type can only change via explicit UpdateBooking from a user action.
UPDATE bookings SET
  confirmation_code = CASE WHEN 'confirmation_code' = ANY (edited_fields) THEN confirmation_code ELSE COALESCE(NULLIF(sqlc.arg(confirmation_code), ''), confirmation_code) END,
  provider          = CASE WHEN 'provider' = ANY (edited_fields) THEN provider ELSE COALESCE(NULLIF(sqlc.arg(provider), ''), provider) END,
  title             = CASE WHEN 'title' = ANY (edited_fields) THEN title ELSE COALESCE(NULLIF(sqlc.arg(title), ''), title) END,
  start_time        = CASE WHEN sqlc.arg(new_times)::boolean THEN sqlc.arg(start_time) ELSE COALESCE(sqlc.arg(start_time), start_time) END,
  end_time          = CASE WHEN sqlc.arg(new_times)::boolean THEN sqlc.arg(end_time) ELSE COALESCE(sqlc.arg(end_time), end_time) END,
  address           = CASE WHEN 'address' = ANY (edited_fields) THEN address ELSE COALESCE(NULLIF(sqlc.arg(address), ''), address) END,
  departure_location = COALESCE(NULLIF(sqlc.arg(departure_location), ''), departure_location),
  arrival_location  = COALESCE(NULLIF(sqlc.arg(arrival_location), ''), arrival_location),
  num_guests        = CASE WHEN 'num_guests' = ANY (edited_fields) THEN num_guests ELSE COALESCE(sqlc.arg(num_guests), num_guests) END,
  price_cents       = CASE WHEN 'price' = ANY (edited_fields) THEN price_cents ELSE COALESCE(sqlc.arg(price_cents), price_cents) END,
  currency          = CASE WHEN 'price' = ANY (edited_fields) THEN currency ELSE COALESCE(NULLIF(sqlc.arg(currency), ''), currency) END,
  timezone          = COALESCE(NULLIF(sqlc.arg(timezone), ''), timezone),
  zone_guessed      = CASE WHEN sqlc.arg(timezone) = '' THEN zone_guessed ELSE sqlc.arg(zone_guessed) END,
  -- An address a person gave or emptied is the column's alone.
  details_json      = CASE WHEN 'address' = ANY (edited_fields) AND jsonb_typeof(COALESCE(sqlc.narg(details_json)::jsonb, details_json)) = 'object'
                           THEN COALESCE(sqlc.narg(details_json)::jsonb, details_json) - 'address'
                           ELSE COALESCE(sqlc.narg(details_json)::jsonb, details_json) END,
  raw_source        = COALESCE(NULLIF(sqlc.arg(raw_source), ''), raw_source),
  apart_key         = CASE WHEN 'confirmation_code' = ANY (edited_fields) OR COALESCE(confirmation_code, '') = COALESCE(NULLIF(sqlc.arg(confirmation_code), ''), confirmation_code, '') THEN apart_key ELSE sqlc.arg(apart_key) END,
  mail_issued_at    = GREATEST(mail_issued_at, sqlc.arg(mail_issued_at)),
  updated_at        = NOW()
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
  AND trip_id = sqlc.arg(trip_id)
  AND NOT edited_by_person
  AND updated_at = sqlc.arg(seen)
RETURNING *;

-- name: FillBooking :one
-- What a mail that does not say what it is about may add to the booking that
-- has its code: a price, or who and how many, that the booking does not have.
-- That changes nothing, so it needs no guard for the traveler's edits.
-- updated_at moves so that a MergeBooking that has read the booking looks again.
UPDATE bookings SET
  provider     = COALESCE(NULLIF(provider, ''), NULLIF(sqlc.arg(provider), '')),
  num_guests   = COALESCE(num_guests, sqlc.arg(num_guests)),
  currency     = CASE WHEN price_cents IS NULL AND NOT 'price' = ANY (edited_fields) AND sqlc.arg(price_cents)::bigint > 0 THEN COALESCE(NULLIF(sqlc.arg(currency), ''), currency) ELSE currency END,
  price_cents  = CASE WHEN 'price' = ANY (edited_fields) THEN price_cents ELSE COALESCE(price_cents, NULLIF(sqlc.arg(price_cents)::bigint, 0)) END,
  details_json = CASE WHEN 'address' = ANY (edited_fields) THEN sqlc.arg(details_json)::jsonb - 'address' ELSE sqlc.arg(details_json)::jsonb END
                 || CASE WHEN jsonb_typeof(details_json) = 'object' THEN details_json ELSE '{}' END,
  updated_at   = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND trip_id = sqlc.arg(trip_id)
RETURNING *;

-- name: SetBookingCancelled :one
-- What a mail says is cancelled, on a person's edited booking too: it is no
-- other wording of what they wrote, but news. updated_at = seen as in
-- MergeBooking.
UPDATE bookings SET
  title             = sqlc.arg(title),
  cancelled_flights = sqlc.arg(cancelled_flights),
  updated_at        = NOW()
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND updated_at = sqlc.arg(seen)
RETURNING *;

-- name: DeleteBooking :execrows
DELETE FROM bookings WHERE id = $1 AND user_id = $2;

-- name: SearchBookings :many
SELECT * FROM bookings
WHERE user_id = sqlc.arg(user_id)
  AND (title ILIKE '%' || sqlc.arg(query) || '%' OR provider ILIKE '%' || sqlc.arg(query) || '%' OR confirmation_code ILIKE '%' || sqlc.arg(query) || '%')
ORDER BY created_at DESC
LIMIT sqlc.arg(max_results);
