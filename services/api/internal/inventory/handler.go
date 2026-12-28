// Package inventory is the partner side of movies: venues, screens (seat
// layouts), show scheduling, gate check-in and settlements, plus the admin
// partner controls. Every query is scoped by httpx.PartnerID(c), which
// mw.RequirePartner resolved from the URL after checking membership.
package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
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
	"github.com/Anjali-534/bookmyseat/services/api/internal/tickets"
)

type Handler struct {
	pool       *pgxpool.Pool
	q          *db.Queries
	bookings   *booking.Service
	cleanupGap time.Duration
	signer     *tickets.Signer
}

func NewHandler(pool *pgxpool.Pool, bookings *booking.Service, cleanupGap time.Duration, signer *tickets.Signer) *Handler {
	return &Handler{pool: pool, q: db.New(pool), bookings: bookings, cleanupGap: cleanupGap, signer: signer}
}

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

// requireApproved stops pending/rejected partners from going live.
func (h *Handler) requireApproved(c *gin.Context) bool {
	t, err := h.q.GetPartnerTerms(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return false
	}
	if t.Status != "approved" {
		httpx.Fail(c, http.StatusForbidden, "partner_not_approved", "Your account must be approved before you can do this")
		return false
	}
	return true
}

func (h *Handler) audit(c *gin.Context, q *db.Queries, action, entity, id string, data any) error {
	b, _ := json.Marshal(data)
	uid := httpx.UserID(c)
	return q.InsertAudit(c.Request.Context(), db.InsertAuditParams{
		ActorUserID: &uid, Action: action, Entity: entity, EntityID: &id, Data: b,
		RequestID: httpx.Ptr(c.GetString(httpx.CtxRequestID)),
	})
}

// ---------- venues ----------

type venueReq struct {
	CityID    uuid.UUID `json:"city_id" binding:"required"`
	Name      string    `json:"name" binding:"required,min=2,max=120"`
	Address   string    `json:"address" binding:"max=300"`
	VenueType string    `json:"venue_type" binding:"omitempty,oneof=cinema event_venue restaurant other"` // default cinema
	Capacity  *int32    `json:"capacity" binding:"omitempty,min=1,max=200000"`
	Lat       *float64  `json:"lat" binding:"omitempty,min=-90,max=90"`   // for the map link
	Lng       *float64  `json:"lng" binding:"omitempty,min=-180,max=180"` // (else an address search)
}

// POST /api/v1/partner/:partnerId/venues
func (h *Handler) CreateVenue(c *gin.Context) {
	var req venueReq
	if !httpx.BindJSON(c, &req) || !h.requireApproved(c) {
		return
	}
	ctx := c.Request.Context()
	ok, err := h.q.CityExists(ctx, req.CityID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if !ok {
		httpx.Fail(c, http.StatusBadRequest, "city_invalid", "Unknown city")
		return
	}
	if req.VenueType == "" {
		req.VenueType = "cinema"
	}
	if (req.Lat == nil) != (req.Lng == nil) {
		httpx.Fail(c, http.StatusBadRequest, "location_invalid", "Send both lat and lng, or neither")
		return
	}
	v, err := h.q.CreateVenue(ctx, db.CreateVenueParams{
		PartnerID: httpx.PartnerID(c), CityID: req.CityID, Name: strings.TrimSpace(req.Name), Address: strings.TrimSpace(req.Address),
		VenueType: req.VenueType, Capacity: req.Capacity, Lat: req.Lat, Lng: req.Lng,
	})
	if isUnique(err) {
		httpx.Fail(c, http.StatusConflict, "venue_exists", "You already have a venue with this name")
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"venue": v})
}

// GET /api/v1/partner/:partnerId/venues
func (h *Handler) ListVenues(c *gin.Context) {
	rows, err := h.q.ListVenues(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"venues": rows})
}

// ---------- screens ----------

type screenReq struct {
	Name string    `json:"name" binding:"required,min=1,max=60"`
	Rows []RowSpec `json:"rows" binding:"required,min=1,max=30,dive"`
	// The layout's seat categories (1-8). Omitted: Classic, Premium, Recliner.
	Categories []CategorySpec `json:"categories" binding:"omitempty,max=8,dive"`
}

