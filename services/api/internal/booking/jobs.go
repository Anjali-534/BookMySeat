package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
	"github.com/Anjali-534/bookmyseat/services/api/internal/seatevents"
)

// ExpireHolds releases seats and GA reservations of holds whose time ran
// out (every 30 s), in the same transaction that marks them expired.
func (s *Service) ExpireHolds(ctx context.Context) (int, error) {
	var ch []seatevents.Change
	var n int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		ids, err := q.ExpireDueHolds(ctx)
		if err != nil || len(ids) == 0 {
			return err
		}
		n = len(ids)
		rows, err := q.FreeSeatsForBookings(ctx, ids)
		if err != nil {
			return err
		}
		for _, r := range rows {
			ch = append(ch, seatevents.Change{ShowID: r.ResourceID, SeatID: r.SeatID, Status: "available"})
		}
		if err := gaAdjust(ctx, q, ids, q.ReleaseGAReserved, nil); err != nil {
			return err
		}
		if err := q.ExpireTravelOrdersForBookings(ctx, ids); err != nil {
			return err
		}
		return coverAdjust(ctx, q, ids, releaseCovers(q), nil)
	})
	if err == nil {
		s.pub.Publish(ctx, ch)
	}
	return n, err
}

// CompleteShows marks ended shows, event sessions and restaurant slots
// completed and queues their settlement (slots only when they have paid
// reservations; the others are marked settled at once).
func (s *Service) CompleteShows(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		ended, err := q.CompleteEndedShows(ctx)
		if err != nil {
			return err
		}
		missed, err := q.ListUnsettledCompletedShows(ctx)
		if err != nil {
			return err
		}
		for _, id := range append(ended, missed...) {
			if err := enqueue(ctx, q, JobSettleShow, map[string]any{"show_id": id}, "settle:"+id.String(), time.Now()); err != nil {
				return err
			}
		}
		endedS, err := q.CompleteEndedSessions(ctx)
		if err != nil {
			return err
		}
		missedS, err := q.ListUnsettledCompletedSessions(ctx)
		if err != nil {
			return err
		}
		for _, id := range append(endedS, missedS...) {
			if err := enqueue(ctx, q, JobSettleShow, map[string]any{"session_id": id}, "settle:"+id.String(), time.Now()); err != nil {
				return err
			}
		}
		endedR, err := q.CompleteEndedSlots(ctx)
		if err != nil {
			return err
		}
		missedR, err := q.ListUnsettledCompletedSlots(ctx)
		if err != nil {
			return err
		}
		for _, r := range endedR {
			if r.NeedsSettlement {
				missedR = append(missedR, r.ID)
			}
		}
		for _, id := range missedR {
			if err := enqueue(ctx, q, JobSettleShow, map[string]any{"slot_id": id}, "settle:"+id.String(), time.Now()); err != nil {
				return err
			}
		}
		return nil
	})
}

type idPayload struct {
	RefundID  uuid.UUID `json:"refund_id"`
	ShowID    uuid.UUID `json:"show_id"`
	SessionID uuid.UUID `json:"session_id"`
	SlotID    uuid.UUID `json:"slot_id"`
	BookingID uuid.UUID `json:"booking_id"`
	PartnerID uuid.UUID `json:"partner_id"`
}

// target returns the show, session or slot the payload is about, and its vertical.
func (p idPayload) target() (uuid.UUID, string) {
	switch {
	case p.SlotID != uuid.Nil:
		return p.SlotID, VerticalRestaurant
	case p.SessionID != uuid.Nil:
		return p.SessionID, VerticalEvent
	}
	return p.ShowID, VerticalMovie
}

