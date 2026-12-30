// Package supplier holds what every travel supplier (bus, flight) shares: the
// ticket states and the typed errors that let the booking service tell
// "definitely not booked" (refund at once) from "don't know" (ask Status,
// never book again).
package supplier

import (
	"errors"
	"fmt"
	"time"
)

// Ticket states reported by Status.
const (
	StateConfirmed = "confirmed"
	StatePending   = "pending"   // held at the supplier, not ticketed
	StateFailed    = "failed"    // never ticketed (hold expired or refused)
	StateCancelled = "cancelled" // ticketed, then cancelled
	StateNotFound  = "not_found"
)

// Who cancelled (Status.CancelledBy).
const (
	ByOperator = "operator" // the bus operator or the airline
	ByCustomer = "customer"
)

// Status is what the supplier says about a hold or a ticket.
type Status struct {
	State       string
	Ref, PNR    string
	CancelledBy string // operator | customer (StateCancelled)

	// Flights only.
	TicketNumbers []string  // one per passenger, in booking order
	Legs          []LegTime // the current schedule (nil: not reported)
	NoShow        bool      // the passengers didn't board
	// FreeCancel: the airline lets these passengers cancel without a charge
	// (its own policy after a schedule change, often better than ours).
	FreeCancel bool
	NetPaise   int64 // what the wallet was debited (0: not reported)
}

// LegTime is the current timing of one flight segment.
type LegTime struct {
	DepartsAt time.Time `json:"departs_at"`
	ArrivesAt time.Time `json:"arrives_at"`
}

// ErrSoldOut: the seats (or the fare) are gone.
var ErrSoldOut = errors.New("supplier: seats no longer available")

// ErrNotFound: unknown trip, offer, hold or ticket.
var ErrNotFound = errors.New("supplier: not found")

// ErrUnknownOutcome: the request may or may not have been applied (timeout
// after sending, 5xx). Never repeat a ticketing call on it: ask Status.
var ErrUnknownOutcome = errors.New("supplier: outcome unknown")

// FareChangedError: the supplier's fare differs from the expected one. Nothing
// was booked.
type FareChangedError struct{ OldPaise, NewPaise int64 }

func (e *FareChangedError) Error() string {
	return fmt.Sprintf("supplier: fare changed from %d to %d paise", e.OldPaise, e.NewPaise)
}

// RejectedError: the supplier definitely refused (nothing was booked).
type RejectedError struct{ Reason string }

func (e *RejectedError) Error() string { return "supplier: rejected: " + e.Reason }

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
