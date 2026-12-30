// Package flight is the provider-agnostic flight inventory interface: one-way
// domestic Indian flights. A Provider is one B2B supplier (Mock now, a real
// one later); the booking service only ever talks to this interface, and any
// implementation must pass flighttest.Contract.
//
//	Search → Reprice (fresh fare and rules)
//	  holdable fare:  Hold (seats and fare kept, PNR) → [customer pays] → Ticket(hold)
//	  other fares:    [customer pays] → Ticket(passengers): books and tickets at once
//	→ Status (after an unknown outcome, and for reconciliation: airline
//	  cancellations, schedule changes, no-shows)
//	→ CancelQuote / Cancel
package flight

import (
	"context"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/supplier"
)

type (
	Status           = supplier.Status
	LegTime          = supplier.LegTime
	FareChangedError = supplier.FareChangedError
	RejectedError    = supplier.RejectedError
)

var (
	ErrSoldOut        = supplier.ErrSoldOut
	ErrNotFound       = supplier.ErrNotFound
	ErrUnknownOutcome = supplier.ErrUnknownOutcome
)

// Passenger types.
const (
	Adult  = "adult"  // 12 and over on the travel date
	Child  = "child"  // 2 to 11
	Infant = "infant" // under 2, on an adult's lap
)

// Cabins.
const (
	Economy        = "economy"
	PremiumEconomy = "premium_economy"
	Business       = "business"
)

var Cabins = []string{Economy, PremiumEconomy, Business}

// MaxSeated is the most seated passengers (adults + children) in a booking.
const MaxSeated = 9

type SearchRequest struct {
	From, To                  string    // IATA codes
	Date                      time.Time // IST day
	Adults, Children, Infants int
	Cabin                     string
}

func (r SearchRequest) Seated() int { return r.Adults + r.Children }

// Types lists the passengers in fare order: adults, children, infants.
func (r SearchRequest) Types() []string {
	var out []string
	for range r.Adults {
		out = append(out, Adult)
	}
	for range r.Children {
		out = append(out, Child)
	}
	for range r.Infants {
		out = append(out, Infant)
	}
	return out
}

// Segment is one flight. Times are real instants (shown in IST).
type Segment struct {
	CarrierCode  string    `json:"carrier_code"`
	Carrier      string    `json:"carrier"`
	FlightNo     string    `json:"flight_no"`
	From         string    `json:"from"`
	FromCity     string    `json:"from_city"`
	FromAirport  string    `json:"from_airport"`
	FromTerminal string    `json:"from_terminal"`
	To           string    `json:"to"`
	ToCity       string    `json:"to_city"`
	ToAirport    string    `json:"to_airport"`
	ToTerminal   string    `json:"to_terminal"`
	DepartsAt    time.Time `json:"departs_at"`
	ArrivesAt    time.Time `json:"arrives_at"`
	Aircraft     string    `json:"aircraft"`
}

// Fare is one passenger's fare, broken down the way the supplier reports it.
// Under DGCA's refund rules a cancellation charge can only come out of
// BasePaise + FuelPaise: airport fees and other statutory charges always go
// back to the passenger.
type Fare struct {
	PaxType      string `json:"pax_type"`
	BasePaise    int64  `json:"base_paise"`
	FuelPaise    int64  `json:"fuel_paise"`         // airline fuel surcharge
	AirportPaise int64  `json:"airport_fees_paise"` // UDF / ADF / PSF / ASF
	OtherPaise   int64  `json:"other_taxes_paise"`  // other statutory charges
	GSTPaise     int64  `json:"gst_paise"`          // on base + fuel
}

func (f Fare) Total() int64 {
	return f.BasePaise + f.FuelPaise + f.AirportPaise + f.OtherPaise + f.GSTPaise
}

// Chargeable is the most a cancellation can cost: basic fare + fuel surcharge.
func (f Fare) Chargeable() int64 { return f.BasePaise + f.FuelPaise }

// Statutory is what always goes back: airport fees and other statutory charges.
func (f Fare) Statutory() int64 { return f.AirportPaise + f.OtherPaise }

// ChargeTier: cancelling at least HoursBefore hours before departure costs
// ChargePaise per passenger. Sorted by HoursBefore, largest first; below the
// smallest tier the ticket can't be cancelled online.
type ChargeTier struct {
	HoursBefore int   `json:"hours_before"`
	ChargePaise int64 `json:"charge_paise"`
}

