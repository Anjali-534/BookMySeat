// Package restaurants serves table reservations: the partner tools
// (restaurants, slot rules and overrides, the day's reservations with
// Arrived / Seated / No-show), the admin review queue and cuisines, and the
// public listings. Bookings themselves go through internal/booking.
//
// Going live: a restaurant is reviewed by an admin before it is public, and
// needs the partner's KYC approved (submit and approval both check it).
// Edits to a published restaurant's name, description, cuisines or photos
// are stored as a pending revision; the public API and search keep the
// approved content until an admin approves it. Other settings (hours, cost,
// reservation mode, deposit, refund policy, rules) apply at once.
//
// Every partner query filters by the partner id resolved by mw.RequirePartner.
package restaurants

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

type Handler struct {
	pool     *pgxpool.Pool
	q        *db.Queries
	bookings *booking.Service
	mat      *Materialiser
	log      *slog.Logger
	now      func() time.Time
}

func NewHandler(pool *pgxpool.Pool, bookings *booking.Service, log *slog.Logger) *Handler {
	return &Handler{pool: pool, q: db.New(pool), bookings: bookings, mat: NewMaterialiser(pool, log), log: log, now: time.Now}
}

var (
	errf = booking.Errf
	fail = booking.Fail
)

func uuidParam(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.NotFound(c)
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) audit(c *gin.Context, q *db.Queries, action, id string, data any) error {
	b, _ := json.Marshal(data)
	uid := httpx.UserID(c)
	return q.InsertAudit(c.Request.Context(), db.InsertAuditParams{
		ActorUserID: &uid, Action: action, Entity: "restaurant", EntityID: &id, Data: b,
		RequestID: httpx.Ptr(c.GetString(httpx.CtxRequestID)),
	})
}

func requireApproved(c *gin.Context, q *db.Queries) error {
	t, err := q.GetPartnerTerms(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		return err
	}
	if t.Status != "approved" {
		return errf(http.StatusForbidden, "partner_not_approved", "Your account must be approved before you can do this")
	}
	return nil
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(name string) string {
	s := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		s = "restaurant"
	}
	const alpha = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 5)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alpha))))
		b[i] = alpha[n.Int64()]
	}
	return s + "-" + string(b)
}

// queueMaterialise records a durable job (the worker re-materialises the
// restaurant) in the caller's transaction.
func queueMaterialise(c *gin.Context, q *db.Queries, id uuid.UUID) error {
	payload, _ := json.Marshal(map[string]any{"restaurant_id": id})
	return q.EnqueueJob(c.Request.Context(), db.EnqueueJobParams{Kind: JobMaterialise, Payload: payload, RunAt: time.Now()})
}

// materialiseNow runs the materialiser after a commit so the partner sees
// the new slots at once; the queued job is the safety net.
func (h *Handler) materialiseNow(c *gin.Context, id uuid.UUID) {
	if _, err := h.mat.One(c.Request.Context(), id); err != nil {
		h.log.Error("materialise after change failed (the queued job will retry)", "restaurant_id", id, "err", err)
	}
}

// ---------- content & settings ----------

// Content is the reviewed part of a restaurant. On a published restaurant a
// change to any of it becomes a pending revision (stored as this JSON).
type Content struct {
	Name        string   `json:"name" binding:"required,min=2,max=120"`
	Description string   `json:"description" binding:"max=3000"`
	Cuisines    []string `json:"cuisines" binding:"max=8,dive,min=1,max=40"`
	Photos      []string `json:"photos" binding:"max=8,dive,url,startswith=https://,max=500"`
}

func (ct *Content) normalise() {
	ct.Name = strings.TrimSpace(ct.Name)
	ct.Description = strings.TrimSpace(ct.Description)
	if ct.Cuisines == nil {
		ct.Cuisines = []string{}
	}
	if ct.Photos == nil {
		ct.Photos = []string{}
	}
	slices.Sort(ct.Cuisines)
	ct.Cuisines = slices.Compact(ct.Cuisines)
}

func (ct Content) equal(o Content) bool {
	return ct.Name == o.Name && ct.Description == o.Description && slices.Equal(ct.Cuisines, o.Cuisines) && slices.Equal(ct.Photos, o.Photos)
}

func contentOf(r db.Restaurant) Content {
	ct := Content{Name: r.Name, Description: r.Description, Cuisines: r.Cuisines, Photos: r.Photos}
	ct.normalise()
	return ct
}

