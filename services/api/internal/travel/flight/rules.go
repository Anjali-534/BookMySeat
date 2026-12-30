package flight

import "time"

// MajorChange: a flight moved by at least this much (either way) lets the
// customer cancel for a full refund. Our own threshold, not a DGCA one; an
// airline policy that is more generous wins (see FreeCancelAfterChange).
// Customers are told about every change, however small.
const MajorChange = 2 * time.Hour

// ChargeCap is the most a cancellation may cost for these fares: basic fare
// plus fuel surcharge (DGCA CAR Section 3, Series M, Part II, Rev. 3).
func ChargeCap(fares []Fare) int64 {
	var n int64
	for _, f := range fares {
		n += f.Chargeable()
	}
	return n
}

// Charge applies the fare rules: the airline's charge for cancelling at now
// for the whole party, never above any passenger's basic fare + fuel
// surcharge. ok=false: too late to cancel online.
func (r Rules) Charge(fares []Fare, departs, now time.Time) (charge int64, ok bool) {
	left := departs.Sub(now)
	for _, t := range r.Tiers {
		if left < time.Duration(t.HoursBefore)*time.Hour {
			continue
		}
		for _, f := range fares {
			c := f.Chargeable()
			if r.Refundable {
				c = min(c, t.ChargePaise)
			}
			charge += c
		}
		return charge, true
	}
	return 0, false
}

// Deadline is the last moment the ticket can be cancelled online.
func (r Rules) Deadline(departs time.Time) time.Time {
	if len(r.Tiers) == 0 {
		return departs
	}
	return departs.Add(-time.Duration(r.Tiers[len(r.Tiers)-1].HoursBefore) * time.Hour)
}

// Refund is what goes back on a cancellation, line by line.
type Refund struct {
	FarePaise      int64 `json:"fare_paise"`       // basic fare + fuel surcharge paid
	ChargePaise    int64 `json:"charge_paise"`     // the airline's charge, capped
	StatutoryPaise int64 `json:"statutory_paise"`  // airport fees and other statutory charges: always in full
	GSTPaise       int64 `json:"gst_refund_paise"` // GST that goes back with the fare
	GSTKeptPaise   int64 `json:"gst_not_refunded_paise"`
	TotalPaise     int64 `json:"refund_paise"`
}

// RefundFor splits a cancellation. charge is capped at basic fare + fuel
// surcharge whatever the supplier says, and statutory charges always go back.
//
// TODO(CA): when the supplier doesn't say how much of the fare's GST comes
// back (gstBack nil), GST goes back in proportion to the fare refunded.
func RefundFor(fares []Fare, charge int64, gstBack *int64) Refund {
	var r Refund
	var gst int64
	for _, f := range fares {
		r.FarePaise += f.Chargeable()
		r.StatutoryPaise += f.Statutory()
		gst += f.GSTPaise
	}
	r.ChargePaise = max(0, min(charge, r.FarePaise))
	back := r.FarePaise - r.ChargePaise
	switch {
	case gstBack != nil:
		r.GSTPaise = max(0, min(*gstBack, gst))
	case r.FarePaise > 0:
		r.GSTPaise = gst * back / r.FarePaise
	default:
		r.GSTPaise = gst
	}
	r.GSTKeptPaise = gst - r.GSTPaise
	r.TotalPaise = back + r.StatutoryPaise + r.GSTPaise
	return r
}

// PaxTypeOn is the passenger type a date of birth gives on the travel date.
func PaxTypeOn(dob, travel time.Time) string {
	age := AgeOn(dob, travel)
	switch {
	case age < 2:
		return Infant
	case age < 12:
		return Child
	}
	return Adult
}

// AgeOn is the age in full years on a date (both as calendar days).
func AgeOn(dob, on time.Time) int {
	y := on.Year() - dob.Year()
	if on.Month() < dob.Month() || (on.Month() == dob.Month() && on.Day() < dob.Day()) {
		y--
	}
	return y
}

// ScheduleChanged: any departure or arrival differs from what the customer
// was last told (or the number of flights did). Nil now: not reported.
func ScheduleChanged(old, now []LegTime) bool {
	if len(now) == 0 {
		return false
	}
	if len(old) != len(now) {
		return true
	}
	for i := range now {
		if !now[i].DepartsAt.Equal(old[i].DepartsAt) || !now[i].ArrivesAt.Equal(old[i].ArrivesAt) {
			return true
		}
	}
	return false
}

// ScheduleShift is the biggest move of any departure or arrival.
func ScheduleShift(old, now []LegTime) time.Duration {
	var d time.Duration
	for i := range min(len(old), len(now)) {
		d = max(d, now[i].DepartsAt.Sub(old[i].DepartsAt).Abs(), now[i].ArrivesAt.Sub(old[i].ArrivesAt).Abs())
	}
	return d
}

// FreeCancelAfterChange decides whether to offer "cancel for a full refund".
// booked is the schedule the customer bought, so several small moves add up.
// It is offered from MajorChange, when the routing changed, or whenever the
// airline itself allows it.
func FreeCancelAfterChange(booked, now []LegTime, airlineAllows bool) bool {
	if !ScheduleChanged(booked, now) {
		return false
	}
	return airlineAllows || len(booked) != len(now) || ScheduleShift(booked, now) >= MajorChange
}

// Legs is the schedule of an itinerary.
func Legs(segs []Segment) []LegTime {
	out := make([]LegTime, len(segs))
	for i, s := range segs {
		out[i] = LegTime{DepartsAt: s.DepartsAt, ArrivesAt: s.ArrivesAt}
	}
	return out
}

// Refund deadline after a cancellation, in working days: the customer must
// have the money by RefundDays; admins are alerted at RefundAlertDay if not.
const (
	RefundDays     = 14
	RefundAlertDay = 10
)

// AddWorkingDays returns the calendar day (in t's zone) that is n working
// days after t. Working days are Monday to Friday and the day of t itself
// isn't counted. Public holidays are not skipped, which only makes the date
// earlier: the safe side for a refund deadline.
func AddWorkingDays(t time.Time, n int) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	for n > 0 {
		d = d.AddDate(0, 0, 1)
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			n--
		}
	}
	return d
}