// POST /api/v1/partner/:partnerId/venues/:venueId/screens
func (h *Handler) CreateScreen(c *gin.Context) {
	venueID, ok := uuidParam(c, "venueId")
	if !ok {
		return
	}
	var req screenReq
	if !httpx.BindJSON(c, &req) || !h.requireApproved(c) {
		return
	}
	if len(req.Categories) == 0 {
		req.Categories = slices.Clone(DefaultCategories)
	}
	seats, err := BuildLayout(req.Rows, req.Categories)
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "layout_invalid", err.Error())
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	var sc db.Screen
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.GetVenue(ctx, db.GetVenueParams{ID: venueID, PartnerID: pid}); err != nil {
			return err
		}
		sc, err = q.CreateScreen(ctx, db.CreateScreenParams{VenueID: venueID, PartnerID: pid, Name: strings.TrimSpace(req.Name), SeatCount: int32(len(seats))})
		if err != nil {
			return err
		}
		for _, cat := range req.Categories {
			if err := q.UpsertLayoutCategory(ctx, db.UpsertLayoutCategoryParams{ScreenID: sc.ID, ID: cat.ID, Name: cat.Name,
				Colour: cat.Colour, Sort: int32(cat.Sort)}); err != nil {
				return err
			}
		}
		rows := make([]db.InsertSeatsParams, len(seats))
		for i, s := range seats {
			rows[i] = db.InsertSeatsParams{ScreenID: sc.ID, RowLabel: s.RowLabel, SeatNumber: int32(s.SeatNumber),
				RowIndex: int32(s.RowIndex), ColIndex: int32(s.ColIndex), Category: s.Category}
		}
		_, err = q.InsertSeats(ctx, rows)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpx.NotFound(c)
	case isUnique(err):
		httpx.Fail(c, http.StatusConflict, "screen_exists", "This venue already has a screen with this name")
	case err != nil:
		httpx.Internal(c, err)
	default:
		c.JSON(http.StatusCreated, gin.H{"screen": sc})
	}
}

// GET /api/v1/partner/:partnerId/screens
func (h *Handler) ListScreens(c *gin.Context) {
	rows, err := h.q.ListScreens(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"screens": rows})
}