// Settings apply at once, even on a published restaurant.
type Settings struct {
	CostForTwoPaise      int64                      `json:"cost_for_two_paise" binding:"required,min=10000,max=10000000"`
	VegOnly              bool                       `json:"veg_only"`
	Amenities            []string                   `json:"amenities" binding:"max=20,dive,min=1,max=40"`
	OpeningHours         Hours                      `json:"opening_hours"`
	ReservationMode      string                     `json:"reservation_mode" binding:"required,oneof=free deposit"`
	DepositPerCoverPaise int64                      `json:"deposit_per_cover_paise" binding:"min=0,max=1000000"`
	DepositGSTRateBps    *int32                     `json:"deposit_gst_rate_bps"` // default 0% (TODO(CA))
	CancellationPolicy   booking.CancellationPolicy `json:"cancellation_policy"`
	MaxPartySize         int32                      `json:"max_party_size" binding:"omitempty,min=1,max=20"`        // default 20
	BookingLeadMin       *int32                     `json:"booking_lead_min" binding:"omitempty,min=0,max=1440"`    // default 30
	DiningDurationMin    int32                      `json:"dining_duration_min" binding:"omitempty,min=15,max=480"` // default 90
}

func (st *Settings) normalise() {
	if st.Amenities == nil {
		st.Amenities = []string{}
	}
	for i := range st.Amenities {
		st.Amenities[i] = strings.TrimSpace(st.Amenities[i])
	}
	if st.OpeningHours == nil {
		st.OpeningHours = Hours{}
	}
	if st.CancellationPolicy.Tiers == nil {
		st.CancellationPolicy.Tiers = []booking.PolicyTier{}
	}
	if st.MaxPartySize == 0 {
		st.MaxPartySize = 20
	}
	if st.BookingLeadMin == nil {
		st.BookingLeadMin = httpx.Ptr(int32(30))
	}
	if st.DiningDurationMin == 0 {
		st.DiningDurationMin = 90
	}
	if st.DepositGSTRateBps == nil {
		st.DepositGSTRateBps = httpx.Ptr(int32(0))
	}
	if st.ReservationMode == "free" {
		st.DepositPerCoverPaise = 0
	}
}

// check validates what the binding tags can't: hours, the deposit, the GST
// rate, the refund policy and cuisines.
func (h *Handler) check(c *gin.Context, q *db.Queries, ct Content, st Settings) error {
	ctx := c.Request.Context()
	if err := st.OpeningHours.Validate(); err != nil {
		return errf(http.StatusBadRequest, "hours_invalid", err.Error())
	}
	if st.ReservationMode == "deposit" && st.DepositPerCoverPaise < 100 {
		return errf(http.StatusBadRequest, "deposit_required", "Set a deposit per person (at least ₹1) or switch to free reservations")
	}
	if err := st.CancellationPolicy.Validate(); err != nil {
		return errf(http.StatusBadRequest, "policy_invalid", err.Error())
	}
	ok, err := q.GSTRateActive(ctx, *st.DepositGSTRateBps)
	if err != nil {
		return err
	}
	if !ok {
		return errf(http.StatusBadRequest, "gst_rate_invalid", "Pick one of the GST rates offered")
	}
	if len(ct.Cuisines) > 0 {
		n, err := q.CountActiveCuisines(ctx, ct.Cuisines)
		if err != nil {
			return err
		}
		if int(n) != len(ct.Cuisines) {
			return errf(http.StatusBadRequest, "cuisine_invalid", "Unknown cuisine")
		}
	}
	return nil
}

type restaurantReq struct {
	VenueID uuid.UUID `json:"venue_id"` // create only: one of the partner's venues of type "restaurant"
	Content
	Settings
}

// RestaurantView is the partner/admin shape (approved content + settings).
type RestaurantView struct {
	ID           uuid.UUID  `json:"id"`
	Slug         string     `json:"slug"`
	VenueID      uuid.UUID  `json:"venue_id"`
	Status       string     `json:"status"`
	ReviewReason *string    `json:"review_reason"`
	SubmittedAt  *time.Time `json:"submitted_at"`
	PublishedAt  *time.Time `json:"published_at"`
	Content
	Settings
}

func restaurantView(r db.Restaurant) RestaurantView {
	var policy booking.CancellationPolicy
	_ = json.Unmarshal(r.CancellationPolicy, &policy)
	if policy.Tiers == nil {
		policy.Tiers = []booking.PolicyTier{}
	}
	amen := r.Amenities
	if amen == nil {
		amen = []string{}
	}
	return RestaurantView{ID: r.ID, Slug: r.Slug, VenueID: r.VenueID, Status: r.Status, ReviewReason: r.ReviewReason,
		SubmittedAt: r.SubmittedAt, PublishedAt: r.PublishedAt, Content: contentOf(r),
		Settings: Settings{CostForTwoPaise: r.CostForTwoPaise, VegOnly: r.VegOnly, Amenities: amen,
			OpeningHours: ParseHours(r.OpeningHours), ReservationMode: r.ReservationMode, DepositPerCoverPaise: r.DepositPerCoverPaise,
			DepositGSTRateBps: &r.DepositGstRateBps, CancellationPolicy: policy, MaxPartySize: r.MaxPartySize,
			BookingLeadMin: &r.BookingLeadMin, DiningDurationMin: r.DiningDurationMin}}
}

