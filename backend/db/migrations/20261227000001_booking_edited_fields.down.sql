-- Without the column a mail may change nothing, or it would undo the corrections.
UPDATE bookings SET edited_by_person = TRUE WHERE edited_fields <> '{}';
ALTER TABLE bookings DROP COLUMN edited_fields;
