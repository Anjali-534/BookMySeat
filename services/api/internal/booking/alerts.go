package booking

// Ops alerts for admins: a booking that needs attention, a low supplier
// wallet, a reconciliation mismatch. One open alert per issue; admins are
// told once when it opens (push if they have devices, SMS, email) and
// reminded once if it is still open after 30 minutes. Alerts are written in
// the transaction of the event that caused them.

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

const (
	AlertAttention = "needs_attention" // key: order id
	AlertWalletLow = "wallet_low"      // key: supplier
	AlertMismatch  = "recon_mismatch"  // key: order id
	AlertRefund    = "refund_overdue"  // key: refund id
)

// alertIssue is the SMS wording. DLT limits each template variable to about
// 30 characters, so SMS gets these short values and not the title and body.
var alertIssue = map[string]string{
	AlertAttention: "booking needs attention",
	AlertWalletLow: "supplier wallet low",
	AlertMismatch:  "reconciliation mismatch",
	AlertRefund:    "refund failed or overdue",
}

// txHook runs at the end of a settling transaction, only if it changed something.
type txHook func(ctx context.Context, q *db.Queries) error

func runHooks(ctx context.Context, q *db.Queries, hooks []txHook) error {
	for _, h := range hooks {
		if err := h(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func raiseAlert(ctx context.Context, q *db.Queries, p db.RaiseOpsAlertParams) error {
	a, err := q.RaiseOpsAlert(ctx, p)
	if err != nil || a.Occurrences > 1 {
		return err
	}
	return tellAdmins(ctx, q, a, "")
}

// tellAdmins queues the alert (or its reminder) for every admin.
func tellAdmins(ctx context.Context, q *db.Queries, a db.OpsAlert, prefix string) error {
	admins, err := q.ListAdminRecipients(ctx)
	if err != nil {
		return err
	}
	key, state, ref := "ops:", "new", a.Key
	if prefix != "" {
		key, state = "ops-reminder:", "still open"
	}
	if a.OrderID != nil {
		b, err := q.GetBookingForTravelOrder(ctx, a.OrderID)
		if err != nil {
			return err
		}
		ref = b.Code
	}
	for _, u := range admins {
		data := map[string]string{"phone": u.Phone, "email": u.Email, "alert_id": a.ID.String(), "alert_kind": a.Kind,
			"alert_state": state, "alert_issue": alertIssue[a.Kind], "alert_ref": ref}
		if a.OrderID != nil {
			data["order_id"] = a.OrderID.String()
		}
		ch := []string{notify.ChannelSMS}
		if u.Email != "" {
			ch = append(ch, notify.ChannelEmail)
		}
		if u.HasDevice {
			ch = append(ch, notify.ChannelPush)
		}
		if err := notify.Enqueue(ctx, q, notify.Message{UserID: u.ID, Kind: notify.KindOpsAlert, Key: key + a.ID.String() + ":" + u.ID.String(),
			Title: prefix + a.Title, Body: a.Body, Data: data}, ch...); err != nil {
			return err
		}
	}
	return nil
}

// RemindOpenAlerts sends the one reminder for alerts open for 30 minutes.
func (s *Service) RemindOpenAlerts(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		due, err := q.ClaimOpsAlertReminders(ctx)
		if err != nil {
			return err
		}
		for _, a := range due {
			if err := tellAdmins(ctx, q, a, "Still open: "); err != nil {
				return err
			}
		}
		return nil
	})
}

// attention hands an order to the admins (inside the caller's transaction).
func (s *Service) attention(ctx context.Context, q *db.Queries, orderID uuid.UUID, reason string) error {
	n, err := q.MarkTravelOrderAttention(ctx, db.MarkTravelOrderAttentionParams{ID: orderID, Reason: &reason})
	if err != nil || n == 0 {
		return err
	}
	s.log.Error("travel order needs attention", "order_id", orderID, "reason", reason)
	b, err := q.GetBookingForTravelOrder(ctx, &orderID)
	if err != nil {
		return err
	}
	return raiseAlert(ctx, q, db.RaiseOpsAlertParams{Kind: AlertAttention, Key: orderID.String(), OrderID: &orderID,
		Title: "Booking " + b.Code + " needs attention", Body: reason})
}

func closeAttention(ctx context.Context, q *db.Queries, orderID uuid.UUID, by *uuid.UUID, note string) error {
	if note == "" {
		note = "The order was settled"
	}
	_, err := q.ResolveOpsAlert(ctx, db.ResolveOpsAlertParams{Kind: AlertAttention, Key: orderID.String(), ResolvedBy: by, Note: &note})
	return err
}

// mismatch records a reconciliation finding. settled: reconciliation already
// fixed it, so admins are told but nothing stays open.
func mismatch(ctx context.Context, q *db.Queries, orderID uuid.UUID, code, detail string, settled bool) error {
	key := orderID.String()
	if !settled {
		// An admin may have closed it while the supplier still shows the old
		// state: don't alert about the same order every hour.
		seen, err := q.OpsAlertExists(ctx, db.OpsAlertExistsParams{Kind: AlertMismatch, Key: key})
		if err != nil || seen {
			return err
		}
	}
	if err := raiseAlert(ctx, q, db.RaiseOpsAlertParams{Kind: AlertMismatch, Key: key, OrderID: &orderID,
		Title: "Reconciliation mismatch: " + code, Body: detail}); err != nil || !settled {
		return err
	}
	note := "Settled by reconciliation"
	_, err := q.ResolveOpsAlert(ctx, db.ResolveOpsAlertParams{Kind: AlertMismatch, Key: key, Note: &note})
	return err
}

// walletSeen raises or closes the low-wallet alert for a balance just read.
// needPaise is the ticket about to be bought (0 for the periodic check).
func (s *Service) walletSeen(ctx context.Context, supplier string, min, balance, needPaise int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if balance-needPaise >= min {
			_, err := q.ResolveWalletAlert(ctx, db.ResolveWalletAlertParams{Supplier: supplier, BalancePaise: balance})
			return err
		}
		clear := min + needPaise
		return raiseAlert(ctx, q, db.RaiseOpsAlertParams{Kind: AlertWalletLow, Key: supplier, ClearAtPaise: &clear,
			Title: "Supplier wallet low: " + supplier,
			Body: fmt.Sprintf("Balance %s, minimum %s. Bookings are refused when a ticket would take the wallet below the minimum. Top it up.",
				rupees(balance), rupees(min))})
	})
}

