package booking

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

// GAItem asks for n tickets of one ticket type (general admission).
type GAItem struct {
	TicketTypeID uuid.UUID `json:"ticket_type_id" binding:"required"`
	Quantity     int       `json:"quantity" binding:"required,min=1,max=10"`
}

// HoldSession holds tickets for an event session: seat ids for a seated
// session, or ticket type quantities for a GA session.
func (s *Service) HoldSession(ctx context.Context, userID, sessionID uuid.UUID, seatIDs []uuid.UUID, items []GAItem) (*HoldResult, error) {
	seatIDs = dedupe(seatIDs)
	qty := map[uuid.UUID]int{}
	total := 0
	for _, it := range items {
		qty[it.TicketTypeID] += it.Quantity
		total += it.Quantity
	}
	if err := s.checkCount(len(seatIDs) + total); err != nil {
		return nil, err
	}
	return s.hold(ctx, userID, func(ctx context.Context, q *db.Queries) (holdPlan, error) {
		ses, err := q.LockSessionForBooking(ctx, sessionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return holdPlan{}, ErrNotFound
		}
		if err != nil {
			return holdPlan{}, err
		}
		if ses.PartnerStatus != "approved" || ses.EventStatus != "published" {
			return holdPlan{}, ErrNotFound
		}
		if ses.Status != "scheduled" || !ses.StartsAt.After(s.now()) {
			return holdPlan{}, errf(http.StatusConflict, "session_not_bookable", "This session is no longer open for booking")
		}
		p := holdPlan{target: target{ID: sessionID, Vertical: VerticalEvent, PartnerID: ses.PartnerID, Title: ses.Title, Fee: ses.ConvenienceFeePaise}}
		if ses.SeatingMode == "seated" {
			if len(items) > 0 || len(seatIDs) == 0 {
				return holdPlan{}, errf(http.StatusBadRequest, "seats_required", "This session has numbered seats: pick seats on the map")
			}
			return p, s.planSeated(ctx, q, &p, sessionID, seatIDs)
		}
		if len(seatIDs) > 0 || len(qty) == 0 {
			return holdPlan{}, errf(http.StatusBadRequest, "tickets_required", "Choose how many tickets of each type you want")
		}
		return p, s.planGA(ctx, q, &p, sessionID, qty)
	})
}

func (s *Service) planSeated(ctx context.Context, q *db.Queries, p *holdPlan, sessionID uuid.UUID, seatIDs []uuid.UUID) error {
	seats, err := q.GetSessionSeatsWithTypes(ctx, db.GetSessionSeatsWithTypesParams{SessionID: sessionID, SeatIds: seatIDs})
	if err != nil {
		return err
	}
	if len(seats) != len(seatIDs) {
		return errf(http.StatusBadRequest, "seat_invalid", "Some seats don't belong to this session or aren't on sale")
	}
	perType := map[uuid.UUID]int{}
	for _, st := range seats {
		if st.TicketTypeStatus != "active" || !st.OnSale {
			return errf(http.StatusConflict, "sale_closed", st.TicketTypeName+" tickets aren't on sale right now")
		}
		perType[st.TicketTypeID]++
		if perType[st.TicketTypeID] > int(st.PerOrderMax) {
			return errf(http.StatusBadRequest, "per_order_max", fmt.Sprintf("You can book up to %d %s tickets per order", st.PerOrderMax, st.TicketTypeName))
		}
		sid, tid := st.ID, st.TicketTypeID
		p.items = append(p.items, item{SeatID: &sid, TicketTypeID: &tid, Label: fmt.Sprintf("%s%d", st.RowLabel, st.SeatNumber),
			Category: st.Category, Line: pricing.Line{Price: st.PricePaise, GSTBps: int(st.GstRateBps)}})
	}
	p.seatIDs = seatIDs
	return nil
}

