-- Phase 1 completion: ticket status for QR check-in, notifications outbox,
-- and a 5% default commission for new partners.

-- Ticket lifecycle, separate from the booking's payment lifecycle:
--   none (not paid yet) → valid (confirmed) → used (scanned at the gate)
--                                   └──────→ void (cancelled)
-- The gate does UPDATE ... WHERE ticket_status = 'valid', so a ticket can be
-- admitted exactly once even if two gates scan it at the same moment.
ALTER TABLE bookings
    ADD COLUMN ticket_status text NOT NULL DEFAULT 'none'
        CHECK (ticket_status IN ('none', 'valid', 'used', 'void'));
UPDATE bookings SET ticket_status = CASE
    WHEN status = 'confirmed' AND checked_in_at IS NOT NULL THEN 'used'
    WHEN status = 'confirmed' THEN 'valid'
    WHEN status = 'cancelled' THEN 'void'
    ELSE 'none' END;

-- New partners default to 5% commission; existing partners keep their rate.
ALTER TABLE partners ALTER COLUMN commission_bps SET DEFAULT 500;

-- Notifications outbox. Rows are written in the same transaction as the event
-- (booking confirmed, cancelled, refund processed, reminder) and sent by the
-- worker, so a crash can't lose or duplicate a message.
CREATE TABLE notifications (
    id          bigserial PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    booking_id  uuid REFERENCES bookings(id) ON DELETE CASCADE,
    kind        text NOT NULL CHECK (kind IN ('booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder')),
    channel     text NOT NULL CHECK (channel IN ('push', 'sms')),
    title       text NOT NULL,
    body        text NOT NULL,
    data        jsonb NOT NULL DEFAULT '{}'::jsonb,
    dedupe_key  text NOT NULL UNIQUE,
    send_after  timestamptz NOT NULL DEFAULT now(),
    status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
    attempts    int NOT NULL DEFAULT 0,
    last_error  text,
    locked_at   timestamptz,
    sent_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_due_idx ON notifications(send_after) WHERE status = 'pending';
CREATE INDEX notifications_booking_idx ON notifications(booking_id);
