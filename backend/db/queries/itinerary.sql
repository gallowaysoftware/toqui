-- name: CreateItineraryItem :one
INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, description, location, start_time, end_time, metadata, estimated_cost_cents, cost_currency)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: CreateItineraryItemForOwnerOrEditor :one
-- Authz-gated insert used by ReplaceItineraryForOwnerOrEditor (#346):
-- the WHERE clause re-checks ownership on every insert so a collaborator
-- who is demoted mid-transaction (after the outer CanEditTrip pre-check
-- but before the inserts land) cannot sneak new items into someone
-- else's trip. When the predicate fails the INSERT matches zero rows
-- and returns ErrNoRows; the service translates that to
-- trip.ErrNotOwnerOrEditor and rolls back the entire transaction.
--
-- Parameters: $1=trip_id $2=day_number $3=order_in_day $4=type
-- $5=title $6=description $7=location $8=start_time $9=end_time
-- $10=metadata $11=estimated_cost_cents $12=cost_currency $13=user_id
-- $14=local_start_time $15=local_end_time
INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, description, location, start_time, end_time, metadata, estimated_cost_cents, cost_currency, local_start_time, local_end_time)
SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, sqlc.narg(local_start_time)::time, sqlc.narg(local_end_time)::time
FROM trips t
WHERE t.id = $1
  AND (
    t.user_id = $13
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id
        AND tc.user_id = $13
        AND tc.accepted_at IS NOT NULL
        AND tc.role = 'editor'
    )
  )
RETURNING *;

-- name: ListItineraryItemsByTrip :many
-- An item with no position counts as at 0, after those that are: the app gets
-- both as 0 and sorts by it. NULLs last would have a plan edit, which numbers a
-- day in this order, send the first items of the day to its end.
SELECT * FROM itinerary_items
WHERE trip_id = $1
ORDER BY day_number, COALESCE(order_in_day, 0), order_in_day, start_time, local_start_time, id;

-- name: ListTransferItemsByTrip :many
-- The items of transfers, whoever booked them: the public view must say of none where it goes.
SELECT i.id FROM itinerary_items i JOIN bookings b ON b.id = i.booking_id
WHERE i.trip_id = $1 AND b.type = 'transfer';

-- name: UpdateItineraryItem :one
UPDATE itinerary_items
SET day_number = $2, order_in_day = $3, type = $4, title = $5, description = $6,
    location = $7, start_time = $8, end_time = $9, metadata = $10
WHERE itinerary_items.id = $1
  AND trip_id IN (SELECT trips.id FROM trips WHERE trips.id = itinerary_items.trip_id AND trips.user_id = $11)
RETURNING *;

-- name: DeleteItineraryItemsByTrip :execrows
DELETE FROM itinerary_items
WHERE trip_id = $1
  AND trip_id IN (SELECT trips.id FROM trips WHERE trips.id = $1 AND trips.user_id = $2);

-- name: CreateItineraryItemFromBooking :one
INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, description, start_time, end_time, booking_id, timezone)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, sqlc.narg(timezone))
RETURNING *;

-- name: CreateItineraryItemFromBookingForOwnerOrEditor :one
-- Authz-gated insert of the plan items that stand for a booking
-- (booking.Service.syncPlanItems; #361 P1 defence-in-depth).
-- Even when CreateBookingForOwnerOrEditor has already verified the
-- caller can edit the trip, this re-checks in SQL so any future
-- invocation with a mismatched (caller, trip) pair cannot plant
-- items into a foreign trip.
--
-- Parameters: $1=trip_id $2=day_number $3=order_in_day $4=type
-- $5=title $6=description $7=start_time $8=end_time $9=booking_id
-- $10=caller_user_id $11=timezone $12=booking_part $13=booking_date
INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, description, start_time, end_time, booking_id, timezone, booking_part, booking_date)
SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, sqlc.narg(timezone), sqlc.narg(booking_part), sqlc.narg(booking_date)
FROM trips t
WHERE t.id = $1
  AND (
    t.user_id = $10
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id
        AND tc.user_id = $10
        AND tc.accepted_at IS NOT NULL
        AND tc.role = 'editor'
    )
  )
RETURNING *;