// GET /api/v1/partner/:partnerId/screens/:screenId
func (h *Handler) GetScreen(c *gin.Context) {
	id, ok := uuidParam(c, "screenId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	sc, err := h.q.GetScreen(ctx, db.GetScreenParams{ID: id, PartnerID: httpx.PartnerID(c)})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	seats, err := h.q.ListScreenSeats(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cats, err := h.q.ListLayoutCategories(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"screen": sc, "seats": seats, "categories": cats})
}

type categoriesReq struct {
	Categories []CategorySpec `json:"categories" binding:"required,min=1,max=8,dive"`
}

// PUT /api/v1/partner/:partnerId/screens/:screenId/categories
// Replaces the layout's category list: rename, recolour, reorder, add, or
// remove a category no seat or ticket type uses. A seat's category is always
// one of its layout's categories (seats has a foreign key to
// layout_categories), so removing a category in use is refused.
func (h *Handler) PutCategories(c *gin.Context) {
	id, ok := uuidParam(c, "screenId")
	if !ok {
		return
	}
	var req categoriesReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := ValidateCategories(req.Categories); err != nil {
		httpx.Fail(c, http.StatusBadRequest, "categories_invalid", err.Error())
		return
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		if _, err := q.LockScreen(ctx, db.LockScreenParams{ID: id, PartnerID: pid}); err != nil {
			return err
		}
		cur, err := q.ListLayoutCategories(ctx, id)
		if err != nil {
			return err
		}
		keep := map[string]bool{}
		for _, cat := range req.Categories {
			keep[cat.ID] = true
			if err := q.UpsertLayoutCategory(ctx, db.UpsertLayoutCategoryParams{ScreenID: id, ID: cat.ID, Name: cat.Name,
				Colour: cat.Colour, Sort: int32(cat.Sort)}); err != nil {
				return err
			}
		}
		for _, cat := range cur {
			if keep[cat.ID] {
				continue
			}
			if cat.SeatCount > 0 {
				return &booking.Error{Status: http.StatusConflict, Code: "category_in_use",
					Message: fmt.Sprintf("%s still has %d seats; it can be renamed but not removed", cat.Name, cat.SeatCount)}
			}
			if _, err := q.DeleteLayoutCategory(ctx, db.DeleteLayoutCategoryParams{ScreenID: id, ID: cat.ID}); err != nil {
				if isFK(err) {
					return &booking.Error{Status: http.StatusConflict, Code: "category_in_use", Message: cat.Name + " is used by a ticket type"}
				}
				return err
			}
		}
		return h.audit(c, q, "screen.categories", "screen", id.String(), req.Categories)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		booking.Fail(c, err)
		return
	}
	h.GetScreen(c)
}

func isFK(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23503"
}

// ---------- shows ----------

var showFormats = []string{"2D", "3D", "IMAX 2D", "IMAX 3D", "4DX"}

type showReq struct {
	ScreenID uuid.UUID        `json:"screen_id" binding:"required"`
	MovieID  uuid.UUID        `json:"movie_id" binding:"required"`
	StartsAt time.Time        `json:"starts_at" binding:"required"`
	Language string           `json:"language" binding:"required,min=2,max=30"`
	Format   string           `json:"format" binding:"required"`
	Prices   map[string]int64 `json:"prices" binding:"required,min=1"` // category → GST-inclusive paise
}

// Intermission + ads + exit, added to the movie's runtime.
const showOverhead = 20 * time.Minute

// POST /api/v1/partner/:partnerId/shows
func (h *Handler) CreateShow(c *gin.Context) {
	var req showReq
	if !httpx.BindJSON(c, &req) || !h.requireApproved(c) {
		return
	}
	if !slices.Contains(showFormats, req.Format) {
		httpx.Fail(c, http.StatusBadRequest, "format_invalid", "Unknown format")
		return
	}
	now := time.Now()
	if req.StartsAt.Before(now.Add(30*time.Minute)) || req.StartsAt.After(now.AddDate(0, 0, 60)) {
		httpx.Fail(c, http.StatusBadRequest, "start_invalid", "Shows must start between 30 minutes and 60 days from now")
		return
	}
	for cat, p := range req.Prices {
		if p < 100 || p > 10_000_000 {
			httpx.Fail(c, http.StatusBadRequest, "price_invalid", "Prices must be between ₹1 and ₹1,00,000 ("+cat+")")
			return
		}
	}
	pid := httpx.PartnerID(c)
	ctx := c.Request.Context()
	var show db.Show
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		// A new show goes live immediately, so it needs approved KYC.
		if err := kyc.RequireVerified(ctx, q, pid); err != nil {
			return err
		}
		if _, err := q.LockScreen(ctx, db.LockScreenParams{ID: req.ScreenID, PartnerID: pid}); err != nil {
			return err
		}
		m, err := q.GetMovie(ctx, req.MovieID)
		if err != nil {
			return err
		}
		if m.Status != "active" {
			return &booking.Error{Status: http.StatusBadRequest, Code: "movie_inactive", Message: "This movie isn't available for scheduling"}
		}
		if len(m.Languages) > 0 && !slices.Contains(m.Languages, req.Language) {
			return &booking.Error{Status: http.StatusBadRequest, Code: "language_invalid", Message: "This movie isn't available in " + req.Language}
		}
		cats, err := q.ListScreenCategories(ctx, req.ScreenID)
		if err != nil {
			return err
		}
		for _, cat := range cats {
			if _, ok := req.Prices[cat]; !ok {
				return &booking.Error{Status: http.StatusBadRequest, Code: "price_missing", Message: "Set a price for " + cat + " seats"}
			}
		}
		// show_prices has no screen_id, so "a price is for one of the
		// layout's categories" is checked here (service layer).
		for cat := range req.Prices {
			if !slices.Contains(cats, cat) {
				return &booking.Error{Status: http.StatusBadRequest, Code: "price_invalid", Message: "This screen has no " + cat + " seats"}
			}
		}
		ends := req.StartsAt.Add(time.Duration(m.DurationMin)*time.Minute + showOverhead)
		n, err := q.CountOverlappingOnScreen(ctx, db.CountOverlappingOnScreenParams{
			ScreenID: req.ScreenID, WindowStart: req.StartsAt.Add(-h.cleanupGap), WindowEnd: ends.Add(h.cleanupGap),
		})
		if err != nil {
			return err
		}
		if n > 0 {
			return &booking.Error{Status: http.StatusConflict, Code: "show_overlap", Message: "Another show or event on this screen overlaps this time (including cleaning time)"}
		}
		uid := httpx.UserID(c)
		show, err = q.CreateShow(ctx, db.CreateShowParams{
			PartnerID: pid, ScreenID: req.ScreenID, MovieID: req.MovieID, StartsAt: req.StartsAt, EndsAt: ends,
			Language: req.Language, Format: req.Format, CreatedBy: &uid,
		})
		if err != nil {
			return err
		}
		for cat, p := range req.Prices {
			if err := q.InsertShowPrice(ctx, db.InsertShowPriceParams{ShowID: show.ID, Category: cat, PricePaise: p}); err != nil {
				return err
			}
		}
		if _, err := q.CreateShowSeats(ctx, db.CreateShowSeatsParams{ShowID: &show.ID, ScreenID: req.ScreenID}); err != nil {
			return err
		}
		return h.audit(c, q, "show.create", "show", show.ID.String(), map[string]any{"movie_id": req.MovieID, "starts_at": req.StartsAt})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, http.StatusBadRequest, "not_found", "Screen or movie not found")
		return
	}
	if err != nil {
		booking.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"show": show})
}

