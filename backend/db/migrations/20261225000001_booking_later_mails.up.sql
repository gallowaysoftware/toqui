-- Whether a person edited the booking: no later mail changes it then. A row
-- changed since it was made may have been changed by a mail or by a person,
-- and nothing tells which, so it stays closed to mails, as it was until now.
ALTER TABLE bookings ADD COLUMN edited_by_person BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE bookings SET edited_by_person = TRUE WHERE updated_at > created_at + interval '1 second';

-- When the latest mail the booking was taken from was issued; NULL if that is
-- not known.
ALTER TABLE bookings ADD COLUMN mail_issued_at TIMESTAMPTZ;