-- name: PlanDayBounds :one
-- The plan is every item on a day that no booking places there: one that
-- stands for no booking, or for a part of one that gives it no date. An item
-- of a booking that says no part of it is neither (KeepUnplacedItems). 0 and
-- 0 for none.
-- No access check of its own: only under a lock on the trip (trips.sql).
SELECT COALESCE(MIN(day_number), 0)::int AS first_day,
       COALESCE(MAX(day_number), 0)::int AS last_day
FROM itinerary_items
WHERE trip_id = $1 AND day_number >= 1
  AND (booking_id IS NULL OR (booking_part IS NOT NULL AND booking_date IS NULL));

-- name: ShiftPlanDays :one
-- Returns the lowest day it left an item on, for the caller to refuse a
-- shift that would take one below day 1. The plan as PlanDayBounds has it.
-- No access check of its own: only under a lock on the trip.
WITH moved AS (
    UPDATE itinerary_items
    SET day_number = day_number + sqlc.arg(days)::int
    WHERE trip_id = sqlc.arg(trip_id) AND day_number >= 1
      AND (booking_id IS NULL OR (booking_part IS NOT NULL AND booking_date IS NULL))
    RETURNING day_number
)
SELECT COALESCE(MIN(day_number), 1)::int AS lowest_day FROM moved;

-- name: RedayBookedItems :exec
-- A date before the trip starts has no day of its own, nor has any date on a
-- trip with no start (a NULL start_date): day 1, as trip.DayNumber.
-- trip.placeArrivals places what it moves.
-- No access check of its own: only under a lock on the trip.
UPDATE itinerary_items
SET day_number = GREATEST(1, booking_date - sqlc.arg(start_date)::date + 1)
WHERE trip_id = sqlc.arg(trip_id)
  AND booking_id IS NOT NULL AND booking_date IS NOT NULL;

-- name: KeepUnplacedItems :exec
-- An item of a booking from before its part and date were kept: the trip's
-- start moves days earlier and it keeps the calendar date it is shown on, or
-- day 1 if that is now before the start. trip.placeArrivals places it.
-- No access check of its own: only under a lock on the trip.
UPDATE itinerary_items
SET day_number = GREATEST(1, day_number + sqlc.arg(days)::int)
WHERE trip_id = sqlc.arg(trip_id) AND day_number >= 1
  AND booking_id IS NOT NULL AND booking_part IS NULL AND booking_date IS NULL;

-- name: ListBookingItems :many
-- No access check of its own: for the booking's writer, under a lock on the trip.
SELECT * FROM itinerary_items
WHERE booking_id = sqlc.arg(booking_id) AND trip_id = sqlc.arg(trip_id)
ORDER BY created_at, id;

-- name: UpdateBookingItem :exec
-- The item moves only when its date does, so one the traveler moved by hand
-- stays through a re-import that changes nothing.
-- No access check of its own: for the booking's writer, under a lock on the
-- trip, for an item ListBookingItems gave.
UPDATE itinerary_items i
SET booking_part = sqlc.arg(booking_part),
    title = COALESCE(sqlc.narg(title), i.title),
    start_time = sqlc.narg(start_time),
    end_time = sqlc.narg(end_time),
    timezone = sqlc.narg(timezone),
    booking_date = sqlc.narg(booking_date),
    day_number = CASE WHEN i.booking_date IS DISTINCT FROM sqlc.narg(booking_date)::date
                      THEN sqlc.arg(day_number)::int ELSE i.day_number END
WHERE i.id = sqlc.arg(id);

-- name: DescribeBookingItems :exec
-- For a new code or company; a description the traveler wrote stays.
-- No access check of its own: for the booking's writer, under a lock on the trip.
UPDATE itinerary_items SET description = sqlc.narg(description)::text
WHERE booking_id = sqlc.arg(booking_id) AND trip_id = sqlc.arg(trip_id) AND (COALESCE(description, '') = sqlc.arg(was)::text
    -- Until 2026-12-27 a mail that changed the code or company left the item as it was made.
    OR description ~ '^Booking(: [^(\n]*)? \(confirmation: [^()\n]*\)$');