// GET /api/v1/partner/:partnerId/shows?from=2026-11-01
func (h *Handler) ListShows(c *gin.Context) {
	from := time.Now().Add(-24 * time.Hour)
	if s := c.Query("from"); s != "" {
		if d, err := time.Parse(time.DateOnly, s); err == nil {
			from = d
		}
	}
	rows, err := h.q.ListPartnerShows(c.Request.Context(), db.ListPartnerShowsParams{PartnerID: httpx.PartnerID(c), FromTs: from})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"shows": rows})
}

type cancelShowReq struct {
	Reason string `json:"reason" binding:"required,min=3,max=300"`
}

// POST /api/v1/partner/:partnerId/shows/:showId/cancel  [Idempotency-Key]
func (h *Handler) CancelShow(c *gin.Context) {
	id, ok := uuidParam(c, "showId")
	if !ok {
		return
	}
	var req cancelShowReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	pid := httpx.PartnerID(c)
	if err := h.bookings.CancelShow(c.Request.Context(), pid, id, req.Reason); err != nil {
		booking.Fail(c, err)
		return
	}
	_ = h.audit(c, h.q, "show.cancel", "show", id.String(), map[string]string{"reason": req.Reason})
	c.JSON(http.StatusOK, gin.H{"status": "cancelled", "message": "Show cancelled. Every customer is being refunded in full."})
}

