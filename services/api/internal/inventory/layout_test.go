package inventory

import "testing"

func TestBuildLayout(t *testing.T) {
	seats, err := BuildLayout([]RowSpec{
		{Label: "A", Seats: 6, Category: "classic", AislesAfter: []int{3}},
		{Label: "B", Seats: 4, Category: "premium", Offset: 1},
	}, DefaultCategories)
	if err != nil {
		t.Fatal(err)
	}
	if len(seats) != 10 {
		t.Fatalf("seats = %d", len(seats))
	}
	// A4 sits after the aisle gap: columns 0,1,2, gap, 4,5,6
	if a4 := seats[3]; a4.RowLabel != "A" || a4.SeatNumber != 4 || a4.ColIndex != 4 {
		t.Fatalf("A4 = %+v", a4)
	}
	if b1 := seats[6]; b1.RowIndex != 1 || b1.ColIndex != 1 || b1.Category != "premium" {
		t.Fatalf("B1 = %+v", b1)
	}
}

func TestBuildLayoutRejects(t *testing.T) {
	cases := map[string][]RowSpec{
		"empty":     {},
		"dup row":   {{Label: "A", Seats: 2, Category: "classic"}, {Label: "A", Seats: 2, Category: "classic"}},
		"bad label": {{Label: "a1", Seats: 2, Category: "classic"}},
	}
	for name, rows := range cases {
		if _, err := BuildLayout(rows, DefaultCategories); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	var big []RowSpec
	for i := range 20 {
		big = append(big, RowSpec{Label: string(rune('A' + i)), Seats: 40, Category: "classic"})
	}
	if _, err := BuildLayout(big, DefaultCategories); err == nil {
		t.Error("800 seats accepted")
	}
}

func TestCustomCategories(t *testing.T) {
	cats := []CategorySpec{{ID: "gold", Name: "Gold Zone", Colour: "#D4AF37"}, {ID: "silver", Name: "Silver", Colour: "#c0c0c0", Sort: 1}}
	seats, err := BuildLayout([]RowSpec{{Label: "A", Seats: 3, Category: "gold"}, {Label: "B", Seats: 3, Category: "silver"}}, cats)
	if err != nil {
		t.Fatal(err)
	}
	if seats[0].Category != "gold" || cats[0].Colour != "#d4af37" {
		t.Fatalf("got %+v / %s", seats[0], cats[0].Colour)
	}
	if _, err := BuildLayout([]RowSpec{{Label: "A", Seats: 3, Category: "classic"}}, cats); err == nil {
		t.Error("row with a category the layout doesn't define was accepted")
	}
	nine := make([]CategorySpec, 9)
	for i := range nine {
		nine[i] = CategorySpec{ID: string(rune('a' + i)), Name: "Zone", Colour: "#000000"}
	}
	bad := map[string][]CategorySpec{
		"none":       {},
		"nine":       nine,
		"dup":        {{ID: "a", Name: "A", Colour: "#000000"}, {ID: "a", Name: "B", Colour: "#000000"}},
		"bad id":     {{ID: "Gold Zone", Name: "A", Colour: "#000000"}},
		"bad colour": {{ID: "a", Name: "A", Colour: "gold"}},
		"blank name": {{ID: "a", Name: "  ", Colour: "#000000"}},
	}
	for name, c := range bad {
		if err := ValidateCategories(c); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
