package events

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
)

// GET /api/v1/admin/events/review-queue
func (h *Handler) AdminReviewQueue(c *gin.Context) {
	rows, err := h.q.ListReviewQueue(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"queue": rows})
}

// GET /api/v1/admin/events?status=published
func (h *Handler) AdminListEvents(c *gin.Context) {
	var status *string
	if s := c.Query("status"); s != "" {
		status = &s
	}
	rows, err := h.q.ListEventsAdmin(c.Request.Context(), status)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": rows})
}

// GET /api/v1/admin/events/:eventId  (approved content + latest revision, to compare)
func (h *Handler) AdminGetEvent(c *gin.Context) {
	id, ok := uuidParam(c, "eventId")
	if !ok {
		return
	}
	ev, err := h.q.GetEventAdmin(c.Request.Context(), id)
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
	row := db.Event{ID: ev.ID, Slug: ev.Slug, Title: ev.Title, Category: ev.Category, Description: ev.Description,
		Lineup: ev.Lineup, Language: ev.Language, AgeLimit: ev.AgeLimit, DurationMin: ev.DurationMin, Terms: ev.Terms,
		PosterUrl: ev.PosterUrl, BannerUrl: ev.BannerUrl, Status: ev.Status, ReviewReason: ev.ReviewReason,
		SubmittedAt: ev.SubmittedAt, PublishedAt: ev.PublishedAt, FeaturedRank: ev.FeaturedRank}
	c.JSON(http.StatusOK, gin.H{"event": eventView(row), "partner_name": ev.PartnerName, "latest_revision": rev})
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

// POST /api/v1/admin/events/:eventId/review  {action: approve|reject, reason}
// Approving publishes the event; it needs the partner's KYC approved.
func (h *Handler) AdminReviewEvent(c *gin.Context) {
	id, ok := uuidParam(c, "eventId")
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
		ev, err := q.GetEventForReview(ctx, id)
		if err != nil {
			return err
		}
		if ev.Status != "pending_review" {
			return errf(http.StatusConflict, "not_pending", "This event isn't waiting for review")
		}
		status := "rejected"
		if req.Action == "approve" {
			status = "published"
			if err := kyc.RequireVerified(ctx, q, ev.PartnerID); err != nil {
				return err
			}
		}
		if _, err := q.ReviewEvent(ctx, db.ReviewEventParams{ID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid}); err != nil {
			return err
		}
		return h.audit(c, q, "event."+req.Action, "event", id.String(), map[string]any{"reason": req.Reason})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.AdminGetEvent(c)
}

// POST /api/v1/admin/revisions/:revisionId/review  {action, reason}
// Approve copies the revision onto the event (now public); reject keeps the
// approved version live and shows the reason to the partner.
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
	var eventID uuid.UUID
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		r, err := q.GetRevisionForUpdate(ctx, id)
		if err != nil {
			return err
		}
		eventID = r.EventID
		if r.Status != "pending" {
			return errf(http.StatusConflict, "not_pending", "This revision was already reviewed")
		}
		if req.Action == "approve" {
			var ct Content
			if err := json.Unmarshal(r.Content, &ct); err != nil {
				return err
			}
			ev, err := q.GetPartnerEventForUpdate(ctx, db.GetPartnerEventForUpdateParams{ID: r.EventID, PartnerID: r.PartnerID})
			if err != nil {
				return err
			}
			if ev.Status != "published" {
				return errf(http.StatusConflict, "event_not_published", "The event is no longer published")
			}
			lineup, _ := json.Marshal(ct.Lineup)
			if _, err := q.UpdateEventContent(ctx, db.UpdateEventContentParams{
				ID: r.EventID, Title: ct.Title, Category: ct.Category, Description: ct.Description, Lineup: lineup,
				Language: ct.Language, AgeLimit: ct.AgeLimit, DurationMin: ct.DurationMin, Terms: ct.Terms,
				PosterUrl: ct.PosterURL, BannerUrl: ct.BannerURL,
			}); err != nil {
				return err
			}
		}
		status := map[string]string{"approve": "approved", "reject": "rejected"}[req.Action]
		if err := q.ReviewRevision(ctx, db.ReviewRevisionParams{ID: id, Status: status, Reason: req.Reason, ReviewedBy: &uid}); err != nil {
			return err
		}
		return h.audit(c, q, "event_revision."+req.Action, "event", r.EventID.String(), map[string]any{"revision_id": id, "reason": req.Reason})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Params = append(c.Params, gin.Param{Key: "eventId", Value: eventID.String()})
	h.AdminGetEvent(c)
}

