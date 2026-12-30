// Package booking runs the booking lifecycle for movie shows, event sessions
// and restaurant slots (the booking's "target"):
//
//	hold ──► pending_payment ──(payment verified)──► confirmed ──► (show/session ends) settled
//	   │            │                                   │
//	   │            ├─ hold expires ─► expired          ├─ customer cancels   ─► cancelled + refund (tickets, per policy)
//	   │            └─ user leaves  ─► released         └─ organiser cancels  ─► cancelled + refund (everything)
//
// Three kinds of inventory, one lifecycle:
//   - Seats (movie shows, seated event sessions) live in show_seats; a seat is
//     taken with a conditional UPDATE, so two customers can never hold or book
//     the same seat.
//   - General admission (GA) tickets are three counters on ticket_types
//     (quota, reserved, sold): a hold does reserved += n under a WHERE that
//     re-checks the quota, confirmation moves reserved to sold in the same
//     transaction, expiry and release give the reservation back.
//   - Restaurant tables are the same three-counter pattern on
//     restaurant_slots (covers_total / covers_reserved / covers_booked); a
//     FREE reservation is confirmed at once without payment (restaurants.go).
//
// A payment that arrives after its hold lapsed takes the same seats or
// tickets again if they are still free, otherwise it is refunded in full.
//
// Every external call (Razorpay) that must happen after a state change is a
// durable job enqueued in the same transaction, so a crash can't lose it.
package booking

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/brand"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/seatevents"
	"github.com/Anjali-534/bookmyseat/services/api/internal/tickets"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// Job kinds (handled by cmd/worker).
const (
	JobRefund        = "refund"
	JobShowCancelled = "show_cancel_fanout" // payload show_id or session_id
	JobRouteTransfer = "route_transfer"
	JobRouteRelease  = "route_release" // payload show_id or session_id, partner_id
	JobSettleShow    = "settle_show"   // payload show_id, session_id or slot_id
)

// Verticals (bookings.vertical).
const (
	VerticalMovie      = "movie"
	VerticalEvent      = "event"
	VerticalRestaurant = "restaurant"
)

type Config struct {
	HoldTTL            time.Duration
	CancelCutoff       time.Duration
	MaxSeatsPerBooking int
	RouteEnabled       bool
	KeySecret          string // verifies Checkout signatures
	TDSBase            pricing.TDSBase
	Signer             *tickets.Signer // signs ticket QR tokens
	Bus                *BusConfig      // nil: bus booking off
	Flight             *FlightConfig   // nil: flight booking off
}

type Service struct {
	pool *pgxpool.Pool
	q    *db.Queries
	gw   razorpay.Gateway
	pub  *seatevents.Publisher
	cfg  Config
	log  *slog.Logger
	now  func() time.Time
}

func NewService(pool *pgxpool.Pool, gw razorpay.Gateway, pub *seatevents.Publisher, cfg Config, log *slog.Logger) *Service {
	return &Service{pool: pool, q: db.New(pool), gw: gw, pub: pub, cfg: cfg, log: log, now: time.Now}
}

func (s *Service) Gateway() razorpay.Gateway { return s.gw }

