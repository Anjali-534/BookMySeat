package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/restaurants"
)

// Two invented demo restaurants in Noida under the demo partner: one takes
// FREE reservations, one a deposit. Names, addresses and text are made up
// for this project; photos are left empty (the apps draw a placeholder).
type demoRule struct {
	weekdays             []int // 0 = Sunday
	start, end, interval int   // minutes after midnight IST
	covers               int
	offer                string
}

type demoRestaurant struct {
	venue, address string
	lat, lng       float64
	slug, name     string
	description    string
	cuisines       []string
	costForTwo     int64
	vegOnly        bool
	amenities      []string
	hours          restaurants.Hours
	mode           string
	depositPaise   int64
	policy         string
	rules          []demoRule
}

var everyDay = []int{0, 1, 2, 3, 4, 5, 6}

func daily(periods ...restaurants.Period) restaurants.Hours {
	h := restaurants.Hours{}
	for _, d := range []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} {
		h[d] = periods
	}
	return h
}

var demoRestaurants = []demoRestaurant{
	{
		venue: "Banyan Courtyard Kitchen: Sector 18", address: "Ground floor, Courtyard Block, Sector 18", lat: 28.5700, lng: 77.3219,
		slug: "banyan-courtyard-kitchen", name: "Banyan Courtyard Kitchen",
		description: "Slow-cooked North Indian and Mughlai plates served around an open courtyard. Invented demo restaurant.",
		cuisines:    []string{"mughlai", "north-indian"}, costForTwo: 140000,
		amenities: []string{"Outdoor seating", "Family friendly", "Wheelchair accessible"},
		hours:     daily(restaurants.Period{Open: 12 * 60, Close: 15*60 + 30}, restaurants.Period{Open: 19 * 60, Close: 23*60 + 30}),
		mode:      "free", policy: `{"tiers": []}`,
		rules: []demoRule{
			{weekdays: everyDay, start: 12 * 60, end: 15 * 60, interval: 30, covers: 12},
			{weekdays: []int{1, 2, 3, 4}, start: 19 * 60, end: 23 * 60, interval: 30, covers: 16, offer: "15% off the food bill"},
			{weekdays: []int{0, 5, 6}, start: 19 * 60, end: 23 * 60, interval: 30, covers: 16},
		},
	},
	{
		venue: "Tidewater Grill: Sector 62", address: "Level 2, Riverside Square, Sector 62", lat: 28.6270, lng: 77.3720,
		slug: "tidewater-grill", name: "Tidewater Grill",
		description: "Continental grills and wood-fired Italian, with a deposit that comes off your bill. Invented demo restaurant.",
		cuisines:    []string{"continental", "italian"}, costForTwo: 250000,
		amenities: []string{"Full bar", "Live music on Fridays", "Valet parking"},
		hours:     daily(restaurants.Period{Open: 18 * 60, Close: 1440}),
		mode:      "deposit", depositPaise: 30000,
		policy: `{"tiers": [{"hours_before": 24, "refund_bps": 10000}, {"hours_before": 4, "refund_bps": 5000}]}`,
		rules: []demoRule{
			{weekdays: []int{0, 1, 2, 3, 4}, start: 18*60 + 30, end: 23 * 60, interval: 30, covers: 10},
			{weekdays: []int{5, 6}, start: 18*60 + 30, end: 23 * 60, interval: 30, covers: 10, offer: "Complimentary dessert platter"},
		},
	},
}

// seedRestaurants creates the venues, restaurants and slot rules (once) and
// publishes them. Slots are materialised after the seed transaction commits.
func seedRestaurants(ctx context.Context, q *db.Queries, partnerID, ownerID uuid.UUID, cityIDs map[string]uuid.UUID) error {
	created := 0
	for _, dr := range demoRestaurants {
		v, err := q.FindVenueByName(ctx, db.FindVenueByNameParams{PartnerID: partnerID, Name: dr.venue})
		if errors.Is(err, pgx.ErrNoRows) {
			lat, lng := dr.lat, dr.lng
			v, err = q.CreateVenue(ctx, db.CreateVenueParams{PartnerID: partnerID, CityID: cityIDs["noida"], Name: dr.venue,
				Address: dr.address, VenueType: "restaurant", Lat: &lat, Lng: &lng})
		}
		if err != nil {
			return fmt.Errorf("restaurant venue %s: %w", dr.venue, err)
		}
		if _, err := q.FindRestaurantByVenue(ctx, v.ID); err == nil {
			continue // already seeded
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rules := []restaurants.Rule{}
		for _, r := range dr.rules {
			for _, wd := range r.weekdays {
				rl := restaurants.Rule{Weekday: wd, StartMin: r.start, EndMin: r.end, IntervalMin: r.interval, CoversPerSlot: r.covers}
				if r.offer != "" {
					rl.OfferText = ptr(r.offer)
				}
				rules = append(rules, rl)
			}
		}
		if err := restaurants.ValidateRules(dr.hours, rules); err != nil {
			return fmt.Errorf("%s: %w", dr.name, err)
		}
		hours, _ := json.Marshal(dr.hours)
		r, err := q.CreateRestaurant(ctx, db.CreateRestaurantParams{
			PartnerID: partnerID, VenueID: v.ID, Slug: dr.slug, Name: dr.name, Description: dr.description,
			Cuisines: dr.cuisines, Photos: []string{}, CostForTwoPaise: dr.costForTwo, VegOnly: dr.vegOnly,
			Amenities: dr.amenities, OpeningHours: hours, ReservationMode: dr.mode, DepositPerCoverPaise: dr.depositPaise,
			DepositGstRateBps:  0, // TODO(CA): GST treatment of restaurant deposits
			CancellationPolicy: []byte(dr.policy), MaxPartySize: 20, BookingLeadMin: 30, DiningDurationMin: 90, CreatedBy: &ownerID,
		})
		if err != nil {
			return fmt.Errorf("restaurant %s: %w", dr.name, err)
		}
		for _, rl := range rules {
			if err := q.InsertSlotRule(ctx, db.InsertSlotRuleParams{RestaurantID: r.ID, Weekday: int16(rl.Weekday), StartMin: int32(rl.StartMin),
				EndMin: int32(rl.EndMin), IntervalMin: int32(rl.IntervalMin), CoversPerSlot: int32(rl.CoversPerSlot), OfferText: rl.OfferText}); err != nil {
				return err
			}
		}
		if _, err := q.ReviewRestaurant(ctx, db.ReviewRestaurantParams{ID: r.ID, Status: "published", ReviewedBy: &ownerID}); err != nil {
			return err
		}
		created++
	}
	fmt.Printf("✓ invented demo restaurants in Noida (1 free, 1 deposit): %d new\n", created)
	return nil
}

// materialiseDemo makes the next 14 days of slots (the worker does this every
// 15 minutes too; running it twice is harmless).
func materialiseDemo(ctx context.Context, pool *pgxpool.Pool) error {
	m := restaurants.NewMaterialiser(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := m.All(ctx); err != nil {
		return err
	}
	fmt.Println("✓ restaurant slots materialised for the next 14 days")
	return nil
}
