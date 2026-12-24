// Package events serves events & shows (concerts, comedy, theatre,
// workshops, sports): the partner tools (events, sessions, ticket types,
// sales, attendee CSV), the admin review queue, categories, GST rates,
// banners and featured events, and the public listings.
//
// Publishing rules:
//   - a new event is reviewed by an admin before it is public, and needs the
//     partner's KYC approved (submit and approval both check it);
//   - edits to a published event's content are stored as a pending revision;
//     the public API keeps serving the approved content (the events row)
//     until an admin approves the revision;
//   - new sessions and ticket types on a published event go live at once.
//
// Every partner query filters by the partner id resolved by mw.RequirePartner.
package events

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/kyc"
)

type Handler struct {
	pool       *pgxpool.Pool
	q          *db.Queries
	bookings   *booking.Service
	cleanupGap time.Duration
}

func NewHandler(pool *pgxpool.Pool, bookings *booking.Service, cleanupGap time.Duration) *Handler {
	return &Handler{pool: pool, q: db.New(pool), bookings: bookings, cleanupGap: cleanupGap}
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

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (h *Handler) audit(c *gin.Context, q *db.Queries, action, entity, id string, data any) error {
	b, _ := json.Marshal(data)
	uid := httpx.UserID(c)
	return q.InsertAudit(c.Request.Context(), db.InsertAuditParams{
		ActorUserID: &uid, Action: action, Entity: entity, EntityID: &id, Data: b,
		RequestID: httpx.Ptr(c.GetString(httpx.CtxRequestID)),
	})
}

// requireApproved: pending/rejected partners can't create live inventory.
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

// ---------- event content ----------

type LineupEntry struct {
	Name string `json:"name" binding:"required,min=1,max=80"`
	Role string `json:"role" binding:"max=60"`
}

// Content is everything public about an event. On a published event, a
// change to any of it becomes a pending revision (stored as this JSON).
type Content struct {
	Title       string        `json:"title" binding:"required,min=2,max=140"`
	Category    string        `json:"category" binding:"required,max=40"`
	Description string        `json:"description" binding:"max=5000"`
	Lineup      []LineupEntry `json:"lineup" binding:"max=30,dive"`
	Language    string        `json:"language" binding:"max=40"`
	AgeLimit    int32         `json:"age_limit" binding:"min=0,max=21"`
	DurationMin int32         `json:"duration_min" binding:"required,min=15,max=1440"`
	Terms       string        `json:"terms" binding:"max=5000"`
	PosterURL   *string       `json:"poster_url" binding:"omitempty,url,startswith=https://,max=500"`
	BannerURL   *string       `json:"banner_url" binding:"omitempty,url,startswith=https://,max=500"`
}

func (ct *Content) normalise() {
	ct.Title = strings.TrimSpace(ct.Title)
	ct.Description = strings.TrimSpace(ct.Description)
	ct.Terms = strings.TrimSpace(ct.Terms)
	ct.Language = strings.TrimSpace(ct.Language)
	if ct.Lineup == nil {
		ct.Lineup = []LineupEntry{}
	}
	for i := range ct.Lineup {
		ct.Lineup[i].Name = strings.TrimSpace(ct.Lineup[i].Name)
		ct.Lineup[i].Role = strings.TrimSpace(ct.Lineup[i].Role)
	}
}

func contentOf(e db.Event) Content {
	var lineup []LineupEntry
	_ = json.Unmarshal(e.Lineup, &lineup)
	if lineup == nil {
		lineup = []LineupEntry{}
	}
	return Content{Title: e.Title, Category: e.Category, Description: e.Description, Lineup: lineup, Language: e.Language,
		AgeLimit: e.AgeLimit, DurationMin: e.DurationMin, Terms: e.Terms, PosterURL: e.PosterUrl, BannerURL: e.BannerUrl}
}

func (h *Handler) checkCategory(c *gin.Context, q *db.Queries, slug string) error {
	cat, err := q.GetEventCategory(c.Request.Context(), slug)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !cat.Active) {
		return errf(http.StatusBadRequest, "category_invalid", "Unknown event category")
	}
	return err
}

