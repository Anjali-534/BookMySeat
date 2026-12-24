-- One ticket (and one QR) per seat. The QR carries only the ticket id and an
-- expiry; the gate looks the ticket up and joins booking/show/venue.
--
-- Seat ticket lifecycle, kept in step with the booking in the same statement:
--   none (not paid) → valid (booking confirmed) → used (scanned at the gate)
--                               └─────────────→ void (booking cancelled)
-- The gate does UPDATE booking_seats ... WHERE ticket_status = 'valid', so a
-- seat is admitted exactly once even if several gates scan it at once.
ALTER TABLE booking_seats
    ADD COLUMN id            uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN ticket_status text NOT NULL DEFAULT 'none'
        CHECK (ticket_status IN ('none', 'valid', 'used', 'void')),
    ADD COLUMN checked_in_at timestamptz,
    ADD COLUMN checked_in_by uuid REFERENCES users(id);
ALTER TABLE booking_seats ADD CONSTRAINT booking_seats_id_key UNIQUE (id);

-- Existing bookings: every seat takes the booking's ticket state.
UPDATE booking_seats bs SET ticket_status = b.ticket_status, checked_in_at = b.checked_in_at, checked_in_by = b.checked_in_by
FROM bookings b WHERE b.id = bs.booking_id;
