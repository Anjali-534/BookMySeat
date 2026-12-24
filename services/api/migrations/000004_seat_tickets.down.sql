ALTER TABLE booking_seats DROP CONSTRAINT booking_seats_id_key;
ALTER TABLE booking_seats DROP COLUMN checked_in_by, DROP COLUMN checked_in_at, DROP COLUMN ticket_status, DROP COLUMN id;
