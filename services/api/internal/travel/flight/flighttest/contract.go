// Package flighttest is the supplier contract suite: the behaviour the
// booking service relies on, checked against any flight.Provider. It runs on
// the Mock in every test run and later against a real supplier's sandbox.
package flighttest

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/supplier"
)

type Env struct {
	Provider flight.Provider
	From, To string
	Date     time.Time // several days ahead
	// Mock-only controls; nil for a real sandbox (those cases are skipped).
	SetFaults     func(flight.Faults)
	AirlineCancel func(ctx context.Context, key string) error
	Reschedule    func(ctx context.Context, key string, shift time.Duration, freeCancel bool) error
	TicketCount   func(ctx context.Context, key string) int
}

// Passengers makes a valid party for a search.
func Passengers(r flight.SearchRequest) []flight.Passenger {
	var out []flight.Passenger
	for _, t := range r.Types() {
		p := flight.Passenger{Type: t, Title: "Ms", FirstName: "Asha", LastName: "Rao", Gender: "F"}
		switch t {
		case flight.Child:
			p.Title, p.DOB = "Miss", r.Date.AddDate(-6, 0, 0)
		case flight.Infant:
			p.Title, p.DOB = "Miss", r.Date.AddDate(-1, 0, 0)
		}
		out = append(out, p)
	}
	return out
}

