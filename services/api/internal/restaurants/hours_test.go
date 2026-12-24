package restaurants

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Lunch and dinner on Monday, dinner only on Friday, closed otherwise.
var testHours = Hours{
	"mon": {{Open: 19 * 60, Close: 23*60 + 30}, {Open: 12 * 60, Close: 15*60 + 30}},
	"fri": {{Open: 18 * 60, Close: 1440}},
}

func TestHoursValidate(t *testing.T) {
	cases := []struct {
		name string
		h    Hours
		bad  string
	}{
		{"ok", testHours, ""},
		{"empty is closed every day", Hours{}, ""},
		{"unknown day", Hours{"monday": {{Open: 600, Close: 700}}}, "unknown day"},
		{"close before open", Hours{"mon": {{Open: 700, Close: 600}}}, "open before it closes"},
		{"past midnight", Hours{"mon": {{Open: 1200, Close: 1500}}}, "open before it closes"},
		{"overlap", Hours{"mon": {{Open: 600, Close: 800}, {Open: 700, Close: 900}}}, "overlap"},
		{"too many", Hours{"mon": {{0, 10}, {20, 30}, {40, 50}, {60, 70}}}, "at most 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.h.Validate()
			if tc.bad == "" && err != nil {
				t.Fatalf("unexpected error %v", err)
			}
			if tc.bad != "" && (err == nil || !strings.Contains(err.Error(), tc.bad)) {
				t.Fatalf("want error containing %q, got %v", tc.bad, err)
			}
		})
	}
}

func TestHoursContainsAndDescribe(t *testing.T) {
	if !testHours.Contains(time.Monday, 12*60, 15*60) {
		t.Fatal("lunch rule should fit")
	}
	if testHours.Contains(time.Monday, 15*60, 20*60) {
		t.Fatal("a rule spanning two periods must not fit")
	}
	if testHours.Contains(time.Tuesday, 12*60, 13*60) {
		t.Fatal("Tuesday is closed")
	}
	if got := testHours.Describe(time.Monday); got != "12:00-15:30, 19:00-23:30" {
		t.Fatalf("describe = %q", got)
	}
	if got := testHours.Describe(time.Sunday); got != "closed" {
		t.Fatalf("describe sunday = %q", got)
	}
}

func TestValidateRules(t *testing.T) {
	ok := []Rule{
		{Weekday: 1, StartMin: 12 * 60, EndMin: 15 * 60, IntervalMin: 30, CoversPerSlot: 10},
		{Weekday: 1, StartMin: 19 * 60, EndMin: 23 * 60, IntervalMin: 30, CoversPerSlot: 10},
		{Weekday: 5, StartMin: 18 * 60, EndMin: 1440, IntervalMin: 60, CoversPerSlot: 20},
	}
	if err := ValidateRules(testHours, ok); err != nil {
		t.Fatalf("valid rules refused: %v", err)
	}

	outside := []Rule{{Weekday: 1, StartMin: 18 * 60, EndMin: 23*60 + 30, IntervalMin: 30, CoversPerSlot: 10}}
	err := ValidateRules(testHours, outside)
	var re *RuleError
	if !errors.As(err, &re) {
		t.Fatalf("want RuleError, got %v", err)
	}
	want := "Monday 18:00-23:30 is outside the opening hours for Monday (12:00-15:30, 19:00-23:30)"
	if !strings.Contains(re.Message, want) {
		t.Fatalf("message %q does not contain %q", re.Message, want)
	}

	closed := []Rule{{Weekday: 2, StartMin: 12 * 60, EndMin: 13 * 60, IntervalMin: 30, CoversPerSlot: 10}}
	if err := ValidateRules(testHours, closed); err == nil || !strings.Contains(err.Error(), "(closed)") {
		t.Fatalf("closed-day rule: %v", err)
	}

	overlap := []Rule{
		{Weekday: 1, StartMin: 12 * 60, EndMin: 14 * 60, IntervalMin: 30, CoversPerSlot: 10},
		{Weekday: 1, StartMin: 13 * 60, EndMin: 15 * 60, IntervalMin: 30, CoversPerSlot: 10},
	}
	if err := ValidateRules(testHours, overlap); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Fatalf("overlap: %v", err)
	}

	backwards := []Rule{{Weekday: 1, StartMin: 14 * 60, EndMin: 13 * 60, IntervalMin: 30, CoversPerSlot: 10}}
	if err := ValidateRules(testHours, backwards); err == nil || !strings.Contains(err.Error(), "end must be after") {
		t.Fatalf("backwards: %v", err)
	}
}