type featuredReq struct {
	Rank *int32 `json:"rank" binding:"omitempty,min=1,max=100"` // null removes it from the home page
}

// PUT /api/v1/admin/events/:eventId/featured
func (h *Handler) AdminSetFeatured(c *gin.Context) {
	id, ok := uuidParam(c, "eventId")
	if !ok {
		return
	}
	var req featuredReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	n, err := h.q.SetEventFeatured(c.Request.Context(), db.SetEventFeaturedParams{ID: id, FeaturedRank: req.Rank})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if n == 0 {
		httpx.NotFound(c)
		return
	}
	_ = h.audit(c, h.q, "event.featured", "event", id.String(), req)
	c.Status(http.StatusNoContent)
}

// ---------- categories & GST rates ----------

// GET /api/v1/admin/event-categories
func (h *Handler) AdminCategories(c *gin.Context) {
	ctx := c.Request.Context()
	cats, err := h.q.ListEventCategories(ctx, false)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rates, err := h.q.ListGSTRates(ctx)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"categories": cats, "gst_rates": rates})
}

type categoryReq struct {
	Name              string `json:"name" binding:"required,min=2,max=60"`
	DefaultGSTRateBps int32  `json:"default_gst_rate_bps" binding:"min=0,max=10000"`
	Sort              int32  `json:"sort" binding:"min=0,max=1000"`
	Active            *bool  `json:"active"`
}

var catSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// PUT /api/v1/admin/event-categories/:slug  (create or update)
// TODO(CA): GST rates on event admissions must be confirmed with a CA; the
// default per category is only what new ticket types start with.
func (h *Handler) AdminPutCategory(c *gin.Context) {
	slug := c.Param("slug")
	if !catSlugRe.MatchString(slug) || len(slug) > 40 {
		httpx.Fail(c, http.StatusBadRequest, "slug_invalid", "Slug must be lowercase letters, digits and dashes")
		return
	}
	var req categoryReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	ok, err := h.q.GSTRateActive(ctx, req.DefaultGSTRateBps)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !ok {
		httpx.Fail(c, http.StatusBadRequest, "gst_rate_invalid", "The default must be an active GST rate")
		return
	}
	active := req.Active == nil || *req.Active
	cat, err := h.q.UpsertEventCategory(ctx, db.UpsertEventCategoryParams{Slug: slug, Name: strings.TrimSpace(req.Name),
		DefaultGstRateBps: req.DefaultGSTRateBps, Sort: req.Sort, Active: active})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	_ = h.audit(c, h.q, "event_category.put", "event_category", slug, req)
	c.JSON(http.StatusOK, gin.H{"category": cat})
}

type gstRateReq struct {
	RateBps int32  `json:"rate_bps" binding:"min=0,max=10000"`
	Label   string `json:"label" binding:"required,min=1,max=40"`
}

// POST /api/v1/admin/gst-rates
func (h *Handler) AdminAddGSTRate(c *gin.Context) {
	var req gstRateReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.q.InsertGSTRate(c.Request.Context(), db.InsertGSTRateParams{RateBps: req.RateBps, Label: strings.TrimSpace(req.Label)}); err != nil {
		httpx.Internal(c, err)
		return
	}
	_ = h.audit(c, h.q, "gst_rate.add", "gst_rate", strconv.Itoa(int(req.RateBps)), req)
	h.AdminCategories(c)
}

type gstActiveReq struct {
	Active bool `json:"active"`
}

// PUT /api/v1/admin/gst-rates/:rateBps  {active}
// A deactivated rate can't be picked for new ticket types; existing ones keep it.
func (h *Handler) AdminSetGSTRateActive(c *gin.Context) {
	rate, err := strconv.Atoi(c.Param("rateBps"))
	if err != nil {
		httpx.NotFound(c)
		return
	}
	var req gstActiveReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	n, err := h.q.SetGSTRateActive(c.Request.Context(), db.SetGSTRateActiveParams{RateBps: int32(rate), Active: req.Active})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if n == 0 {
		httpx.NotFound(c)
		return
	}
	_ = h.audit(c, h.q, "gst_rate.active", "gst_rate", c.Param("rateBps"), req)
	h.AdminCategories(c)
}