// Error is a business-rule failure with an HTTP status and stable code.
type Error struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func errf(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

// Errf builds a business-rule error (for other packages sharing booking.Fail).
func Errf(status int, code, msg string) *Error { return errf(status, code, msg) }

var (
	ErrNotFound = errf(http.StatusNotFound, "not_found", "Not found")
)

// ---------- booking codes ----------

// No 0/O/1/I/L so codes read cleanly at the gate.
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// NewCode returns e.g. "BKS7K3M9Q2X": the brand prefix (packages/brand,
// default BKS) followed by 8 random characters.
func NewCode() string {
	b := make([]byte, 8)
	n := big.NewInt(int64(len(codeAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, n)
		if err != nil {
			panic(err)
		}
		b[i] = codeAlphabet[v.Int64()]
	}
	return brand.Get().BookingCodePrefix + string(b)
}

// ---------- hold ----------

type Checkout struct {
	Provider    string `json:"provider"` // razorpay | fake
	KeyID       string `json:"key_id"`
	OrderID     string `json:"order_id"`
	AmountPaise int64  `json:"amount_paise"`
	Currency    string `json:"currency"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type HoldResult struct {
	Booking  db.Booking
	Quote    pricing.Quote
	Checkout Checkout
}

// target is what a booking is for.
type target struct {
	ID        uuid.UUID
	Vertical  string
	PartnerID uuid.UUID
	Title     string
	Fee       int64 // convenience fee per ticket
}

// item is one ticket of a hold: a seat, or one GA admission.
type item struct {
	SeatID       *uuid.UUID
	TicketTypeID *uuid.UUID
	Label        string
	Category     string
	Line         pricing.Line
}

// holdPlan is what a vertical-specific prepare step decided, inside the hold
// transaction, after locking the target. GA counters are already reserved.
type holdPlan struct {
	target  target
	items   []item
	seatIDs []uuid.UUID // seats to take in show_seats under target.ID
	// free: confirm in the same transaction, no payment (FREE reservations).
	free bool
	// afterInsert runs after the booking and its items are written (e.g. the
	// reservations row).
	afterInsert func(context.Context, *db.Queries, db.Booking) error
}

// Hold reserves movie seats for HoldTTL and creates the payment order.
func (s *Service) Hold(ctx context.Context, userID, showID uuid.UUID, seatIDs []uuid.UUID) (*HoldResult, error) {
	seatIDs = dedupe(seatIDs)
	if err := s.checkCount(len(seatIDs)); err != nil {
		return nil, err
	}
	return s.hold(ctx, userID, func(ctx context.Context, q *db.Queries) (holdPlan, error) {
		show, err := q.LockShowForBooking(ctx, showID)
		if errors.Is(err, pgx.ErrNoRows) {
			return holdPlan{}, ErrNotFound
		}
		if err != nil {
			return holdPlan{}, err
		}
		if show.PartnerStatus != "approved" {
			return holdPlan{}, ErrNotFound
		}
		if show.Status != "scheduled" || !show.StartsAt.After(s.now()) {
			return holdPlan{}, errf(http.StatusConflict, "show_not_bookable", "This show is no longer open for booking")
		}
		seats, err := q.GetSeatsWithPrices(ctx, db.GetSeatsWithPricesParams{ShowID: showID, SeatIds: seatIDs})
		if err != nil {
			return holdPlan{}, err
		}
		if len(seats) != len(seatIDs) {
			return holdPlan{}, errf(http.StatusBadRequest, "seat_invalid", "Some seats don't belong to this show")
		}
		p := holdPlan{
			target:  target{ID: showID, Vertical: VerticalMovie, PartnerID: show.PartnerID, Title: show.Title, Fee: show.ConvenienceFeePaise},
			seatIDs: seatIDs,
		}
		for _, st := range seats {
			id := st.ID
			p.items = append(p.items, item{SeatID: &id, Label: fmt.Sprintf("%s%d", st.RowLabel, st.SeatNumber), Category: st.Category,
				Line: pricing.Line{Price: st.PricePaise, GSTBps: pricing.TicketGSTBps(st.PricePaise)}})
		}
		return p, nil
	})
}

func (s *Service) checkCount(n int) error {
	if n == 0 {
		return errf(http.StatusBadRequest, "seats_required", "Pick at least one seat or ticket")
	}
	if n > s.cfg.MaxSeatsPerBooking {
		return errf(http.StatusBadRequest, "too_many_seats", fmt.Sprintf("You can book up to %d tickets at a time", s.cfg.MaxSeatsPerBooking))
	}
	return nil
}

// hold is the shared core: plan (vertical-specific, inside the transaction),
// write the booking and its tickets, take the seats, replace the user's
// earlier hold on the same target, then create the payment order.
func (s *Service) hold(ctx context.Context, userID uuid.UUID, prepare func(context.Context, *db.Queries) (holdPlan, error)) (*HoldResult, error) {
	var (
		bk       db.Booking
		quote    pricing.Quote
		released []seatevents.Change
		plan     holdPlan
	)
	err := retryOnCodeClash(func() error {
		released = nil
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			var err error
			if plan, err = prepare(ctx, q); err != nil {
				return err
			}
			if err := s.checkCount(len(plan.items)); err != nil {
				return err
			}
			lines := make([]pricing.Line, len(plan.items))
			for i, it := range plan.items {
				lines[i] = it.Line
			}
			quote = pricing.QuoteLines(lines, plan.target.Fee)
			params := db.InsertBookingParams{
				Code: NewCode(), UserID: userID, Vertical: plan.target.Vertical, PartnerID: &plan.target.PartnerID,
				SeatCount: int32(len(plan.items)), TicketAmountPaise: quote.TicketAmount, TicketGstPaise: quote.TicketGST,
				FeePaise: quote.Fee, FeeGstPaise: quote.FeeGST, TotalPaise: quote.Total,
				HoldExpiresAt: s.now().Add(s.cfg.HoldTTL),
			}
			if plan.free {
				params.HoldExpiresAt = s.now()
			}
			tid := plan.target.ID
			switch plan.target.Vertical {
			case VerticalEvent:
				params.EventSessionID = &tid
			case VerticalRestaurant:
				params.RestaurantSlotID = &tid
			default:
				params.ShowID = &tid
			}
			if bk, err = q.InsertBooking(ctx, params); err != nil {
				return err
			}
			if len(plan.seatIDs) > 0 {
				if err := s.takeSeats(ctx, q, bk, plan.seatIDs); err != nil {
					return err
				}
			}
			for _, it := range plan.items {
				kind := "seat"
				switch {
				case plan.target.Vertical == VerticalRestaurant:
					kind = "reservation"
				case it.SeatID == nil:
					kind = "ga_ticket"
				}
				_, gst := it.Line.Split()
				rate := int32(it.Line.GSTBps)
				if err := q.InsertBookingItem(ctx, db.InsertBookingItemParams{
					BookingID: bk.ID, ItemType: kind, SeatID: it.SeatID, TicketTypeID: it.TicketTypeID,
					SeatLabel: it.Label, Category: it.Category, PricePaise: it.Line.Price, GstRateBps: &rate, GstPaise: &gst,
				}); err != nil {
					return err
				}
			}
			if plan.afterInsert != nil {
				if err := plan.afterInsert(ctx, q, bk); err != nil {
					return err
				}
			}
			if plan.free {
				if err := s.confirm(ctx, q, bk); err != nil {
					return err
				}
				bk.Status = "confirmed"
			}
			// One hold per user per show/session: picking again replaces the old hold.
			others, err := q.ListOtherPendingBookings(ctx, db.ListOtherPendingBookingsParams{UserID: userID, TargetID: tid, KeepID: bk.ID})
			if err != nil {
				return err
			}
			for _, id := range others {
				ch, err := s.releasePending(ctx, q, id)
				if err != nil {
					return err
				}
				released = append(released, ch...)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	s.pub.Publish(ctx, append(released, seatevents.Same(plan.target.ID, "held", plan.seatIDs)...))
	if plan.free {
		return &HoldResult{Booking: bk, Quote: quote}, nil
	}

	co, err := s.createOrder(ctx, userID, bk, quote.Total, checkoutDescription(plan, bk.Code))
	if err != nil {
		return nil, err
	}
	return &HoldResult{Booking: bk, Quote: quote, Checkout: *co}, nil
}

// createOrder creates the payment order for a pending booking; if that
// fails the hold is released.
func (s *Service) createOrder(ctx context.Context, userID uuid.UUID, bk db.Booking, total int64, desc string) (*Checkout, error) {
	order, err := s.gw.CreateOrder(ctx, total, bk.Code, map[string]string{"booking_id": bk.ID.String(), "booking_code": bk.Code})
	if err == nil {
		_, err = s.q.InsertPayment(ctx, db.InsertPaymentParams{
			BookingID: bk.ID, Provider: s.gw.Name(), ProviderOrderID: order.ID, AmountPaise: total,
		})
	}
	if err != nil {
		s.log.Error("create payment order failed", "err", err, "booking_id", bk.ID)
		_ = s.Release(context.WithoutCancel(ctx), userID, bk.ID)
		return nil, errf(http.StatusBadGateway, "payment_unavailable", "Payments are temporarily unavailable. Please try again.")
	}
	return &Checkout{
		Provider: s.gw.Name(), KeyID: s.gw.KeyID(), OrderID: order.ID, AmountPaise: total, Currency: "INR",
		Name: brand.Get().Name, Description: desc,
	}, nil
}

func checkoutDescription(p holdPlan, code string) string {
	if p.target.Vertical == VerticalRestaurant && len(p.items) == 1 {
		return fmt.Sprintf("%s · %s deposit · %s", p.target.Title, p.items[0].Label, code)
	}
	return fmt.Sprintf("%s · %d ticket(s) · %s", p.target.Title, len(p.items), code)
}

// takeSeats locks the seats in a fixed order and holds them for the booking.
func (s *Service) takeSeats(ctx context.Context, q *db.Queries, bk db.Booking, seatIDs []uuid.UUID) error {
	if _, err := q.LockShowSeats(ctx, db.LockShowSeatsParams{ResourceID: bk.TargetID, SeatIds: seatIDs}); err != nil {
		return err
	}
	held, err := q.HoldSeats(ctx, db.HoldSeatsParams{
		ResourceID: bk.TargetID, SeatIds: seatIDs, BookingID: &bk.ID, HeldUntil: &bk.HoldExpiresAt,
	})
	if err != nil {
		return err
	}
	if len(held) == len(seatIDs) {
		return nil
	}
	var gone []uuid.UUID
	for _, id := range seatIDs {
		if !slices.Contains(held, id) {
			gone = append(gone, id)
		}
	}
	return &Error{Status: http.StatusConflict, Code: "seats_unavailable",
		Message: "Some of those seats were just taken. Please pick again.",
		Details: map[string]any{"seat_ids": gone}}
}

// releasePending gives up one pending hold inside the caller's transaction:
// its seats go back on sale and its GA reservations are returned.
func (s *Service) releasePending(ctx context.Context, q *db.Queries, bookingID uuid.UUID) ([]seatevents.Change, error) {
	rows, err := q.FreeBookingSeats(ctx, &bookingID)
	if err != nil {
		return nil, err
	}
	if err := gaAdjust(ctx, q, []uuid.UUID{bookingID}, q.ReleaseGAReserved, nil); err != nil {
		return nil, err
	}
	if err := coverAdjust(ctx, q, []uuid.UUID{bookingID}, releaseCovers(q), nil); err != nil {
		return nil, err
	}
	if err := q.ExpireTravelOrdersForBookings(ctx, []uuid.UUID{bookingID}); err != nil {
		return nil, err
	}
	return freed(rows), q.SetBookingReleased(ctx, bookingID)
}

// Release gives up a pending hold (customer closed the payment window).
func (s *Service) Release(ctx context.Context, userID, bookingID uuid.UUID) error {
	var ch []seatevents.Change
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && b.UserID != userID) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if b.Status != "pending_payment" {
			return nil // already confirmed/expired: nothing to release
		}
		ch, err = s.releasePending(ctx, q, b.ID)
		return err
	})
	if err == nil {
		s.pub.Publish(ctx, ch)
	}
	return err
}

// ---------- GA counters ----------

// gaAdjust applies a counter change to every ticket type the bookings hold GA
// tickets of, one type at a time in id order (so concurrent transactions take
// the row locks in the same order and can't deadlock). For :execrows
// statements pass rows instead of fn; a type that matches no row fails with
// errCounter.
func gaAdjust(ctx context.Context, q *db.Queries, bookingIDs []uuid.UUID, fn func(context.Context, db.ReleaseGAReservedParams) error,
	rows func(context.Context, uuid.UUID, int32) (int64, error)) error {
	counts, err := q.CountGAItems(ctx, bookingIDs)
	if err != nil {
		return err
	}
	for _, c := range counts {
		if c.TicketTypeID == nil {
			continue
		}
		if fn != nil {
			if err := fn(ctx, db.ReleaseGAReservedParams{ID: *c.TicketTypeID, N: c.N}); err != nil {
				return err
			}
			continue
		}
		n, err := rows(ctx, *c.TicketTypeID, c.N)
		if err != nil {
			return err
		}
		if n == 0 {
			return errCounter
		}
	}
	return nil
}

var errCounter = errors.New("ga counter: not enough tickets left")

// ---------- payment confirmation ----------

// VerifyCheckout is called with the Checkout success handler's fields.
// The signature is checked against the order id from our database.
func (s *Service) VerifyCheckout(ctx context.Context, userID, bookingID uuid.UUID, paymentID, signature string) (db.Booking, error) {
	b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Booking{}, ErrNotFound
	}
	if err != nil {
		return db.Booking{}, err
	}
	pay, err := s.q.GetLatestPaymentForBooking(ctx, bookingID)
	if err != nil {
		return db.Booking{}, ErrNotFound
	}
	if !razorpay.VerifyPaymentSignature(s.cfg.KeySecret, pay.ProviderOrderID, paymentID, signature) {
		s.log.Warn("checkout signature mismatch", "booking_id", bookingID)
		return db.Booking{}, errf(http.StatusBadRequest, "signature_invalid", "Payment could not be verified")
	}
	if b.Status == "confirmed" && pay.ProviderPaymentID != nil && *pay.ProviderPaymentID == paymentID {
		return s.bookingRow(ctx, bookingID)
	}
	// A valid signature proves the payment was authorised for this order;
	// fetch it to confirm it was captured and for the right amount.
	p, err := s.gw.FetchPayment(ctx, paymentID)
	if err != nil {
		s.log.Error("fetch payment failed", "err", err, "payment_id", paymentID)
		return db.Booking{}, errf(http.StatusBadGateway, "payment_pending", "We're confirming your payment. This can take a minute.")
	}
	if p.OrderID != pay.ProviderOrderID {
		return db.Booking{}, errf(http.StatusBadRequest, "signature_invalid", "Payment could not be verified")
	}
	if p.Status != "captured" {
		return db.Booking{}, errf(http.StatusAccepted, "payment_pending", "We're confirming your payment. This can take a minute.")
	}
	if err := s.ApplyCapturedPayment(ctx, pay.ProviderOrderID, p.ID, p.Amount, p.Method); err != nil {
		return db.Booking{}, err
	}
	return s.bookingRow(ctx, bookingID)
}

func (s *Service) bookingRow(ctx context.Context, id uuid.UUID) (db.Booking, error) {
	var b db.Booking
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		b, err = s.q.WithTx(tx).GetBookingForUpdate(ctx, id)
		return err
	})
	return b, err
}

// ErrUnknownOrder: the order isn't ours (e.g. another integration on the same account).
var ErrUnknownOrder = errors.New("unknown order")

// targetState returns the status and start time of the booking's show or session.
func (s *Service) targetState(ctx context.Context, q *db.Queries, b db.Booking) (string, time.Time, error) {
	switch b.Vertical {
	case VerticalEvent:
		d, err := q.GetSessionDetail(ctx, b.TargetID)
		return d.Status, d.StartsAt, err
	case VerticalRestaurant:
		d, err := q.GetSlotState(ctx, b.TargetID)
		return d.Status, d.StartsAt, err
	}
	d, err := q.GetShowDetail(ctx, b.TargetID)
	return d.Status, d.StartsAt, err
}

// ApplyCapturedPayment records a captured payment and confirms the booking.
// Safe to call any number of times, from the Checkout handler and from
// webhooks in any order.
func (s *Service) ApplyCapturedPayment(ctx context.Context, orderID, paymentID string, amount int64, method string) error {
	var ch []seatevents.Change
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		pay, err := q.GetPaymentByOrderForUpdate(ctx, orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownOrder
		}
		if err != nil {
			return err
		}
		b, err := q.GetBookingForUpdate(ctx, pay.BookingID)
		if err != nil {
			return err
		}
		if pay.Status == "captured" {
			if pay.ProviderPaymentID != nil && *pay.ProviderPaymentID == paymentID {
				return nil // duplicate delivery
			}
			// A second payment on the same order: keep the first, refund this one.
			return s.refundStray(ctx, q, b.ID, orderID, paymentID, amount, "duplicate_payment")
		}
		if err := q.MarkPaymentCaptured(ctx, db.MarkPaymentCapturedParams{ID: pay.ID, ProviderPaymentID: &paymentID, Method: strPtr(method)}); err != nil {
			return err
		}
		if b.Vertical == VerticalFlight {
			return s.flightPaid(ctx, q, b, pay, paymentID, amount)
		}
		if amount != pay.AmountPaise {
			s.log.Error("payment amount mismatch", "booking_id", b.ID, "expected", pay.AmountPaise, "got", amount)
			c, err := s.giveUp(ctx, q, b, "amount_mismatch", paymentID, amount, "amount_mismatch")
			ch = c
			return err
		}
		if b.Vertical == VerticalBus {
			return s.busPaid(ctx, q, b, orderID, paymentID, amount)
		}
		status, startsAt, err := s.targetState(ctx, q, b)
		if err != nil {
			return err
		}
		if status == "cancelled" {
			c, err := s.giveUp(ctx, q, b, "show_cancelled", paymentID, amount, "show_cancelled")
			ch = c
			return err
		}
		switch b.Status {
		case "confirmed":
			return s.refundStray(ctx, q, b.ID, orderID, paymentID, amount, "duplicate_payment")
		case "cancelled":
			return s.refundOnly(ctx, q, b.ID, paymentID, amount, "late_payment")
		}
		// pending_payment: take what the hold reserved. expired or released
		// (late payment): take the same seats/tickets again if still free;
		// a late event or restaurant payment also needs the session/slot not
		// to have started.
		late := b.Status != "pending_payment"
		ok := !(late && b.Vertical != VerticalMovie && (status != "scheduled" || !startsAt.After(s.now())))
		var seatIDs []uuid.UUID
		if ok {
			if seatIDs, ok, err = s.take(ctx, tx, b); err != nil {
				return err
			}
		}
		if !ok {
			s.log.Warn("late payment, seats/tickets gone: refunding", "booking_id", b.ID)
			c, err := s.giveUp(ctx, q, b, "late_payment", paymentID, amount, "late_payment")
			ch = c
			return err
		}
		if err := s.confirm(ctx, q, b); err != nil {
			return err
		}
		ch = append(ch, seatevents.Same(b.TargetID, "booked", seatIDs)...)
		return nil
	})
	if err == nil {
		s.pub.Publish(ctx, ch)
	}
	return err
}

// take turns the booking's seats into 'booked' and its GA reservations into
// sales (or, for a late payment, sells the same tickets again if quota is
// left). Runs in a savepoint so a partial result is rolled back.
func (s *Service) take(ctx context.Context, tx pgx.Tx, b db.Booking) ([]uuid.UUID, bool, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	fail := func(err error) ([]uuid.UUID, bool, error) {
		_ = sp.Rollback(ctx)
		if errors.Is(err, errCounter) {
			return nil, false, nil
		}
		return nil, false, err
	}
	q := s.q.WithTx(sp)
	items, err := q.ListBookingItems(ctx, b.ID)
	if err != nil {
		return fail(err)
	}
	seats := 0
	for _, it := range items {
		if it.SeatID != nil {
			seats++
		}
	}
	var got []uuid.UUID
	if seats > 0 {
		if got, err = q.ReacquireSeats(ctx, db.ReacquireSeatsParams{BookingID: &b.ID, ResourceID: b.TargetID}); err != nil {
			return fail(err)
		}
		if len(got) != seats {
			return fail(errCounter)
		}
	}
	sell := func(ctx context.Context, id uuid.UUID, n int32) (int64, error) {
		if b.Status == "pending_payment" {
			return q.ConfirmGAReserved(ctx, db.ConfirmGAReservedParams{ID: id, N: n})
		}
		return q.SellGALate(ctx, db.SellGALateParams{ID: id, N: n})
	}
	if err := gaAdjust(ctx, q, []uuid.UUID{b.ID}, nil, sell); err != nil {
		return fail(err)
	}
	book := func(ctx context.Context, id uuid.UUID, n int32) (int64, error) {
		if b.Status == "pending_payment" {
			return q.ConfirmCoversReserved(ctx, db.ConfirmCoversReservedParams{ID: id, N: n})
		}
		return q.BookCoversLate(ctx, db.BookCoversLateParams{ID: id, N: n})
	}
	if err := coverAdjust(ctx, q, []uuid.UUID{b.ID}, nil, book); err != nil {
		return fail(err)
	}
	return got, true, sp.Commit(ctx)
}

// confirm fixes the partner settlement lines and, with Route on, queues the
// on-hold transfer.
func (s *Service) confirm(ctx context.Context, q *db.Queries, b db.Booking) error {
	if b.PartnerID == nil {
		return fmt.Errorf("booking %s has no partner", b.ID)
	}
	terms, err := q.GetPartnerTerms(ctx, *b.PartnerID)
	if err != nil {
		return err
	}
	lines := pricing.Settle(b.TicketAmountPaise, b.TicketAmountPaise-b.TicketGstPaise, pricing.PartnerTerms{
		CommissionBps: int(terms.CommissionBps), TCSBps: int(terms.TcsBps), TDSBps: int(terms.TdsBps),
		TDSBase: s.cfg.tdsBase(),
	})
	if _, err := q.ConfirmBooking(ctx, db.ConfirmBookingParams{
		ID: b.ID, CommissionPaise: lines.Commission, CommissionGstPaise: lines.CommissionGST,
		TcsPaise: lines.TCS, TdsPaise: lines.TDS, PartnerNetPaise: lines.Net,
	}); err != nil {
		return err
	}
	if err := notifyConfirmed(ctx, q, b.ID); err != nil {
		return err
	}
	if s.cfg.RouteEnabled && terms.RazorpayAccountID != nil && *terms.RazorpayAccountID != "" && lines.Net > 0 {
		n, err := q.InsertRouteTransfer(ctx, db.InsertRouteTransferParams{
			BookingID: b.ID, PartnerID: *b.PartnerID, ShowID: b.ShowID, EventSessionID: b.EventSessionID, RestaurantSlotID: b.RestaurantSlotID,
			LinkedAccountID: *terms.RazorpayAccountID, AmountPaise: lines.Net,
		})
		if err != nil {
			return err
		}
		if n > 0 {
			return enqueue(ctx, q, JobRouteTransfer, map[string]any{"booking_id": b.ID}, "route_transfer:"+b.ID.String(), time.Now())
		}
	}
	return nil
}

// unwind gives a booking's inventory back before it is cancelled: seats go
// back on sale; GA reservations (pending) or sales (confirmed) are returned.
func (s *Service) unwind(ctx context.Context, q *db.Queries, b db.Booking) ([]seatevents.Change, error) {
	rows, err := q.FreeBookingSeats(ctx, &b.ID)
	if err != nil {
		return nil, err
	}
	switch b.Status {
	case "pending_payment":
		if err = gaAdjust(ctx, q, []uuid.UUID{b.ID}, q.ReleaseGAReserved, nil); err == nil {
			err = coverAdjust(ctx, q, []uuid.UUID{b.ID}, releaseCovers(q), nil)
		}
	case "confirmed":
		err = gaAdjust(ctx, q, []uuid.UUID{b.ID}, func(ctx context.Context, p db.ReleaseGAReservedParams) error {
			return q.ReturnGASold(ctx, db.ReturnGASoldParams(p))
		}, nil)
		if err == nil {
			err = coverAdjust(ctx, q, []uuid.UUID{b.ID}, returnCovers(q), nil)
		}
	}
	return freed(rows), err
}

// giveUp cancels a booking we can't honour and refunds the payment in full.
func (s *Service) giveUp(ctx context.Context, q *db.Queries, b db.Booking, cancelReason, paymentID string, amount int64, refundReason string) ([]seatevents.Change, error) {
	ch, err := s.unwind(ctx, q, b)
	if err != nil {
		return nil, err
	}
	if _, err := q.CancelBooking(ctx, db.CancelBookingParams{ID: b.ID, Reason: &cancelReason}); err != nil {
		return nil, err
	}
	if b.TravelOrderID != nil {
		// The supplier block lapses on its own; the order records why.
		if _, err := q.MarkTravelOrderFailed(ctx, db.MarkTravelOrderFailedParams{ID: *b.TravelOrderID, LastError: &cancelReason}); err != nil {
			return nil, err
		}
	}
	if err := notifyCancelled(ctx, q, b.ID, cancelReason, amount); err != nil {
		return nil, err
	}
	return ch, s.refundOnly(ctx, q, b.ID, paymentID, amount, refundReason)
}

// giveUpAll cancels a paid travel booking and refunds everything that hasn't
// gone back yet, over all its payments (a flight can have two).
func (s *Service) giveUpAll(ctx context.Context, q *db.Queries, b db.Booking, cancelReason, refundReason string) error {
	if _, err := q.CancelBooking(ctx, db.CancelBookingParams{ID: b.ID, Reason: &cancelReason}); err != nil {
		return err
	}
	if _, err := q.MarkTravelOrderFailed(ctx, db.MarkTravelOrderFailedParams{ID: *b.TravelOrderID, LastError: &cancelReason}); err != nil {
		return err
	}
	n, err := s.refundUpTo(ctx, q, b.ID, math.MaxInt64, refundReason)
	if err != nil {
		return err
	}
	return notifyCancelled(ctx, q, b.ID, cancelReason, n)
}

// refundUpTo refunds amount, or whatever is left if that's less, spread over
// the booking's payments, and returns how much it was.
func (s *Service) refundUpTo(ctx context.Context, q *db.Queries, bookingID uuid.UUID, amount int64, reason string) (int64, error) {
	pays, err := q.ListRefundablePayments(ctx, bookingID)
	if err != nil {
		return 0, err
	}
	var done int64
	for _, p := range pays {
		n := min(p.LeftPaise, amount-done)
		if n <= 0 {
			continue
		}
		if err := s.refundOnly(ctx, q, bookingID, p.ProviderPaymentID, n, reason); err != nil {
			return done, err
		}
		done += n
	}
	return done, nil
}

func (s *Service) refundStray(ctx context.Context, q *db.Queries, bookingID uuid.UUID, orderID, paymentID string, amount int64, reason string) error {
	if _, err := q.InsertStrayPayment(ctx, db.InsertStrayPaymentParams{
		ProviderPaymentID: paymentID, ProviderOrderID: orderID, BookingID: &bookingID, AmountPaise: amount, Reason: reason,
	}); err != nil {
		return err
	}
	return s.refundOnly(ctx, q, bookingID, paymentID, amount, reason)
}

// refundOnly records a refund and queues the job that calls Razorpay.
func (s *Service) refundOnly(ctx context.Context, q *db.Queries, bookingID uuid.UUID, paymentID string, amount int64, reason string) error {
	if amount <= 0 {
		return nil
	}
	id, err := q.InsertRefund(ctx, db.InsertRefundParams{BookingID: bookingID, ProviderPaymentID: paymentID, AmountPaise: amount, Reason: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // this payment already has a refund for this reason
	}
	if err != nil {
		return err
	}
	return enqueue(ctx, q, JobRefund, map[string]any{"refund_id": id}, "refund:"+id.String(), time.Now())
}

// ApplyFailedPayment records a failed attempt. The hold (seats and GA
// reservations) stays: Razorpay lets the customer retry on the same order, so
// it is released only when the payment window is closed (POST .../release)
// or the hold expires.
func (s *Service) ApplyFailedPayment(ctx context.Context, orderID string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		pay, err := q.GetPaymentByOrderForUpdate(ctx, orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnknownOrder
		}
		if err != nil {
			return err
		}
		return q.MarkPaymentFailed(ctx, pay.ID)
	})
}

// ---------- cancellation ----------

// RefundQuote is what the customer would get back if they cancelled now.
type RefundQuote struct {
	Cancellable bool   `json:"cancellable"`
	RefundPaise int64  `json:"refund_paise"`
	Reason      string `json:"reason,omitempty"` // why not cancellable
	Deadline    string `json:"deadline,omitempty"`
	// Flights only.
	Breakdown  *flight.Refund `json:"breakdown,omitempty"`   // how the refund is made up
	FreeCancel bool           `json:"free_cancel,omitempty"` // the schedule changed: everything back, fee included
}

// CancelPolicy (movies): confirmed, not checked in, and at least CancelCutoff
// before the show. Ticket amount is refunded; the convenience fee is not.
func (s *Service) CancelPolicy(b db.Booking, startsAt time.Time) RefundQuote {
	deadline := startsAt.Add(-s.cfg.CancelCutoff)
	rq := RefundQuote{RefundPaise: b.TicketAmountPaise, Deadline: deadline.Format(time.RFC3339)}
	switch {
	case b.Status != "confirmed":
		rq.Reason = "Only confirmed bookings can be cancelled"
	case b.CheckedInAt != nil:
		rq.Reason = "Tickets already scanned at the venue"
	case !s.now().Before(deadline):
		rq.Reason = fmt.Sprintf("Cancellation closes %s before the show", humanDuration(s.cfg.CancelCutoff))
	default:
		rq.Cancellable = true
	}
	return rq
}

// cancelQuote picks the movie rule or the session's own policy.
func (s *Service) cancelQuote(ctx context.Context, q *db.Queries, b db.Booking, startsAt time.Time) (RefundQuote, error) {
	switch b.Vertical {
	case VerticalRestaurant:
		return s.restaurantQuote(ctx, q, b, startsAt)
	case VerticalBus:
		return s.busQuote(ctx, q, b)
	case VerticalFlight:
		return s.flightQuote(ctx, q, b)
	case VerticalMovie:
		return s.CancelPolicy(b, startsAt), nil
	}
	raw, err := q.GetSessionPolicy(ctx, b.TargetID)
	if err != nil {
		return RefundQuote{}, err
	}
	var p CancellationPolicy
	_ = json.Unmarshal(raw, &p)
	return p.Quote(b, startsAt, s.now()), nil
}

func (s *Service) CancelByUser(ctx context.Context, userID, bookingID uuid.UUID) (db.Booking, error) {
	if b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID}); err == nil {
		switch b.Vertical {
		case VerticalBus:
			return s.cancelBus(ctx, userID, bookingID)
		case VerticalFlight:
			return s.cancelFlight(ctx, userID, bookingID)
		}
	}
	var (
		out db.Booking
		ch  []seatevents.Change
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && b.UserID != userID) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if b.Status == "cancelled" {
			out = b
			return nil // idempotent
		}
		_, startsAt, err := s.targetState(ctx, q, b)
		if err != nil {
			return err
		}
		rq, err := s.cancelQuote(ctx, q, b, startsAt)
		if err != nil {
			return err
		}
		if !rq.Cancellable {
			return errf(http.StatusConflict, "not_cancellable", rq.Reason)
		}
		var paymentID string
		if b.TotalPaise > 0 { // a FREE reservation has no payment
			pay, err := q.GetCapturedPaymentForBooking(ctx, b.ID)
			if err != nil {
				return err
			}
			paymentID = *pay.ProviderPaymentID
		}
		if ch, err = s.unwind(ctx, q, b); err != nil {
			return err
		}
		reason := "user"
		if out, err = q.CancelBooking(ctx, db.CancelBookingParams{ID: b.ID, Reason: &reason}); err != nil {
			return err
		}
		if err := notifyCancelled(ctx, q, b.ID, reason, rq.RefundPaise); err != nil {
			return err
		}
		if paymentID == "" {
			return nil
		}
		return s.refundOnly(ctx, q, b.ID, paymentID, rq.RefundPaise, "user_cancel")
	})
	if err == nil {
		s.pub.Publish(ctx, ch)
	}
	return out, err
}

// CancelShow marks the show cancelled; a job then cancels and fully refunds
// every booking (including the convenience fee).
func (s *Service) CancelShow(ctx context.Context, partnerID, showID uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.CancelShow(ctx, db.CancelShowParams{ID: showID, PartnerID: partnerID, Reason: &reason}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errf(http.StatusConflict, "show_not_cancellable", "Only upcoming scheduled shows can be cancelled")
			}
			return err
		}
		return enqueue(ctx, q, JobShowCancelled, map[string]any{"show_id": showID}, "show_cancel:"+showID.String(), time.Now())
	})
}

// CancelSession is CancelShow for an event session: every confirmed booking
// is cancelled and refunded in full (fee included), pending holds released.
func (s *Service) CancelSession(ctx context.Context, partnerID, sessionID uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.CancelSession(ctx, db.CancelSessionParams{ID: sessionID, PartnerID: partnerID, Reason: &reason}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				// Another partner's session (or none): 404, without saying which.
				if _, err := q.GetPartnerSession(ctx, db.GetPartnerSessionParams{ID: sessionID, PartnerID: partnerID}); errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return errf(http.StatusConflict, "session_not_cancellable", "Only upcoming scheduled sessions can be cancelled")
			}
			return err
		}
		return enqueue(ctx, q, JobShowCancelled, map[string]any{"session_id": sessionID}, "session_cancel:"+sessionID.String(), time.Now())
	})
}

// ---------- helpers ----------

func enqueue(ctx context.Context, q *db.Queries, kind string, payload any, dedupe string, at time.Time) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return q.EnqueueJob(ctx, db.EnqueueJobParams{Kind: kind, Payload: b, DedupeKey: &dedupe, RunAt: at})
}

func freed(rows []db.FreeBookingSeatsRow) []seatevents.Change {
	out := make([]seatevents.Change, len(rows))
	for i, r := range rows {
		out[i] = seatevents.Change{ShowID: r.ResourceID, SeatID: r.SeatID, Status: "available"}
	}
	return out
}

func dedupe(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func humanDuration(d time.Duration) string {
	if d%time.Hour == 0 {
		h := int(d / time.Hour)
		if h == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", h)
	}
	return fmt.Sprintf("%d minutes", int(d/time.Minute))
}

// retryOnCodeClash retries once more if the random booking code collided.
func retryOnCodeClash(fn func() error) error {
	var err error
	for range 3 {
		err = fn()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != "bookings_code_key" {
			return err
		}
	}
	return err
}
