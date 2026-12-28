// Command seed inserts development data (cities, admin, demo partner with
// approved KYC and a verified bank account, invented demo movies, venues,
// screens and 3 days of shows, invented demo events, and two invented demo
// restaurants in Noida with 14 days of slots). Safe to run
// repeatedly.
//
// Requires DATABASE_URL, SEED_ADMIN_PHONE and SEED_PARTNER_PHONE (your own
// test numbers: you log in with them via OTP, and the OTP is printed in the
// API console in dev).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx/mw"
	"github.com/Anjali-534/bookmyseat/services/api/internal/platform/store"
)

func main() {
	_ = godotenv.Load()
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	// Demo data only ever goes into a dev database on this machine.
	if err := config.SeedAllowed(os.Getenv("APP_ENV"), url, os.Getenv("RAILWAY_ENVIRONMENT"), os.Getenv("RAILWAY_PROJECT_ID")); err != nil {
		return err
	}
	adminPhone, err := phoneFromEnv("SEED_ADMIN_PHONE")
	if err != nil {
		return err
	}
	partnerPhone, err := phoneFromEnv("SEED_PARTNER_PHONE")
	if err != nil {
		return err
	}
	if adminPhone == partnerPhone {
		return errors.New("SEED_ADMIN_PHONE and SEED_PARTNER_PHONE must be different numbers")
	}
	pool, err := store.OpenPostgres(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		cityIDs := map[string]uuid.UUID{}
		for i, c := range []db.UpsertCityParams{
			{Slug: "delhi", Name: "Delhi", State: "Delhi"},
			{Slug: "noida", Name: "Noida", State: "Uttar Pradesh"},
			{Slug: "gurugram", Name: "Gurugram", State: "Haryana"},
		} {
			c.SortOrder = int32(i)
			id, err := q.UpsertCity(ctx, c)
			if err != nil {
				return fmt.Errorf("city %s: %w", c.Slug, err)
			}
			cityIDs[c.Slug] = id
		}
		fmt.Println("✓ cities: Delhi, Noida, Gurugram")

		if _, err := q.UpsertAdminByPhone(ctx, db.UpsertAdminByPhoneParams{Phone: adminPhone, Name: ptr("Platform Admin")}); err != nil {
			return fmt.Errorf("admin: %w", err)
		}
		fmt.Println("✓ admin user:", auth.MaskPhone(adminPhone))

		ownerID, err := q.UpsertUserByPhone(ctx, db.UpsertUserByPhoneParams{Phone: partnerPhone, Name: ptr("Demo Partner Owner")})
		if err != nil {
			return fmt.Errorf("partner owner: %w", err)
		}
		const legal = "Demo Cinemas Private Limited"
		pid, err := q.FindPartnerByLegalName(ctx, legal)
		if errors.Is(err, pgx.ErrNoRows) {
			p, err := q.CreatePartner(ctx, db.CreatePartnerParams{
				LegalName: legal, DisplayName: "Demo Cinemas", BusinessType: "cinema",
				ContactEmail: ptr("partner@example.com"), CreatedBy: &ownerID,
			})
			if err != nil {
				return fmt.Errorf("partner: %w", err)
			}
			pid = p.ID
		} else if err != nil {
			return err
		}
		if err := q.SetPartnerStatus(ctx, db.SetPartnerStatusParams{ID: pid, Status: "approved"}); err != nil {
			return err
		}
		if err := q.AddPartnerUser(ctx, db.AddPartnerUserParams{PartnerID: pid, UserID: ownerID, Role: mw.RolePartnerOwner}); err != nil {
			return err
		}
		fmt.Printf("✓ demo partner %q (approved), owner %s\n", "Demo Cinemas", auth.MaskPhone(partnerPhone))
		if err := seedKYC(ctx, q, pid, ownerID); err != nil {
			return fmt.Errorf("kyc: %w", err)
		}
		if err := seedDemo(ctx, q, pid, ownerID, cityIDs); err != nil {
			return err
		}
		if err := seedEvents(ctx, q, pid, ownerID, cityIDs); err != nil {
			return err
		}
		return seedRestaurants(ctx, q, pid, ownerID, cityIDs)
	})
	if err != nil {
		return err
	}
	return materialiseDemo(ctx, pool)
}

func phoneFromEnv(key string) (string, error) {
	v := os.Getenv(key)
	if v == "" {
		return "", fmt.Errorf("%s is not set (use your own test mobile number)", key)
	}
	p, err := auth.NormalizeIndianPhone(v)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	return p, nil
}

func ptr[T any](v T) *T { return &v }