func TestPlan(t *testing.T) {
	// Monday 2027-01-04 00:00 IST.
	mon := time.Date(2027, 1, 4, 0, 0, 0, 0, IST)
	offer := "20% off food"
	rules := []Rule{
		{Weekday: 1, StartMin: 12 * 60, EndMin: 13 * 60, IntervalMin: 30, CoversPerSlot: 10, OfferText: &offer},
		{Weekday: 5, StartMin: 22 * 60, EndMin: 1440, IntervalMin: 60, CoversPerSlot: 20},
	}

	t.Run("a week", func(t *testing.T) {
		got := Plan(testHours, rules, nil, 90, mon, 7, mon.Add(-time.Hour))
		if len(got) != 4 { // Mon 12:00, 12:30; Fri 22:00, 23:00
			t.Fatalf("got %d slots: %+v", len(got), got)
		}
		if !got[0].StartsAt.Equal(mon.Add(12*time.Hour)) || got[0].Covers != 10 || got[0].Offer != offer {
			t.Fatalf("first slot %+v", got[0])
		}
		if !got[0].EndsAt.Equal(got[0].StartsAt.Add(90 * time.Minute)) {
			t.Fatalf("dining duration not applied: %+v", got[0])
		}
		if got[3].StartsAt.Weekday() != time.Friday || got[3].Covers != 20 || got[3].Offer != "" {
			t.Fatalf("last slot %+v", got[3])
		}
	})

	t.Run("past slots skipped", func(t *testing.T) {
		got := Plan(testHours, rules, nil, 90, mon, 1, mon.Add(12*time.Hour+10*time.Minute))
		if len(got) != 1 || !got[0].StartsAt.Equal(mon.Add(12*time.Hour+30*time.Minute)) {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("override closes a day", func(t *testing.T) {
		got := Plan(testHours, rules, map[string]Override{"2027-01-04": {Closed: true}}, 90, mon, 7, mon.Add(-time.Hour))
		if len(got) != 2 || got[0].StartsAt.Weekday() != time.Friday {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("override changes capacity but adds nothing", func(t *testing.T) {
		four := 4
		got := Plan(testHours, rules, map[string]Override{"2027-01-05": {CoversPerSlot: &four}, "2027-01-04": {CoversPerSlot: &four}}, 90, mon, 7, mon.Add(-time.Hour))
		if len(got) != 4 {
			t.Fatalf("an override on a closed Tuesday must not create slots: %+v", got)
		}
		if got[0].Covers != 4 || got[1].Covers != 4 || got[2].Covers != 20 {
			t.Fatalf("capacity: %+v", got)
		}
	})

	t.Run("rule outside changed hours makes nothing", func(t *testing.T) {
		lunchGone := Hours{"mon": {{Open: 19 * 60, Close: 23 * 60}}, "fri": testHours["fri"]}
		got := Plan(lunchGone, rules, nil, 90, mon, 7, mon.Add(-time.Hour))
		if len(got) != 2 {
			t.Fatalf("got %+v", got)
		}
	})
}

func TestMoneyNote(t *testing.T) {
	// 2 covers × ₹500 deposit; ₹950 to the restaurant after commission.
	got := MoneyNote("deposit", 100000, 95000)
	if got != "Guest paid ₹1000 deposit; deduct ₹1000 from the bill; you receive ₹950 after commission." {
		t.Fatalf("money note = %q", got)
	}
	if got := MoneyNote("free", 0, 0); got != "Free reservation: no deposit collected." {
		t.Fatalf("free note = %q", got)
	}
}
