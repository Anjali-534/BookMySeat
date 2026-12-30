package flight

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

var dep = time.Date(2027, 1, 20, 9, 0, 0, 0, ist)

func legs(times ...time.Time) []LegTime {
	var out []LegTime
	for i := 0; i < len(times); i += 2 {
		out = append(out, LegTime{DepartsAt: times[i], ArrivesAt: times[i+1]})
	}
	return out
}

func TestScheduleChangeRules(t *testing.T) {
	arr := dep.Add(2 * time.Hour)
	booked := legs(dep, arr)
	move := func(d time.Duration) []LegTime { return legs(dep.Add(d), arr.Add(d)) }
	for _, tc := range []struct {
		name          string
		now           []LegTime
		airline       bool
		changed, free bool
	}{
		{"not reported", nil, true, false, false},
		{"unchanged", move(0), true, false, false},
		{"one minute later: told, no free cancel", move(time.Minute), false, true, false},
		{"just under 2 h", move(2*time.Hour - time.Minute), false, true, false},
		{"2 h later", move(2 * time.Hour), false, true, true},
		{"2 h earlier", move(-2 * time.Hour), false, true, true},
		{"only the arrival moved 2 h", legs(dep, arr.Add(2*time.Hour)), false, true, true},
		{"small move, airline policy more generous", move(10 * time.Minute), true, true, true},
		{"rerouted via a stop", legs(dep, dep.Add(time.Hour), dep.Add(90*time.Minute), arr), false, true, true},
	} {
		assert.Equal(t, tc.changed, ScheduleChanged(booked, tc.now), tc.name)
		assert.Equal(t, tc.free, FreeCancelAfterChange(booked, tc.now, tc.airline), tc.name)
	}
	// The same instant in another zone is not a change.
	assert.False(t, ScheduleChanged(booked, legs(dep.UTC(), arr.UTC())))
}

func TestCancellationChargeAndRefund(t *testing.T) {
	fares := []Fare{
		{PaxType: Adult, BasePaise: 300000, FuelPaise: 50000, AirportPaise: 40000, OtherPaise: 5000, GSTPaise: 17500},
		{PaxType: Infant, BasePaise: 150000, GSTPaise: 7500},
	}
	r := Rules{Refundable: true, Tiers: []ChargeTier{{96, 300000}, {2, 400000}}}
	c, ok := r.Charge(fares, dep, dep.Add(-100*time.Hour))
	assert.True(t, ok)
	assert.EqualValues(t, 300000+150000, c, "never above a passenger's basic fare + fuel")
	c, _ = r.Charge(fares, dep, dep.Add(-3*time.Hour))
	assert.EqualValues(t, 350000+150000, c)
	_, ok = r.Charge(fares, dep, dep.Add(-time.Hour))
	assert.False(t, ok)
	c, _ = Rules{Tiers: []ChargeTier{{HoursBefore: 2}}}.Charge(fares, dep, dep.Add(-100*time.Hour))
	assert.EqualValues(t, ChargeCap(fares), c, "non-refundable: all of basic fare + fuel")

	// A supplier charge above the cap is cut, and airport fees always go back.
	x := RefundFor(fares, 99999999, nil)
	assert.EqualValues(t, 500000, x.ChargePaise)
	assert.EqualValues(t, 45000, x.TotalPaise)
	assert.EqualValues(t, 25000, x.GSTKeptPaise)
	var total int64
	for _, f := range fares {
		total += f.Total()
	}
	assert.Equal(t, total, RefundFor(fares, 0, nil).TotalPaise, "no charge: everything")
	half := RefundFor(fares, 250000, nil)
	assert.EqualValues(t, 12500, half.GSTPaise, "GST in proportion when the supplier is silent")
	all := int64(25000)
	assert.EqualValues(t, 25000, RefundFor(fares, 250000, &all).GSTPaise, "the supplier's own figure wins")
}

func TestPassengerTypesOnTravelDate(t *testing.T) {
	d := func(y, m, day int) time.Time { return time.Date(y, time.Month(m), day, 0, 0, 0, 0, ist) }
	assert.Equal(t, Infant, PaxTypeOn(d(2025, 1, 21), dep))
	assert.Equal(t, Child, PaxTypeOn(d(2025, 1, 20), dep), "second birthday on the travel date")
	assert.Equal(t, Child, PaxTypeOn(d(2015, 1, 21), dep))
	assert.Equal(t, Adult, PaxTypeOn(d(2015, 1, 20), dep))
}

// Working days are Monday to Friday; public holidays are not excluded.
func TestRefundWorkingDays(t *testing.T) {
	fri := time.Date(2027, 1, 22, 18, 0, 0, 0, ist)
	assert.Equal(t, "2027-01-25", AddWorkingDays(fri, 1).Format(time.DateOnly))
	assert.Equal(t, "2027-02-05", AddWorkingDays(fri, RefundAlertDay).Format(time.DateOnly), "26 January (Republic Day) still counts")
	assert.Equal(t, "2027-02-11", AddWorkingDays(fri, RefundDays).Format(time.DateOnly))
	assert.Equal(t, "2027-01-25", AddWorkingDays(fri.AddDate(0, 0, 1), 1).Format(time.DateOnly), "from a Saturday")
}
