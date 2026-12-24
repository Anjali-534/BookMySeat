DROP TABLE IF EXISTS notifications;
ALTER TABLE partners ALTER COLUMN commission_bps SET DEFAULT 1000;
ALTER TABLE bookings DROP COLUMN IF EXISTS ticket_status;
