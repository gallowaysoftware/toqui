-- The IANA zone an item's start_time is read in.
ALTER TABLE itinerary_items ADD COLUMN timezone VARCHAR(64);

-- Items that start when their booking does take the booking's zone.
UPDATE itinerary_items i
SET timezone = b.timezone
FROM bookings b
WHERE i.booking_id = b.id
  AND i.start_time = b.start_time
  AND b.timezone IN (SELECT name FROM pg_timezone_names);

-- A return flight's item shares the booking but leaves from another zone:
-- take the zone of the leg whose ticket time matches the item's start. The
-- CASE keeps AT TIME ZONE away from strings that are not zones, and the
-- comparison is on text so a malformed departure_time cannot fail the cast.
UPDATE itinerary_items i
SET timezone = leg.tz
FROM bookings b
CROSS JOIN LATERAL (
    SELECT l ->> 'departure_timezone' AS tz,
           replace(l ->> 'departure_time', ' ', 'T') AS departs
    FROM jsonb_array_elements(
        CASE WHEN jsonb_typeof(b.details_json -> 'legs') = 'array'
             THEN b.details_json -> 'legs' ELSE '[]'::jsonb END
    ) AS l
) AS leg
WHERE i.booking_id = b.id
  AND i.timezone IS NULL
  AND i.start_time IS NOT NULL
  AND leg.departs ~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2})?$'
  AND left(leg.departs, 16) = CASE
        WHEN leg.tz IN (SELECT name FROM pg_timezone_names)
        THEN to_char(i.start_time AT TIME ZONE leg.tz, 'YYYY-MM-DD"T"HH24:MI')
      END;
