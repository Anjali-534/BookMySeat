package restaurants

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
)

// GET /api/v1/admin/restaurants/review-queue
// New restaurants waiting for approval and pending edits to published ones.
func (h *Handler) AdminReviewQueue(c *gin.Context) {
	rows, err := h.q.ListRestaurantReviewQueue(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"queue": rows})
}

// GET /api/v1/admin/restaurants?status=published
func (h *Handler) AdminList(c *gin.Context) {
	var status *string
	if s := c.Query("status"); s != "" {
		status = &s
	}
	rows, err := h.q.ListRestaurantsAdmin(c.Request.Context(), status)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"restaurants": rows})
}

// GET /api/v1/admin/restaurants/:restaurantId  (approved content + latest revision, to compare)
func (h *Handler) AdminGet(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.q.GetRestaurantAdmin(ctx, id)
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
	row := db.Restaurant{ID: r.ID, PartnerID: r.PartnerID, VenueID: r.VenueID, Slug: r.Slug, Name: r.Name, Description: r.Description,
		Cuisines: r.Cuisines, Photos: r.Photos, CostForTwoPaise: r.CostForTwoPaise, VegOnly: r.VegOnly, Amenities: r.Amenities,
		OpeningHours: r.OpeningHours, ReservationMode: r.ReservationMode, DepositPerCoverPaise: r.DepositPerCoverPaise,
		DepositGstRateBps: r.DepositGstRateBps, CancellationPolicy: r.CancellationPolicy, MaxPartySize: r.MaxPartySize,
		BookingLeadMin: r.BookingLeadMin, DiningDurationMin: r.DiningDurationMin, Status: r.Status, ReviewReason: r.ReviewReason,
		SubmittedAt: r.SubmittedAt, PublishedAt: r.PublishedAt}
	c.JSON(http.StatusOK, gin.H{"restaurant": restaurantView(row), "partner_name": r.PartnerName, "latest_revision": rev,
		"slot_rules": ruleViews(rules)})
}

type reviewReq struct {
	Action string  `json:"action" binding:"required,oneof=approve reject"`
	Reason *string `json:"reason" binding:"omitempty,max=500"`
}

func (r *reviewReq) check(c *gin.Context) bool {
	if r.Action == "reject" && (r.Reason == nil || strings.TrimSpace(*r.Reason) == "") {
		httpx.Fail(c, http.StatusBadRequest, "reason_required", "Give a reason the partner will see")
		return false
	}
	if r.Action == "approve" {
		r.Reason = nil
	}
	return true
}