// GET /api/v1/partner/:partnerId/shows/:showId/bookings
func (h *Handler) ShowBookings(c *gin.Context) {
	id, ok := uuidParam(c, "showId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	show, err := h.q.GetPartnerShow(ctx, db.GetPartnerShowParams{ID: id, PartnerID: pid})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows, err := h.q.ListShowBookingsForPartner(ctx, db.ListShowBookingsForPartnerParams{ShowID: id, PartnerID: pid})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"show": show, "bookings": rows})
}

// ---------- gate check-in ----------

// Scan results. Every processed scan returns 200 with one of these, so the
// gate UI can show a clear green/red screen; only a malformed request is 4xx.
const (
	ScanValid       = "valid"
	ScanAlreadyUsed = "already_used"
	ScanInvalid     = "invalid"
	ScanWrongVenue  = "wrong_venue"
	ScanWrongDate   = "wrong_show_date"
	// ScanConfirm: a typed booking code passed every check; nothing is
	// admitted yet. The response lists the seats; the gate shows them and
	// sends them back as ticket_ids when staff tap Confirm.
	ScanConfirm = "confirm"
)

type checkinReq struct {
	// A scanned seat QR token (base64url) or a typed booking code.
	Code string `json:"code" binding:"required,min=6,max=1024"`
	// The venue this gate is at. Optional; when set, tickets for the
	// partner's other venues are refused as wrong_venue.
	VenueID *uuid.UUID `json:"venue_id"`
	// Typed codes only: the seats shown in the "confirm" response, sent back
	// when gate staff tap Confirm. Only these seats are admitted.
	TicketIDs []uuid.UUID `json:"ticket_ids" binding:"omitempty,max=20"`
}

var istZone = time.FixedZone("IST", 19800)

func scan(c *gin.Context, result, msg string, booking any) {
	c.JSON(http.StatusOK, gin.H{"result": result, "message": msg, "booking": booking})
}

// POST /api/v1/partner/:partnerId/checkin  (any partner role, incl. gate staff)
//
// A QR is one seat's ticket: its Ed25519 signature is verified first (a forged
// or edited QR never reaches the database), then the ticket is looked up and
// joined to its booking/show/venue, and admitted with one atomic
// UPDATE booking_items ... WHERE ticket_status = 'valid'.
// A typed booking code admits every seat of that booking that is still valid.
func (h *Handler) CheckIn(c *gin.Context) {
	var req checkinReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	raw := strings.TrimSpace(req.Code)
	if tickets.LooksLikeToken(raw) {
		h.checkInTicket(c, raw, req.VenueID)
		return
	}
	h.checkInCode(c, strings.ToUpper(strings.ReplaceAll(raw, " ", "")), req.VenueID, req.TicketIDs)
}

func istTime(t time.Time) string { return t.In(istZone).Format("3:04 PM") }

func isToday(t time.Time) bool {
	return t.In(istZone).Format(time.DateOnly) == time.Now().In(istZone).Format(time.DateOnly)
}

func (h *Handler) checkInTicket(c *gin.Context, token string, gateVenue *uuid.UUID) {
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	claims, err := h.signer.Verify(token)
	if err != nil {
		scan(c, ScanInvalid, "This QR code isn't a valid ticket", nil)
		return
	}
	t, err := h.q.GetTicketForCheckin(ctx, claims.TicketID)
	if errors.Is(err, pgx.ErrNoRows) {
		scan(c, ScanInvalid, "This ticket doesn't exist", nil)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if t.PartnerID == nil || *t.PartnerID != pid {
		// Another partner's ticket: say so, but reveal nothing about it.
		scan(c, ScanWrongVenue, "This ticket is for a different venue", nil)
		return
	}
	view := gin.H{"code": t.Code, "vertical": t.Vertical, "title": t.Title, "movie_title": t.Title, "screen_name": t.HallName,
		"venue_name": t.VenueName, "seats": t.SeatLabel, "seat_count": 1, "starts_at": t.StartsAt, "checked_in_at": t.CheckedInAt}
	label := ticketLabel(t.ItemType, t.SeatLabel)
	h.addReservation(ctx, view, t.Vertical, t.BookingID)
	if gateVenue != nil && *gateVenue != t.VenueID {
		scan(c, ScanWrongVenue, "This ticket is for "+t.VenueName, view)
		return
	}
	switch t.TicketStatus {
	case "used":
		at := "earlier"
		if t.CheckedInAt != nil {
			at = istTime(*t.CheckedInAt)
		}
		scan(c, ScanAlreadyUsed, label+" already used at "+at, view)
		return
	case "void":
		scan(c, ScanInvalid, "This booking was cancelled", view)
		return
	case "none":
		scan(c, ScanInvalid, "This booking isn't paid", view)
		return
	}
	if !isToday(t.StartsAt) {
		scan(c, ScanWrongDate, "This ticket is for "+t.StartsAt.In(istZone).Format("Mon 2 Jan, 3:04 PM"), view)
		return
	}
	if claims.Expired(time.Now()) {
		scan(c, ScanInvalid, "This QR has expired", view)
		return
	}

	uid := httpx.UserID(c)
	var at *time.Time
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var err error
		if at, err = q.CheckInTicket(ctx, db.CheckInTicketParams{ID: t.TicketID, PartnerID: pid, By: &uid}); err != nil {
			return err
		}
		if t.Vertical == booking.VerticalRestaurant { // the guest has arrived
			return q.MarkReservationArrivedByCheckin(ctx, db.MarkReservationArrivedByCheckinParams{BookingID: t.BookingID, By: &uid})
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Another gate admitted it a moment ago (or it was just cancelled).
		again, err := h.q.GetTicketForCheckin(ctx, t.TicketID)
		if err == nil && again.TicketStatus == "void" {
			scan(c, ScanInvalid, "This booking was cancelled", view)
			return
		}
		msg := label + " already used"
		if err == nil && again.CheckedInAt != nil {
			msg += " at " + istTime(*again.CheckedInAt)
			view["checked_in_at"] = again.CheckedInAt
		}
		scan(c, ScanAlreadyUsed, msg, view)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	view["checked_in_at"] = at
	if t.Vertical == booking.VerticalRestaurant {
		h.addReservation(ctx, view, t.Vertical, t.BookingID)
		scan(c, ScanValid, "Guest arrived · "+label, view)
		return
	}
	scan(c, ScanValid, "Admit 1 · "+label, view)
}

// addReservation adds the party, status and request of a restaurant
// reservation to a scan result, so the gate can offer Seated / No-show.
func (h *Handler) addReservation(ctx context.Context, view gin.H, vertical string, bookingID uuid.UUID) {
	if vertical != booking.VerticalRestaurant {
		return
	}
	r, err := h.q.GetReservationForBooking(ctx, bookingID)
	if err != nil {
		return
	}
	view["reservation"] = gin.H{"booking_id": bookingID, "party_size": r.PartySize, "status": r.Status,
		"special_request": r.SpecialRequest, "mode": r.Mode}
}

// ticketLabel names a ticket at the gate: "Seat A1", or the GA ticket's
// label ("Early Bird 2").
func ticketLabel(itemType, label string) string {
	if itemType == "ga_ticket" || itemType == "reservation" {
		return label
	}
	return "Seat " + label
}

// checkInCode is the typed-code fallback, in two steps. Without ticketIDs it
// runs every check and answers "confirm" with the seats still valid ("Admit 3
// · A1, A2, A3"), admitting nothing. With ticketIDs (staff tapped Confirm) it
// runs the checks again and admits exactly those seats that are still valid.
func (h *Handler) checkInCode(c *gin.Context, code string, gateVenue *uuid.UUID, ticketIDs []uuid.UUID) {
	ctx := c.Request.Context()
	pid := httpx.PartnerID(c)
	b, err := h.q.GetBookingForCheckin(ctx, db.GetBookingForCheckinParams{PartnerID: pid, Code: &code})
	if errors.Is(err, pgx.ErrNoRows) {
		scan(c, ScanInvalid, "No ticket with this code at your venues", nil)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	view := gin.H{"code": b.Code, "vertical": b.Vertical, "title": b.Title, "movie_title": b.Title, "screen_name": b.HallName,
		"venue_name": b.VenueName, "seats": b.Seats, "seat_count": b.SeatCount, "starts_at": b.StartsAt, "checked_in_at": b.CheckedInAt}
	h.addReservation(ctx, view, b.Vertical, b.ID)
	if gateVenue != nil && *gateVenue != b.VenueID {
		scan(c, ScanWrongVenue, "This ticket is for "+b.VenueName, view)
		return
	}
	switch b.TicketStatus {
	case "void":
		scan(c, ScanInvalid, "This booking was cancelled", view)
		return
	case "none":
		scan(c, ScanInvalid, "This booking isn't paid", view)
		return
	}
	alreadyUsed := func() bool {
		seats, err := h.q.ListBookingItems(ctx, b.ID)
		if err != nil {
			return false
		}
		var last *time.Time
		for _, st := range seats {
			if st.TicketStatus == "valid" {
				return false
			}
			if st.CheckedInAt != nil && (last == nil || st.CheckedInAt.After(*last)) {
				last = st.CheckedInAt
			}
		}
		msg := "Already used"
		if last != nil {
			msg += " at " + istTime(*last)
			view["checked_in_at"] = last
		}
		scan(c, ScanAlreadyUsed, msg, view)
		return true
	}
	if alreadyUsed() {
		return
	}
	if !isToday(b.StartsAt) {
		scan(c, ScanWrongDate, "This ticket is for "+b.StartsAt.In(istZone).Format("Mon 2 Jan, 3:04 PM"), view)
		return
	}

	if len(ticketIDs) == 0 {
		valid, err := h.q.ListValidTicketsForBooking(ctx, b.ID)
		if err != nil {
			httpx.Internal(c, err)
			return
		}
		if len(valid) == 0 { // every seat was scanned a moment ago
			alreadyUsed()
			return
		}
		list := make([]gin.H, len(valid))
		labels := make([]string, len(valid))
		for i, v := range valid {
			list[i] = gin.H{"ticket_id": v.ID, "seat_label": v.SeatLabel}
			labels[i] = v.SeatLabel
		}
		view["seats"] = strings.Join(labels, ", ")
		view["seat_count"] = len(valid)
		c.JSON(http.StatusOK, gin.H{"result": ScanConfirm, "booking": view, "tickets": list,
			"message": fmt.Sprintf("Admit %d · %s", len(valid), strings.Join(labels, ", "))})
		return
	}

	uid := httpx.UserID(c)
	var admitted []db.CheckInBookingSeatsRow
	err = pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var err error
		if admitted, err = q.CheckInBookingSeats(ctx, db.CheckInBookingSeatsParams{BookingID: b.ID, TicketIds: ticketIDs, PartnerID: pid, By: &uid}); err != nil {
			return err
		}
		if len(admitted) > 0 && b.Vertical == booking.VerticalRestaurant {
			return q.MarkReservationArrivedByCheckin(ctx, db.MarkReservationArrivedByCheckinParams{BookingID: b.ID, By: &uid})
		}
		return nil
	})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if len(admitted) == 0 {
		if alreadyUsed() { // every seat was scanned in between
			return
		}
		scan(c, ScanAlreadyUsed, "These seats were already admitted", view)
		return
	}
	labels := make([]string, len(admitted))
	done := map[string]bool{}
	for i, a := range admitted {
		labels[i] = a.SeatLabel
		done[a.SeatLabel] = true
	}
	msg := fmt.Sprintf("Admit %d · %s", len(admitted), strings.Join(labels, ", "))
	// Name the listed seats of this booking that were scanned in between.
	if seats, err := h.q.ListBookingItems(ctx, b.ID); err == nil {
		listed := map[uuid.UUID]bool{}
		for _, id := range ticketIDs {
			listed[id] = true
		}
		var skipped []string
		for _, st := range seats {
			if listed[st.ID] && !done[st.SeatLabel] {
				skipped = append(skipped, st.SeatLabel)
			}
		}
		if len(skipped) > 0 {
			msg += " (" + strings.Join(skipped, ", ") + " already scanned)"
		}
	}
	view["seats"] = strings.Join(labels, ", ")
	view["seat_count"] = len(admitted)
	view["checked_in_at"] = admitted[0].CheckedInAt
	if b.Vertical == booking.VerticalRestaurant {
		h.addReservation(ctx, view, b.Vertical, b.ID)
		msg = "Guest arrived · " + strings.Join(labels, ", ")
	}
	scan(c, ScanValid, msg, view)
}

// GET /api/v1/partner/:partnerId/checkin/stats?venue_id=  (any role)
// "admitted / total" for each of today's shows and sessions at the venue.
func (h *Handler) CheckinStats(c *gin.Context) {
	venueID, err := uuid.Parse(c.Query("venue_id"))
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "venue_required", "Pass ?venue_id=")
		return
	}
	rows, err := h.q.AdmissionCounts(c.Request.Context(), db.AdmissionCountsParams{PartnerID: httpx.PartnerID(c), VenueID: venueID})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"sessions": rows})
}

