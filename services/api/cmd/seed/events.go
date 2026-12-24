package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/inventory"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
)

// seedKYC gives the demo partner approved KYC and a verified bank account,
// so shows and events can be published. The PAN and account number are
// invented, and sealed with the same key the API uses (KYC_ENC_KEY, or in dev
// the key derived from JWT_SECRET).
func seedKYC(ctx context.Context, q *db.Queries, partnerID, ownerID uuid.UUID) error {
	if ok, err := q.KYCVerified(ctx, partnerID); err != nil || ok {
		return err
	}
	key := config.Config{KYCEncKey: os.Getenv("KYC_ENC_KEY"), JWTSecret: os.Getenv("JWT_SECRET")}.KYCKey()
	box, err := kyc.NewBox(key)
	if err != nil {
		return err
	}
	const pan, acct = "AAACD1234K", "000123456789" // invented
	sealed, err := box.Seal(partnerID, kyc.FieldPAN, pan)
	if err != nil {
		return err
	}
	if _, err := q.UpsertKYC(ctx, db.UpsertKYCParams{PartnerID: partnerID, LegalName: ptr("Demo Cinemas Private Limited"),
		PanEnc: sealed, PanLast4: ptr(kyc.Last4(pan)), LegalAddress: ptr("Demo address, Sector 18, Noida")}); err != nil {
		return err
	}
	if _, err := q.ReviewKYC(ctx, db.ReviewKYCParams{PartnerID: partnerID, Status: "verified"}); err != nil {
		return err
	}
	if n, err := q.CountBankAccounts(ctx, partnerID); err != nil || n > 0 {
		return err
	}
	sealedAcct, err := box.Seal(partnerID, kyc.FieldAccount, acct)
	if err != nil {
		return err
	}
	if _, err := q.InsertBankAccount(ctx, db.InsertBankAccountParams{PartnerID: partnerID, HolderName: "Demo Cinemas Private Limited",
		AccountNoEnc: sealedAcct, AccountLast4: kyc.Last4(acct), Ifsc: "DEMO0000001", IsPrimary: true, CreatedBy: &ownerID}); err != nil {
		return err
	}
	if _, err := q.VerifyPartnerBank(ctx, db.VerifyPartnerBankParams{ID: partnerID}); err != nil {
		return err
	}
	fmt.Println("✓ demo partner KYC approved, bank account verified (invented PAN/account)")
	return nil
}

// A seated auditorium with its own seat categories.
var auditoriumCats = []inventory.CategorySpec{
	{ID: "gold", Name: "Gold", Colour: "#d4a017", Sort: 0},
	{ID: "silver", Name: "Silver", Colour: "#64748b", Sort: 1},
	{ID: "balcony", Name: "Balcony", Colour: "#7c3aed", Sort: 2},
}

var auditorium = []inventory.RowSpec{
	{Label: "A", Seats: 10, Category: "gold", AislesAfter: []int{5}},
	{Label: "B", Seats: 10, Category: "gold", AislesAfter: []int{5}},
	{Label: "C", Seats: 12, Category: "silver", AislesAfter: []int{6}},
	{Label: "D", Seats: 12, Category: "silver", AislesAfter: []int{6}},
	{Label: "E", Seats: 12, Category: "silver", AislesAfter: []int{6}},
	{Label: "F", Seats: 14, Category: "balcony", AislesAfter: []int{7}},
	{Label: "G", Seats: 14, Category: "balcony", AislesAfter: []int{7}},
}

type demoTicket struct {
	name     string
	category string // seated only
	price    int64
	quota    int32
}

type demoEvent struct {
	slug, title, category, description, terms, language string
	lineup                                              []map[string]string
	ageLimit, durationMin                               int32
	seated                                              bool
	days                                                []int // days from today
	hour                                                int
	tickets                                             []demoTicket
}

// Every event, artist and venue name here is invented for this project.
var demoEvents = []demoEvent{
	{slug: "demo-laugh-riot-night", title: "Laugh Riot Night", category: "comedy", language: "Hindi, English",
		description: "Five comics, one mic and absolutely no topic off limits. A fast-paced stand-up showcase.",
		lineup:      []map[string]string{{"name": "Kabir Mehta", "role": "Host"}, {"name": "Tara Joshi", "role": "Comic"}, {"name": "Rohan Dsouza", "role": "Comic"}},
		ageLimit:    16, durationMin: 120, days: []int{1, 3}, hour: 20,
		terms:   "Entry 30 minutes before the show. Latecomers may be seated at the back.",
		tickets: []demoTicket{{name: "Early Bird", price: 49900, quota: 60}, {name: "Standard", price: 79900, quota: 140}}},
	{slug: "demo-monsoon-strings-live", title: "Monsoon Strings Live", category: "concert", language: "Instrumental",
		description: "An evening of indie folk and sitar fusion under the stars.",
		lineup:      []map[string]string{{"name": "The Paper Boats", "role": "Band"}, {"name": "Meera Iyer", "role": "Sitar"}},
		durationMin: 180, days: []int{2}, hour: 19,
		terms:   "No outside food or drinks. Re-entry not allowed.",
		tickets: []demoTicket{{name: "General", price: 99900, quota: 400}, {name: "VIP Lounge", price: 299900, quota: 50}}},
	{slug: "demo-the-glass-courtyard", title: "The Glass Courtyard", category: "theatre", language: "English",
		description: "A two-act play about three generations sharing one crumbling house.",
		lineup:      []map[string]string{{"name": "Aanya Kapoor", "role": "Director"}, {"name": "Vikram Sethi", "role": "Lead"}},
		ageLimit:    12, durationMin: 140, seated: true, days: []int{1, 2, 4}, hour: 18,
		tickets: []demoTicket{{name: "Gold", category: "gold", price: 120000}, {name: "Silver", category: "silver", price: 80000},
			{name: "Balcony", category: "balcony", price: 50000}}},
}

