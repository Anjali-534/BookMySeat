-- Ops alerts: things an admin must look at (a booking whose ticket is
-- unknown, a low supplier wallet, a reconciliation mismatch).
--
-- * One OPEN alert per issue (kind + key): raising it again only counts.
-- * It is written in the same transaction as the event that caused it, with
--   the admins' notifications, so neither can exist without the other.
-- * reminded_at: one reminder if it is still open after 30 minutes.
-- * clear_at_paise (wallet_low): the balance at which the alert closes itself.
CREATE TABLE ops_alerts (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind            text NOT NULL CHECK (kind IN ('needs_attention', 'wallet_low', 'recon_mismatch')),
    key             text NOT NULL,          -- order id, or supplier name for wallet_low
    title           text NOT NULL,
    body            text NOT NULL,
    order_id        uuid REFERENCES travel_orders(id) ON DELETE CASCADE,
    clear_at_paise  bigint,
    occurrences     int NOT NULL DEFAULT 1,
    opened_at       timestamptz NOT NULL DEFAULT now(),
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    reminded_at     timestamptz,
    resolved_at     timestamptz,
    resolved_by     uuid REFERENCES users(id),   -- null: closed by itself
    resolution_note text
);
CREATE UNIQUE INDEX ops_alerts_open_uq ON ops_alerts(kind, key) WHERE resolved_at IS NULL;
CREATE INDEX ops_alerts_opened_idx ON ops_alerts(opened_at DESC);

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'booking_confirmed', 'booking_cancelled', 'refund_processed', 'show_reminder', 'bank_details_changed',
    'partner_reservation_new', 'partner_reservation_cancelled', 'partner_reservation_refunded', 'ops_alert'));
