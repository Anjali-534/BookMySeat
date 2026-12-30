package booking

// Bus bookings (Phase 3A). The seats belong to a supplier (bus.Provider);
// the booking is ours:
//
//	Block at supplier ─► pending_payment ──(paid)──► processing ──(Confirm)──► confirmed
//	     │                     │                        │
//	     │                     └─ hold lapses ─► expired ├─ refused ──────► cancelled (ticket_failed) + full refund
//	     │                                               └─ no answer ─► status checks ─► … ─► needs attention (admin)
//	confirmed ─► customer cancels ─► cancelled + refund of fare minus the operator's charge (the fee is kept)
//	          └► operator cancels (reconciliation) ─► cancelled + full refund, fee included
//
// Every supplier call is logged in travel_calls. Confirm runs in a durable
// job; its attempt is counted (and committed) before the call, so a retry
// after a crash asks Status first and can never ticket twice.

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

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

const (
	VerticalBus = "bus"

	JobBusConfirm = "bus_confirm" // payload booking_id
	JobBusStatus  = "bus_status"  // payload booking_id, n (the check number)

	// PIIRetention: passenger names, ID numbers and contact details are
	// removed this long after the journey.
	PIIRetention = 90 * 24 * time.Hour

	blockMargin = 2 * time.Minute // our hold ends this long before the supplier's block
)

// DefaultStatusBackoff: waits between status checks after an unknown
// Confirm outcome (about 40 minutes in all) before an admin is asked.
var DefaultStatusBackoff = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 20 * time.Minute}

// BusConfig wires the bus vertical into the booking service.
type BusConfig struct {
	Provider bus.Provider
	Box      *travel.Box
	// TODO(CA): fare GST rate and liability (see travel.FareGST).
	GSTRateBps   int
	GSTLiability map[string]string // nil: undetermined, and GST isn't shown on tickets
	WalletMin    int64             // paise the supplier wallet must keep after a ticket
	// StatusBackoff overrides DefaultStatusBackoff (tests).
	StatusBackoff []time.Duration
}

func (s *Service) Bus() *BusConfig { return s.cfg.Bus }

func (s *Service) busCfg() (*BusConfig, error) {
	if s.cfg.Bus == nil || s.cfg.Bus.Provider == nil {
		return nil, errf(http.StatusNotFound, "feature_disabled", "Bus booking isn't available")
	}
	return s.cfg.Bus, nil
}

func (c *BusConfig) backoff() []time.Duration {
	if len(c.StatusBackoff) > 0 {
		return c.StatusBackoff
	}
	return DefaultStatusBackoff
}

// ---------- supplier call log ----------

// call runs one supplier call and logs it (outside any transaction, so the
// log survives a rollback). No passenger data is logged.
func call[T any](ctx context.Context, s *Service, orderID *uuid.UUID, op, ref string, fn func() (T, error)) (T, error) {
	name := "unknown"
	if s.cfg.Bus != nil && s.cfg.Bus.Provider != nil {
		name = s.cfg.Bus.Provider.Name()
	}
	return callAs(ctx, s, name, orderID, op, ref, fn)
}

// callAs is call for a named supplier.
func callAs[T any](ctx context.Context, s *Service, supplier string, orderID *uuid.UUID, op, ref string, fn func() (T, error)) (T, error) {
	start := time.Now()
	v, err := fn()
	var msg *string
	if err != nil {
		m := err.Error()
		if len(m) > 300 {
			m = m[:300]
		}
		msg = &m
	}
	var refp *string
	if ref != "" {
		refp = &ref
	}
	if e := s.q.InsertTravelCall(context.WithoutCancel(ctx), db.InsertTravelCallParams{
		OrderID: orderID, Supplier: supplier, Op: op, Ref: refp, Outcome: bus.Outcome(err), Error: msg,
		DurationMs: int32(time.Since(start).Milliseconds()),
	}); e != nil {
		s.log.Error("travel call log failed", "err", e)
	}
	return v, err
}

// ---------- hold ----------

type BusPassengerReq struct {
	SeatID   string `json:"seat_id" binding:"required,max=20"`
	Name     string `json:"name" binding:"required,max=80"`
	Age      int    `json:"age" binding:"required,min=1,max=120"`
	Gender   string `json:"gender" binding:"required,oneof=M F"`
	IDType   string `json:"id_type" binding:"omitempty,oneof=aadhaar pan passport driving_licence voter_id"`
	IDNumber string `json:"id_number" binding:"omitempty,max=30"`
}

type BusHoldReq struct {
	TripID            string            `json:"trip_id" binding:"required,max=120"`
	BoardingPointID   string            `json:"boarding_point_id" binding:"required,max=40"`
	DroppingPointID   string            `json:"dropping_point_id" binding:"required,max=40"`
	Passengers        []BusPassengerReq `json:"passengers" binding:"required,min=1,max=6,dive"`
	ContactPhone      string            `json:"contact_phone" binding:"omitempty,max=20"`
	ContactEmail      string            `json:"contact_email" binding:"omitempty,email,max=120"`
	ExpectedFarePaise int64             `json:"expected_fare_paise" binding:"required,min=1"`
}

func invalid(code, msg string, field string) *Error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: code, Message: msg, Details: map[string]any{"field": field}}
}

