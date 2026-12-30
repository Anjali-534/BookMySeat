DELETE FROM notifications WHERE kind = 'ops_alert';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed',
    'partner_reservation_new', 'partner_reservation_cancelled', 'partner_reservation_refunded'));
DROP TABLE ops_alerts;
