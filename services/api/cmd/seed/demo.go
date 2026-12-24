package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/inventory"
)

// Demo catalogue. Every title is invented for this project, and poster_url is
// left empty: the apps draw a placeholder poster (gradient + title). Never put
// real film names or real posters here.
var demoMovies = []db.UpsertMovieBySlugParams{
	{Slug: "monsoon-express", Title: "Monsoon Express", DurationMin: 142, Certificate: "UA13+",
		Languages: []string{"Hindi", "English"}, Genres: []string{"Action", "Thriller"},
		Synopsis: "A night train, a missing ledger and four strangers who each have a reason to stop it before dawn."},
	{Slug: "the-last-chai-stall", Title: "The Last Chai Stall", DurationMin: 118, Certificate: "U",
		Languages: []string{"Hindi"}, Genres: []string{"Comedy", "Drama"},
		Synopsis: "A stubborn tea seller refuses to make way for a glass tower, and the whole street takes sides."},
	{Slug: "orbit-of-ashes", Title: "Orbit of Ashes", DurationMin: 156, Certificate: "UA16+",
		Languages: []string{"English", "Hindi"}, Genres: []string{"Sci-Fi", "Adventure"},
		Synopsis: "The crew of a failing station has one launch window to bring a dead satellite home."},
	{Slug: "saffron-skies", Title: "Saffron Skies", DurationMin: 131, Certificate: "UA7+",
		Languages: []string{"Hindi", "Punjabi"}, Genres: []string{"Romance", "Musical"},
		Synopsis: "Two kite makers from rival families meet every spring, for ten years."},
	{Slug: "neon-rickshaw", Title: "Neon Rickshaw", DurationMin: 124, Certificate: "UA13+",
		Languages: []string{"Hindi"}, Genres: []string{"Crime", "Comedy"},
		Synopsis: "An auto driver accidentally becomes the most wanted getaway artist in the city."},
	{Slug: "brass-lantern-bay", Title: "Brass Lantern Bay", DurationMin: 137, Certificate: "UA",
		Languages: []string{"English"}, Genres: []string{"Mystery"},
		Synopsis: "A lighthouse keeper finds a logbook pointing to a shipwreck nobody reported."},
}

// Release offsets in days from today: the last two are "coming soon".
var releaseOffsets = []int{-12, -5, -2, 0, 9, 21}

var bigScreen = []inventory.RowSpec{
	{Label: "A", Seats: 12, Category: "classic", AislesAfter: []int{3, 9}},
	{Label: "B", Seats: 12, Category: "classic", AislesAfter: []int{3, 9}},
	{Label: "C", Seats: 12, Category: "classic", AislesAfter: []int{3, 9}},
	{Label: "D", Seats: 12, Category: "classic", AislesAfter: []int{3, 9}},
	{Label: "E", Seats: 12, Category: "classic", AislesAfter: []int{3, 9}},
	{Label: "F", Seats: 12, Category: "premium", AislesAfter: []int{3, 9}},
	{Label: "G", Seats: 12, Category: "premium", AislesAfter: []int{3, 9}},
	{Label: "H", Seats: 12, Category: "premium", AislesAfter: []int{3, 9}},
	{Label: "J", Seats: 8, Category: "recliner", AislesAfter: []int{4}, Offset: 2},
}

var smallScreen = []inventory.RowSpec{
	{Label: "A", Seats: 10, Category: "classic", AislesAfter: []int{5}},
	{Label: "B", Seats: 10, Category: "classic", AislesAfter: []int{5}},
	{Label: "C", Seats: 10, Category: "classic", AislesAfter: []int{5}},
	{Label: "D", Seats: 10, Category: "premium", AislesAfter: []int{5}},
	{Label: "E", Seats: 10, Category: "premium", AislesAfter: []int{5}},
}

var ist = time.FixedZone("IST", 5*3600+1800)

// GST-inclusive prices per category, paise.
var demoPrices = map[string]int64{"classic": 23600, "premium": 35400, "recliner": 70800}

type demoVenue struct{ city, name, address string }

var demoVenues = []demoVenue{
	{"delhi", "Demo Cinemas: Connaught Arcade", "Block B, Inner Circle"},
	{"noida", "Demo Cinemas: Sector 18 Galleria", "Third floor, Galleria Mall"},
	{"gurugram", "Demo Cinemas: Cyber Plaza", "Tower 2, Cyber Plaza"},
}