// FareChanged is the 409 body when the fare moved: the client shows the new
// total and asks again.
func fareChanged(old, new int64) *Error {
	return &Error{Status: http.StatusConflict, Code: "fare_changed",
		Message: fmt.Sprintf("The fare for these seats changed from %s to %s. Please review and continue.", rupees(old), rupees(new)),
		Details: map[string]any{"old_fare_paise": old, "new_fare_paise": new}}
}

var errBusUnavailable = errf(http.StatusServiceUnavailable, "bus_unavailable", "Bus bookings are paused for a moment. Please try again shortly.")

// HoldBus blocks the seats at the supplier, writes the order and the
// pending booking, and creates the payment order.
func (s *Service) HoldBus(ctx context.Context, userID uuid.UUID, r BusHoldReq) (*HoldResult, error) {
	bc, err := s.busCfg()
	if err != nil {
		return nil, err
	}
	p := bc.Provider
	caps := p.Capabilities()
	if caps.MaxSeats > 0 && len(r.Passengers) > caps.MaxSeats {
		return nil, invalid("too_many_seats", fmt.Sprintf("You can book up to %d seats at a time", caps.MaxSeats), "passengers")
	}
	// Passengers: names exactly as on the ID; ID numbers checked and sealed later.
	type pax struct {
		BusPassengerReq
		idNumber string
	}
	people := make([]pax, len(r.Passengers))
	for i, in := range r.Passengers {
		in.Name = travel.NormaliseName(in.Name)
		field := fmt.Sprintf("passengers[%d]", i)
		if msg := travel.NameError(in.Name); msg != "" {
			return nil, invalid("invalid_name", msg, field+".name")
		}
		pp := pax{BusPassengerReq: in}
		if in.IDType != "" || in.IDNumber != "" {
			pp.idNumber = travel.NormaliseID(in.IDNumber)
			if in.IDType == "" {
				return nil, invalid("invalid_id", "Pick the ID type", field+".id_type")
			}
			if msg := travel.IDError(in.IDType, pp.idNumber); msg != "" {
				return nil, invalid("invalid_id", msg, field+".id_number")
			}
		} else if i == 0 && caps.IDProofRequired {
			return nil, invalid("id_required", "This operator needs the first traveller's ID", field+".id_type")
		}
		people[i] = pp
	}
	user, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	phone := user.Phone
	if r.ContactPhone != "" {
		if phone, err = auth.NormalizeIndianPhone(r.ContactPhone); err != nil {
			return nil, invalid("invalid_phone", "Enter a valid Indian mobile number", "contact_phone")
		}
	}
	email := strings.TrimSpace(r.ContactEmail)
	if email == "" && user.Email != nil {
		email = *user.Email
	}

	// Fresh layout: seats free, points valid, fare as shown.
	l, err := call(ctx, s, nil, "layout", r.TripID, func() (*bus.Layout, error) { return p.Layout(ctx, r.TripID) })
	if errors.Is(err, bus.ErrNotFound) {
		return nil, errf(http.StatusNotFound, "trip_not_found", "This bus is no longer listed")
	}
	if err != nil {
		return nil, errBusUnavailable
	}
	if !l.Trip.DepartsAt.After(s.now().Add(30 * time.Minute)) {
		return nil, errf(http.StatusConflict, "trip_closed", "Booking has closed for this bus")
	}
	boarding, ok := l.Trip.Point(l.Trip.Boarding, r.BoardingPointID)
	if !ok {
		return nil, invalid("invalid_point", "Pick a boarding point", "boarding_point_id")
	}
	dropping, ok := l.Trip.Point(l.Trip.Dropping, r.DroppingPointID)
	if !ok {
		return nil, invalid("invalid_point", "Pick a dropping point", "dropping_point_id")
	}
	var fare int64
	var gone []string
	seats := make([]bus.Seat, len(people))
	seen := map[string]bool{}
	for i, pp := range people {
		st, ok := l.Seat(pp.SeatID)
		if !ok || seen[pp.SeatID] {
			return nil, invalid("invalid_seat", "Pick each seat once, from this bus", fmt.Sprintf("passengers[%d].seat_id", i))
		}
		seen[pp.SeatID] = true
		if st.LadiesOnly && pp.Gender != "F" {
			return nil, invalid("seat_ladies_only", fmt.Sprintf("Seat %s is reserved for women", st.Label), fmt.Sprintf("passengers[%d].gender", i))
		}
		if !st.Available {
			gone = append(gone, st.ID)
		}
		seats[i] = st
		fare += st.FarePaise
	}
	if len(gone) > 0 {
		return nil, &Error{Status: http.StatusConflict, Code: "seats_unavailable", Message: "Some of those seats were just taken. Please pick again.",
			Details: map[string]any{"seat_ids": gone}}
	}
	// The customer pays only a fare they were shown. Normally that is the
	// layout's fare. A higher expected fare is a supplier re-quote they already
	// accepted (409 fare_changed from Block below): the supplier's Block is the
	// authority on it and refuses any other amount, so this never overcharges.
	if r.ExpectedFarePaise < fare {
		return nil, fareChanged(r.ExpectedFarePaise, fare)
	}

	// Block at the supplier (the authoritative fare and seat check).
	req := bus.BlockRequest{TripID: r.TripID, BoardingID: boarding.ID, DroppingID: dropping.ID, ContactPhone: phone, ExpectedFarePaise: r.ExpectedFarePaise}
	for i, pp := range people {
		req.Passengers = append(req.Passengers, bus.Passenger{SeatID: pp.SeatID, Name: pp.Name, Age: pp.Age, Gender: pp.Gender, Primary: i == 0})
	}
	blk, err := call(ctx, s, nil, "block", r.TripID, func() (*bus.Block, error) { return p.Block(ctx, req) })
	var fc *bus.FareChangedError
	var rj *bus.RejectedError
	switch {
	case errors.As(err, &fc):
		return nil, fareChanged(r.ExpectedFarePaise, fc.NewPaise)
	case errors.Is(err, bus.ErrSoldOut):
		return nil, errf(http.StatusConflict, "seats_unavailable", "Some of those seats were just taken. Please pick again.")
	case errors.As(err, &rj):
		return nil, errf(http.StatusConflict, "bus_rejected", "The operator couldn't hold these seats: "+rj.Reason)
	case err != nil:
		return nil, errBusUnavailable
	}
	if blk.FarePaise != r.ExpectedFarePaise {
		return nil, fareChanged(r.ExpectedFarePaise, blk.FarePaise)
	}

	// The wallet must cover the ticket and keep its minimum: otherwise no
	// payment is taken (the block simply lapses).
	bal, err := call(ctx, s, nil, "balance", "", func() (int64, error) { return p.Balance(ctx) })
	if err != nil {
		return nil, errBusUnavailable
	}
	if bal-blk.NetPaise < bc.WalletMin {
		s.log.Error("supplier wallet low: bus bookings refused until it is topped up", "supplier", p.Name(),
			"balance_paise", bal, "needed_paise", blk.NetPaise, "min_paise", bc.WalletMin)
		if err := s.walletSeen(ctx, p.Name(), bc.WalletMin, bal, blk.NetPaise); err != nil {
			s.log.Error("wallet alert", "err", err)
		}
		return nil, errBusUnavailable
	}

	setting, err := s.q.GetTravelFee(ctx, VerticalBus)
	if err != nil {
		return nil, err
	}
	fee := travel.ComputeFee(travel.FeeSetting{Mode: setting.FeeMode, AmountPaise: setting.AmountPaise}, len(people))
	fares := make([]int64, len(blk.Seats))
	byID := map[string]bus.BlockedSeat{}
	for i, bs := range blk.Seats {
		fares[i] = bs.FarePaise
		byID[bs.SeatID] = bs
	}
	gst := travel.ComputeFareGST(fares, bc.GSTRateBps, l.Trip.OperatorEntity, bc.GSTLiability)
	until := s.now().Add(s.cfg.HoldTTL)
	if lim := blk.ExpiresAt.Add(-blockMargin); lim.Before(until) {
		until = lim
	}
	if until.Before(s.now().Add(time.Minute)) {
		return nil, errBusUnavailable
	}
	bpt, _ := json.Marshal(boarding)
	dpt, _ := json.Marshal(dropping)
	pol, _ := json.Marshal(map[string]any{"tiers": l.Trip.Policy})
	total := blk.FarePaise + fee.Paise + fee.GST

	var bk db.Booking
	err = retryOnCodeClash(func() error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			o, err := q.InsertTravelOrder(ctx, db.InsertTravelOrderParams{
				Vertical: VerticalBus, UserID: userID, Supplier: p.Name(), TripID: r.TripID, BlockKey: blk.Key, BlockExpiresAt: blk.ExpiresAt,
				OperatorName: l.Trip.Operator, OperatorEntityType: entityOrUnknown(l.Trip.OperatorEntity), BusType: l.Trip.BusType,
				Origin: l.Trip.Origin, Destination: l.Trip.Destination, DepartsAt: l.Trip.DepartsAt, ArrivesAt: l.Trip.ArrivesAt,
				BoardingPoint: bpt, DroppingPoint: dpt, CancellationPolicy: pol,
				FarePaise: blk.FarePaise, GstRateBps: int32(gst.RateBps), GstPaise: gst.Paise, GstLiable: gst.Liable,
				FeeMode: fee.Mode, FeePaise: fee.Paise, FeeGstPaise: fee.GST, SupplierNetPaise: blk.NetPaise,
				ContactPhone: &phone, ContactEmail: strPtr(email),
			})
			if err != nil {
				return err
			}
			for i, pp := range people {
				id := uuid.New()
				prm := db.InsertTravelPassengerParams{ID: id, OrderID: o.ID, SeatID: pp.SeatID, SeatLabel: seats[i].Label,
					FarePaise: byID[pp.SeatID].FarePaise, Name: pp.Name, Age: int32(pp.Age), Gender: pp.Gender, IsPrimary: i == 0}
				if pp.idNumber != "" {
					sealed, err := bc.Box.Seal(id, pp.idNumber)
					if err != nil {
						return err
					}
					last4 := pp.idNumber[len(pp.idNumber)-4:]
					prm.IDType, prm.IDNumberEnc, prm.IDLast4 = &pp.IDType, sealed, &last4
				}
				if err := q.InsertTravelPassenger(ctx, prm); err != nil {
					return err
				}
			}
			oid := o.ID
			if bk, err = q.InsertBooking(ctx, db.InsertBookingParams{
				Code: NewCode(), UserID: userID, Vertical: VerticalBus, TravelOrderID: &oid, SeatCount: int32(len(people)),
				TicketAmountPaise: blk.FarePaise, TicketGstPaise: gst.Paise, FeePaise: fee.Paise, FeeGstPaise: fee.GST,
				TotalPaise: total, HoldExpiresAt: until,
			}); err != nil {
				return err
			}
			for _, st := range seats {
				price := byID[st.ID].FarePaise
				rate := int32(bc.GSTRateBps)
				g := travel.InclusiveGST(price, bc.GSTRateBps)
				if err := q.InsertBookingItem(ctx, db.InsertBookingItemParams{
					BookingID: bk.ID, ItemType: "bus_seat", SeatLabel: st.Label, Category: st.Deck + " " + st.Kind,
					PricePaise: price, GstRateBps: &rate, GstPaise: &g,
				}); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	co, err := s.createOrder(ctx, userID, bk, total, fmt.Sprintf("%s → %s · %d seat(s) · %s", l.Trip.Origin, l.Trip.Destination, len(people), bk.Code))
	if err != nil {
		return nil, err
	}
	return &HoldResult{Booking: bk, Checkout: *co}, nil
}

func entityOrUnknown(e string) string {
	switch e {
	case bus.EntityCompany, bus.EntityNonCompany:
		return e
	}
	return bus.EntityUnknown
}

// ---------- payment ----------

// busPaid handles a captured payment for a bus booking (inside
// ApplyCapturedPayment's transaction): the ticket is issued by a job.
func (s *Service) busPaid(ctx context.Context, q *db.Queries, b db.Booking, orderID, paymentID string, amount int64) error {
	switch b.Status {
	case "processing", "confirmed":
		return s.refundStray(ctx, q, b.ID, orderID, paymentID, amount, "duplicate_payment")
	case "cancelled":
		return s.refundOnly(ctx, q, b.ID, paymentID, amount, "late_payment")
	}
	o, err := q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	// Pending, or a late payment while the supplier still holds the seats.
	if (o.Status != "held" && o.Status != "expired") || !o.BlockExpiresAt.After(s.now().Add(30*time.Second)) {
		s.log.Warn("bus payment after the supplier block lapsed: refunding", "booking_id", b.ID)
		_, err := s.giveUp(ctx, q, b, "late_payment", paymentID, amount, "late_payment")
		return err
	}
	if _, err := q.SetBookingProcessing(ctx, b.ID); err != nil {
		return err
	}
	if _, err := q.SetTravelOrderTicketing(ctx, o.ID); err != nil {
		return err
	}
	return enqueue(ctx, q, JobBusConfirm, map[string]any{"booking_id": b.ID}, "bus_confirm:"+b.ID.String(), time.Now())
}

// ---------- ticketing jobs ----------

type busPayload struct {
	BookingID uuid.UUID `json:"booking_id"`
	N         int       `json:"n"`
}

// BusConfirmJob tickets a paid booking.
func (s *Service) BusConfirmJob(ctx context.Context, payload json.RawMessage) error {
	bc, err := s.busCfg()
	if err != nil {
		return err
	}
	var p busPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	var (
		o        db.TravelOrder
		attempts int32
		skip     bool
	)
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, p.BookingID)
		if err != nil {
			return err
		}
		if o, err = q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID); err != nil {
			return err
		}
		if o.Status != "ticketing" {
			skip = true
			return nil
		}
		attempts, err = q.ClaimConfirmAttempt(ctx, o.ID)
		return err
	}); err != nil || skip {
		return err
	}
	oid := o.ID
	if attempts > 1 {
		// An earlier attempt may have ticketed before we lost track (crash,
		// timeout): ask, never confirm blind.
		st, err := call(ctx, s, &oid, "status", o.BlockKey, func() (*bus.Status, error) { return bc.Provider.Status(ctx, o.BlockKey) })
		if err != nil {
			return s.busScheduleCheck(ctx, p.BookingID, 0)
		}
		switch st.State {
		case bus.StateConfirmed:
			return s.ticketed(ctx, p.BookingID, st.Ref, st.PNR, nil, "")
		case bus.StateFailed, bus.StateNotFound:
			return s.ticketFailed(ctx, p.BookingID, "supplier: not ticketed ("+st.State+")", nil, "")
		case bus.StateCancelled:
			return s.needsAttention(ctx, oid, "The supplier reports this ticket cancelled before we recorded it")
		}
	}
	t, err := call(ctx, s, &oid, "confirm", o.BlockKey, func() (*bus.Ticket, error) { return bc.Provider.Confirm(ctx, o.BlockKey) })
	var rj *bus.RejectedError
	switch {
	case err == nil:
		return s.ticketed(ctx, p.BookingID, t.Ref, t.PNR, nil, "")
	case errors.As(err, &rj):
		return s.ticketFailed(ctx, p.BookingID, rj.Reason, nil, "")
	}
	msg := err.Error()
	_ = s.q.NoteTravelOrderError(ctx, db.NoteTravelOrderErrorParams{ID: oid, LastError: &msg})
	return s.busScheduleCheck(ctx, p.BookingID, 0)
}

