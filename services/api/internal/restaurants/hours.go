package restaurants

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// IST is the zone every restaurant time of day is in.
var IST = time.FixedZone("IST", 5*3600+1800)

// Weekday keys of opening_hours, indexed by time.Weekday (0 = Sunday).
var weekdayKeys = [7]string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
var weekdayNames = [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// Period is one opening period, minutes after midnight IST, same day
// (close may be 1440 = midnight).
type Period struct {
	Open  int `json:"open"`
	Close int `json:"close"`
}

// Hours is the weekly opening hours: weekday key → periods. A missing or
// empty day is closed.
type Hours map[string][]Period

// ParseHours reads the stored JSON (an empty object is "closed every day").
func ParseHours(raw []byte) Hours {
	h := Hours{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &h)
	}
	return h
}

// Day returns the periods of a weekday, sorted.
func (h Hours) Day(wd time.Weekday) []Period {
	p := slices.Clone(h[weekdayKeys[wd]])
	sort.Slice(p, func(i, j int) bool { return p[i].Open < p[j].Open })
	return p
}

// Validate checks keys, ranges and overlaps (at most 3 periods a day).
func (h Hours) Validate() error {
	for k, periods := range h {
		if !slices.Contains(weekdayKeys[:], k) {
			return fmt.Errorf("unknown day %q (use sun, mon, tue, wed, thu, fri, sat)", k)
		}
		if len(periods) > 3 {
			return fmt.Errorf("%s: at most 3 opening periods a day", k)
		}
		p := slices.Clone(periods)
		sort.Slice(p, func(i, j int) bool { return p[i].Open < p[j].Open })
		for i, x := range p {
			if x.Open < 0 || x.Close > 1440 || x.Close <= x.Open {
				return fmt.Errorf("%s: each period must open before it closes, within the same day (00:00-24:00)", k)
			}
			if i > 0 && x.Open < p[i-1].Close {
				return fmt.Errorf("%s: opening periods overlap", k)
			}
		}
	}
	return nil
}

// Contains reports whether [start, end) lies inside one opening period of the day.
func (h Hours) Contains(wd time.Weekday, start, end int) bool {
	for _, p := range h.Day(wd) {
		if p.Open <= start && end <= p.Close {
			return true
		}
	}
	return false
}

// Describe is "12:00-15:30, 19:00-23:30" or "closed".
func (h Hours) Describe(wd time.Weekday) string {
	d := h.Day(wd)
	if len(d) == 0 {
		return "closed"
	}
	parts := make([]string, len(d))
	for i, p := range d {
		parts[i] = Clock(p.Open) + "-" + Clock(p.Close)
	}
	return strings.Join(parts, ", ")
}

// Clock formats minutes after midnight as HH:MM (1440 → 24:00).
func Clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// Rule is one weekly slot rule.
type Rule struct {
	Weekday       int     `json:"weekday" binding:"min=0,max=6"` // 0 = Sunday
	StartMin      int     `json:"start_min" binding:"min=0,max=1439"`
	EndMin        int     `json:"end_min" binding:"min=1,max=1440"`
	IntervalMin   int     `json:"interval_min" binding:"required,oneof=15 30 45 60 90 120"`
	CoversPerSlot int     `json:"covers_per_slot" binding:"required,min=1,max=500"`
	OfferText     *string `json:"offer_text" binding:"omitempty,min=1,max=80"`
}

// RuleError explains why a set of rules can't be saved (HTTP 422).
type RuleError struct{ Message string }

func (e *RuleError) Error() string { return e.Message }

// ValidateRules checks every rule sits inside that weekday's opening hours
// and that rules on the same day don't overlap.
func ValidateRules(h Hours, rules []Rule) error {
	if len(rules) > 50 {
		return &RuleError{"At most 50 slot rules"}
	}
	byDay := map[int][]Rule{}
	for _, r := range rules {
		if r.EndMin <= r.StartMin {
			return &RuleError{fmt.Sprintf("%s %s-%s: the end must be after the start", weekdayNames[r.Weekday], Clock(r.StartMin), Clock(r.EndMin))}
		}
		if !h.Contains(time.Weekday(r.Weekday), r.StartMin, r.EndMin) {
			return &RuleError{fmt.Sprintf("%s %s-%s is outside the opening hours for %s (%s). Slot rules must sit inside one opening period.",
				weekdayNames[r.Weekday], Clock(r.StartMin), Clock(r.EndMin), weekdayNames[r.Weekday], h.Describe(time.Weekday(r.Weekday)))}
		}
		byDay[r.Weekday] = append(byDay[r.Weekday], r)
	}
	for wd, rs := range byDay {
		sort.Slice(rs, func(i, j int) bool { return rs[i].StartMin < rs[j].StartMin })
		for i := 1; i < len(rs); i++ {
			if rs[i].StartMin < rs[i-1].EndMin {
				return &RuleError{fmt.Sprintf("%s: slot rules %s-%s and %s-%s overlap", weekdayNames[wd],
					Clock(rs[i-1].StartMin), Clock(rs[i-1].EndMin), Clock(rs[i].StartMin), Clock(rs[i].EndMin))}
			}
		}
	}
	return nil
}

// Override changes one date: closed, or a capacity for every slot.
type Override struct {
	Closed        bool
	CoversPerSlot *int
}

// PlannedSlot is a slot the rules call for.
type PlannedSlot struct {
	StartsAt time.Time
	EndsAt   time.Time
	Covers   int
	Offer    string
}

// Plan lists the slots for the IST dates [from, from+days) that start after
// now. Rules outside the current opening hours make nothing (they are
// refused on save, but the hours may have changed since); an override only
// closes a day or changes capacity, so it never adds a slot.
func Plan(h Hours, rules []Rule, overrides map[string]Override, diningMin int, from time.Time, days int, now time.Time) []PlannedSlot {
	var out []PlannedSlot
	start := time.Date(from.In(IST).Year(), from.In(IST).Month(), from.In(IST).Day(), 0, 0, 0, 0, IST)
	for d := range days {
		day := start.AddDate(0, 0, d)
		ov, hasOv := overrides[day.Format(time.DateOnly)]
		if hasOv && ov.Closed {
			continue
		}
		wd := day.Weekday()
		for _, r := range rules {
			if time.Weekday(r.Weekday) != wd || !h.Contains(wd, r.StartMin, r.EndMin) {
				continue
			}
			covers := r.CoversPerSlot
			if hasOv && ov.CoversPerSlot != nil {
				covers = *ov.CoversPerSlot
			}
			offer := ""
			if r.OfferText != nil {
				offer = *r.OfferText
			}
			for m := r.StartMin; m < r.EndMin; m += r.IntervalMin {
				at := day.Add(time.Duration(m) * time.Minute)
				if !at.After(now) {
					continue
				}
				out = append(out, PlannedSlot{StartsAt: at, EndsAt: at.Add(time.Duration(diningMin) * time.Minute), Covers: covers, Offer: offer})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.Before(out[j].StartsAt) })
	// Rules can't overlap, but keep one slot per start time whatever happens.
	return slices.CompactFunc(out, func(a, b PlannedSlot) bool { return a.StartsAt.Equal(b.StartsAt) })
}
