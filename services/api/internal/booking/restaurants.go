package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

// Restaurant reservations ride on the same booking lifecycle. A slot's
// availability is three counters on restaurant_slots, like a GA ticket type:
//
//	FREE:    covers_booked += n under a WHERE that re-checks capacity; the
//	         booking is confirmed in the same transaction (no payment).
//	DEPOSIT: covers_reserved += n (a hold), then the normal checkout; payment
//	         moves the reservation to covers_booked, expiry gives it back.
//
// A reservation is one ticket (one QR) for the whole party.

const (
	// FreeReservationLimit: upcoming FREE reservations one user may hold.
	FreeReservationLimit = 3
	// FreeCancelCutoff: a FREE reservation can be cancelled until this long
	// before the slot.
	FreeCancelCutoff = 30 * time.Minute
	// NoShowLimit no-shows within NoShowWindowDays block FREE reservations
	// (DEPOSIT ones are still allowed).
	NoShowLimit      = 3
	NoShowWindowDays = 90
	// NoShowGrace: a reservation can be marked no-show this long after the slot starts.
	NoShowGrace = 15 * time.Minute
)

// ReserveRequest is a customer's table request.
type ReserveRequest struct {
	PartySize      int    `json:"party_size" binding:"required,min=1,max=20"`
	SpecialRequest string `json:"special_request" binding:"max=200"`
}

// Reserve books a table in a slot. FREE restaurants confirm at once (the
// result has no Checkout); DEPOSIT restaurants hold the covers and return the
// checkout for deposit × party size, plus the convenience fee once.
func (s *Service) Reserve(ctx context.Context, userID, slotID uuid.UUID, req ReserveRequest) (*HoldResult, error) {
	req.SpecialRequest = strings.TrimSpace(req.SpecialRequest)
	if req.PartySize < 1 || req.PartySize > 20 {
		return nil, errf(http.StatusBadRequest, "party_size_invalid", "Party size must be 1 to 20")
	}
	var mode string
	prepare := func(ctx context.Context, q *db.Queries) (holdPlan, error) {
		sl, err := q.LockSlotForBooking(ctx, slotID)
		if errors.Is(err, pgx.ErrNoRows) {
			return holdPlan{}, ErrNotFound
		}
		if err != nil {
			return holdPlan{}, err
		}
		if sl.PartnerStatus != "approved" || sl.RestaurantStatus != "published" {
			return holdPlan{}, ErrNotFound
		}
		mode = sl.ReservationMode
		lead := time.Duration(sl.BookingLeadMin) * time.Minute
		switch {
		case sl.Status != "scheduled" || sl.Blocked || sl.Retired:
			return holdPlan{}, errf(http.StatusConflict, "slot_not_bookable", "This time slot isn't taking reservations")
		case !sl.StartsAt.After(s.now().Add(lead)):
			return holdPlan{}, errf(http.StatusConflict, "slot_too_soon",
				fmt.Sprintf("Reservations for this slot closed %s before it starts", humanDuration(lead)))
		case req.PartySize > int(sl.MaxPartySize):
			return holdPlan{}, errf(http.StatusBadRequest, "party_too_large",
				fmt.Sprintf("This restaurant takes reservations for up to %d people", sl.MaxPartySize))
		}
		if mode == "free" {
			if err := s.checkFreeLimits(ctx, q, userID); err != nil {
				return holdPlan{}, err
			}
		}
		n := int32(req.PartySize)
		var got int64
		if mode == "free" {
			got, err = q.BookCovers(ctx, db.BookCoversParams{ID: slotID, N: n})
		} else {
			got, err = q.ReserveCovers(ctx, db.ReserveCoversParams{ID: slotID, N: n})
		}
		if err != nil {
			return holdPlan{}, err
		}
		if got == 0 {
			left := max(sl.CoversTotal-sl.CoversReserved-sl.CoversBooked, 0)
			return holdPlan{}, &Error{Status: http.StatusConflict, Code: "slot_full",
				Message: "Not enough tables left in this slot for your party. Please pick another time.",
				Details: map[string]any{"covers_left": left}}
		}
		price, fee := int64(0), int64(0)
		if mode == "deposit" {
			price, fee = sl.DepositPerCoverPaise*int64(req.PartySize), sl.ConvenienceFeePaise
		}
		policy := sl.CancellationPolicy
		if len(policy) == 0 {
			policy = json.RawMessage(`{"tiers": []}`)
		}
		p := holdPlan{
			target: target{ID: slotID, Vertical: VerticalRestaurant, PartnerID: sl.PartnerID, Title: sl.Name, Fee: fee},
			items: []item{{Label: tableLabel(req.PartySize), Category: "reservation",
				Line: pricing.Line{Price: price, GSTBps: int(sl.DepositGstRateBps)}}},
			free: mode == "free",
		}
		p.afterInsert = func(ctx context.Context, q *db.Queries, bk db.Booking) error {
			return q.InsertReservation(ctx, db.InsertReservationParams{
				BookingID: bk.ID, RestaurantID: sl.RestaurantID, SlotID: slotID, UserID: userID, PartySize: n,
				Mode: mode, DepositPerCoverPaise: sl.DepositPerCoverPaise, CancellationPolicy: policy,
				SpecialRequest: req.SpecialRequest,
			})
		}
		return p, nil
	}
	return s.hold(ctx, userID, prepare)
}

func tableLabel(n int) string {
	if n == 1 {
		return "Table for 1"
	}
	return fmt.Sprintf("Table for %d", n)
}

