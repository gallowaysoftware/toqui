ALTER TABLE itinerary_items DROP COLUMN IF EXISTS booking_date;
ALTER TABLE itinerary_items DROP COLUMN IF EXISTS booking_part;
ALTER TABLE trips DROP COLUMN IF EXISTS dates_from_bookings;
-- The index allows one booking to a code, so the ones kept apart are told
-- from it by more than the code.
UPDATE bookings SET confirmation_code = left(confirmation_code, 240) || ' #' || left(apart_key, 8) WHERE apart_key <> '';
DROP INDEX IF EXISTS bookings_user_trip_confirmation_unique;
ALTER TABLE bookings DROP COLUMN IF EXISTS apart_key;
CREATE UNIQUE INDEX bookings_user_trip_confirmation_unique
  ON bookings (user_id, trip_id, confirmation_code)
  WHERE confirmation_code IS NOT NULL
    AND confirmation_code != ''
    AND trip_id IS NOT NULL;
