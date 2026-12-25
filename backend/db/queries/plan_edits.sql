-- name: PlaceItineraryItems :execrows
-- The three arrays are read in step, one item per index.
-- No access check of its own: only under LockTrip.
UPDATE itinerary_items ii
SET day_number = p.day_number, order_in_day = p.order_in_day
FROM (
  SELECT unnest(sqlc.arg(ids)::uuid[]) AS id,
         unnest(sqlc.arg(day_numbers)::int[]) AS day_number,
         unnest(sqlc.arg(orders)::int[]) AS order_in_day
) p
WHERE ii.id = p.id AND ii.trip_id = sqlc.arg(trip_id);

-- name: RemoveItineraryItems :execrows
-- No access check of its own: only under LockTrip.
DELETE FROM itinerary_items
WHERE trip_id = sqlc.arg(trip_id) AND id = ANY(sqlc.arg(ids)::uuid[]);

-- name: EditItineraryItem :execrows
-- Writes what an item says of itself; its day and position are
-- PlaceItineraryItems'. A new place takes the map position with it. Where the
-- times change, instants left from a booking the item no longer stands for go,
-- or they would be a second answer. An item tied to a booking since it was
-- read is not written.
-- No access check of its own: only under LockTrip.
UPDATE itinerary_items
SET title = sqlc.narg(title), description = sqlc.narg(description), type = sqlc.narg(type),
    estimated_cost_cents = sqlc.narg(estimated_cost_cents), cost_currency = sqlc.narg(cost_currency),
    location = CASE WHEN location_name IS DISTINCT FROM sqlc.narg(location_name)::text THEN NULL ELSE location END,
    location_checked_at = CASE WHEN location_name IS DISTINCT FROM sqlc.narg(location_name)::text THEN NULL ELSE location_checked_at END,
    location_name = sqlc.narg(location_name)::text,
    local_start_time = sqlc.narg(local_start_time)::time, local_end_time = sqlc.narg(local_end_time)::time,
    start_time = CASE WHEN sqlc.arg(retimed)::boolean THEN NULL ELSE start_time END,
    end_time = CASE WHEN sqlc.arg(retimed)::boolean THEN NULL ELSE end_time END,
    timezone = CASE WHEN sqlc.arg(retimed)::boolean THEN NULL ELSE timezone END
WHERE id = sqlc.arg(id) AND trip_id = sqlc.arg(trip_id)
  AND booking_id IS NOT DISTINCT FROM sqlc.narg(booking_id)::uuid;
