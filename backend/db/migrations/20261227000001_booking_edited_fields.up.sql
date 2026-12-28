-- What a person corrected of a booking that later mails may still change
-- otherwise. edited_by_person closes it to them altogether: its times were set.
ALTER TABLE bookings ADD COLUMN edited_fields TEXT[] NOT NULL DEFAULT '{}';