// targetPayload is the job payload naming a show, a session or a slot.
func targetPayload(id uuid.UUID, vertical string, extra map[string]any) map[string]any {
	key := map[string]string{VerticalEvent: "session_id", VerticalRestaurant: "slot_id"}[vertical]
	if key == "" {
		key = "show_id"
	}
	m := map[string]any{key: id}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func parse(p json.RawMessage) (idPayload, error) {
	var v idPayload
	err := json.Unmarshal(p, &v)
	return v, err
}

// RefundJob calls Razorpay for one refund. If the booking's partner payout
// is still held on Route, the transfer is reversed first so the platform
// isn't out of pocket.
func (s *Service) RefundJob(ctx context.Context, payload json.RawMessage) error {
	p, err := parse(payload)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		r, err := q.GetRefundForUpdate(ctx, p.RefundID)
		if err != nil {
			return err
		}
		if r.Status == "processed" || r.Status == "failed" || r.Status == "processing" {
			return nil
		}
		if r.Reason == "user_cancel" || r.Reason == "show_cancelled" {
			// (show_cancelled is also used for cancelled sessions and slots)
			if err := s.reverseTransfer(ctx, q, r.BookingID); err != nil {
				return err
			}
		}
		rf, err := s.gw.Refund(ctx, r.ProviderPaymentID, r.AmountPaise, r.ID.String(), map[string]string{
			"booking_id": r.BookingID.String(), "reason": r.Reason,
		})
		if err != nil {
			if razorpay.Retryable(err) {
				return err // job retries with backoff
			}
			msg := err.Error()
			s.log.Error("refund rejected by Razorpay", "refund_id", r.ID, "err", msg)
			return q.SetRefundResult(ctx, db.SetRefundResultParams{ID: r.ID, Status: "failed", LastError: &msg})
		}
		status := "processing"
		switch rf.Status {
		case "processed":
			status = "processed"
		case "failed":
			status = "failed"
		}
		if err := q.SetRefundResult(ctx, db.SetRefundResultParams{ID: r.ID, Status: status, ProviderRefundID: &rf.ID}); err != nil {
			return err
		}
		if status == "processed" {
			return notifyRefunded(ctx, q, r.BookingID, r.ID, r.AmountPaise)
		}
		return nil
	})
}

func (s *Service) reverseTransfer(ctx context.Context, q *db.Queries, bookingID uuid.UUID) error {
	rt, err := q.GetRouteTransferForUpdate(ctx, bookingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	switch rt.Status {
	case "pending":
		// Never created at Razorpay: just make sure it never will be.
		return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: bookingID, Status: "reversed"})
	case "on_hold", "released":
		if err := s.gw.ReverseTransfer(ctx, *rt.ProviderTransferID); err != nil {
			return fmt.Errorf("reverse transfer %s: %w", *rt.ProviderTransferID, err)
		}
		return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: bookingID, Status: "reversed"})
	}
	return nil
}

// ShowCancelledJob cancels every booking of a cancelled show, event session
// or restaurant slot and refunds the full amount paid (fee included). FREE
// reservations have nothing to refund; they are cancelled and the guest told.
func (s *Service) ShowCancelledJob(ctx context.Context, payload json.RawMessage) error {
	p, err := parse(payload)
	if err != nil {
		return err
	}
	tid, _ := p.target()
	ids, err := s.q.ListBookingIDsForTarget(ctx, tid)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var ch []seatevents.Change
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			b, err := q.GetBookingForUpdate(ctx, id)
			if err != nil {
				return err
			}
			switch b.Status {
			case "pending_payment":
				ch, err = s.releasePending(ctx, q, b.ID)
				return err
			case "confirmed":
				if b.TotalPaise == 0 {
					c, err := s.giveUp(ctx, q, b, "show_cancelled", "", 0, "show_cancelled")
					ch = c
					return err
				}
				pay, err := q.GetCapturedPaymentForBooking(ctx, b.ID)
				if err != nil {
					return err
				}
				c, err := s.giveUp(ctx, q, b, "show_cancelled", *pay.ProviderPaymentID, pay.AmountPaise, "show_cancelled")
				ch = c
				return err
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("booking %s: %w", id, err)
		}
		s.pub.Publish(ctx, ch)
	}
	return nil
}

