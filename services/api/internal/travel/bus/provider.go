// Package bus is the provider-agnostic bus inventory interface. A Provider
// is one B2B supplier (SeatSeller, TBO, ... in Phase 3A.2; Mock now); the
// booking service only ever talks to this interface.
//
// The lifecycle the booking service drives:
//
//	Search → Layout → Block (seats held at the supplier, fare re-quoted)
//	       → [customer pays] → Confirm (ticket issued, wallet debited)
//	       → Status (after an unknown outcome, and for reconciliation)
//	       → CancelQuote / Cancel (customer cancellation)
//
// Errors are typed so the caller can tell "definitely not booked" (refund at
// once) from "don't know" (poll Status, never Confirm twice).
package bus

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Operator legal entity types (drives the bus GST liability, see config.ParseGSTLiability).
const (
	EntityCompany    = "company"
	EntityNonCompany = "non_company"
	EntityUnknown    = "unknown"
)

type City struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Popular bool   `json:"popular"`
}

// Point is a boarding or dropping point.
type Point struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Landmark string    `json:"landmark"`
	Time     time.Time `json:"time"`
}

// PolicyTier: cancelling at least HoursBefore hours before departure costs
// ChargeBps of the fare. Tiers are sorted by HoursBefore, largest first; below
// the smallest tier the ticket can't be cancelled.
type PolicyTier struct {
	HoursBefore int `json:"hours_before"`
	ChargeBps   int `json:"charge_bps"`
}

type Trip struct {
	ID             string       `json:"id"`
	Operator       string       `json:"operator"`
	OperatorEntity string       `json:"-"` // company | non_company | unknown (internal: GST)
	BusType        string       `json:"bus_type"`
	AC             bool         `json:"ac"`
	Sleeper        bool         `json:"sleeper"`
	Origin         string       `json:"origin"`
	Destination    string       `json:"destination"`
	DepartsAt      time.Time    `json:"departs_at"`
	ArrivesAt      time.Time    `json:"arrives_at"`
	FarePaiseFrom  int64        `json:"fare_from_paise"`
	SeatsAvailable int          `json:"seats_available"`
	Rating         float64      `json:"rating"`
	Amenities      []string     `json:"amenities"`
	Boarding       []Point      `json:"boarding_points"`
	Dropping       []Point      `json:"dropping_points"`
	Policy         []PolicyTier `json:"cancellation_policy"`
}

type Seat struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Deck       string `json:"deck"` // lower | upper
	Row        int    `json:"row"`
	Col        int    `json:"col"`
	Kind       string `json:"kind"` // seater | sleeper (a sleeper spans two rows)
	FarePaise  int64  `json:"fare_paise"`
	Available  bool   `json:"available"`
	LadiesOnly bool   `json:"ladies_only"`
}

type Layout struct {
	Trip  Trip   `json:"trip"`
	Decks int    `json:"decks"`
	Rows  int    `json:"rows"`
	Cols  int    `json:"cols"`
	Seats []Seat `json:"seats"`
}

func (l *Layout) Seat(id string) (Seat, bool) {
	for _, s := range l.Seats {
		if s.ID == id {
			return s, true
		}
	}
	return Seat{}, false
}

func (t Trip) Point(points []Point, id string) (Point, bool) {
	for _, p := range points {
		if p.ID == id {
			return p, true
		}
	}
	return Point{}, false
}

type Passenger struct {
	SeatID  string
	Name    string
	Age     int
	Gender  string // M | F
	Primary bool
}

type BlockRequest struct {
	TripID            string
	BoardingID        string
	DroppingID        string
	Passengers        []Passenger
	ContactPhone      string
	ExpectedFarePaise int64 // what the customer was shown; a different supplier fare is ErrFareChanged
}

type BlockedSeat struct {
	SeatID    string `json:"seat_id"`
	Label     string `json:"label"`
	FarePaise int64  `json:"fare_paise"`
}

// Block is a seat hold at the supplier.
type Block struct {
	Key       string
	ExpiresAt time.Time
	FarePaise int64 // total the customer pays for the seats (GST-inclusive)
	NetPaise  int64 // what the supplier wallet is debited on Confirm
	Seats     []BlockedSeat
}

type Ticket struct {
	Ref string // supplier ticket number
	PNR string // operator PNR
}

// Ticket states reported by Status.
const (
	StateConfirmed = "confirmed"
	StatePending   = "pending"   // block alive, not ticketed
	StateFailed    = "failed"    // never ticketed (block expired or refused)
	StateCancelled = "cancelled" // ticketed, then cancelled
	StateNotFound  = "not_found"
)

type Status struct {
	State       string
	Ref, PNR    string
	CancelledBy string // operator | customer (StateCancelled)
}

type CancelQuote struct {
	Cancellable bool
	ChargePaise int64
	RefundPaise int64 // to the customer (fare minus charge)
	Reason      string
}

type Cancelled struct {
	ChargePaise       int64
	RefundPaise       int64 // to the customer
	WalletCreditPaise int64 // back into the supplier wallet
}

type Capabilities struct {
	BlockTTL        time.Duration // how long a Block holds the seats
	MaxSeats        int           // per booking
	IDProofRequired bool          // the primary passenger's ID at booking
	PartialCancel   bool          // (not used in the MVP: whole tickets only)
}

type Provider interface {
	Name() string
	Capabilities() Capabilities
	Cities(ctx context.Context) ([]City, error)
	// Search lists trips from → to (city ids) departing on date (IST day).
	Search(ctx context.Context, from, to string, date time.Time) ([]Trip, error)
	Layout(ctx context.Context, tripID string) (*Layout, error)
	Block(ctx context.Context, r BlockRequest) (*Block, error)
	// Confirm tickets a block. Idempotent per block key at the supplier; the
	// caller still checks Status before retrying after an unknown outcome.
	Confirm(ctx context.Context, blockKey string) (*Ticket, error)
	Status(ctx context.Context, blockKey string) (*Status, error)
	CancelQuote(ctx context.Context, ticketRef string) (*CancelQuote, error)
	Cancel(ctx context.Context, ticketRef string) (*Cancelled, error)
	// Balance is the prepaid wallet balance at the supplier.
	Balance(ctx context.Context) (int64, error)
}

// ---------- errors ----------

// ErrSoldOut: one of the seats was taken.
var ErrSoldOut = errors.New("bus: seats no longer available")

// ErrNotFound: unknown trip, block or ticket.
var ErrNotFound = errors.New("bus: not found")

// ErrUnknownOutcome: the request may or may not have been applied (timeout
// after sending, 5xx). Never repeat a Confirm on it: poll Status.
var ErrUnknownOutcome = errors.New("bus: supplier outcome unknown")

// FareChangedError: the supplier's fare differs from what the customer saw.
type FareChangedError struct{ OldPaise, NewPaise int64 }

func (e *FareChangedError) Error() string {
	return fmt.Sprintf("bus: fare changed from %d to %d paise", e.OldPaise, e.NewPaise)
}

// RejectedError: the supplier definitely refused (nothing was booked).
type RejectedError struct{ Reason string }

func (e *RejectedError) Error() string { return "bus: rejected: " + e.Reason }

// Outcome classifies an error for the call log.
func Outcome(err error) string {
	var fc *FareChangedError
	var rj *RejectedError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &fc):
		return "fare_changed"
	case errors.Is(err, ErrSoldOut):
		return "sold_out"
	case errors.As(err, &rj):
		return "rejected"
	case errors.Is(err, ErrUnknownOutcome):
		return "unknown"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	}
	return "error"
}