var slugUnsafe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(title string) string {
	s := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 60 {
		s = strings.Trim(s[:60], "-")
	}
	if s == "" {
		s = "event"
	}
	const alpha = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 5)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(alpha))))
		b[i] = alpha[n.Int64()]
	}
	return s + "-" + string(b)
}

// ---------- events ----------

// GET /api/v1/partner/:partnerId/events
func (h *Handler) ListEvents(c *gin.Context) {
	rows, err := h.q.ListPartnerEvents(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": rows})
}

// POST /api/v1/partner/:partnerId/events  (creates a draft)
func (h *Handler) CreateEvent(c *gin.Context) {
	var req Content
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.normalise()
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	var ev db.Event
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if err := requireApproved(c, q); err != nil {
			return err
		}
		if err := h.checkCategory(c, q, req.Category); err != nil {
			return err
		}
		lineup, _ := json.Marshal(req.Lineup)
		var err error
		ev, err = q.CreateEvent(ctx, db.CreateEventParams{
			PartnerID: pid, Slug: slugify(req.Title), Title: req.Title, Category: req.Category, Description: req.Description,
			Lineup: lineup, Language: req.Language, AgeLimit: req.AgeLimit, DurationMin: req.DurationMin, Terms: req.Terms,
			PosterUrl: req.PosterURL, BannerUrl: req.BannerURL, CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		return h.audit(c, q, "event.create", "event", ev.ID.String(), map[string]any{"title": ev.Title})
	})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"event": eventView(ev)})
}

// EventView is the partner/admin shape of an event row (approved content).
type EventView struct {
	ID           uuid.UUID  `json:"id"`
	Slug         string     `json:"slug"`
	Status       string     `json:"status"`
	ReviewReason *string    `json:"review_reason"`
	FeaturedRank *int32     `json:"featured_rank"`
	SubmittedAt  *time.Time `json:"submitted_at"`
	PublishedAt  *time.Time `json:"published_at"`
	Content
}

func eventView(e db.Event) EventView {
	return EventView{ID: e.ID, Slug: e.Slug, Status: e.Status, ReviewReason: e.ReviewReason, FeaturedRank: e.FeaturedRank,
		SubmittedAt: e.SubmittedAt, PublishedAt: e.PublishedAt, Content: contentOf(e)}
}

type revisionView struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"` // pending | approved | rejected
	Reason     *string    `json:"reason"`
	Content    Content    `json:"content"`
	CreatedAt  time.Time  `json:"created_at"`
	ReviewedAt *time.Time `json:"reviewed_at"`
}