// RouteTransferJob creates the on-hold transfer to the partner's linked account.
func (s *Service) RouteTransferJob(ctx context.Context, payload json.RawMessage) error {
	p, err := parse(payload)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		rt, err := q.GetRouteTransferForUpdate(ctx, p.BookingID)
		if err != nil {
			return err
		}
		if rt.Status != "pending" {
			return nil
		}
		b, err := q.GetBookingForUpdate(ctx, p.BookingID)
		if err != nil {
			return err
		}
		if b.Status != "confirmed" {
			return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: b.ID, Status: "reversed"})
		}
		pay, err := q.GetCapturedPaymentForBooking(ctx, b.ID)
		if err != nil {
			return err
		}
		t, err := s.gw.TransferOnHold(ctx, *pay.ProviderPaymentID, rt.LinkedAccountID, rt.AmountPaise, map[string]string{
			"booking_code": b.Code, "target_id": b.TargetID.String(),
		})
		if err != nil {
			if razorpay.Retryable(err) {
				return err
			}
			msg := err.Error()
			s.log.Error("route transfer rejected", "booking_id", b.ID, "err", msg)
			return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: b.ID, Status: "failed", LastError: &msg})
		}
		return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: b.ID, Status: "on_hold", ProviderTransferID: &t.ID})
	})
}

// SettleShowJob writes the settlement of a completed show, event session or
// restaurant slot (deposits)
// from its confirmed bookings' fixed lines and, with Route, queues the
// release of the held transfers.
//
// While the partner's payouts are on hold (bank details changed and not yet
// re-verified) it writes nothing and leaves the show/session unsettled;
// re-verifying the bank details queues it again (OnBankVerified).
func (s *Service) SettleShowJob(ctx context.Context, payload json.RawMessage) error {
	p, err := parse(payload)
	if err != nil {
		return err
	}
	tid, vertical := p.target()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var partnerID uuid.UUID
		switch vertical {
		case VerticalEvent:
			ses, err := q.GetSessionForUpdate(ctx, tid)
			if err != nil {
				return err
			}
			if ses.SettledAt != nil || ses.Status != "completed" {
				return nil
			}
			partnerID = ses.PartnerID
		case VerticalRestaurant:
			sl, err := q.GetSlotForUpdate(ctx, tid)
			if err != nil {
				return err
			}
			if sl.SettledAt != nil || sl.Status != "completed" {
				return nil
			}
			partnerID = sl.PartnerID
		default:
			show, err := q.GetShowForUpdate(ctx, tid)
			if err != nil {
				return err
			}
			if show.SettledAt != nil || show.Status != "completed" {
				return nil
			}
			partnerID = show.PartnerID
		}
		payout, err := q.GetPartnerPayout(ctx, partnerID)
		if err != nil {
			return err
		}
		if payout.PayoutStatus != "active" {
			s.log.Warn("settlement skipped: partner payouts on hold", "partner_id", partnerID, "target_id", tid)
			return nil
		}
		sum, err := q.SumConfirmedBookingsForTarget(ctx, tid)
		if err != nil {
			return err
		}
		transfers, err := q.ListRouteTransfersForTarget(ctx, tid)
		if err != nil {
			return err
		}
		mode := "manual"
		if s.cfg.RouteEnabled && len(transfers) > 0 {
			mode = "route"
		}
		params := db.InsertSettlementParams{
			PartnerID: partnerID, BookingCount: sum.BookingCount, SeatCount: sum.SeatCount,
			TicketGrossPaise: sum.TicketGrossPaise, TicketGstPaise: sum.TicketGstPaise,
			TaxableValuePaise: sum.TicketGrossPaise - sum.TicketGstPaise,
			CommissionPaise:   sum.CommissionPaise, CommissionGstPaise: sum.CommissionGstPaise,
			TcsPaise: sum.TcsPaise, TdsPaise: sum.TdsPaise, NetPayablePaise: sum.NetPayablePaise,
			PayoutMode: mode, Status: "pending",
		}
		switch vertical {
		case VerticalEvent:
			params.EventSessionID = &tid
		case VerticalRestaurant:
			params.RestaurantSlotID = &tid
		default:
			params.ShowID = &tid
		}
		if err := q.InsertSettlement(ctx, params); err != nil {
			return err
		}
		switch vertical {
		case VerticalEvent:
			err = q.MarkSessionSettled(ctx, tid)
		case VerticalRestaurant:
			err = q.MarkSlotSettled(ctx, tid)
		default:
			err = q.MarkShowSettled(ctx, tid)
		}
		if err != nil {
			return err
		}
		if mode == "route" {
			return enqueue(ctx, q, JobRouteRelease, targetPayload(tid, vertical, map[string]any{"partner_id": partnerID}),
				"route_release:"+tid.String(), time.Now())
		}
		return nil
	})
}

