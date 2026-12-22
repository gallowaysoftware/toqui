DROP TABLE IF EXISTS place_lookups;
ALTER TABLE itinerary_items DROP COLUMN IF EXISTS location_checked_at;
ALTER TABLE itinerary_items DROP COLUMN IF EXISTS location_name;