// checkFreeLimits runs under a per-user advisory lock, so two parallel
// requests can't both slip under the limit.
func (s *Service) checkFreeLimits(ctx context.Context, q *db.Queries, userID uuid.UUID) error {
	if err := q.LockUserReservations(ctx, userID.String()); err != nil {
		return err
	}
	noShows, err := q.CountRecentNoShows(ctx, db.CountRecentNoShowsParams{UserID: userID, Days: NoShowWindowDays})
	if err != nil {
		return err
	}
	if noShows >= NoShowLimit {
		return errf(http.StatusForbidden, "free_reservations_blocked",
			fmt.Sprintf("Free reservations are paused for your account after %d no-shows in %d days. Restaurants that take a deposit can still be booked.", NoShowLimit, NoShowWindowDays))
	}
	upcoming, err := q.CountUpcomingFreeReservations(ctx, userID)
	if err != nil {
		return err
	}
	if upcoming >= FreeReservationLimit {
		return errf(http.StatusConflict, "free_reservation_limit",
			fmt.Sprintf("You can hold up to %d upcoming free reservations. Cancel one to book another.", FreeReservationLimit))
	}
	return nil
}

// ---------- cover counters ----------

// coverAdjust applies a counter change to every slot the bookings hold
// reservations in, one slot at a time in id order (no deadlocks). For
// :execrows statements pass rows instead of fn; a slot that matches no row
// fails with errCounter.
func coverAdjust(ctx context.Context, q *db.Queries, bookingIDs []uuid.UUID, fn func(context.Context, uuid.UUID, int32) error,
	rows func(context.Context, uuid.UUID, int32) (int64, error)) error {
	counts, err := q.CountCovers(ctx, bookingIDs)
	if err != nil {
		return err
	}
	for _, c := range counts {
		if fn != nil {
			if err := fn(ctx, c.SlotID, c.N); err != nil {
				return err
			}
			continue
		}
		n, err := rows(ctx, c.SlotID, c.N)
		if err != nil {
			return err
		}
		if n == 0 {
			return errCounter
		}
	}
	return nil
}

func releaseCovers(q *db.Queries) func(context.Context, uuid.UUID, int32) error {
	return func(ctx context.Context, id uuid.UUID, n int32) error {
		return q.ReleaseCoversReserved(ctx, db.ReleaseCoversReservedParams{ID: id, N: n})
	}
}

func returnCovers(q *db.Queries) func(context.Context, uuid.UUID, int32) error {
	return func(ctx context.Context, id uuid.UUID, n int32) error {
		return q.ReturnCoversBooked(ctx, db.ReturnCoversBookedParams{ID: id, N: n})
	}
}

// ---------- cancellation ----------

// restaurantQuote: a FREE reservation can be cancelled until 30 minutes
// before the slot (nothing to refund). A DEPOSIT one can be cancelled until
// the slot starts; the refund follows the restaurant's policy as it was when
// the guest booked (no tier left: no refund, but the table is freed).
func (s *Service) restaurantQuote(ctx context.Context, q *db.Queries, b db.Booking, startsAt time.Time) (RefundQuote, error) {
	switch {
	case b.Status != "confirmed":
		return RefundQuote{Reason: "Only confirmed reservations can be cancelled"}, nil
	case b.CheckedInAt != nil:
		return RefundQuote{Reason: "You've already arrived at the restaurant"}, nil
	}
	r, err := q.GetReservationForBooking(ctx, b.ID)
	if err != nil {
		return RefundQuote{}, err
	}
	if r.Status != "booked" {
		return RefundQuote{Reason: "This reservation can no longer be cancelled"}, nil
	}
	now := s.now()
	if r.Mode == "free" {
		deadline := startsAt.Add(-FreeCancelCutoff)
		if !now.Before(deadline) {
			return RefundQuote{Reason: fmt.Sprintf("Free reservations can be cancelled until %s before the slot", humanDuration(FreeCancelCutoff)),
				Deadline: deadline.Format(time.RFC3339)}, nil
		}
		return RefundQuote{Cancellable: true, Deadline: deadline.Format(time.RFC3339)}, nil
	}
	if !now.Before(startsAt) {
		return RefundQuote{Reason: "This reservation's time has passed"}, nil
	}
	var p CancellationPolicy
	_ = json.Unmarshal(r.CancellationPolicy, &p)
	for _, t := range p.Sorted() {
		deadline := startsAt.Add(-time.Duration(t.HoursBefore) * time.Hour)
		if now.Before(deadline) {
			return RefundQuote{Cancellable: true, RefundPaise: pricing.PctOf(b.TicketAmountPaise, t.RefundBps), Deadline: deadline.Format(time.RFC3339)}, nil
		}
	}
	return RefundQuote{Cancellable: true, RefundPaise: 0, Deadline: startsAt.Format(time.RFC3339)}, nil
}

// CancelSlot (partner): the slot takes no more reservations and a job
// cancels every reservation in it with a full refund (fee included).
func (s *Service) CancelSlot(ctx context.Context, partnerID, slotID uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.CancelSlot(ctx, db.CancelSlotParams{ID: slotID, PartnerID: partnerID, Reason: &reason}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				if _, err := q.GetPartnerSlotForUpdate(ctx, db.GetPartnerSlotForUpdateParams{ID: slotID, PartnerID: partnerID}); errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return errf(http.StatusConflict, "slot_not_cancellable", "Only upcoming slots can be cancelled")
			}
			return err
		}
		return enqueue(ctx, q, JobShowCancelled, map[string]any{"slot_id": slotID}, "slot_cancel:"+slotID.String(), time.Now())
	})
}
