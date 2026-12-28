// Package bustest is the supplier contract suite: the behaviour the booking
// service relies on, checked against any bus.Provider. It runs on the Mock in
// every test run; with sandbox credentials (Phase 3A.2) the same suite runs
// against SeatSeller / TBO (see TestContractSandbox in package bus).
package bustest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

type Env struct {
	Provider bus.Provider
	From, To string    // city ids of a route that has buses on Date
	Date     time.Time // a day with departures still ahead
	// Mock-only controls; leave nil for a real sandbox (those cases skip).
	SetFaults      func(bus.Faults)
	OperatorCancel func(ctx context.Context, blockKey string) error
	ConfirmCount   func(ctx context.Context, blockKey string) int
}

// Run runs every contract case as a subtest.
func Run(t *testing.T, e Env) {
	ctx := context.Background()
	p := e.Provider

	trip := func(t *testing.T) bus.Trip {
		trips, err := p.Search(ctx, e.From, e.To, e.Date)
		require.NoError(t, err)
		require.NotEmpty(t, trips, "the route needs buses on the contract date")
		return trips[len(trips)-1] // the latest departure: furthest from "too late to cancel"
	}
	block := func(t *testing.T, l *bus.Layout, n int, fareDelta int64) (*bus.Block, error) {
		seats := PickSeats(l, n)
		require.Len(t, seats, n, "not enough free seats on the bus")
		req := bus.BlockRequest{TripID: l.Trip.ID, BoardingID: l.Trip.Boarding[0].ID, DroppingID: l.Trip.Dropping[0].ID, ContactPhone: "+919000000000"}
		for i, s := range seats {
			req.Passengers = append(req.Passengers, bus.Passenger{SeatID: s.ID, Name: "Test Traveller", Age: 30, Gender: "M", Primary: i == 0})
			req.ExpectedFarePaise += s.FarePaise
		}
		req.ExpectedFarePaise += fareDelta
		return p.Block(ctx, req)
	}

	t.Run("cities", func(t *testing.T) {
		cs, err := p.Cities(ctx)
		require.NoError(t, err)
		ids := map[string]bool{}
		for _, c := range cs {
			assert.False(t, ids[c.ID], "duplicate city id %s", c.ID)
			ids[c.ID] = true
			assert.NotEmpty(t, c.Name)
		}
		assert.True(t, ids[e.From] && ids[e.To])
	})

	t.Run("search", func(t *testing.T) {
		trips, err := p.Search(ctx, e.From, e.To, e.Date)
		require.NoError(t, err)
		require.NotEmpty(t, trips)
		for _, tr := range trips {
			assert.NotEmpty(t, tr.ID)
			assert.NotEmpty(t, tr.Operator)
			assert.True(t, tr.DepartsAt.After(time.Now()), "only future departures")
			assert.True(t, tr.ArrivesAt.After(tr.DepartsAt))
			assert.Positive(t, tr.FarePaiseFrom)
			assert.NotEmpty(t, tr.Boarding)
			assert.NotEmpty(t, tr.Dropping)
			assert.Contains(t, []string{bus.EntityCompany, bus.EntityNonCompany, bus.EntityUnknown}, tr.OperatorEntity)
			for i := 1; i < len(tr.Policy); i++ {
				assert.Greater(t, tr.Policy[i-1].HoursBefore, tr.Policy[i].HoursBefore, "policy tiers sorted, largest first")
			}
		}
		_, err = p.Search(ctx, "no-such-city", e.To, e.Date)
		assert.Error(t, err)
	})

	t.Run("layout", func(t *testing.T) {
		tr := trip(t)
		l, err := p.Layout(ctx, tr.ID)
		require.NoError(t, err)
		assert.Equal(t, tr.ID, l.Trip.ID)
		ids := map[string]bool{}
		free := 0
		for _, s := range l.Seats {
			assert.False(t, ids[s.ID], "duplicate seat %s", s.ID)
			ids[s.ID] = true
			assert.Positive(t, s.FarePaise)
			if s.Available {
				free++
			}
		}
		assert.Positive(t, free)
		_, err = p.Layout(ctx, "no-such-trip")
		assert.ErrorIs(t, err, bus.ErrNotFound)
	})

	t.Run("block, confirm, cancel", func(t *testing.T) {
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		b, err := block(t, l, 2, 0)
		require.NoError(t, err)
		assert.NotEmpty(t, b.Key)
		assert.True(t, b.ExpiresAt.After(time.Now()))
		assert.Positive(t, b.FarePaise)
		assert.LessOrEqual(t, b.NetPaise, b.FarePaise)
		assert.Len(t, b.Seats, 2)

		after, err := p.Layout(ctx, l.Trip.ID)
		require.NoError(t, err)
		for _, s := range b.Seats {
			st, _ := after.Seat(s.SeatID)
			assert.False(t, st.Available, "a blocked seat is no longer offered")
		}
		st, err := p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StatePending, st.State)

		tk, err := p.Confirm(ctx, b.Key)
		require.NoError(t, err)
		assert.NotEmpty(t, tk.Ref)
		again, err := p.Confirm(ctx, b.Key)
		require.NoError(t, err, "confirm is idempotent per block")
		assert.Equal(t, tk.Ref, again.Ref)
		st, err = p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StateConfirmed, st.State)
		assert.Equal(t, tk.Ref, st.Ref)

		q, err := p.CancelQuote(ctx, tk.Ref)
		require.NoError(t, err)
		require.True(t, q.Cancellable, q.Reason)
		assert.Equal(t, b.FarePaise, q.ChargePaise+q.RefundPaise)
		c, err := p.Cancel(ctx, tk.Ref)
		require.NoError(t, err)
		assert.Equal(t, q.RefundPaise, c.RefundPaise)
		st, err = p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StateCancelled, st.State)
		_, err = p.Cancel(ctx, tk.Ref)
		var rj *bus.RejectedError
		assert.True(t, err == nil || errors.As(err, &rj), "a second cancel is idempotent or refused, never a second refund: %v", err)
	})

	t.Run("seat contention", func(t *testing.T) {
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		_, err = block(t, l, 1, 0)
		require.NoError(t, err)
		// The same (stale) layout: the first free seat is now blocked.
		_, err = block(t, l, 1, 0)
		assert.ErrorIs(t, err, bus.ErrSoldOut)
	})

	t.Run("fare changed", func(t *testing.T) {
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		_, err = block(t, l, 1, -100)
		var fc *bus.FareChangedError
		require.ErrorAs(t, err, &fc)
		assert.Equal(t, fc.OldPaise+100, fc.NewPaise)
	})

	t.Run("balance", func(t *testing.T) {
		b, err := p.Balance(ctx)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, b, int64(0))
	})

	if e.SetFaults == nil {
		return
	}
	t.Run("faults: refused confirm", func(t *testing.T) {
		defer e.SetFaults(bus.Faults{})
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		b, err := block(t, l, 1, 0)
		require.NoError(t, err)
		e.SetFaults(bus.Faults{Confirm: "reject"})
		_, err = p.Confirm(ctx, b.Key)
		var rj *bus.RejectedError
		require.ErrorAs(t, err, &rj)
		st, err := p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StateFailed, st.State)
	})
	t.Run("faults: lost reply after ticketing", func(t *testing.T) {
		defer e.SetFaults(bus.Faults{})
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		b, err := block(t, l, 1, 0)
		require.NoError(t, err)
		e.SetFaults(bus.Faults{Confirm: "unknown_after"})
		_, err = p.Confirm(ctx, b.Key)
		require.ErrorIs(t, err, bus.ErrUnknownOutcome)
		st, err := p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StateConfirmed, st.State, "status tells the truth")
		if e.ConfirmCount != nil {
			assert.Equal(t, 1, e.ConfirmCount(ctx, b.Key))
		}
	})
	t.Run("faults: lost request", func(t *testing.T) {
		defer e.SetFaults(bus.Faults{})
		l, err := p.Layout(ctx, trip(t).ID)
		require.NoError(t, err)
		b, err := block(t, l, 1, 0)
		require.NoError(t, err)
		e.SetFaults(bus.Faults{Confirm: "unknown_before"})
		_, err = p.Confirm(ctx, b.Key)
		require.ErrorIs(t, err, bus.ErrUnknownOutcome)
		st, err := p.Status(ctx, b.Key)
		require.NoError(t, err)
		assert.Equal(t, bus.StatePending, st.State)
	})
	if e.OperatorCancel != nil {
		t.Run("operator cancellation shows in status", func(t *testing.T) {
			l, err := p.Layout(ctx, trip(t).ID)
			require.NoError(t, err)
			b, err := block(t, l, 1, 0)
			require.NoError(t, err)
			_, err = p.Confirm(ctx, b.Key)
			require.NoError(t, err)
			require.NoError(t, e.OperatorCancel(ctx, b.Key))
			st, err := p.Status(ctx, b.Key)
			require.NoError(t, err)
			assert.Equal(t, bus.StateCancelled, st.State)
			assert.Equal(t, "operator", st.CancelledBy)
		})
	}
}

// PickSeats returns n free seats that anyone may book (not ladies-only).
func PickSeats(l *bus.Layout, n int) []bus.Seat {
	var out []bus.Seat
	for _, s := range l.Seats {
		if s.Available && !s.LadiesOnly && len(out) < n {
			out = append(out, s)
		}
	}
	return out
}