func seedDemo(ctx context.Context, q *db.Queries, partnerID, ownerID uuid.UUID, cityIDs map[string]uuid.UUID) error {
	now := time.Now().In(ist)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, ist)
	var movies []db.Movie
	for i, m := range demoMovies {
		m.ReleaseDate = today.AddDate(0, 0, releaseOffsets[i])
		mv, err := q.UpsertMovieBySlug(ctx, m)
		if err != nil {
			return fmt.Errorf("movie %s: %w", m.Slug, err)
		}
		movies = append(movies, mv)
	}
	fmt.Printf("✓ %d invented demo movies (placeholder posters)\n", len(movies))
	showing := movies[:4]

	shows := 0
	for _, dv := range demoVenues {
		v, err := q.FindVenueByName(ctx, db.FindVenueByNameParams{PartnerID: partnerID, Name: dv.name})
		if errors.Is(err, pgx.ErrNoRows) {
			v, err = q.CreateVenue(ctx, db.CreateVenueParams{PartnerID: partnerID, CityID: cityIDs[dv.city], Name: dv.name, Address: dv.address, VenueType: "cinema"})
		}
		if err != nil {
			return fmt.Errorf("venue %s: %w", dv.name, err)
		}
		for si, spec := range []struct {
			name string
			rows []inventory.RowSpec
		}{{"Audi 1", bigScreen}, {"Audi 2", smallScreen}} {
			sc, err := ensureScreen(ctx, q, partnerID, v.ID, spec.name, spec.rows, inventory.DefaultCategories)
			if err != nil {
				return err
			}
			cats, err := q.ListScreenCategories(ctx, sc.ID)
			if err != nil {
				return err
			}
			// 4 shows a day for the next 3 days, rotating the movies.
			for day := range 3 {
				for slot, hm := range [][2]int{{10, 0}, {13, 45}, {17, 30}, {21, 15}} {
					start := today.AddDate(0, 0, day).Add(time.Duration(hm[0])*time.Hour + time.Duration(hm[1])*time.Minute)
					if start.Before(time.Now().Add(30 * time.Minute)) {
						continue
					}
					m := showing[(day+slot+si)%len(showing)]
					end := start.Add(time.Duration(m.DurationMin)*time.Minute + 20*time.Minute)
					n, err := q.CountOverlappingOnScreen(ctx, db.CountOverlappingOnScreenParams{ScreenID: sc.ID, WindowStart: start, WindowEnd: end})
					if err != nil {
						return err
					}
					if n > 0 {
						continue // already seeded
					}
					s, err := q.CreateShow(ctx, db.CreateShowParams{
						PartnerID: partnerID, ScreenID: sc.ID, MovieID: m.ID, StartsAt: start, EndsAt: end,
						Language: m.Languages[slot%len(m.Languages)], Format: []string{"2D", "2D", "3D", "2D"}[slot], CreatedBy: &ownerID,
					})
					if err != nil {
						return err
					}
					for _, c := range cats {
						if err := q.InsertShowPrice(ctx, db.InsertShowPriceParams{ShowID: s.ID, Category: c, PricePaise: demoPrices[c]}); err != nil {
							return err
						}
					}
					if _, err := q.CreateShowSeats(ctx, db.CreateShowSeatsParams{ShowID: &s.ID, ScreenID: sc.ID}); err != nil {
						return err
					}
					shows++
				}
			}
		}
	}
	fmt.Printf("✓ demo venues in 3 cities, 2 screens each; %d new shows over the next 3 days\n", shows)
	return nil
}

func ensureScreen(ctx context.Context, q *db.Queries, partnerID, venueID uuid.UUID, name string, spec []inventory.RowSpec, cats []inventory.CategorySpec) (db.Screen, error) {
	sc, err := q.FindScreenByName(ctx, db.FindScreenByNameParams{VenueID: venueID, Name: name})
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return sc, err
	}
	seats, err := inventory.BuildLayout(spec, cats)
	if err != nil {
		return sc, err
	}
	sc, err = q.CreateScreen(ctx, db.CreateScreenParams{VenueID: venueID, PartnerID: partnerID, Name: name, SeatCount: int32(len(seats))})
	if err != nil {
		return sc, err
	}
	for _, c := range cats {
		if err := q.UpsertLayoutCategory(ctx, db.UpsertLayoutCategoryParams{ScreenID: sc.ID, ID: c.ID, Name: c.Name, Colour: c.Colour, Sort: int32(c.Sort)}); err != nil {
			return sc, err
		}
	}
	rows := make([]db.InsertSeatsParams, len(seats))
	for i, s := range seats {
		rows[i] = db.InsertSeatsParams{ScreenID: sc.ID, RowLabel: s.RowLabel, SeatNumber: int32(s.SeatNumber),
			RowIndex: int32(s.RowIndex), ColIndex: int32(s.ColIndex), Category: s.Category}
	}
	_, err = q.InsertSeats(ctx, rows)
	return sc, err
}