func Run(t *testing.T, e Env) {
	ctx := context.Background()
	p := e.Provider
	party := flight.SearchRequest{From: e.From, To: e.To, Date: e.Date, Adults: 2, Children: 1, Infants: 1, Cabin: flight.Economy}

	pick := func(t *testing.T, holdable bool) *flight.Offer {
		offers, err := p.Search(ctx, party)
		require.NoError(t, err)
		for i := range offers {
			if offers[i].Holdable == holdable && offers[i].Rules.Refundable {
				o, err := p.Reprice(ctx, offers[i].ID)
				require.NoError(t, err)
				return o
			}
		}
		t.Skipf("no refundable offer with holdable=%v on this date", holdable)
		return nil
	}
	hold := func(t *testing.T) (*flight.Offer, *flight.Held) {
		o := pick(t, true)
		h, err := p.Hold(ctx, flight.HoldRequest{OfferID: o.ID, Passengers: Passengers(party), ContactPhone: "+919000000000", ExpectedPaise: o.TotalPaise})
		require.NoError(t, err)
		return o, h
	}
	instant := func(o *flight.Offer) flight.TicketRequest {
		return flight.TicketRequest{Key: "BKS-" + uuid.NewString(), Instant: true, ExpectedPaise: o.TotalPaise, OfferID: o.ID, Passengers: Passengers(party), ContactPhone: "+919000000000"}
	}
	faults := func(t *testing.T, f flight.Faults) {
		if e.SetFaults == nil {
			t.Skip("needs the mock's faults")
		}
		e.SetFaults(f)
		t.Cleanup(func() { e.SetFaults(flight.Faults{}) })
	}

	t.Run("search", func(t *testing.T) {
		offers, err := p.Search(ctx, party)
		require.NoError(t, err)
		require.NotEmpty(t, offers)
		ids := map[string]bool{}
		for _, o := range offers {
			assert.False(t, ids[o.ID], "duplicate offer")
			ids[o.ID] = true
			require.Len(t, o.Fares, 4, "one fare per passenger")
			var sum int64
			for i, f := range o.Fares {
				assert.Equal(t, party.Types()[i], f.PaxType)
				sum += f.Total()
			}
			assert.Equal(t, sum, o.TotalPaise)
			assert.GreaterOrEqual(t, o.SeatsLeft, party.Seated(), "infants don't take a seat")
			assert.Equal(t, party.From, o.Segments[0].From)
			assert.Equal(t, party.To, o.Segments[len(o.Segments)-1].To)
			for i, s := range o.Segments {
				assert.True(t, s.ArrivesAt.After(s.DepartsAt))
				if i > 0 {
					assert.Equal(t, o.Segments[i-1].To, s.From)
					assert.True(t, s.DepartsAt.After(o.Segments[i-1].ArrivesAt))
				}
			}
		}
	})

	t.Run("reprice an unknown offer", func(t *testing.T) {
		_, err := p.Reprice(ctx, "nonsense")
		assert.ErrorIs(t, err, flight.ErrNotFound)
	})

	t.Run("hold, ticket, status, ticket again", func(t *testing.T) {
		o, h := hold(t)
		assert.NotEmpty(t, h.PNR)
		assert.True(t, h.ExpiresAt.After(time.Now()))
		st, err := p.Status(ctx, h.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.StatePending, st.State)
		before, err := p.Balance(ctx)
		require.NoError(t, err)
		req := flight.TicketRequest{Key: h.Key, ExpectedPaise: o.TotalPaise}
		tk, err := p.Ticket(ctx, req)
		require.NoError(t, err)
		assert.Len(t, tk.TicketNumbers, 4)
		again, err := p.Ticket(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, tk.Ref, again.Ref, "idempotent per key")
		after, _ := p.Balance(ctx)
		assert.Equal(t, h.NetPaise, before-after, "one debit")
		st, err = p.Status(ctx, h.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.StateConfirmed, st.State)
		assert.Equal(t, tk.TicketNumbers, st.TicketNumbers)
		assert.False(t, flight.ScheduleChanged(flight.Legs(o.Segments), st.Legs))
	})

	t.Run("instant ticketing", func(t *testing.T) {
		o := pick(t, false)
		req := instant(o)
		st, err := p.Status(ctx, req.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.StateNotFound, st.State)
		tk, err := p.Ticket(ctx, req)
		require.NoError(t, err)
		st, err = p.Status(ctx, req.Key)
		require.NoError(t, err)
		assert.Equal(t, tk.Ref, st.Ref, "Status accepts our own reference")
	})

	t.Run("a different fare books nothing", func(t *testing.T) {
		o := pick(t, false)
		req := instant(o)
		req.ExpectedPaise -= 100
		_, err := p.Ticket(ctx, req)
		var fc *flight.FareChangedError
		require.ErrorAs(t, err, &fc)
		assert.Equal(t, o.TotalPaise, fc.NewPaise)
		st, err := p.Status(ctx, req.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.StateNotFound, st.State)
	})

	t.Run("wrong date of birth is refused", func(t *testing.T) {
		o := pick(t, false)
		req := instant(o)
		req.Passengers[2].DOB = party.Date.AddDate(-30, 0, 0)
		_, err := p.Ticket(ctx, req)
		var rj *flight.RejectedError
		require.ErrorAs(t, err, &rj)
	})

	t.Run("a held fare doesn't move", func(t *testing.T) {
		o, h := hold(t)
		faults(t, flight.Faults{FareBumpPaise: 50000})
		_, err := p.Ticket(ctx, flight.TicketRequest{Key: h.Key, ExpectedPaise: o.TotalPaise})
		require.NoError(t, err)
	})

	t.Run("lost reply: Status has the answer", func(t *testing.T) {
		for _, tc := range []struct{ fault, state string }{{"unknown_after", supplier.StateConfirmed}, {"unknown_before", supplier.StateNotFound}} {
			o := pick(t, false)
			req := instant(o)
			faults(t, flight.Faults{Ticket: tc.fault})
			_, err := p.Ticket(ctx, req)
			require.ErrorIs(t, err, flight.ErrUnknownOutcome)
			e.SetFaults(flight.Faults{})
			st, err := p.Status(ctx, req.Key)
			require.NoError(t, err)
			assert.Equal(t, tc.state, st.State, tc.fault)
			if tc.state == supplier.StateConfirmed {
				_, err = p.Ticket(ctx, req)
				require.NoError(t, err)
				assert.Equal(t, 1, e.TicketCount(ctx, req.Key))
			}
		}
	})

	t.Run("cancel", func(t *testing.T) {
		o, h := hold(t)
		tk, err := p.Ticket(ctx, flight.TicketRequest{Key: h.Key, ExpectedPaise: o.TotalPaise})
		require.NoError(t, err)
		q, err := p.CancelQuote(ctx, tk.Ref)
		require.NoError(t, err)
		require.True(t, q.Cancellable, q.Reason)
		c, err := p.Cancel(ctx, tk.Ref)
		require.NoError(t, err)
		assert.Equal(t, q.ChargePaise, c.ChargePaise)
		again, err := p.Cancel(ctx, tk.Ref)
		require.NoError(t, err)
		assert.Equal(t, c, again, "idempotent")
		st, err := p.Status(ctx, h.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.StateCancelled, st.State)
		assert.Equal(t, supplier.ByCustomer, st.CancelledBy)
	})

	t.Run("airline cancels", func(t *testing.T) {
		if e.AirlineCancel == nil {
			t.Skip("mock only")
		}
		o, h := hold(t)
		_, err := p.Ticket(ctx, flight.TicketRequest{Key: h.Key, ExpectedPaise: o.TotalPaise})
		require.NoError(t, err)
		require.NoError(t, e.AirlineCancel(ctx, h.Key))
		st, err := p.Status(ctx, h.Key)
		require.NoError(t, err)
		assert.Equal(t, supplier.ByOperator, st.CancelledBy)
	})

	t.Run("schedule changes", func(t *testing.T) {
		if e.Reschedule == nil {
			t.Skip("mock only")
		}
		for _, tc := range []struct {
			shift         time.Duration
			airline, free bool
		}{{15 * time.Minute, false, false}, {15 * time.Minute, true, true}, {3 * time.Hour, false, true}} {
			o, h := hold(t)
			tk, err := p.Ticket(ctx, flight.TicketRequest{Key: h.Key, ExpectedPaise: o.TotalPaise})
			require.NoError(t, err)
			require.NoError(t, e.Reschedule(ctx, h.Key, tc.shift, tc.airline))
			st, err := p.Status(ctx, h.Key)
			require.NoError(t, err)
			booked := flight.Legs(o.Segments)
			assert.True(t, flight.ScheduleChanged(booked, st.Legs), "reported however small")
			assert.Equal(t, tc.free, flight.FreeCancelAfterChange(booked, st.Legs, st.FreeCancel))
			q, err := p.CancelQuote(ctx, tk.Ref)
			require.NoError(t, err)
			assert.Equal(t, tc.free, q.ChargePaise == 0, "free only when offered")
		}
	})
}
