-- The booking of someone else on the trip that shows this one's reservation;
-- NULL for a booking shown itself. No foreign key: a copy whose shown booking
-- went with its person's account is known by the id that is gone.
ALTER TABLE bookings ADD COLUMN same_as UUID;
-- Whether the one shown has had news that this one has not.
ALTER TABLE bookings ADD COLUMN outdated BOOLEAN NOT NULL DEFAULT FALSE;