// busScheduleCheck queues status check n, or hands the order to an admin
// once the checks are used up.
func (s *Service) busScheduleCheck(ctx context.Context, bookingID uuid.UUID, n int) error {
	bo := s.cfg.Bus.backoff()
	if n >= len(bo) {
		b, err := s.q.GetBookingByID(ctx, bookingID)
		if err != nil {
			return err
		}
		return s.needsAttention(ctx, *b.TravelOrderID, fmt.Sprintf(
			"The supplier hasn't confirmed or refused after %d checks. Check the supplier's panel, then confirm the ticket (with its PNR) or refund.", n))
	}
	return enqueue(ctx, s.q, JobBusStatus, busPayload{BookingID: bookingID, N: n},
		fmt.Sprintf("bus_status:%s:%d", bookingID, n), time.Now().Add(bo[n]))
}

// BusStatusJob asks the supplier what happened to an unknown Confirm.
func (s *Service) BusStatusJob(ctx context.Context, payload json.RawMessage) error {
	bc, err := s.busCfg()
	if err != nil {
		return err
	}
	var p busPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	b, err := s.q.GetBookingByID(ctx, p.BookingID)
	if err != nil {
		return err
	}
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil || o.Status != "ticketing" {
		return err
	}
	oid := o.ID
	st, err := call(ctx, s, &oid, "status", o.BlockKey, func() (*bus.Status, error) { return bc.Provider.Status(ctx, o.BlockKey) })
	var last *string
	if err != nil {
		m := err.Error()
		last = &m
	}
	_ = s.q.NoteTravelOrderError(ctx, db.NoteTravelOrderErrorParams{ID: oid, LastError: last, Checks: 1})
	if err != nil {
		return s.busScheduleCheck(ctx, p.BookingID, p.N+1)
	}
	switch st.State {
	case bus.StateConfirmed:
		return s.ticketed(ctx, p.BookingID, st.Ref, st.PNR, nil, "")
	case bus.StateFailed, bus.StateNotFound:
		return s.ticketFailed(ctx, p.BookingID, "supplier: not ticketed ("+st.State+")", nil, "")
	case bus.StateCancelled:
		return s.needsAttention(ctx, oid, "The supplier reports this ticket cancelled before we recorded it")
	}
	return s.busScheduleCheck(ctx, p.BookingID, p.N+1)
}