type revisionView struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"` // pending | approved | rejected
	Reason     *string    `json:"reason"`
	Content    Content    `json:"content"`
	CreatedAt  time.Time  `json:"created_at"`
	ReviewedAt *time.Time `json:"reviewed_at"`
}

func latestRevision(c *gin.Context, q *db.Queries, id uuid.UUID) (*revisionView, error) {
	r, err := q.GetLatestRestaurantRevision(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := &revisionView{ID: r.ID, Status: r.Status, Reason: r.Reason, CreatedAt: r.CreatedAt, ReviewedAt: r.ReviewedAt}
	_ = json.Unmarshal(r.Content, &v.Content)
	return v, nil
}

func ruleViews(rows []db.ListSlotRulesRow) []Rule {
	out := make([]Rule, len(rows))
	for i, r := range rows {
		out[i] = Rule{Weekday: int(r.Weekday), StartMin: int(r.StartMin), EndMin: int(r.EndMin), IntervalMin: int(r.IntervalMin),
			CoversPerSlot: int(r.CoversPerSlot), OfferText: r.OfferText}
	}
	return out
}

// ---------- restaurants ----------

// GET /api/v1/partner/:partnerId/restaurants
func (h *Handler) List(c *gin.Context) {
	rows, err := h.q.ListPartnerRestaurants(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"restaurants": rows})
}