-- name: ReleaseBookingItems :exec
-- An item whose part another item was found to be, so says none.
-- No access check of its own: for the booking's writer, under a lock on the trip.
UPDATE itinerary_items
SET booking_part = NULL
WHERE booking_id = sqlc.arg(booking_id)
  AND trip_id = sqlc.arg(trip_id)
  AND booking_part < sqlc.arg(parts)::int
  AND NOT (id = ANY (sqlc.arg(kept)::uuid[]));

-- name: DropLostBookingItems :exec
-- The items for parts the booking, now of so many parts, no longer has.
-- No access check of its own: for the booking's writer, under a lock on the trip.
DELETE FROM itinerary_items
WHERE booking_id = sqlc.arg(booking_id)
  AND trip_id = sqlc.arg(trip_id)
  AND booking_part >= sqlc.arg(parts)::int
  AND NOT (id = ANY (sqlc.arg(kept)::uuid[]));

-- name: DeleteBookingItems :exec
-- Every item that stands for the booking.
-- No access check of its own: for the booking's writer, under a lock on the trip.
DELETE FROM itinerary_items
WHERE booking_id = sqlc.arg(booking_id)
  AND trip_id = sqlc.arg(trip_id);

-- name: MoveBookingItems :exec
-- Another copy of the reservation is shown now, and the items stand for it.
-- No access check of its own: for settleCopies, under a lock on the trip.
UPDATE itinerary_items SET booking_id = sqlc.arg(to_booking)::uuid
WHERE booking_id = sqlc.arg(from_booking)::uuid AND trip_id = sqlc.arg(trip_id);

-- name: DeleteLeaverBookingItems :exec
-- The plan items that stand for the bookings UnlinkLeaverBookings is about to
-- take off the trip, by the same rule.
-- No access check of its own: only in the removal, under LockTrip.
DELETE FROM itinerary_items i
USING bookings b, trips t
WHERE t.id = sqlc.arg(trip_id)::uuid
  AND i.trip_id = t.id
  AND i.booking_id = b.id
  AND b.trip_id = t.id
  AND b.user_id = sqlc.arg(user_id)::uuid
  AND b.user_id <> t.user_id;

-- name: GetItineraryItemByID :one
SELECT * FROM itinerary_items
WHERE itinerary_items.id = $1
  AND trip_id IN (SELECT trips.id FROM trips WHERE trips.id = itinerary_items.trip_id AND trips.user_id = $2);

-- name: DeleteItineraryItemsByTripForOwnerOrEditor :execrows
DELETE FROM itinerary_items ii
WHERE ii.trip_id = $1
  AND ii.trip_id IN (
    SELECT t.id FROM trips t WHERE t.id = $1 AND (
      t.user_id = $2
      OR EXISTS (
        SELECT 1 FROM trip_collaborators tc
        WHERE tc.trip_id = t.id AND tc.user_id = $2 AND tc.accepted_at IS NOT NULL AND tc.role = 'editor'
      )
    )
  );

-- name: CloneItineraryItems :exec
INSERT INTO itinerary_items (trip_id, day_number, order_in_day, type, title, description, metadata, estimated_cost_cents, cost_currency, location, location_name, local_start_time, local_end_time)
SELECT sqlc.arg(new_trip_id)::uuid, day_number, order_in_day, type, title, description, metadata, estimated_cost_cents, cost_currency, location, location_name, local_start_time, local_end_time
FROM itinerary_items
WHERE trip_id = sqlc.arg(source_trip_id)::uuid;

-- name: SearchItineraryItems :many
-- Every trip the caller can read, as GetTripByIDOrCollaborator decides it.
SELECT ii.* FROM itinerary_items ii
JOIN trips t ON t.id = ii.trip_id
WHERE (t.user_id = sqlc.arg(user_id) OR EXISTS (
    SELECT 1 FROM trip_collaborators tc
    WHERE tc.trip_id = t.id AND tc.user_id = sqlc.arg(user_id) AND tc.accepted_at IS NOT NULL
  ))
  AND (ii.title ILIKE '%' || sqlc.arg(query) || '%' OR ii.description ILIKE '%' || sqlc.arg(query) || '%')
ORDER BY ii.created_at DESC
LIMIT sqlc.arg(max_results);