// needsAttention hands an order to the admins, in its own transaction.
func (s *Service) needsAttention(ctx context.Context, orderID uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.attention(ctx, s.q.WithTx(tx), orderID, reason) })
}

// ticketed records the issued ticket: booking confirmed, wallet debited,
// customer told. Safe to call twice.
func (s *Service) ticketed(ctx context.Context, bookingID uuid.UUID, ref, pnr string, by *uuid.UUID, note string, after ...txHook) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		o, err := q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID)
		if err != nil {
			return err
		}
		n, err := q.MarkTravelOrderTicketed(ctx, db.MarkTravelOrderTicketedParams{ID: o.ID, TicketRef: &ref, Pnr: strPtr(pnr),
			ResolvedBy: by, ResolutionNote: strPtr(note)})
		if err != nil || n == 0 {
			return err
		}
		if b.Status == "confirmed" {
			// We already showed it confirmed and the supplier (or an admin)
			// says the ticket is good after all: nothing else changes.
			if err := closeAttention(ctx, q, o.ID, by, note); err != nil {
				return err
			}
			return runHooks(ctx, q, after)
		}
		if b.Status != "processing" {
			// Paid, then cancelled/refunded meanwhile (an admin refund raced a
			// late supplier answer): the ticket exists but the money went back.
			return s.attention(ctx, q, o.ID, "Ticketed by the supplier after the booking was "+b.Status+": cancel the ticket at the supplier")
		}
		if _, err := q.ConfirmBooking(ctx, db.ConfirmBookingParams{ID: b.ID}); err != nil {
			return err
		}
		if _, err := q.InsertWalletEntry(ctx, db.InsertWalletEntryParams{Supplier: o.Supplier, Kind: "ticket", AmountPaise: -o.SupplierNetPaise,
			OrderID: &o.ID, Note: b.Code}); err != nil {
			return err
		}
		if err := closeAttention(ctx, q, o.ID, by, note); err != nil {
			return err
		}
		if err := notifyConfirmed(ctx, q, b.ID); err != nil {
			return err
		}
		return runHooks(ctx, q, after)
	})
}