// POST /api/v1/admin/restaurants/:restaurantId/review  {action: approve|reject, reason}
// Approving publishes the restaurant; it needs the partner's KYC approved.
func (h *Handler) AdminReview(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	var req reviewReq
	if !httpx.BindJSON(c, &req) || !req.check(c) {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetRestaurantForUpdate(ctx, id)
		if err != nil {
			return err
		}
		if r.Status != "pending_review" {
			return errf(http.StatusConflict, "not_pending", "This restaurant isn't waiting for review")
		}
		status := "rejected"
		if req.Action == "approve" {
			status = "published"
			if err := kyc.RequireVerified(ctx, q, r.PartnerID); err != nil {
				return err
			}
		}
		if _, err := q.ReviewRestaurant(ctx, db.ReviewRestaurantParams{ID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid}); err != nil {
			return err
		}
		if err := queueMaterialise(c, q, id); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant."+req.Action, id.String(), map[string]any{"reason": req.Reason})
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
	h.AdminGet(c)
}

// POST /api/v1/admin/restaurant-revisions/:revisionId/review  {action, reason}
// Approve copies the revision onto the restaurant: it is public and
// searchable from then on (the search vector is a generated column of the
// restaurants row, so it re-indexes in the same statement). Reject keeps
// the approved version live and shows the reason to the partner.
func (h *Handler) AdminReviewRevision(c *gin.Context) {
	id, ok := uuidParam(c, "revisionId")
	if !ok {
		return
	}
	var req reviewReq
	if !httpx.BindJSON(c, &req) || !req.check(c) {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	var restaurantID uuid.UUID
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		rv, err := q.GetRestaurantRevisionForUpdate(ctx, id)
		if err != nil {
			return err
		}
		restaurantID = rv.RestaurantID
		if rv.Status != "pending" {
			return errf(http.StatusConflict, "not_pending", "This revision was already reviewed")
		}
		if req.Action == "approve" {
			var ct Content
			if err := json.Unmarshal(rv.Content, &ct); err != nil {
				return err
			}
			ct.normalise()
			r, err := q.GetRestaurantForUpdate(ctx, rv.RestaurantID)
			if err != nil {
				return err
			}
			if r.Status != "published" {
				return errf(http.StatusConflict, "restaurant_not_published", "The restaurant is no longer published")
			}
			if err := q.UpdateRestaurantContent(ctx, db.UpdateRestaurantContentParams{
				ID: rv.RestaurantID, Name: ct.Name, Description: ct.Description, Cuisines: ct.Cuisines, Photos: ct.Photos}); err != nil {
				return err
			}
		}
		status := map[string]string{"approve": "approved", "reject": "rejected"}[req.Action]
		if err := q.ReviewRestaurantRevision(ctx, db.ReviewRestaurantRevisionParams{ID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid}); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant_revision."+req.Action, rv.RestaurantID.String(), map[string]any{"revision_id": id, "reason": req.Reason})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Params = append(c.Params, gin.Param{Key: "restaurantId", Value: restaurantID.String()})
	h.AdminGet(c)
}

type suspendReq struct {
	Suspend bool    `json:"suspend"`
	Reason  *string `json:"reason" binding:"omitempty,max=500"`
}

// POST /api/v1/admin/restaurants/:restaurantId/suspend  {suspend, reason}
// Suspended: hidden from customers, no new reservations, no new slots.
// Existing reservations stay. Unsuspending publishes it again.
func (h *Handler) AdminSuspend(c *gin.Context) {
	id, ok := uuidParam(c, "restaurantId")
	if !ok {
		return
	}
	var req suspendReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetRestaurantForUpdate(ctx, id)
		if err != nil {
			return err
		}
		switch {
		case req.Suspend && r.Status != "published":
			return errf(http.StatusConflict, "not_published", "Only published restaurants can be suspended")
		case !req.Suspend && r.Status != "suspended":
			return errf(http.StatusConflict, "not_suspended", "This restaurant isn't suspended")
		}
		status := "published"
		if req.Suspend {
			status = "suspended"
		}
		if _, err := q.ReviewRestaurant(ctx, db.ReviewRestaurantParams{ID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid}); err != nil {
			return err
		}
		if err := queueMaterialise(c, q, id); err != nil {
			return err
		}
		return h.audit(c, q, "restaurant."+map[bool]string{true: "suspend", false: "unsuspend"}[req.Suspend], id.String(), map[string]any{"reason": req.Reason})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.AdminGet(c)
}

// GET /api/v1/admin/cuisines
func (h *Handler) AdminCuisines(c *gin.Context) {
	rows, err := h.q.ListCuisines(c.Request.Context(), false)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"cuisines": rows})
}

type cuisineReq struct {
	Name   string `json:"name" binding:"required,min=2,max=40"`
	Sort   int32  `json:"sort" binding:"min=0,max=1000"`
	Active *bool  `json:"active"`
}

// PUT /api/v1/admin/cuisines/:slug  (create or update; deactivate to retire)
func (h *Handler) AdminPutCuisine(c *gin.Context) {
	slug := c.Param("slug")
	if !slugOK(slug) {
		httpx.Fail(c, http.StatusBadRequest, "slug_invalid", "Use lower-case letters, digits and dashes")
		return
	}
	var req cuisineReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	active := req.Active == nil || *req.Active
	row, err := h.q.UpsertCuisine(c.Request.Context(), db.UpsertCuisineParams{Slug: slug, Name: strings.TrimSpace(req.Name), Sort: req.Sort, Active: active})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"cuisine": row})
}

func slugOK(s string) bool {
	if len(s) < 2 || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}