// POST /api/v1/partner/:partnerId/restaurants  (creates a draft)
func (h *Handler) Create(c *gin.Context) {
	var req restaurantReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.Content.normalise()
	req.Settings.normalise()
	pid, uid := httpx.PartnerID(c), httpx.UserID(c)
	ctx := c.Request.Context()
	var r db.Restaurant
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if err := requireApproved(c, q); err != nil {
			return err
		}
		v, err := q.GetPartnerVenueForRestaurant(ctx, db.GetPartnerVenueForRestaurantParams{ID: req.VenueID, PartnerID: pid})
		if errors.Is(err, pgx.ErrNoRows) {
			return errf(http.StatusBadRequest, "venue_invalid", "Pick one of your venues")
		}
		if err != nil {
			return err
		}
		switch {
		case v.VenueType != "restaurant":
			return errf(http.StatusBadRequest, "venue_invalid", "The venue must be of type \"restaurant\"")
		case v.HasRestaurant:
			return errf(http.StatusConflict, "venue_taken", "This venue already has a restaurant")
		}
		if err := h.check(c, q, req.Content, req.Settings); err != nil {
			return err
		}
		hours, _ := json.Marshal(req.OpeningHours)
		policy, _ := json.Marshal(req.CancellationPolicy)
		r, err = q.CreateRestaurant(ctx, db.CreateRestaurantParams{
			PartnerID: pid, VenueID: req.VenueID, Slug: slugify(req.Name), Name: req.Name, Description: req.Description,
			Cuisines: req.Cuisines, Photos: req.Photos, CostForTwoPaise: req.CostForTwoPaise, VegOnly: req.VegOnly,
			Amenities: req.Amenities, OpeningHours: hours, ReservationMode: req.ReservationMode,
			DepositPerCoverPaise: req.DepositPerCoverPaise, DepositGstRateBps: *req.DepositGSTRateBps, CancellationPolicy: policy,
			MaxPartySize: req.MaxPartySize, BookingLeadMin: *req.BookingLeadMin, DiningDurationMin: req.DiningDurationMin, CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		return h.audit(c, q, "restaurant.create", r.ID.String(), map[string]any{"name": r.Name})
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.Params = append(c.Params, gin.Param{Key: "restaurantId", Value: r.ID.String()})
	h.write(c, http.StatusCreated)
}

// GET /api/v1/partner/:partnerId/restaurants/:restaurantId
// Approved content + settings, the latest revision, slot rules and upcoming overrides.
func (h *Handler) Get(c *gin.Context) { h.write(c, http.StatusOK) }

func (h *Handler) write(c *gin.Context, status int) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.q.GetPartnerRestaurant(ctx, db.GetPartnerRestaurantParams{ID: id, PartnerID: httpx.PartnerID(c)})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rev, err := latestRevision(c, h.q, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rules, err := h.q.ListSlotRules(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	today := time.Date(h.now().In(IST).Year(), h.now().In(IST).Month(), h.now().In(IST).Day(), 0, 0, 0, 0, IST)
	ovs, err := h.q.ListSlotOverrides(ctx, db.ListSlotOverridesParams{RestaurantID: id, FromDate: today})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	overrides := make([]gin.H, len(ovs))
	for i, o := range ovs {
		overrides[i] = gin.H{"date": o.Date.Format(time.DateOnly), "closed": o.Closed, "covers_per_slot": o.CoversPerSlot, "note": o.Note}
	}
	c.JSON(status, gin.H{"restaurant": restaurantView(r), "latest_revision": rev, "slot_rules": ruleViews(rules), "overrides": overrides})
}

// PUT /api/v1/partner/:partnerId/restaurants/:restaurantId
// Not yet live: everything is edited in place. Published: settings apply at
// once; a change to name/description/cuisines/photos is stored as a pending
// revision (202) and the public pages keep the approved version.
func (h *Handler) Update(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	var req restaurantReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.Content.normalise()
	req.Settings.normalise()
	pid, uid := httpx.PartnerID(c), httpx.UserID(c)
	ctx := c.Request.Context()
	pending := false
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetPartnerRestaurantForUpdate(ctx, db.GetPartnerRestaurantForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if r.Status == "suspended" {
			return errf(http.StatusConflict, "restaurant_suspended", "This restaurant is suspended. Contact support.")
		}
		if err := h.check(c, q, req.Content, req.Settings); err != nil {
			return err
		}
		// The rules must still fit the (new) opening hours.
		rules, err := q.ListSlotRules(ctx, id)
		if err != nil {
			return err
		}
		if err := ValidateRules(req.OpeningHours, ruleViews(rules)); err != nil {
			return errf(http.StatusUnprocessableEntity, "rule_outside_hours", "These opening hours leave a slot rule outside them: "+err.Error())
		}
		hours, _ := json.Marshal(req.OpeningHours)
		policy, _ := json.Marshal(req.CancellationPolicy)
		if err := q.UpdateRestaurantSettings(ctx, db.UpdateRestaurantSettingsParams{
			ID: id, CostForTwoPaise: req.CostForTwoPaise, VegOnly: req.VegOnly, Amenities: req.Amenities, OpeningHours: hours,
			ReservationMode: req.ReservationMode, DepositPerCoverPaise: req.DepositPerCoverPaise, DepositGstRateBps: *req.DepositGSTRateBps,
			CancellationPolicy: policy, MaxPartySize: req.MaxPartySize, BookingLeadMin: *req.BookingLeadMin, DiningDurationMin: req.DiningDurationMin,
		}); err != nil {
			return err
		}
		if r.Status == "published" {
			if !req.Content.equal(contentOf(r)) {
				pending = true
				content, _ := json.Marshal(req.Content)
				rv, err := q.UpsertPendingRestaurantRevision(ctx, db.UpsertPendingRestaurantRevisionParams{
					RestaurantID: id, PartnerID: pid, Content: content, SubmittedBy: &uid})
				if err != nil {
					return err
				}
				if err := h.audit(c, q, "restaurant.revision", id.String(), map[string]any{"revision_id": rv.ID}); err != nil {
					return err
				}
			}
		} else if err := q.UpdateRestaurantContent(ctx, db.UpdateRestaurantContentParams{
			ID: id, Name: req.Name, Description: req.Description, Cuisines: req.Cuisines, Photos: req.Photos}); err != nil {
			return err
		}
		if err := queueMaterialise(c, q, id); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant.update", id.String(), map[string]any{"name": req.Name})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.materialiseNow(c, id)
	if pending {
		h.write(c, http.StatusAccepted)
		return
	}
	h.write(c, http.StatusOK)
}

// POST /api/v1/partner/:partnerId/restaurants/:restaurantId/submit
func (h *Handler) Submit(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if err := requireApproved(c, q); err != nil {
			return err
		}
		if err := kyc.RequireVerified(ctx, q, pid); err != nil {
			return err
		}
		r, err := q.GetPartnerRestaurantForUpdate(ctx, db.GetPartnerRestaurantForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if r.Status != "draft" && r.Status != "rejected" {
			return errf(http.StatusConflict, "not_submittable", "Only draft or rejected restaurants can be submitted")
		}
		rules, err := q.ListSlotRules(ctx, id)
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			return errf(http.StatusBadRequest, "rules_required", "Add at least one slot rule before submitting")
		}
		if _, err := q.SubmitRestaurant(ctx, db.SubmitRestaurantParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant.submit", id.String(), nil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.write(c, http.StatusOK)
}

// ---------- slot rules & overrides ----------

type rulesReq struct {
	Rules []Rule `json:"rules" binding:"max=50,dive"`
}

// PUT /api/v1/partner/:partnerId/restaurants/:restaurantId/slot-rules
// Replaces every rule. Each must sit inside that weekday's opening hours
// (422 otherwise). Slots that already have reservations are never removed:
// a slot the new rules don't make is kept as "retired" with its reservations.
func (h *Handler) PutRules(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	var req rulesReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetPartnerRestaurantForUpdate(ctx, db.GetPartnerRestaurantForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if err := ValidateRules(ParseHours(r.OpeningHours), req.Rules); err != nil {
			return errf(http.StatusUnprocessableEntity, "rule_outside_hours", err.Error())
		}
		if err := q.DeleteSlotRules(ctx, id); err != nil {
			return err
		}
		for _, rl := range req.Rules {
			var offer *string
			if rl.OfferText != nil && strings.TrimSpace(*rl.OfferText) != "" {
				offer = httpx.Ptr(strings.TrimSpace(*rl.OfferText))
			}
			if err := q.InsertSlotRule(ctx, db.InsertSlotRuleParams{RestaurantID: id, Weekday: int16(rl.Weekday), StartMin: int32(rl.StartMin),
				EndMin: int32(rl.EndMin), IntervalMin: int32(rl.IntervalMin), CoversPerSlot: int32(rl.CoversPerSlot), OfferText: offer}); err != nil {
				return err
			}
		}
		if err := queueMaterialise(c, q, id); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant.slot_rules", id.String(), map[string]any{"rules": len(req.Rules)})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.materialiseNow(c, id)
	h.write(c, http.StatusOK)
}

type overrideReq struct {
	Closed        bool   `json:"closed"`
	CoversPerSlot *int32 `json:"covers_per_slot" binding:"omitempty,min=0,max=500"`
	Note          string `json:"note" binding:"max=120"`
}

func (h *Handler) overrideDate(c *gin.Context) (time.Time, bool) {
	d, err := time.ParseInLocation(time.DateOnly, c.Param("date"), IST)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "date_invalid", "Date must be YYYY-MM-DD")
		return d, false
	}
	today := time.Date(h.now().In(IST).Year(), h.now().In(IST).Month(), h.now().In(IST).Day(), 0, 0, 0, 0, IST)
	if d.Before(today) || d.After(today.AddDate(1, 0, 0)) {
		httpx.Fail(c, http.StatusBadRequest, "date_invalid", "Pick a date from today to a year ahead")
		return d, false
	}
	return d, true
}

// PUT /api/v1/partner/:partnerId/restaurants/:restaurantId/overrides/:date
// Close a day, or set the capacity of every slot that day. It can't add
// slots, so it can't open the restaurant outside its hours. Reserved slots
// on a closed day are kept (retired) with their reservations.
func (h *Handler) PutOverride(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	d, ok := h.overrideDate(c)
	if !ok {
		return
	}
	var req overrideReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if !req.Closed && req.CoversPerSlot == nil {
		httpx.Fail(c, http.StatusBadRequest, "override_invalid", "Close the day or set covers_per_slot")
		return
	}
	if req.Closed {
		req.CoversPerSlot = nil
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.GetPartnerRestaurantForUpdate(ctx, db.GetPartnerRestaurantForUpdateParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		if err := q.UpsertSlotOverride(ctx, db.UpsertSlotOverrideParams{RestaurantID: id, Date: d, Closed: req.Closed,
			CoversPerSlot: req.CoversPerSlot, Note: strings.TrimSpace(req.Note)}); err != nil {
			return err
		}
		if err := queueMaterialise(c, q, id); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant.override", id.String(), map[string]any{"date": c.Param("date"), "closed": req.Closed, "covers_per_slot": req.CoversPerSlot})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.materialiseNow(c, id)
	h.write(c, http.StatusOK)
}

// DELETE /api/v1/partner/:partnerId/restaurants/:restaurantId/overrides/:date
func (h *Handler) DeleteOverride(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	d, err := time.ParseInLocation(time.DateOnly, c.Param("date"), IST)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "date_invalid", "Date must be YYYY-MM-DD")
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.GetPartnerRestaurantForUpdate(ctx, db.GetPartnerRestaurantForUpdateParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		if _, err := q.DeleteSlotOverride(ctx, db.DeleteSlotOverrideParams{RestaurantID: id, Date: d}); err != nil {
			return err
		}
		return queueMaterialise(c, q, id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.materialiseNow(c, id)
	h.write(c, http.StatusOK)
}

// ---------- slots ----------

// dayRange parses ?date=YYYY-MM-DD (default today, IST) into [from, to).
func (h *Handler) dayRange(c *gin.Context) (time.Time, time.Time, bool) {
	n := h.now().In(IST)
	day := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, IST)
	if s := c.Query("date"); s != "" {
		d, err := time.ParseInLocation(time.DateOnly, s, IST)
		if err != nil {
			httpx.Fail(c, http.StatusBadRequest, "date_invalid", "date must be YYYY-MM-DD")
			return day, day, false
		}
		day = d
	}
	return day, day.AddDate(0, 0, 1), true
}

func (h *Handler) partnerRestaurant(c *gin.Context) (db.Restaurant, bool) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return db.Restaurant{}, false
	}
	r, err := h.q.GetPartnerRestaurant(c.Request.Context(), db.GetPartnerRestaurantParams{ID: id, PartnerID: httpx.PartnerID(c)})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return r, false
	}
	if err != nil {
		httpx.Internal(c, err)
		return r, false
	}
	return r, true
}

// GET /api/v1/partner/:partnerId/restaurants/:restaurantId/slots?date=
func (h *Handler) Slots(c *gin.Context) {
	r, ok := h.partnerRestaurant(c)
	if !ok {
		return
	}
	from, to, ok := h.dayRange(c)
	if !ok {
		return
	}
	rows, err := h.q.ListPartnerSlotsForDay(c.Request.Context(), db.ListPartnerSlotsForDayParams{
		RestaurantID: r.ID, PartnerID: r.PartnerID, FromTs: from, ToTs: to})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"date": from.Format(time.DateOnly), "slots": rows})
}

type slotReq struct {
	Blocked *bool `json:"blocked"`
	// Offer shown on this slot ("" removes it). Set: the materialiser stops
	// copying the rule's offer onto this slot. reset_offer goes back to it.
	OfferText  *string `json:"offer_text" binding:"omitempty,max=80"`
	ResetOffer bool    `json:"reset_offer"`
}

// PUT /api/v1/partner/:partnerId/restaurant-slots/:slotId  {blocked, offer_text, reset_offer}
// Blocking stops new reservations; existing ones stay (cancel the slot to
// refund them).
func (h *Handler) UpdateSlot(c *gin.Context) {
	id, ok := uuidParam(c, "slotId")
	if !ok {
		return
	}
	var req slotReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid, uid := httpx.PartnerID(c), httpx.UserID(c)
	ctx := c.Request.Context()
	var restaurantID uuid.UUID
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		sl, err := q.GetPartnerSlotForUpdate(ctx, db.GetPartnerSlotForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		restaurantID = sl.RestaurantID
		if sl.Status != "scheduled" {
			return errf(http.StatusConflict, "slot_closed", "This slot is "+sl.Status)
		}
		if req.Blocked != nil {
			if err := q.SetSlotBlocked(ctx, db.SetSlotBlockedParams{ID: id, Blocked: *req.Blocked, By: uid}); err != nil {
				return err
			}
		}
		switch {
		case req.ResetOffer:
			if err := q.SetSlotOffer(ctx, db.SetSlotOfferParams{ID: id, OfferText: sl.OfferText, OfferManual: false}); err != nil {
				return err
			}
		case req.OfferText != nil:
			var offer *string
			if t := strings.TrimSpace(*req.OfferText); t != "" {
				offer = &t
			}
			if err := q.SetSlotOffer(ctx, db.SetSlotOfferParams{ID: id, OfferText: offer, OfferManual: true}); err != nil {
				return err
			}
		}
		return h.audit(c, q, "restaurant.slot_update", sl.RestaurantID.String(), map[string]any{"slot_id": id, "blocked": req.Blocked,
			"offer_text": req.OfferText, "reset_offer": req.ResetOffer})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	if req.ResetOffer {
		h.materialiseNow(c, restaurantID)
	}
	c.Status(http.StatusNoContent)
}

type cancelReq struct {
	Reason string `json:"reason" binding:"required,min=3,max=300"`
}

// POST /api/v1/partner/:partnerId/restaurant-slots/:slotId/cancel  [Idempotency-Key]
// Every reservation in the slot is cancelled and refunded in full (a job).
func (h *Handler) CancelSlot(c *gin.Context) {
	id, ok := uuidParam(c, "slotId")
	if !ok {
		return
	}
	var req cancelReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.bookings.CancelSlot(c.Request.Context(), httpx.PartnerID(c), id, strings.TrimSpace(req.Reason)); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusAccepted)
}

// ---------- the day's reservations ----------

// ReservationView is one reservation in the partner's day view. The guest's
// first name and the last 4 digits of their phone are shown, nothing more.
type ReservationView struct {
	BookingID      uuid.UUID  `json:"booking_id"`
	Code           string     `json:"code"`
	BookingStatus  string     `json:"booking_status"` // confirmed | cancelled
	CancelReason   *string    `json:"cancel_reason"`
	Status         string     `json:"status"` // booked | arrived | seated | no_show
	PartySize      int32      `json:"party_size"`
	Mode           string     `json:"mode"` // free | deposit
	SpecialRequest string     `json:"special_request"`
	GuestName      string     `json:"guest_name"`
	PhoneLast4     string     `json:"phone_last4"`
	StartsAt       time.Time  `json:"starts_at"`
	ConfirmedAt    *time.Time `json:"confirmed_at"`
	ArrivedAt      *time.Time `json:"arrived_at"`
	SeatedAt       *time.Time `json:"seated_at"`
	NoShowAt       *time.Time `json:"no_show_at"`
	New            bool       `json:"new"` // confirmed after this user last looked
	// Deposit lines: what the guest paid (deduct it from the bill) and what
	// the restaurant receives after commission (and TCS/TDS).
	DepositPaise       int64  `json:"deposit_paise"`
	CommissionPaise    int64  `json:"commission_paise"`
	CommissionGstPaise int64  `json:"commission_gst_paise"`
	TcsPaise           int64  `json:"tcs_paise"`
	TdsPaise           int64  `json:"tds_paise"`
	PartnerNetPaise    int64  `json:"partner_net_paise"`
	MoneyNote          string `json:"money_note"`
}

func rupees(p int64) string {
	if p%100 == 0 {
		return fmt.Sprintf("₹%d", p/100)
	}
	return fmt.Sprintf("₹%d.%02d", p/100, p%100)
}

func firstName(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return "Guest"
	}
	return f[0]
}