// ticketFailed: the supplier definitely didn't ticket. The booking is cancelled
// and everything paid (fee included) refunded. That includes a booking we
// already showed as confirmed (an admin refunding a ticket the supplier lost).
func (s *Service) ticketFailed(ctx context.Context, bookingID uuid.UUID, reason string, by *uuid.UUID, note string, after ...txHook) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		n, err := q.MarkTravelOrderFailed(ctx, db.MarkTravelOrderFailedParams{ID: *b.TravelOrderID, LastError: &reason,
			ResolvedBy: by, ResolutionNote: strPtr(note)})
		if err != nil || n == 0 {
			return err
		}
		if err := closeAttention(ctx, q, *b.TravelOrderID, by, note); err != nil {
			return err
		}
		if b.Status != "processing" && b.Status != "confirmed" {
			return runHooks(ctx, q, after) // the money already went back
		}
		if err := s.giveUpAll(ctx, q, b, "ticket_failed", "ticket_failed"); err != nil {
			return err
		}
		return runHooks(ctx, q, after)
	})
}

// ---------- cancellation ----------

// busQuote is the customer-facing quote from the policy frozen at booking
// (the supplier's live quote is asked for when they actually cancel).
func (s *Service) busQuote(ctx context.Context, q *db.Queries, b db.Booking) (RefundQuote, error) {
	o, err := q.GetTravelOrder(ctx, b.TargetID)
	if err != nil {
		return RefundQuote{}, err
	}
	var pol struct {
		Tiers []bus.PolicyTier `json:"tiers"`
	}
	_ = json.Unmarshal(o.CancellationPolicy, &pol)
	rq := RefundQuote{}
	if n := len(pol.Tiers); n > 0 {
		rq.Deadline = o.DepartsAt.Add(-time.Duration(pol.Tiers[n-1].HoursBefore) * time.Hour).Format(time.RFC3339)
	}
	if b.Status != "confirmed" || o.Status != "confirmed" {
		rq.Reason = "Only confirmed tickets can be cancelled"
		return rq, nil
	}
	charge, ok := bus.PolicyCharge(pol.Tiers, o.DepartsAt, s.now(), o.FarePaise)
	if !ok {
		rq.Reason = "Too close to departure to cancel"
		return rq, nil
	}
	rq.Cancellable, rq.RefundPaise = true, o.FarePaise-charge
	return rq, nil
}