// Rules are the fare's cancellation rules, copied onto the booking. For a
// non-refundable fare the charge is the whole of basic fare + fuel surcharge.
type Rules struct {
	Refundable bool         `json:"refundable"`
	Tiers      []ChargeTier `json:"tiers"`
}

type Baggage struct {
	CabinKg   int `json:"cabin_kg"`
	CheckinKg int `json:"checkin_kg"`
}

// Offer is one bookable fare on one itinerary, priced for the whole party.
type Offer struct {
	ID          string    `json:"id"`
	CarrierCode string    `json:"carrier_code"`
	Carrier     string    `json:"carrier"`
	Cabin       string    `json:"cabin"`
	FareName    string    `json:"fare_name"`
	Segments    []Segment `json:"segments"`
	Fares       []Fare    `json:"fares"` // one per passenger: adults, children, infants
	TotalPaise  int64     `json:"total_paise"`
	GSTRateBps  int       `json:"gst_rate_bps"` // 0: the supplier didn't say
	SeatsLeft   int       `json:"seats_left"`
	// Holdable: the seats and the fare can be kept while the customer pays.
	// Otherwise the ticket is bought right after payment and the fare can
	// still move until then.
	Holdable bool    `json:"holdable"`
	Rules    Rules   `json:"rules"`
	Baggage  Baggage `json:"baggage"`
}

func (o *Offer) DepartsAt() time.Time { return o.Segments[0].DepartsAt }
func (o *Offer) ArrivesAt() time.Time { return o.Segments[len(o.Segments)-1].ArrivesAt }

// Passenger as the airline needs it. DOB is only set for children and infants.
type Passenger struct {
	Type      string
	Title     string // Mr | Mrs | Ms | Mstr | Miss
	FirstName string
	LastName  string
	Gender    string // M | F
	DOB       time.Time
}

type HoldRequest struct {
	OfferID       string
	Passengers    []Passenger
	ContactPhone  string
	ContactEmail  string
	ExpectedPaise int64 // what the customer was shown; anything else is FareChangedError
}

// Held is a reservation at the airline: seats and fare kept until ExpiresAt.
type Held struct {
	Key       string
	PNR       string
	ExpiresAt time.Time
	NetPaise  int64 // what the wallet is debited on ticketing
}

type TicketRequest struct {
	// Key: the hold's key, or (Instant) our own unique reference, which Status
	// accepts too.
	Key     string
	Instant bool
	// ExpectedPaise is the fare to ticket at. A different fare is
	// FareChangedError and nothing is booked.
	ExpectedPaise int64
	// Instant only: what to book.
	OfferID      string
	Passengers   []Passenger
	ContactPhone string
	ContactEmail string
}

type Ticket struct {
	Ref           string // supplier booking reference
	PNR           string // airline PNR
	TicketNumbers []string
	NetPaise      int64
}

// CancelQuote is the airline's charge now. Nil GSTRefundPaise: the supplier
// doesn't say (TODO(CA) in the booking service).
type CancelQuote struct {
	Cancellable    bool
	ChargePaise    int64 // total, all passengers
	GSTRefundPaise *int64
	Reason         string
}

type Cancelled struct {
	ChargePaise       int64
	GSTRefundPaise    *int64
	WalletCreditPaise int64
}

type Capabilities struct {
	Holds bool // some fares can be held
}

type Provider interface {
	Name() string
	Capabilities() Capabilities
	Search(ctx context.Context, r SearchRequest) ([]Offer, error)
	// Reprice returns the offer at today's fare and rules, ErrSoldOut, or
	// ErrNotFound when it's no longer sold.
	Reprice(ctx context.Context, offerID string) (*Offer, error)
	Hold(ctx context.Context, r HoldRequest) (*Held, error)
	// Ticket issues the ticket. Idempotent per key at the supplier; the caller
	// still asks Status before repeating it after an unknown outcome.
	Ticket(ctx context.Context, r TicketRequest) (*Ticket, error)
	Status(ctx context.Context, key string) (*Status, error)
	CancelQuote(ctx context.Context, ref string) (*CancelQuote, error)
	Cancel(ctx context.Context, ref string) (*Cancelled, error)
	// Balance is the prepaid wallet balance at the supplier.
	Balance(ctx context.Context) (int64, error)
}
