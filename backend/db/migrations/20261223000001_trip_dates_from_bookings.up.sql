-- Whether the trip's dates were taken from its bookings, and so follow them
-- as more arrive. False for every trip already stored: their dates stay put.
ALTER TABLE trips ADD COLUMN dates_from_bookings BOOLEAN NOT NULL DEFAULT FALSE;

-- For a plan item that stands for a booking: which part of it (0 the booking
-- itself, or a flight's outbound; n its nth later journey), and the local
-- date that part starts on, by the booking's own clock. The item's day is
-- that date counted from the trip's start, whatever the start becomes. Both
-- NULL on an item from before them, until its booking is next written.
ALTER TABLE itinerary_items ADD COLUMN booking_part SMALLINT;
ALTER TABLE itinerary_items ADD COLUMN booking_date DATE;

-- A second booking under one confirmation code: one of another type, or a
-- mail about a flight that cannot be told from another flight of that booking.
-- The key is the type or what the mail names, so that one mail is still kept
-- only once.
ALTER TABLE bookings ADD COLUMN apart_key TEXT NOT NULL DEFAULT '';
DROP INDEX IF EXISTS bookings_user_trip_confirmation_unique;
CREATE UNIQUE INDEX bookings_user_trip_confirmation_unique
  ON bookings (user_id, trip_id, confirmation_code, apart_key)
  WHERE confirmation_code IS NOT NULL
    AND confirmation_code != ''
    AND trip_id IS NOT NULL;

-- Nothing else already stored is changed: an item and its booking can disagree
-- and either be the one that is right. These two are filled in only where they
-- agree on the start and the item is on the day that gives. A flight's return
-- has the title booking.JourneyTitle makes; its start can be the booking's
-- after a mail about the return alone, and it is not the first part.
WITH zones AS MATERIALIZED (SELECT name FROM pg_timezone_names),
first_part AS (
    SELECT i.id, (i.start_time AT TIME ZONE COALESCE(item_zone.name, booking_zone.name))::date AS starts,
           i.day_number, t.start_date, COUNT(*) OVER (PARTITION BY b.id) AS claims
    FROM itinerary_items i
    JOIN trips t ON t.id = i.trip_id
    JOIN bookings b ON b.id = i.booking_id AND b.trip_id = i.trip_id AND b.start_time = i.start_time
    LEFT JOIN zones item_zone ON item_zone.name = i.timezone
    LEFT JOIN zones booking_zone ON booking_zone.name = b.timezone
    WHERE b.type <> 'flight' OR i.title NOT LIKE 'Flight % → %'
)
UPDATE itinerary_items i
SET booking_part = 0, booking_date = f.starts
FROM first_part f
WHERE f.id = i.id AND f.claims = 1 AND f.day_number = f.starts - f.start_date + 1;