func last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

// MoneyNote is the line the partner sees on a deposit reservation.
func MoneyNote(mode string, deposit, net int64) string {
	if mode != "deposit" || deposit == 0 {
		return "Free reservation: no deposit collected."
	}
	return fmt.Sprintf("Guest paid %s deposit; deduct %s from the bill; you receive %s after commission.", rupees(deposit), rupees(deposit), rupees(net))
}

// GET /api/v1/partner/:partnerId/restaurants/:restaurantId/reservations?date=  (any role)
// The day's slots with their covers and reservations, plus a count of
// reservations confirmed since this user last marked the list seen. The
// partner panel polls this every 10 seconds.
func (h *Handler) Reservations(c *gin.Context) {
	r, ok := h.partnerRestaurant(c)
	if !ok {
		return
	}
	from, to, ok := h.dayRange(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	seen, err := h.q.GetReservationViewSeenAt(ctx, db.GetReservationViewSeenAtParams{RestaurantID: r.ID, UserID: uid})
	var since *time.Time
	switch {
	case err == nil:
		since = &seen
	case !errors.Is(err, pgx.ErrNoRows):
		httpx.Internal(c, err)
		return
	default:
		since = &r.CreatedAt // never looked: everything is new
	}
	slots, err := h.q.ListPartnerSlotsForDay(ctx, db.ListPartnerSlotsForDayParams{RestaurantID: r.ID, PartnerID: r.PartnerID, FromTs: from, ToTs: to})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows, err := h.q.ListRestaurantReservationsForDay(ctx, db.ListRestaurantReservationsForDayParams{
		RestaurantID: r.ID, PartnerID: r.PartnerID, FromTs: from, ToTs: to})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	newCount, err := h.q.CountNewReservations(ctx, db.CountNewReservationsParams{RestaurantID: r.ID, Since: since})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	bySlot := map[uuid.UUID][]ReservationView{}
	for _, x := range rows {
		bySlot[x.SlotID] = append(bySlot[x.SlotID], ReservationView{
			BookingID: x.BookingID, Code: x.Code, BookingStatus: x.BookingStatus, CancelReason: x.CancelReason, Status: x.Status,
			PartySize: x.PartySize, Mode: x.Mode, SpecialRequest: x.SpecialRequest, GuestName: firstName(x.GuestName),
			PhoneLast4: last4(x.GuestPhone), StartsAt: x.StartsAt, ConfirmedAt: x.ConfirmedAt, ArrivedAt: x.ArrivedAt,
			SeatedAt: x.SeatedAt, NoShowAt: x.NoShowAt,
			New:          x.BookingStatus == "confirmed" && x.ConfirmedAt != nil && x.ConfirmedAt.After(*since),
			DepositPaise: x.TicketAmountPaise, CommissionPaise: x.CommissionPaise, CommissionGstPaise: x.CommissionGstPaise,
			TcsPaise: x.TcsPaise, TdsPaise: x.TdsPaise, PartnerNetPaise: x.PartnerNetPaise,
			MoneyNote: MoneyNote(x.Mode, x.TicketAmountPaise, x.PartnerNetPaise),
		})
	}
	type slotOut struct {
		db.ListPartnerSlotsForDayRow
		CoversLeft   int32             `json:"covers_left"`
		Reservations []ReservationView `json:"reservations"`
	}
	out := make([]slotOut, 0, len(slots))
	totals := map[string]int32{"booked": 0, "arrived": 0, "seated": 0, "no_show": 0}
	for _, s := range slots {
		res := bySlot[s.ID]
		if res == nil {
			res = []ReservationView{}
		}
		for _, x := range res {
			if x.BookingStatus == "confirmed" {
				totals[x.Status] += x.PartySize
			}
		}
		out = append(out, slotOut{ListPartnerSlotsForDayRow: s, CoversLeft: max(s.CoversTotal-s.CoversReserved-s.CoversBooked, 0), Reservations: res})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"date": from.Format(time.DateOnly), "restaurant": gin.H{"id": r.ID, "name": r.Name, "status": r.Status},
		"slots": out, "covers": totals, "new_count": newCount, "seen_at": since, "poll_seconds": 10})
}