// RouteReleaseJob releases every held transfer of a settled show or session:
// PATCH /v1/transfers/{id} {"on_hold": false}. Nothing is released while the
// partner's payouts are on hold; re-verifying the bank details queues it again.
func (s *Service) RouteReleaseJob(ctx context.Context, payload json.RawMessage) error {
	p, err := parse(payload)
	if err != nil {
		return err
	}
	tid, _ := p.target()
	if p.PartnerID != uuid.Nil {
		payout, err := s.q.GetPartnerPayout(ctx, p.PartnerID)
		if err != nil {
			return err
		}
		if payout.PayoutStatus != "active" {
			s.log.Warn("route release skipped: partner payouts on hold", "partner_id", p.PartnerID, "target_id", tid)
			return nil
		}
	}
	transfers, err := s.q.ListRouteTransfersForTarget(ctx, tid)
	if err != nil {
		return err
	}
	waiting := 0
	for _, t := range transfers {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			rt, err := q.GetRouteTransferForUpdate(ctx, t.BookingID)
			if err != nil {
				return err
			}
			switch rt.Status {
			case "pending":
				waiting++ // creation job hasn't succeeded yet
				return nil
			case "on_hold":
				if err := s.gw.ReleaseTransfer(ctx, *rt.ProviderTransferID); err != nil {
					return err
				}
				return q.SetRouteTransferState(ctx, db.SetRouteTransferStateParams{BookingID: rt.BookingID, Status: "released"})
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if waiting > 0 {
		return fmt.Errorf("%d transfers not created yet; retrying", waiting)
	}
	return s.q.SetSettlementStatus(ctx, db.SetSettlementStatusParams{TargetID: tid, Status: "released"})
}

// OnBankVerified runs in the admin's re-verification transaction: every
// settlement or Route release skipped while the partner's payouts were on
// hold is queued again (new dedupe keys, since the skipped jobs are done).
func OnBankVerified(ctx context.Context, q *db.Queries, partnerID uuid.UUID) (int, error) {
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	targets, err := q.ListUnsettledCompletedTargetsForPartner(ctx, partnerID)
	if err != nil {
		return 0, err
	}
	for _, t := range targets {
		if err := enqueue(ctx, q, JobSettleShow, targetPayload(t.ID, t.Vertical, nil),
			"settle:"+t.ID.String()+":"+stamp, time.Now()); err != nil {
			return 0, err
		}
	}
	rel, err := q.ListUnreleasedRouteSettlementsForPartner(ctx, partnerID)
	if err != nil {
		return 0, err
	}
	for _, r := range rel {
		if err := enqueue(ctx, q, JobRouteRelease, targetPayload(r.TargetID, r.Vertical, map[string]any{"partner_id": partnerID}),
			"route_release:"+r.TargetID.String()+":"+stamp, time.Now()); err != nil {
			return 0, err
		}
	}
	return len(targets) + len(rel), nil
}

// ApplyRefundStatus records refund.processed / refund.failed from a webhook.
func (s *Service) ApplyRefundStatus(ctx context.Context, providerRefundID, status string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		r, err := q.SetRefundStatusByProviderID(ctx, db.SetRefundStatusByProviderIDParams{ProviderRefundID: &providerRefundID, Status: status})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // unknown or already processed
		}
		if err != nil {
			return err
		}
		if r.Status == "processed" {
			return notifyRefunded(ctx, q, r.BookingID, r.ID, r.AmountPaise)
		}
		return nil
	})
}