// ---------- settlements ----------

// GET /api/v1/partner/:partnerId/settlements
func (h *Handler) Settlements(c *gin.Context) {
	rows, err := h.q.ListPartnerSettlements(c.Request.Context(), httpx.PartnerID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"settlements": rows})
}

// ---------- admin ----------

type partnerStatusReq struct {
	Status string  `json:"status" binding:"required,oneof=approved rejected suspended"`
	Reason *string `json:"reason" binding:"omitempty,max=300"`
}

// POST /api/v1/admin/partners/:id/status
func (h *Handler) AdminSetPartnerStatus(c *gin.Context) {
	id, ok := uuidParam(c, "id")
	if !ok {
		return
	}
	var req partnerStatusReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.Status != "approved" && (req.Reason == nil || strings.TrimSpace(*req.Reason) == "") {
		httpx.Fail(c, http.StatusBadRequest, "reason_required", "Give a reason the partner will see")
		return
	}
	ctx := c.Request.Context()
	var out db.SetPartnerStatusWithReasonRow
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var err error
		out, err = q.SetPartnerStatusWithReason(ctx, db.SetPartnerStatusWithReasonParams{ID: id, Status: req.Status, Reason: req.Reason})
		if err != nil {
			return err
		}
		return h.audit(c, q, "partner.status", "partner", id.String(), req)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"partner": out})
}

