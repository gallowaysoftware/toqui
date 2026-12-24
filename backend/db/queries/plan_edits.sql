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