// cancelBus: the supplier cancels first (outside our transaction), then the
// booking is cancelled and the fare minus the operator's charge refunded.
// The convenience fee is not refunded (stated at booking).
func (s *Service) cancelBus(ctx context.Context, userID, bookingID uuid.UUID) (db.Booking, error) {
	bc, err := s.busCfg()
	if err != nil {
		return db.Booking{}, err
	}
	b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Booking{}, ErrNotFound
	}
	if err != nil {
		return db.Booking{}, err
	}
	if b.Status == "cancelled" {
		return s.bookingRow(ctx, b.ID)
	}
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return db.Booking{}, err
	}
	if b.Status != "confirmed" || o.Status != "confirmed" || o.TicketRef == nil {
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", "Only confirmed tickets can be cancelled")
	}
	// Our quote (the policy shown at booking) first, then the supplier's.
	if rq, err := s.busQuote(ctx, s.q, db.Booking{Status: b.Status, TargetID: b.TargetID}); err != nil {
		return db.Booking{}, err
	} else if !rq.Cancellable {
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", rq.Reason)
	}
	oid, ref := o.ID, *o.TicketRef
	cq, err := call(ctx, s, &oid, "cancel_quote", ref, func() (*bus.CancelQuote, error) { return bc.Provider.CancelQuote(ctx, ref) })
	if err != nil {
		return db.Booking{}, errf(http.StatusBadGateway, "bus_unavailable", "We couldn't reach the operator. Please try again.")
	}
	if !cq.Cancellable {
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", cq.Reason)
	}
	c, err := call(ctx, s, &oid, "cancel", ref, func() (*bus.Cancelled, error) { return bc.Provider.Cancel(ctx, ref) })
	var rj *bus.RejectedError
	if errors.As(err, &rj) {
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", "The operator refused: "+rj.Reason)
	}
	if err != nil {
		return db.Booking{}, errf(http.StatusBadGateway, "bus_unavailable", "We couldn't reach the operator. Please try again.")
	}
	refund := min(c.RefundPaise, b.TicketAmountPaise)
	var out db.Booking
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		bk, err := q.GetBookingForUpdate(ctx, b.ID)
		if err != nil {
			return err
		}
		if bk.Status == "cancelled" {
			out = bk
			return nil
		}
		if _, err := q.MarkTravelOrderCancelled(ctx, db.MarkTravelOrderCancelledParams{ID: oid, Status: "cancelled",
			ChargePaise: &c.ChargePaise, RefundPaise: &refund}); err != nil {
			return err
		}
		reason := "user"
		if out, err = q.CancelBooking(ctx, db.CancelBookingParams{ID: bk.ID, Reason: &reason}); err != nil {
			return err
		}
		if err := notifyCancelled(ctx, q, bk.ID, reason, refund); err != nil {
			return err
		}
		if _, err := q.InsertWalletEntry(ctx, db.InsertWalletEntryParams{Supplier: o.Supplier, Kind: "refund", AmountPaise: c.WalletCreditPaise,
			OrderID: &oid, Note: bk.Code + " cancelled by customer"}); err != nil {
			return err
		}
		pay, err := q.GetCapturedPaymentForBooking(ctx, bk.ID)
		if err != nil {
			return err
		}
		return s.refundOnly(ctx, q, bk.ID, *pay.ProviderPaymentID, refund, "user_cancel")
	})
	return out, err
}

// operatorCancelled: the operator cancelled a ticketed trip. Everything
// paid (fee included) is refunded.
func (s *Service) operatorCancelled(ctx context.Context, bookingID uuid.UUID, walletCredit int64, after ...txHook) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		zero := int64(0)
		n, err := q.MarkTravelOrderCancelled(ctx, db.MarkTravelOrderCancelledParams{ID: *b.TravelOrderID, Status: "operator_cancelled",
			ChargePaise: &zero, RefundPaise: &b.TotalPaise})
		if err != nil || n == 0 || b.Status != "confirmed" {
			return err
		}
		o, err := q.GetTravelOrder(ctx, *b.TravelOrderID)
		if err != nil {
			return err
		}
		if _, err := q.InsertWalletEntry(ctx, db.InsertWalletEntryParams{Supplier: o.Supplier, Kind: "refund", AmountPaise: walletCredit,
			OrderID: &o.ID, Note: b.Code + " cancelled by operator"}); err != nil {
			return err
		}
		if err := s.giveUpAll(ctx, q, b, "operator_cancelled", "operator_cancelled"); err != nil {
			return err
		}
		if err := closeAttention(ctx, q, o.ID, nil, "Cancelled by the operator"); err != nil {
			return err
		}
		return runHooks(ctx, q, after)
	})
}

