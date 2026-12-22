-- The place an item is at, as named by whoever created it.
ALTER TABLE itinerary_items ADD COLUMN location_name TEXT;

-- Set once a lookup has run for the item, found or not, so each runs once.
ALTER TABLE itinerary_items ADD COLUMN location_checked_at TIMESTAMPTZ;

-- Every answer a lookup service has given. A NULL location is a place the
-- service did not know. The public OpenStreetMap service requires callers to
-- keep their results, and blocks ones that repeat a query.
CREATE TABLE place_lookups (
    provider     VARCHAR(32) NOT NULL,
    query        TEXT NOT NULL,
    location     GEOGRAPHY(Point, 4326),
    looked_up_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, query)
);
