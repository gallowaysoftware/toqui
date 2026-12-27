-- The booking's zone is a guess: its mail gave the hour and no zone. The hour is
-- what is known, so the first mail that says the zone moves the instant.
ALTER TABLE bookings ADD COLUMN zone_guessed BOOLEAN NOT NULL DEFAULT FALSE;