var linkedAccountRe = regexp.MustCompile(`^acc_[A-Za-z0-9]{6,32}$`)

type payoutReq struct {
	RazorpayAccountID *string `json:"razorpay_account_id"`
}

// PUT /api/v1/admin/partners/:id/payout  (Route linked account; null clears it)
func (h *Handler) AdminSetPayoutAccount(c *gin.Context) {
	id, ok := uuidParam(c, "id")
	if !ok {
		return
	}
	var req payoutReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.RazorpayAccountID != nil && !linkedAccountRe.MatchString(*req.RazorpayAccountID) {
		httpx.Fail(c, http.StatusBadRequest, "account_invalid", "Linked account ids look like acc_XXXXXXXXXXXXXX")
		return
	}
	ctx := c.Request.Context()
	if err := h.q.SetPartnerLinkedAccount(ctx, db.SetPartnerLinkedAccountParams{ID: id, AccountID: req.RazorpayAccountID}); err != nil {
		httpx.Internal(c, err)
		return
	}
	_ = h.audit(c, h.q, "partner.payout_account", "partner", id.String(), req)
	c.Status(http.StatusNoContent)
}

// GET /api/v1/admin/bookings?code=BKS...
func (h *Handler) AdminFindBooking(c *gin.Context) {
	code := strings.ToUpper(strings.TrimSpace(c.Query("code")))
	if code == "" {
		httpx.Fail(c, http.StatusBadRequest, "code_required", "Pass ?code=")
		return
	}
	b, err := h.q.GetBookingByCodeAdmin(c.Request.Context(), code)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	refunds, err := h.q.ListRefundsForBooking(c.Request.Context(), b.ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"booking": b, "refunds": refunds})
}