// planGA reserves each ticket type's quantity with one atomic UPDATE (in id
// order, so concurrent holds lock rows in the same order).
func (s *Service) planGA(ctx context.Context, q *db.Queries, p *holdPlan, sessionID uuid.UUID, qty map[uuid.UUID]int) error {
	ids := make([]uuid.UUID, 0, len(qty))
	for id := range qty {
		ids = append(ids, id)
	}
	types, err := q.GetTicketTypesForHold(ctx, db.GetTicketTypesForHoldParams{SessionID: sessionID, Ids: ids})
	if err != nil {
		return err
	}
	if len(types) != len(ids) {
		return errf(http.StatusBadRequest, "ticket_type_invalid", "Some ticket types don't belong to this session")
	}
	now := s.now()
	for _, tt := range types { // ordered by id
		n := qty[tt.ID]
		switch {
		case tt.Seated || tt.Status != "active":
			return errf(http.StatusBadRequest, "ticket_type_invalid", tt.Name+" can't be booked here")
		case now.Before(tt.SaleStartsAt):
			return errf(http.StatusConflict, "sale_not_started", fmt.Sprintf("%s goes on sale %s", tt.Name, when(tt.SaleStartsAt)))
		case !now.Before(tt.SaleEndsAt):
			return errf(http.StatusConflict, "sale_ended", "Sales for "+tt.Name+" have closed")
		case n > int(tt.PerOrderMax):
			return errf(http.StatusBadRequest, "per_order_max", fmt.Sprintf("You can book up to %d %s tickets per order", tt.PerOrderMax, tt.Name))
		}
		got, err := q.ReserveGATickets(ctx, db.ReserveGATicketsParams{ID: tt.ID, SessionID: sessionID, N: int32(n)})
		if err != nil {
			return err
		}
		if got == 0 {
			return &Error{Status: http.StatusConflict, Code: "sold_out",
				Message: fmt.Sprintf("Not enough %s tickets left", tt.Name),
				Details: map[string]any{"ticket_type_id": tt.ID, "remaining": max(tt.Remaining, 0)}}
		}
		id := tt.ID
		for i := range n {
			p.items = append(p.items, item{TicketTypeID: &id, Label: fmt.Sprintf("%s %d", tt.Name, i+1), Category: "ga",
				Line: pricing.Line{Price: tt.PricePaise, GSTBps: int(tt.GstRateBps)}})
		}
	}
	return nil
}

// ---------- cancellation policy ----------

// CancellationPolicy is an event session's customer refund rule. Tiers are
// checked from the earliest deadline: the first whose deadline (start minus
// HoursBefore) hasn't passed gives RefundBps of the ticket amount. No tiers,
// or every deadline passed, means non-refundable. The convenience fee is not
// refunded when the customer cancels (it is when the organiser does).
type CancellationPolicy struct {
	Tiers []PolicyTier `json:"tiers"`
}

type PolicyTier struct {
	HoursBefore int `json:"hours_before"`
	RefundBps   int `json:"refund_bps"`
}

// Validate checks the shape a partner submits.
func (p CancellationPolicy) Validate() error {
	if len(p.Tiers) > 5 {
		return errors.New("at most 5 refund tiers")
	}
	seen := map[int]bool{}
	for _, t := range p.Tiers {
		if t.HoursBefore < 1 || t.HoursBefore > 720 {
			return errors.New("hours_before must be 1-720")
		}
		if t.RefundBps < 1 || t.RefundBps > 10000 {
			return errors.New("refund_bps must be 1-10000")
		}
		if seen[t.HoursBefore] {
			return errors.New("two tiers have the same hours_before")
		}
		seen[t.HoursBefore] = true
	}
	return nil
}

// Sorted returns the tiers earliest deadline first (largest HoursBefore).
func (p CancellationPolicy) Sorted() []PolicyTier {
	t := slices.Clone(p.Tiers)
	sort.Slice(t, func(i, j int) bool { return t[i].HoursBefore > t[j].HoursBefore })
	return t
}

// Quote is the refund the customer would get if they cancelled at now.
func (p CancellationPolicy) Quote(b db.Booking, startsAt, now time.Time) RefundQuote {
	rq := RefundQuote{}
	switch {
	case b.Status != "confirmed":
		rq.Reason = "Only confirmed bookings can be cancelled"
		return rq
	case b.CheckedInAt != nil:
		rq.Reason = "Tickets already scanned at the venue"
		return rq
	case len(p.Tiers) == 0:
		rq.Reason = "These tickets are non-refundable"
		return rq
	}
	for _, t := range p.Sorted() {
		deadline := startsAt.Add(-time.Duration(t.HoursBefore) * time.Hour)
		if now.Before(deadline) {
			return RefundQuote{Cancellable: true, RefundPaise: pricing.PctOf(b.TicketAmountPaise, t.RefundBps), Deadline: deadline.Format(time.RFC3339)}
		}
	}
	last := p.Sorted()[len(p.Tiers)-1]
	rq.Reason = fmt.Sprintf("Cancellation closed %s before the start", humanDuration(time.Duration(last.HoursBefore)*time.Hour))
	return rq
}
