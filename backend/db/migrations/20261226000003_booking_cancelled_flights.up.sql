-- The flights of a booking that a mail said are cancelled, apart from its
-- details: a flight that takes the place of one there is not cancelled with it.
ALTER TABLE bookings ADD COLUMN cancelled_flights JSONB NOT NULL DEFAULT '[]';