// GET /api/v1/admin/settlements
func (h *Handler) AdminSettlements(c *gin.Context) {
	rows, err := h.q.ListAllSettlements(c.Request.Context(), db.ListAllSettlementsParams{Lim: 200, Off: 0})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"settlements": rows})
}

type termsReq struct {
	CommissionBps       *int32 `json:"commission_bps" binding:"omitempty,min=0,max=3000"`
	ConvenienceFeePaise *int64 `json:"convenience_fee_paise" binding:"omitempty,min=0,max=20000"`
}

// PUT /api/v1/admin/partners/:id/terms  (commission % and per-ticket fee)
// Applies to bookings confirmed from now on; confirmed bookings keep the
// lines fixed at confirmation.
func (h *Handler) AdminSetPartnerTerms(c *gin.Context) {
	id, ok := uuidParam(c, "id")
	if !ok {
		return
	}
	var req termsReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	if req.CommissionBps == nil && req.ConvenienceFeePaise == nil {
		httpx.Fail(c, http.StatusBadRequest, "nothing_to_update", "Send commission_bps and/or convenience_fee_paise")
		return
	}
	ctx := c.Request.Context()
	var out db.UpdatePartnerTermsRow
	err := pgx.BeginFunc(ctx, h.pool, func(tx pgx.Tx) error {
		q := h.q.WithTx(tx)
		var err error
		out, err = q.UpdatePartnerTerms(ctx, db.UpdatePartnerTermsParams{ID: id, CommissionBps: req.CommissionBps, ConvenienceFeePaise: req.ConvenienceFeePaise})
		if err != nil {
			return err
		}
		return h.audit(c, q, "partner.terms", "partner", id.String(), req)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"partner": out})
}