// ---------- reconciliation & purge ----------

var errTravelOff = errf(http.StatusNotFound, "feature_disabled", "Travel bookings aren't available")

// sells: this vertical is switched on in this process.
func (s *Service) sells(vertical string) bool {
	switch vertical {
	case VerticalBus:
		return s.cfg.Bus != nil
	case VerticalFlight:
		return s.cfg.Flight != nil
	}
	return false
}

// supplierStatus asks the order's own supplier what happened to it.
func (s *Service) supplierStatus(ctx context.Context, o db.TravelOrder) (*bus.Status, error) {
	if o.Vertical == VerticalFlight {
		p := s.cfg.Flight.Provider
		return callAs(ctx, s, p.Name(), &o.ID, "status", o.BlockKey, func() (*bus.Status, error) { return p.Status(ctx, o.BlockKey) })
	}
	p := s.cfg.Bus.Provider
	return call(ctx, s, &o.ID, "status", o.BlockKey, func() (*bus.Status, error) { return p.Status(ctx, o.BlockKey) })
}

// ticketedFrom records a ticket the supplier's Status reported.
func (s *Service) ticketedFrom(ctx context.Context, bookingID uuid.UUID, o db.TravelOrder, st *bus.Status, by *uuid.UUID, note string, after ...txHook) error {
	if o.Vertical == VerticalFlight {
		return s.flightTicketed(ctx, bookingID, st.Ref, st.PNR, st.TicketNumbers, st.NetPaise, by, note, after...)
	}
	return s.ticketed(ctx, bookingID, st.Ref, st.PNR, by, note, after...)
}

func operatorWord(vertical string) string {
	if vertical == VerticalFlight {
		return "The airline"
	}
	return "The operator"
}

