package inventory

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// RowSpec describes one row of a screen, front (nearest the screen) first.
type RowSpec struct {
	Label       string `json:"label" binding:"required"`
	Seats       int    `json:"seats" binding:"required,min=1,max=40"`
	Category    string `json:"category" binding:"required,max=24"` // a category id of this layout
	AislesAfter []int  `json:"aisles_after"`                       // leave a gap after these seat numbers
	Offset      int    `json:"offset"`                             // empty columns before seat 1 (for centring)
}

type SeatSpec struct {
	RowLabel   string
	SeatNumber int
	RowIndex   int
	ColIndex   int
	Category   string
}

const (
	maxRows  = 30
	maxSeats = 600
)

var rowLabelRe = regexp.MustCompile(`^[A-Z]{1,2}$`)

// CategorySpec is one seat category of a layout (e.g. "Gold Zone").
type CategorySpec struct {
	ID     string `json:"id" binding:"required,max=24"`
	Name   string `json:"name" binding:"required,min=1,max=40"`
	Colour string `json:"colour" binding:"required,len=7"`
	Sort   int    `json:"sort" binding:"min=0,max=100"`
}

// MaxCategories is the per-layout limit (enforced here and by the categories endpoint).
const MaxCategories = 8

// DefaultCategories are the three categories every layout had before
// layouts defined their own; layouts created without categories get them.
var DefaultCategories = []CategorySpec{
	{ID: "classic", Name: "Classic", Colour: "#16a34a", Sort: 0},
	{ID: "premium", Name: "Premium", Colour: "#2563eb", Sort: 1},
	{ID: "recliner", Name: "Recliner", Colour: "#d97706", Sort: 2},
}

var (
	categoryIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)
	colourRe     = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// ValidateCategories checks a layout's category list (and lowercases colours).
func ValidateCategories(cats []CategorySpec) error {
	if len(cats) == 0 || len(cats) > MaxCategories {
		return fmt.Errorf("a layout needs 1-%d seat categories", MaxCategories)
	}
	seen := map[string]bool{}
	for i := range cats {
		c := &cats[i]
		c.Colour = strings.ToLower(c.Colour)
		c.Name = strings.TrimSpace(c.Name)
		switch {
		case !categoryIDRe.MatchString(c.ID):
			return fmt.Errorf("category id %q: use lowercase letters, digits, - or _ (max 24)", c.ID)
		case seen[c.ID]:
			return fmt.Errorf("category %s appears twice", c.ID)
		case c.Name == "" || len(c.Name) > 40:
			return fmt.Errorf("category %s needs a name (max 40 characters)", c.ID)
		case !colourRe.MatchString(c.Colour):
			return fmt.Errorf("category %s: colour must be #rrggbb", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

// BuildLayout turns row specs into positioned seats and validates them.
// Every row's category must be one of cats.
func BuildLayout(rows []RowSpec, cats []CategorySpec) ([]SeatSpec, error) {
	if err := ValidateCategories(cats); err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, c := range cats {
		known[c.ID] = true
	}
	if len(rows) == 0 || len(rows) > maxRows {
		return nil, fmt.Errorf("a screen needs 1-%d rows", maxRows)
	}
	seen := map[string]bool{}
	var out []SeatSpec
	for ri, r := range rows {
		if !rowLabelRe.MatchString(r.Label) {
			return nil, fmt.Errorf("row label %q must be 1-2 capital letters", r.Label)
		}
		if seen[r.Label] {
			return nil, fmt.Errorf("row %s appears twice", r.Label)
		}
		seen[r.Label] = true
		if !known[r.Category] {
			return nil, fmt.Errorf("row %s: category %q isn't one of this layout's categories", r.Label, r.Category)
		}
		if r.Offset < 0 || r.Offset > 20 {
			return nil, fmt.Errorf("row %s: offset must be 0-20", r.Label)
		}
		col := r.Offset
		for n := 1; n <= r.Seats; n++ {
			out = append(out, SeatSpec{RowLabel: r.Label, SeatNumber: n, RowIndex: ri, ColIndex: col, Category: r.Category})
			col++
			if slices.Contains(r.AislesAfter, n) && n < r.Seats {
				col++
			}
		}
	}
	if len(out) > maxSeats {
		return nil, fmt.Errorf("a screen can have at most %d seats", maxSeats)
	}
	return out, nil
}