func seedEvents(ctx context.Context, q *db.Queries, partnerID, ownerID uuid.UUID, cityIDs map[string]uuid.UUID) error {
	const venueName = "Demo Arena: Sector 38"
	v, err := q.FindVenueByName(ctx, db.FindVenueByNameParams{PartnerID: partnerID, Name: venueName})
	if errors.Is(err, pgx.ErrNoRows) {
		capacity := int32(800)
		lat, lng := 28.5672, 77.3260
		v, err = q.CreateVenue(ctx, db.CreateVenueParams{PartnerID: partnerID, CityID: cityIDs["noida"], Name: venueName,
			Address: "Plot 4, Sector 38", VenueType: "event_venue", Capacity: &capacity, Lat: &lat, Lng: &lng})
	}
	if err != nil {
		return fmt.Errorf("event venue: %w", err)
	}
	hall, err := ensureScreen(ctx, q, partnerID, v.ID, "Main Auditorium", auditorium, auditoriumCats)
	if err != nil {
		return err
	}
	now := time.Now().In(ist)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, ist)
	created := 0
	for _, de := range demoEvents {
		ev, err := q.FindEventBySlug(ctx, de.slug)
		if err == nil && ev.Status == "published" {
			continue // already seeded
		}
		if errors.Is(err, pgx.ErrNoRows) {
			lineup, _ := json.Marshal(de.lineup)
			ev, err = q.CreateEvent(ctx, db.CreateEventParams{PartnerID: partnerID, Slug: de.slug, Title: de.title, Category: de.category,
				Description: de.description, Lineup: lineup, Language: de.language, AgeLimit: de.ageLimit, DurationMin: de.durationMin,
				Terms: de.terms, CreatedBy: &ownerID})
		}
		if err != nil {
			return fmt.Errorf("event %s: %w", de.slug, err)
		}
		cat, err := q.GetEventCategory(ctx, de.category)
		if err != nil {
			return err
		}
		policy := []byte(`{"tiers": [{"hours_before": 48, "refund_bps": 10000}, {"hours_before": 24, "refund_bps": 5000}]}`)
		for _, d := range de.days {
			start := today.AddDate(0, 0, d).Add(time.Duration(de.hour) * time.Hour)
			end := start.Add(time.Duration(de.durationMin) * time.Minute)
			p := db.CreateSessionParams{EventID: ev.ID, PartnerID: partnerID, VenueID: v.ID, StartsAt: start, EndsAt: end,
				SeatingMode: "ga", CancellationPolicy: policy, CreatedBy: &ownerID}
			if de.seated {
				n, err := q.CountOverlappingOnScreen(ctx, db.CountOverlappingOnScreenParams{ScreenID: hall.ID, WindowStart: start, WindowEnd: end})
				if err != nil {
					return err
				}
				if n > 0 {
					continue
				}
				p.SeatingMode, p.ScreenID = "seated", &hall.ID
			}
			ses, err := q.CreateSession(ctx, p)
			if err != nil {
				return err
			}
			if de.seated {
				if _, err := q.CreateSessionSeats(ctx, db.CreateSessionSeatsParams{SessionID: &ses.ID, ScreenID: hall.ID}); err != nil {
					return err
				}
			}
			for i, t := range de.tickets {
				tp := db.CreateTicketTypeParams{SessionID: ses.ID, PartnerID: partnerID, Name: t.name, PricePaise: t.price,
					GstRateBps: cat.DefaultGstRateBps, Quota: t.quota, PerOrderMax: 10, SaleStartsAt: time.Now().Add(-time.Minute),
					SaleEndsAt: start, Sort: int32(i)}
				if de.seated {
					n, err := q.CountSeatsInCategory(ctx, db.CountSeatsInCategoryParams{ScreenID: hall.ID, Category: t.category})
					if err != nil {
						return err
					}
					c := t.category
					tp.Quota, tp.ScreenID, tp.SeatCategory = n, &hall.ID, &c
				}
				if _, err := q.CreateTicketType(ctx, tp); err != nil {
					return err
				}
			}
		}
		if err := q.SetEventStatusForSeed(ctx, db.SetEventStatusForSeedParams{ID: ev.ID, Status: "published"}); err != nil {
			return err
		}
		created++
	}
	fmt.Printf("✓ demo event venue (Noida) with a seated auditorium; %d invented events published\n", created)
	return nil
}