// ---------- banners ----------

type bannerReq struct {
	Vertical string     `json:"vertical" binding:"required,oneof=movies events restaurants"`
	CityID   *uuid.UUID `json:"city_id"` // null = every city
	Title    string     `json:"title" binding:"required,min=2,max=80"`
	Subtitle string     `json:"subtitle" binding:"max=160"`
	ImageURL *string    `json:"image_url" binding:"omitempty,url,startswith=https://,max=500"`
	LinkURL  string     `json:"link_url" binding:"max=300"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
	Sort     int32      `json:"sort" binding:"min=0,max=1000"`
	Active   *bool      `json:"active"`
}

// Links are site paths ("/noida/events") or https URLs.
func (r bannerReq) linkOK() bool {
	return r.LinkURL == "" || (strings.HasPrefix(r.LinkURL, "/") && !strings.HasPrefix(r.LinkURL, "//")) || strings.HasPrefix(r.LinkURL, "https://")
}

// GET /api/v1/admin/banners
func (h *Handler) AdminBanners(c *gin.Context) {
	rows, err := h.q.ListBannersAdmin(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"banners": rows})
}

func (h *Handler) bindBanner(c *gin.Context) (bannerReq, time.Time, bool, bool) {
	var req bannerReq
	if !httpx.BindJSON(c, &req) {
		return req, time.Time{}, false, false
	}
	if !req.linkOK() {
		httpx.Fail(c, http.StatusBadRequest, "link_invalid", "Links must be a site path like /noida/events or an https URL")
		return req, time.Time{}, false, false
	}
	start := time.Now()
	if req.StartsAt != nil {
		start = *req.StartsAt
	}
	if req.EndsAt != nil && !req.EndsAt.After(start) {
		httpx.Fail(c, http.StatusBadRequest, "dates_invalid", "A banner must end after it starts")
		return req, time.Time{}, false, false
	}
	return req, start, req.Active == nil || *req.Active, true
}

// POST /api/v1/admin/banners
func (h *Handler) AdminCreateBanner(c *gin.Context) {
	req, start, active, ok := h.bindBanner(c)
	if !ok {
		return
	}
	b, err := h.q.CreateBanner(c.Request.Context(), db.CreateBannerParams{Vertical: req.Vertical, CityID: req.CityID,
		Title: strings.TrimSpace(req.Title), Subtitle: strings.TrimSpace(req.Subtitle), ImageUrl: req.ImageURL, LinkUrl: req.LinkURL,
		StartsAt: start, EndsAt: req.EndsAt, Sort: req.Sort, Active: active})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	_ = h.audit(c, h.q, "banner.create", "banner", b.ID.String(), req)
	c.JSON(http.StatusCreated, gin.H{"banner": b})
}

// PUT /api/v1/admin/banners/:bannerId
func (h *Handler) AdminUpdateBanner(c *gin.Context) {
	id, ok := uuidParam(c, "bannerId")
	if !ok {
		return
	}
	req, start, active, ok := h.bindBanner(c)
	if !ok {
		return
	}
	b, err := h.q.UpdateBanner(c.Request.Context(), db.UpdateBannerParams{ID: id, Vertical: req.Vertical, CityID: req.CityID,
		Title: strings.TrimSpace(req.Title), Subtitle: strings.TrimSpace(req.Subtitle), ImageUrl: req.ImageURL, LinkUrl: req.LinkURL,
		StartsAt: start, EndsAt: req.EndsAt, Sort: req.Sort, Active: active})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	_ = h.audit(c, h.q, "banner.update", "banner", id.String(), req)
	c.JSON(http.StatusOK, gin.H{"banner": b})
}

// DELETE /api/v1/admin/banners/:bannerId
func (h *Handler) AdminDeleteBanner(c *gin.Context) {
	id, ok := uuidParam(c, "bannerId")
	if !ok {
		return
	}
	n, err := h.q.DeleteBanner(c.Request.Context(), id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if n == 0 {
		httpx.NotFound(c)
		return
	}
	_ = h.audit(c, h.q, "banner.delete", "banner", id.String(), nil)
	c.Status(http.StatusNoContent)
}