// wallet is one supplier's prepaid balance.
type wallet struct {
	vertical, name string
	min            int64
	balance        func(context.Context) (int64, error)
	topUp          func(context.Context, int64) error // mock suppliers only
}

func (s *Service) wallets() []wallet {
	var out []wallet
	if c := s.cfg.Bus; c != nil {
		w := wallet{vertical: VerticalBus, name: c.Provider.Name(), min: c.WalletMin, balance: c.Provider.Balance}
		if m, ok := c.Provider.(*bus.Mock); ok {
			w.topUp = m.TopUp
		}
		out = append(out, w)
	}
	if c := s.cfg.Flight; c != nil {
		w := wallet{vertical: VerticalFlight, name: c.Provider.Name(), min: c.WalletMin, balance: c.Provider.Balance}
		if m, ok := c.Provider.(*flight.Mock); ok {
			w.topUp = m.TopUp
		}
		out = append(out, w)
	}
	return out
}

// CheckWallet reads each supplier's balance (worker, every few minutes).
func (s *Service) CheckWallet(ctx context.Context) error {
	var errs []error
	for _, w := range s.wallets() {
		bal, err := callAs(ctx, s, w.name, nil, "balance", "", func() (int64, error) { return w.balance(ctx) })
		if err == nil {
			err = s.walletSeen(ctx, w.name, w.min, bal, 0)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ResolveAlert is an admin closing a mismatch or a refund alert (a refused
// refund may have been paid by hand). The other kinds close
// themselves when the order is settled or the wallet recovers.
func (s *Service) ResolveAlert(ctx context.Context, adminID, id uuid.UUID, note string) (db.OpsAlert, error) {
	a, err := s.q.GetOpsAlert(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	if a.Kind != AlertMismatch && a.Kind != AlertRefund {
		return a, errf(http.StatusConflict, "closes_itself", "This alert closes by itself once the booking is settled or the wallet is topped up")
	}
	a, err = s.q.ResolveOpsAlertByID(ctx, db.ResolveOpsAlertByIDParams{ID: id, ResolvedBy: &adminID, Note: &note})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, errf(http.StatusConflict, "already_resolved", "This alert is already closed")
	}
	return a, err
}