func latestRevision(c *gin.Context, q *db.Queries, eventID uuid.UUID) (*revisionView, error) {
	r, err := q.GetLatestRevision(c.Request.Context(), eventID)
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

// GET /api/v1/partner/:partnerId/events/:eventId
// The approved content, the latest revision (pending, or rejected with the
// admin's reason), and every session with its sales.
func (h *Handler) GetEvent(c *gin.Context) { h.writeEvent(c, http.StatusOK) }

// writeEvent replies with the event, its latest revision and sessions.
func (h *Handler) writeEvent(c *gin.Context, status int) {
	id, ok := uuidParam(c, "eventId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	ev, err := h.q.GetPartnerEvent(ctx, db.GetPartnerEventParams{ID: id, PartnerID: pid})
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
	sessions, err := h.q.ListEventSessionsForPartner(ctx, db.ListEventSessionsForPartnerParams{EventID: id, PartnerID: pid})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(status, gin.H{"event": eventView(ev), "latest_revision": rev, "sessions": sessions})
}

// PUT /api/v1/partner/:partnerId/events/:eventId
// Not yet live (draft, rejected, pending_review): edited in place. Published:
// stored as a pending revision; the public pages keep the approved version
// until an admin approves it.
func (h *Handler) UpdateEvent(c *gin.Context) {
	id, ok := uuidParam(c, "eventId")
	if !ok {
		return
	}
	var req Content
	if !httpx.BindJSON(c, &req) {
		return
	}
	req.normalise()
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	pending := false
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		ev, err := q.GetPartnerEventForUpdate(ctx, db.GetPartnerEventForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if err := h.checkCategory(c, q, req.Category); err != nil {
			return err
		}
		switch ev.Status {
		case "cancelled":
			return errf(http.StatusConflict, "event_cancelled", "This event was cancelled")
		case "published":
			pending = true
			content, _ := json.Marshal(req)
			r, err := q.UpsertPendingRevision(ctx, db.UpsertPendingRevisionParams{EventID: id, PartnerID: pid, Content: content, SubmittedBy: &uid})
			if err != nil {
				return err
			}
			return h.audit(c, q, "event.revision", "event", id.String(), map[string]any{"revision_id": r.ID})
		}
		lineup, _ := json.Marshal(req.Lineup)
		if _, err := q.UpdateEventContent(ctx, db.UpdateEventContentParams{
			ID: id, Title: req.Title, Category: req.Category, Description: req.Description, Lineup: lineup, Language: req.Language,
			AgeLimit: req.AgeLimit, DurationMin: req.DurationMin, Terms: req.Terms, PosterUrl: req.PosterURL, BannerUrl: req.BannerURL,
		}); err != nil {
			return err
		}
		return h.audit(c, q, "event.update", "event", id.String(), map[string]any{"title": req.Title})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	if pending {
		h.writeEvent(c, http.StatusAccepted)
		return
	}
	h.GetEvent(c)
}

// POST /api/v1/partner/:partnerId/events/:eventId/submit
func (h *Handler) SubmitEvent(c *gin.Context) {
	id, ok := uuidParam(c, "eventId")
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
		ev, err := q.GetPartnerEventForUpdate(ctx, db.GetPartnerEventForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		if ev.Status != "draft" && ev.Status != "rejected" {
			return errf(http.StatusConflict, "not_submittable", "Only draft or rejected events can be submitted")
		}
		sessions, err := q.ListEventSessionsForPartner(ctx, db.ListEventSessionsForPartnerParams{EventID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		sellable := false
		for _, s := range sessions {
			if s.Status != "scheduled" {
				continue
			}
			types, err := q.ListSessionTicketTypes(ctx, s.ID)
			if err != nil {
				return err
			}
			for _, t := range types {
				sellable = sellable || t.Status == "active"
			}
		}
		if !sellable {
			return errf(http.StatusBadRequest, "sessions_required", "Add at least one session with a ticket type before submitting")
		}
		if _, err := q.SubmitEvent(ctx, db.SubmitEventParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		return h.audit(c, q, "event.submit", "event", id.String(), nil)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.GetEvent(c)
}

// ---------- sessions ----------

type sessionReq struct {
	VenueID            uuid.UUID                  `json:"venue_id" binding:"required"`
	SeatingMode        string                     `json:"seating_mode" binding:"required,oneof=ga seated"`
	ScreenID           *uuid.UUID                 `json:"screen_id"` // seated: the seat layout (a screen of the venue)
	StartsAt           time.Time                  `json:"starts_at" binding:"required"`
	EndsAt             *time.Time                 `json:"ends_at"` // default: start + the event's duration
	CancellationPolicy booking.CancellationPolicy `json:"cancellation_policy"`
}

// livePublishing: adding to a published event goes live at once, so it
// needs approved KYC (like submitting a new event).
func livePublishing(c *gin.Context, q *db.Queries, eventStatus string) error {
	if eventStatus != "published" {
		return nil
	}
	return kyc.RequireVerified(c.Request.Context(), q, httpx.PartnerID(c))
}

// POST /api/v1/partner/:partnerId/events/:eventId/sessions
func (h *Handler) CreateSession(c *gin.Context) {
	eventID, ok := uuidParam(c, "eventId")
	if !ok {
		return
	}
	var req sessionReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := req.CancellationPolicy.Validate(); err != nil {
		httpx.Fail(c, http.StatusBadRequest, "policy_invalid", err.Error())
		return
	}
	if req.CancellationPolicy.Tiers == nil {
		req.CancellationPolicy.Tiers = []booking.PolicyTier{}
	}
	now := time.Now()
	if req.StartsAt.Before(now.Add(30*time.Minute)) || req.StartsAt.After(now.AddDate(1, 0, 0)) {
		httpx.Fail(c, http.StatusBadRequest, "start_invalid", "Sessions must start between 30 minutes and a year from now")
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	var ses db.EventSession
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if err := requireApproved(c, q); err != nil {
			return err
		}
		ev, err := q.GetPartnerEventForUpdate(ctx, db.GetPartnerEventForUpdateParams{ID: eventID, PartnerID: pid})
		if err != nil {
			return err
		}
		if ev.Status == "cancelled" {
			return errf(http.StatusConflict, "event_cancelled", "This event was cancelled")
		}
		if err := livePublishing(c, q, ev.Status); err != nil {
			return err
		}
		if _, err := q.GetVenue(ctx, db.GetVenueParams{ID: req.VenueID, PartnerID: pid}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errf(http.StatusBadRequest, "venue_invalid", "Unknown venue")
			}
			return err
		}
		ends := req.StartsAt.Add(time.Duration(ev.DurationMin) * time.Minute)
		if req.EndsAt != nil {
			ends = *req.EndsAt
		}
		if !ends.After(req.StartsAt) || ends.Sub(req.StartsAt) > 24*time.Hour {
			return errf(http.StatusBadRequest, "end_invalid", "A session ends after it starts and lasts at most 24 hours")
		}
		var screenID *uuid.UUID
		if req.SeatingMode == "seated" {
			if req.ScreenID == nil {
				return errf(http.StatusBadRequest, "layout_required", "Seated sessions need a seat layout (screen)")
			}
			sc, err := q.GetScreen(ctx, db.GetScreenParams{ID: *req.ScreenID, PartnerID: pid})
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && sc.VenueID != req.VenueID) {
				return errf(http.StatusBadRequest, "layout_invalid", "That seat layout isn't at this venue")
			}
			if err != nil {
				return err
			}
			if _, err := q.LockScreen(ctx, db.LockScreenParams{ID: sc.ID, PartnerID: pid}); err != nil {
				return err
			}
			n, err := q.CountOverlappingOnScreen(ctx, db.CountOverlappingOnScreenParams{
				ScreenID: sc.ID, WindowStart: req.StartsAt.Add(-h.cleanupGap), WindowEnd: ends.Add(h.cleanupGap)})
			if err != nil {
				return err
			}
			if n > 0 {
				return errf(http.StatusConflict, "show_overlap", "Another show or event on this layout overlaps this time (including changeover)")
			}
			screenID = &sc.ID
		} else if req.ScreenID != nil {
			return errf(http.StatusBadRequest, "layout_invalid", "General admission sessions have no seat layout")
		}
		policy, _ := json.Marshal(req.CancellationPolicy)
		ses, err = q.CreateSession(ctx, db.CreateSessionParams{
			EventID: eventID, PartnerID: pid, VenueID: req.VenueID, ScreenID: screenID, StartsAt: req.StartsAt, EndsAt: ends,
			SeatingMode: req.SeatingMode, CancellationPolicy: policy, CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		if screenID != nil {
			if _, err := q.CreateSessionSeats(ctx, db.CreateSessionSeatsParams{SessionID: &ses.ID, ScreenID: *screenID}); err != nil {
				return err
			}
		}
		return h.audit(c, q, "session.create", "event_session", ses.ID.String(), map[string]any{"event_id": eventID, "starts_at": req.StartsAt})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"session": ses})
}

// GET /api/v1/partner/:partnerId/sessions/:sessionId
// The session with every ticket type's counters and sales.
func (h *Handler) GetSession(c *gin.Context) {
	id, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	ses, err := h.q.GetPartnerSession(ctx, db.GetPartnerSessionParams{ID: id, PartnerID: httpx.PartnerID(c)})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	types, err := h.q.ListSessionTicketTypes(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cats := []db.ListLayoutCategoriesRow{}
	if ses.ScreenID != nil {
		if cats, err = h.q.ListLayoutCategories(ctx, *ses.ScreenID); err != nil {
			httpx.Internal(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"session": ses, "ticket_types": types, "categories": cats})
}

type cancelReq struct {
	Reason string `json:"reason" binding:"required,min=3,max=300"`
}

// POST /api/v1/partner/:partnerId/sessions/:sessionId/cancel  [Idempotency-Key]
// Every confirmed booking is cancelled and refunded in full (a job).
func (h *Handler) CancelSession(c *gin.Context) {
	id, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	var req cancelReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.bookings.CancelSession(c.Request.Context(), httpx.PartnerID(c), id, req.Reason); err != nil {
		fail(c, err)
		return
	}
	_ = h.audit(c, h.q, "session.cancel", "event_session", id.String(), map[string]string{"reason": req.Reason})
	c.JSON(http.StatusOK, gin.H{"status": "cancelled", "message": "Session cancelled. Every customer is being refunded in full."})
}

// ---------- ticket types ----------

type ticketTypeReq struct {
	Name         string     `json:"name" binding:"required,min=1,max=60"`
	Description  string     `json:"description" binding:"max=300"`
	SeatCategory *string    `json:"seat_category" binding:"omitempty,max=24"`            // seated: the layout category this type prices
	PricePaise   int64      `json:"price_paise" binding:"required,min=100,max=10000000"` // GST-inclusive
	GSTRateBps   *int32     `json:"gst_rate_bps"`                                        // default: the category's default rate
	Quota        int32      `json:"quota" binding:"min=0,max=200000"`                    // GA only
	PerOrderMax  int32      `json:"per_order_max" binding:"omitempty,min=1,max=10"`
	SaleStartsAt *time.Time `json:"sale_starts_at"` // default: now
	SaleEndsAt   *time.Time `json:"sale_ends_at"`   // default: the session's start
	Sort         int32      `json:"sort" binding:"min=0,max=1000"`
	Status       string     `json:"status" binding:"omitempty,oneof=active hidden"`
}

func (r *ticketTypeReq) window(ses db.GetPartnerSessionRow) (time.Time, time.Time, error) {
	start, end := time.Now(), ses.StartsAt
	if r.SaleStartsAt != nil {
		start = *r.SaleStartsAt
	}
	if r.SaleEndsAt != nil {
		end = *r.SaleEndsAt
	}
	if !end.After(start) || end.After(ses.EndsAt) {
		return start, end, errf(http.StatusBadRequest, "sale_window_invalid", "The sale must end after it starts, and no later than the session ends")
	}
	return start, end, nil
}

func (h *Handler) gstRate(c *gin.Context, q *db.Queries, req *int32, category string, current *int32) (int32, error) {
	ctx := c.Request.Context()
	if req == nil {
		if current != nil {
			return *current, nil
		}
		cat, err := q.GetEventCategory(ctx, category)
		if err != nil {
			return 0, err
		}
		return cat.DefaultGstRateBps, nil
	}
	if current != nil && *req == *current {
		return *req, nil // keeping a rate that has since been deactivated is fine
	}
	ok, err := q.GSTRateActive(ctx, *req)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, errf(http.StatusBadRequest, "gst_rate_invalid", "Pick one of the GST rates on the list")
	}
	return *req, nil
}

// POST /api/v1/partner/:partnerId/sessions/:sessionId/ticket-types
func (h *Handler) CreateTicketType(c *gin.Context) {
	sessionID, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	var req ticketTypeReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	var tt db.TicketType
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.GetSessionForUpdate(ctx, sessionID); err != nil {
			return err
		}
		ses, err := q.GetPartnerSession(ctx, db.GetPartnerSessionParams{ID: sessionID, PartnerID: pid})
		if err != nil {
			return err
		}
		if ses.Status != "scheduled" {
			return errf(http.StatusConflict, "session_not_scheduled", "This session isn't scheduled")
		}
		if err := livePublishing(c, q, ses.EventStatus); err != nil {
			return err
		}
		rate, err := h.gstRate(c, q, req.GSTRateBps, ses.EventCategory, nil)
		if err != nil {
			return err
		}
		start, end, err := req.window(ses)
		if err != nil {
			return err
		}
		quota, err := h.quota(c, q, ses, req, uuid.Nil)
		if err != nil {
			return err
		}
		perOrder := req.PerOrderMax
		if perOrder == 0 {
			perOrder = 10
		}
		p := db.CreateTicketTypeParams{
			SessionID: sessionID, PartnerID: pid, Name: strings.TrimSpace(req.Name), Description: strings.TrimSpace(req.Description),
			PricePaise: req.PricePaise, GstRateBps: rate, Quota: quota, PerOrderMax: perOrder,
			SaleStartsAt: start, SaleEndsAt: end, Sort: req.Sort,
		}
		if ses.SeatingMode == "seated" {
			p.ScreenID, p.SeatCategory = ses.ScreenID, req.SeatCategory
		}
		if tt, err = q.CreateTicketType(ctx, p); err != nil {
			return err
		}
		return h.audit(c, q, "ticket_type.create", "ticket_type", tt.ID.String(), map[string]any{"session_id": sessionID, "price_paise": tt.PricePaise})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpx.NotFound(c)
	case isUnique(err):
		httpx.Fail(c, http.StatusConflict, "ticket_type_exists", "This session already has a ticket type with this name or seat category")
	case err != nil:
		fail(c, err)
	default:
		c.JSON(http.StatusCreated, gin.H{"ticket_type": tt})
	}
}

// quota: GA types take the quota given (within the venue's capacity, if
// set); seated types are as many as the layout has seats in the category.
func (h *Handler) quota(c *gin.Context, q *db.Queries, ses db.GetPartnerSessionRow, req ticketTypeReq, self uuid.UUID) (int32, error) {
	ctx := c.Request.Context()
	if ses.SeatingMode == "seated" {
		if req.SeatCategory == nil {
			return 0, errf(http.StatusBadRequest, "seat_category_required", "Pick the seat category this ticket type is for")
		}
		n, err := q.CountSeatsInCategory(ctx, db.CountSeatsInCategoryParams{ScreenID: *ses.ScreenID, Category: *req.SeatCategory})
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, errf(http.StatusBadRequest, "seat_category_invalid", "This layout has no seats in that category")
		}
		return n, nil
	}
	if req.SeatCategory != nil {
		return 0, errf(http.StatusBadRequest, "seat_category_invalid", "General admission tickets have no seat category")
	}
	if req.Quota < 1 {
		return 0, errf(http.StatusBadRequest, "quota_required", "Set how many tickets of this type are for sale")
	}
	if ses.VenueCapacity != nil {
		others, err := q.SumGAQuota(ctx, db.SumGAQuotaParams{SessionID: ses.ID, ExcludeID: self})
		if err != nil {
			return 0, err
		}
		if others+req.Quota > *ses.VenueCapacity {
			return 0, errf(http.StatusBadRequest, "over_capacity",
				fmt.Sprintf("Ticket quotas would exceed the venue's capacity of %d (other types: %d)", *ses.VenueCapacity, others))
		}
	}
	return req.Quota, nil
}

// PUT /api/v1/partner/:partnerId/ticket-types/:ticketTypeId
// A price or GST rate change applies to new holds only: existing holds and
// sold tickets keep the values copied when they were held.
func (h *Handler) UpdateTicketType(c *gin.Context) {
	id, ok := uuidParam(c, "ticketTypeId")
	if !ok {
		return
	}
	var req ticketTypeReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	var tt db.TicketType
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		cur, err := q.GetPartnerTicketTypeForUpdate(ctx, db.GetPartnerTicketTypeForUpdateParams{ID: id, PartnerID: pid})
		if err != nil {
			return err
		}
		ses, err := q.GetPartnerSession(ctx, db.GetPartnerSessionParams{ID: cur.SessionID, PartnerID: pid})
		if err != nil {
			return err
		}
		if err := livePublishing(c, q, ses.EventStatus); err != nil {
			return err
		}
		rate, err := h.gstRate(c, q, req.GSTRateBps, ses.EventCategory, &cur.GstRateBps)
		if err != nil {
			return err
		}
		if req.SaleStartsAt == nil {
			req.SaleStartsAt = &cur.SaleStartsAt
		}
		if req.SaleEndsAt == nil {
			req.SaleEndsAt = &cur.SaleEndsAt
		}
		start, end, err := req.window(ses)
		if err != nil {
			return err
		}
		req.SeatCategory = cur.SeatCategory // a type's seat category can't change
		quota := cur.Quota
		if ses.SeatingMode == "ga" {
			if quota, err = h.quota(c, q, ses, req, id); err != nil {
				return err
			}
			if quota < cur.Sold+cur.Reserved {
				return errf(http.StatusConflict, "quota_below_sold",
					fmt.Sprintf("%d tickets are sold or held; the quota can't go below that", cur.Sold+cur.Reserved))
			}
		}
		perOrder, status := req.PerOrderMax, req.Status
		if perOrder == 0 {
			perOrder = cur.PerOrderMax
		}
		if status == "" {
			status = cur.Status
		}
		if tt, err = q.UpdateTicketType(ctx, db.UpdateTicketTypeParams{
			ID: id, Name: strings.TrimSpace(req.Name), Description: strings.TrimSpace(req.Description), PricePaise: req.PricePaise,
			GstRateBps: rate, Quota: quota, PerOrderMax: perOrder, SaleStartsAt: start, SaleEndsAt: end, Sort: req.Sort, Status: status,
		}); err != nil {
			return err
		}
		return h.audit(c, q, "ticket_type.update", "ticket_type", id.String(), map[string]any{
			"price_paise":  map[string]int64{"from": cur.PricePaise, "to": tt.PricePaise},
			"gst_rate_bps": map[string]int32{"from": cur.GstRateBps, "to": tt.GstRateBps}})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpx.NotFound(c)
	case isUnique(err):
		httpx.Fail(c, http.StatusConflict, "ticket_type_exists", "This session already has a ticket type with this name")
	case err != nil:
		fail(c, err)
	default:
		c.JSON(http.StatusOK, gin.H{"ticket_type": tt})
	}
}

// ---------- attendee CSV ----------

// mask keeps the last 4 characters and replaces the rest with '*'.
func mask(s string) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= 4 {
		return string(r)
	}
	return strings.Repeat("*", len(r)-4) + string(r[len(r)-4:])
}

// GET /api/v1/partner/:partnerId/sessions/:sessionId/attendees.csv
// One row per ticket. Names and phone numbers are masked except their last 4
// characters.
func (h *Handler) AttendeesCSV(c *gin.Context) {
	id, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	ses, err := h.q.GetPartnerSession(ctx, db.GetPartnerSessionParams{ID: id, PartnerID: pid})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows, err := h.q.ListSessionAttendees(ctx, db.ListSessionAttendeesParams{SessionID: id, PartnerID: pid})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	name := fmt.Sprintf("attendees-%s.csv", ses.StartsAt.In(ist).Format("2006-01-02-1504"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+name+`"`)
	c.Header("Cache-Control", "no-store")
	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"booking_code", "ticket", "ticket_type", "name", "phone", "status", "checked_in_at"})
	for _, r := range rows {
		at := ""
		if r.CheckedInAt != nil {
			at = r.CheckedInAt.In(ist).Format("2006-01-02 15:04")
		}
		_ = w.Write([]string{r.Code, r.SeatLabel, r.TicketType, mask(r.Name), mask(r.Phone), r.TicketStatus, at})
	}
	w.Flush()
}

var ist = time.FixedZone("IST", 5*3600+1800)
