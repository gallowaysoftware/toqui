-- name: LockTripForPlanEdit :one
-- Held while a move or removal renumbers a day, so two edits to one trip
-- cannot interleave. NO KEY: adding an item (a foreign key to this row) is
-- not held up. No row means the caller is neither the owner nor an accepted
-- editor, or the trip does not exist.
SELECT t.* FROM trips t
WHERE t.id = sqlc.arg(trip_id)
  AND (
    t.user_id = sqlc.arg(user_id)
    OR EXISTS (
      SELECT 1 FROM trip_collaborators tc
      WHERE tc.trip_id = t.id
        AND tc.user_id = sqlc.arg(user_id)
        AND tc.accepted_at IS NOT NULL
        AND tc.role = 'editor'
    )
  )
FOR NO KEY UPDATE OF t;

-- name: PlaceItineraryItems :execrows
-- The three arrays are read in step, one item per index.
-- No access check of its own: only under LockTripForPlanEdit.
UPDATE itinerary_items ii
SET day_number = p.day_number, order_in_day = p.order_in_day
FROM (
  SELECT unnest(sqlc.arg(ids)::uuid[]) AS id,
         unnest(sqlc.arg(day_numbers)::int[]) AS day_number,
         unnest(sqlc.arg(orders)::int[]) AS order_in_day
) p
WHERE ii.id = p.id AND ii.trip_id = sqlc.arg(trip_id);

-- name: RemoveItineraryItems :execrows
-- No access check of its own: only under LockTripForPlanEdit.
DELETE FROM itinerary_items
WHERE trip_id = sqlc.arg(trip_id) AND id = ANY(sqlc.arg(ids)::uuid[]);