type ReconNote struct {
	OrderID uuid.UUID `json:"order_id"`
	Code    string    `json:"code"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Detail  string    `json:"detail"`
}

type ReconSummary struct {
	RunID   int64       `json:"run_id"`
	Checked int         `json:"checked"`
	Changed int         `json:"changed"`
	Errors  int         `json:"errors"`
	Notes   []ReconNote `json:"notes"`
}

// ReconcileTravel compares our open bus and flight orders with the suppliers: operator
// cancellations are refunded, stuck orders settled, mismatches flagged.
func (s *Service) ReconcileTravel(ctx context.Context) (ReconSummary, error) {
	if s.cfg.Bus == nil && s.cfg.Flight == nil {
		return ReconSummary{}, errTravelOff
	}
	sum := ReconSummary{Notes: []ReconNote{}}
	var err error
	if sum.RunID, err = s.q.InsertReconRun(ctx); err != nil {
		return sum, err
	}
	ids, err := s.q.ListOrdersToReconcile(ctx)
	if err != nil {
		return sum, err
	}
	for _, id := range ids {
		o, err := s.q.GetTravelOrder(ctx, id)
		if err != nil {
			sum.Errors++
			continue
		}
		b, err := s.q.GetBookingForTravelOrder(ctx, &id)
		if err != nil {
			sum.Errors++
			continue
		}
		if !s.sells(o.Vertical) {
			continue // that vertical is switched off here
		}
		st, err := s.supplierStatus(ctx, o)
		if err != nil {
			sum.Errors++
			continue
		}
		sum.Checked++
		note := func(to, detail string) {
			sum.Changed++
			sum.Notes = append(sum.Notes, ReconNote{OrderID: o.ID, Code: b.Code, From: o.Status, To: to, Detail: detail})
		}
		// Alerts are written in the same transaction as the fix.
		alert := func(detail string) txHook {
			return func(ctx context.Context, q *db.Queries) error { return mismatch(ctx, q, o.ID, b.Code, detail, true) }
		}
		switch o.Status {
		case "confirmed":
			switch {
			case st.State == bus.StateCancelled && st.CancelledBy == "operator":
				if err := s.operatorCancelled(ctx, b.ID, o.SupplierNetPaise, alert(operatorWord(o.Vertical)+" cancelled the trip. The customer was refunded in full.")); err != nil {
					sum.Errors++
					continue
				}
				note("operator_cancelled", operatorWord(o.Vertical)+" cancelled the trip: full refund, fee included")
			case st.State == bus.StateConfirmed && o.Vertical == VerticalFlight:
				detail, err := s.flightUpdates(ctx, b, o, st)
				if err != nil {
					sum.Errors++
					continue
				}
				if detail != "" {
					note("confirmed", detail)
				}
			case st.State == bus.StateFailed || st.State == bus.StateNotFound || st.State == bus.StateCancelled:
				if err := s.needsAttention(ctx, o.ID, "The supplier reports this ticket as "+st.State+" ("+st.CancelledBy+") but we show it confirmed"); err != nil {
					sum.Errors++
					continue
				}
				note("needs_attention", "Supplier status "+st.State)
			}
		case "ticketing", "needs_attention":
			switch st.State {
			case bus.StateConfirmed:
				if err := s.ticketedFrom(ctx, b.ID, o, st, nil, "reconciliation", alert("The supplier had ticketed this order; the booking is now confirmed.")); err != nil {
					sum.Errors++
					continue
				}
				note("confirmed", "The supplier had ticketed it")
			case bus.StateFailed, bus.StateNotFound:
				if b.Status == "confirmed" {
					continue // the customer was told it's confirmed: an admin decides
				}
				if err := s.ticketFailed(ctx, b.ID, "supplier: not ticketed ("+st.State+")", nil, "reconciliation",
					alert("The supplier never ticketed this order. The customer was refunded in full.")); err != nil {
					sum.Errors++
					continue
				}
				note("failed", "The supplier never ticketed it: refunded in full")
			}
		}
	}
	s.verifySettled(ctx, &sum)
	raw, _ := json.Marshal(sum.Notes)
	err = s.q.FinishReconRun(ctx, db.FinishReconRunParams{ID: sum.RunID, Checked: int32(sum.Checked), Changed: int32(sum.Changed),
		Errors: int32(sum.Errors), Notes: raw})
	if sum.Changed > 0 || sum.Errors > 0 {
		s.log.Info("travel reconciliation", "checked", sum.Checked, "changed", sum.Changed, "errors", sum.Errors)
	}
	return sum, err
}

// verifySettled looks for live supplier tickets on orders we refunded: we
// would be paying for a seat nobody has. There is no safe automatic fix, so an
// admin cancels it at the supplier and closes the alert.
func (s *Service) verifySettled(ctx context.Context, sum *ReconSummary) {
	ids, err := s.q.ListSettledOrdersToVerify(ctx)
	if err != nil {
		sum.Errors++
		return
	}
	for _, id := range ids {
		o, err := s.q.GetTravelOrder(ctx, id)
		if err != nil {
			sum.Errors++
			continue
		}
		if !s.sells(o.Vertical) {
			continue
		}
		st, err := s.supplierStatus(ctx, o)
		if err != nil {
			sum.Errors++
			continue
		}
		sum.Checked++
		if st.State != bus.StateConfirmed {
			continue
		}
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			b, err := q.GetBookingForTravelOrder(ctx, &id)
			if err != nil {
				return err
			}
			detail := "We refunded this booking, but the supplier has a live ticket (" + st.Ref + "). Cancel it at the supplier, then close this alert."
			sum.Changed++
			sum.Notes = append(sum.Notes, ReconNote{OrderID: id, Code: b.Code, From: o.Status, To: o.Status, Detail: detail})
			return mismatch(ctx, q, id, b.Code, detail, false)
		}); err != nil {
			sum.Errors++
		}
	}
}

// PurgeTravelPII removes passenger names, ID numbers and contact details
// PIIRetention after the journey.
func (s *Service) PurgeTravelPII(ctx context.Context) (int, error) {
	ids, err := s.q.PurgeTravelPII(ctx, s.now().Add(-PIIRetention))
	return len(ids), err
}

// ---------- admin ----------

// recheckOrder asks the supplier now (admin) and settles the order if the
// answer is definite.
func (s *Service) recheckOrder(ctx context.Context, bookingID uuid.UUID) error {
	b, err := s.q.GetBookingByID(ctx, bookingID)
	if err != nil {
		return err
	}
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	if o.Status != "ticketing" && o.Status != "needs_attention" {
		return errf(http.StatusConflict, "not_resolvable", "Only orders waiting for a ticket can be re-checked")
	}
	if !s.sells(o.Vertical) {
		return errTravelOff
	}
	st, err := s.supplierStatus(ctx, o)
	if err != nil {
		return errf(http.StatusBadGateway, "supplier_unavailable", "The supplier didn't answer. Try again in a minute.")
	}
	switch st.State {
	case bus.StateConfirmed:
		return s.ticketedFrom(ctx, b.ID, o, st, nil, "admin re-check")
	case bus.StateFailed, bus.StateNotFound:
		return s.ticketFailed(ctx, b.ID, "supplier: not ticketed ("+st.State+")", nil, "admin re-check")
	}
	return nil
}

// ResolveOrder is an admin's decision on an order stuck in needs_attention
// (or still ticketing): confirm (with the supplier's ticket ref) or refund.
func (s *Service) ResolveOrder(ctx context.Context, adminID, orderID uuid.UUID, action, ref, pnr, note string) error {
	o, err := s.q.GetTravelOrder(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if o.Status != "needs_attention" && o.Status != "ticketing" {
		return errf(http.StatusConflict, "not_resolvable", "Only orders waiting for a ticket can be resolved")
	}
	b, err := s.q.GetBookingForTravelOrder(ctx, &orderID)
	if err != nil {
		return err
	}
	switch action {
	case "confirm":
		if strings.TrimSpace(ref) == "" {
			return invalid("ticket_ref_required", "Enter the supplier's ticket number", "ticket_ref")
		}
		return s.ticketed(ctx, b.ID, strings.TrimSpace(ref), strings.TrimSpace(pnr), &adminID, note)
	case "refund":
		return s.ticketFailed(ctx, b.ID, "refunded by admin", &adminID, note)
	}
	return invalid("invalid_action", "Action must be confirm or refund", "action")
}
