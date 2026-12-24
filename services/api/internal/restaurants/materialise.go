package restaurants

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
)

// HorizonDays: slots are materialised this many IST days ahead (today included).
const HorizonDays = 14

// JobMaterialise re-materialises one restaurant (payload restaurant_id),
// queued when its rules, overrides, hours or dining time change.
const JobMaterialise = "materialise_slots"

// Materialiser turns slot rules into restaurant_slots rows. It runs in the
// worker (every 15 minutes for every restaurant, and as a job after a
// change) and is safe to run any number of times, also concurrently:
//
//   - one run per restaurant at a time (transaction-scoped advisory lock);
//   - desired slots are upserted; a second run with nothing changed writes
//     nothing (the upsert skips identical rows);
//   - a slot with reservations is never deleted and never shrinks below its
//     reserved + booked covers. If the rules stop making it, it is marked
//     retired (no new reservations; existing ones stay and are listed for
//     the partner). Slots no booking ever pointed at are deleted;
//   - a slot the partner blocked or gave its own offer keeps that.
type Materialiser struct {
	pool *pgxpool.Pool
	q    *db.Queries
	log  *slog.Logger
	now  func() time.Time
}

func NewMaterialiser(pool *pgxpool.Pool, log *slog.Logger) *Materialiser {
	return &Materialiser{pool: pool, q: db.New(pool), log: log, now: time.Now}
}

// Result counts what one run changed.
type Result struct {
	Upserted int64 `json:"upserted"`
	Deleted  int64 `json:"deleted"`
	Retired  int64 `json:"retired"`
}

// All materialises every restaurant (the 15-minute worker task). One
// restaurant's failure doesn't stop the others.
func (m *Materialiser) All(ctx context.Context) error {
	ids, err := m.q.ListRestaurantsToMaterialise(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if _, err := m.One(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("restaurant %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// Job handles JobMaterialise.
func (m *Materialiser) Job(ctx context.Context, payload json.RawMessage) error {
	var p struct {
		RestaurantID uuid.UUID `json:"restaurant_id"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	_, err := m.One(ctx, p.RestaurantID)
	return err
}

// One materialises one restaurant.
func (m *Materialiser) One(ctx context.Context, id uuid.UUID) (Result, error) {
	var res Result
	err := pgx.BeginFunc(ctx, m.pool, func(tx pgx.Tx) error {
		q := m.q.WithTx(tx)
		if err := q.LockMaterialise(ctx, id.String()); err != nil {
			return err
		}
		r, err := q.GetRestaurantForMaterialise(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if r.Status == "suspended" {
			return nil // keep what exists; make nothing new
		}
		now := m.now()
		today := time.Date(now.In(IST).Year(), now.In(IST).Month(), now.In(IST).Day(), 0, 0, 0, 0, IST)
		until := today.AddDate(0, 0, HorizonDays)

		ruleRows, err := q.ListSlotRules(ctx, id)
		if err != nil {
			return err
		}
		rules := make([]Rule, len(ruleRows))
		for i, rr := range ruleRows {
			rules[i] = Rule{Weekday: int(rr.Weekday), StartMin: int(rr.StartMin), EndMin: int(rr.EndMin),
				IntervalMin: int(rr.IntervalMin), CoversPerSlot: int(rr.CoversPerSlot), OfferText: rr.OfferText}
		}
		ovRows, err := q.ListSlotOverrides(ctx, db.ListSlotOverridesParams{RestaurantID: id, FromDate: today})
		if err != nil {
			return err
		}
		overrides := map[string]Override{}
		for _, o := range ovRows {
			ov := Override{Closed: o.Closed}
			if o.CoversPerSlot != nil {
				c := int(*o.CoversPerSlot)
				ov.CoversPerSlot = &c
			}
			overrides[o.Date.Format(time.DateOnly)] = ov
		}

		plan := Plan(ParseHours(r.OpeningHours), rules, overrides, int(r.DiningDurationMin), today, HorizonDays, now)
		p := db.UpsertSlotsParams{RestaurantID: id, PartnerID: r.PartnerID,
			Starts: make([]time.Time, len(plan)), Ends: make([]time.Time, len(plan)),
			Covers: make([]int32, len(plan)), Offers: make([]string, len(plan))}
		for i, s := range plan {
			p.Starts[i], p.Ends[i], p.Covers[i], p.Offers[i] = s.StartsAt, s.EndsAt, int32(s.Covers), s.Offer
		}
		if len(plan) > 0 {
			if res.Upserted, err = q.UpsertSlots(ctx, p); err != nil {
				return err
			}
		}
		if res.Deleted, err = q.DeleteUnusedSlots(ctx, db.DeleteUnusedSlotsParams{RestaurantID: id, Until: until, Keep: p.Starts}); err != nil {
			return err
		}
		res.Retired, err = q.RetireUsedSlots(ctx, db.RetireUsedSlotsParams{RestaurantID: id, Until: until, Keep: p.Starts})
		return err
	})
	if err == nil && (res.Upserted+res.Deleted+res.Retired) > 0 {
		m.log.Info("slots materialised", "restaurant_id", id, "upserted", res.Upserted, "deleted", res.Deleted, "retired", res.Retired)
	}
	return res, err
}