// POST /api/v1/partner/:partnerId/restaurants/:restaurantId/reservations/seen  (any role)
// Clears this user's "new" badge.
func (h *Handler) MarkSeen(c *gin.Context) {
	r, ok := h.partnerRestaurant(c)
	if !ok {
		return
	}
	at, err := h.q.MarkReservationsSeen(c.Request.Context(), db.MarkReservationsSeenParams{RestaurantID: r.ID, UserID: httpx.UserID(c)})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"seen_at": at})
}

type statusReq struct {
	Status string `json:"status" binding:"required,oneof=arrived seated no_show booked"`
}

// POST /api/v1/partner/:partnerId/reservations/:bookingId/status  (any role, incl. gate staff)
//
//	arrived  from booked / no_show, on the slot's day (the QR ticket is used)
//	seated   from booked / arrived / no_show, on the slot's day
//	no_show  from booked, from 15 minutes after the slot starts (the deposit
//	         stays with the restaurant; counts toward the guest's limit)
//	booked   undoes a no-show the same day
func (h *Handler) SetStatus(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	var req statusReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid, uid := httpx.PartnerID(c), httpx.UserID(c)
	ctx := c.Request.Context()
	now := h.now()
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetPartnerReservationForUpdate(ctx, db.GetPartnerReservationForUpdateParams{BookingID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if r.BookingStatus != "confirmed" {
			return errf(http.StatusConflict, "reservation_cancelled", "This reservation was cancelled")
		}
		sameDay := r.StartsAt.In(IST).Format(time.DateOnly) == now.In(IST).Format(time.DateOnly)
		from := map[string][]string{
			"arrived": {"booked", "no_show"},
			"seated":  {"booked", "arrived", "no_show"},
			"no_show": {"booked"},
			"booked":  {"no_show"},
		}[req.Status]
		if r.Status == req.Status {
			return nil // idempotent
		}
		if !slices.Contains(from, r.Status) {
			return errf(http.StatusConflict, "status_invalid", fmt.Sprintf("A reservation that is %s can't be marked %s", strings.ReplaceAll(r.Status, "_", "-"), strings.ReplaceAll(req.Status, "_", "-")))
		}
		switch req.Status {
		case "arrived", "seated", "booked":
			if !sameDay {
				return errf(http.StatusConflict, "wrong_day", "This reservation is for "+r.StartsAt.In(IST).Format("Mon 2 Jan, 3:04 PM"))
			}
		case "no_show":
			if now.Before(r.StartsAt.Add(booking.NoShowGrace)) {
				return errf(http.StatusConflict, "too_early", fmt.Sprintf("A guest can be marked no-show from %s",
					r.StartsAt.Add(booking.NoShowGrace).In(IST).Format("3:04 PM")))
			}
		}
		if req.Status == "arrived" || req.Status == "seated" {
			if _, err := q.CheckInReservationTicket(ctx, db.CheckInReservationTicketParams{BookingID: id, By: &uid}); err != nil {
				return err
			}
		}
		if err := q.SetReservationStatus(ctx, db.SetReservationStatusParams{BookingID: id, Status: req.Status, By: &uid}); err != nil {
			return err
		}
		return h.audit(c, q, "reservation."+req.Status, r.RestaurantID.String(), map[string]any{"booking_id": id, "code": r.Code, "from": r.Status})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	res, err := h.q.GetReservationForBooking(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"reservation": gin.H{"booking_id": id, "status": res.Status, "party_size": res.PartySize,
		"arrived_at": res.ArrivedAt, "seated_at": res.SeatedAt, "no_show_at": res.NoShowAt}})
}

// DepositSplit is the GST split of a deposit (display only; TODO(CA)).
func DepositSplit(amount int64, rateBps int32) pricing.PriceSplit {
	t, g := pricing.Line{Price: amount, GSTBps: int(rateBps)}.Split()
	return pricing.PriceSplit{Price: amount, Taxable: t, GST: g, GSTRateBps: int(rateBps)}
}
