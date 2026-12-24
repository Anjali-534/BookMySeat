package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

// Public handlers read only the events table (approved content): a pending
// revision is never visible here.

// GET /api/v1/event-categories
func (h *Handler) Categories(c *gin.Context) {
	rows, err := h.q.ListEventCategories(c.Request.Context(), true)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.JSON(http.StatusOK, gin.H{"categories": rows})
}

// GET /api/v1/gst-rates  (active rates, for the partner ticket type form)
func (h *Handler) GSTRates(c *gin.Context) {
	rows, err := h.q.ListGSTRates(c.Request.Context())
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	out := rows[:0]
	for _, r := range rows {
		if r.Active {
			out = append(out, r)
		}
	}
	c.JSON(http.StatusOK, gin.H{"gst_rates": out})
}

// dateRange turns ?when=today|weekend|date&date=YYYY-MM-DD into [from, to)
// in IST. Default: the next 60 days.
func dateRange(when, date string, now time.Time) (time.Time, time.Time, error) {
	n := now.In(ist)
	midnight := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, ist)
	switch when {
	case "", "all":
		return now, now.AddDate(0, 0, 60), nil
	case "today":
		return now, midnight.AddDate(0, 0, 1), nil
	case "weekend":
		// Saturday 00:00 to Monday 00:00; on a weekend, from now.
		daysToSat := (int(time.Saturday) - int(n.Weekday()) + 7) % 7
		if n.Weekday() == time.Sunday {
			daysToSat = -1
		}
		sat := midnight.AddDate(0, 0, daysToSat)
		from := sat
		if from.Before(now) {
			from = now
		}
		return from, sat.AddDate(0, 0, 2), nil
	case "date":
		d, err := time.ParseInLocation(time.DateOnly, date, ist)
		if err != nil {
			return now, now, errors.New("date must be YYYY-MM-DD")
		}
		return d, d.AddDate(0, 0, 1), nil
	}
	return now, now, errors.New("when must be today, weekend or date")
}

// GET /api/v1/cities/:slug/events?category=comedy&when=today|weekend|date&date=2026-12-31
func (h *Handler) CityEvents(c *gin.Context) {
	ctx := c.Request.Context()
	city, err := h.q.GetCityBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	from, to, err := dateRange(c.Query("when"), c.Query("date"), time.Now())
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "date_invalid", err.Error())
		return
	}
	var cat *string
	if s := c.Query("category"); s != "" {
		cat = &s
	}
	rows, err := h.q.ListCityEvents(ctx, db.ListCityEventsParams{CityID: city.ID, FromTs: from, ToTs: to, Category: cat})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cats, err := h.q.ListEventCategories(ctx, true)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"city": city, "events": rows, "categories": cats})
}

// GET /api/v1/cities/:slug/home  (banners per vertical + featured events)
func (h *Handler) CityHome(c *gin.Context) {
	ctx := c.Request.Context()
	city, err := h.q.GetCityBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	banners, err := h.q.ListActiveBanners(ctx, &city.ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	featured, err := h.q.ListFeaturedEvents(ctx, city.ID)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	byVertical := map[string][]db.ListActiveBannersRow{"movies": {}, "events": {}, "restaurants": {}}
	for _, b := range banners {
		byVertical[b.Vertical] = append(byVertical[b.Vertical], b)
	}
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, gin.H{"city": city, "banners": byVertical, "featured_events": featured})
}

func mapURL(name, address string, lat, lng *float64) string {
	q := name + ", " + address
	if lat != nil && lng != nil {
		q = fmt.Sprintf("%.6f,%.6f", *lat, *lng)
	}
	return "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(q)
}

type publicSession struct {
	ID                 uuid.UUID       `json:"id"`
	StartsAt           time.Time       `json:"starts_at"`
	EndsAt             time.Time       `json:"ends_at"`
	SeatingMode        string          `json:"seating_mode"`
	VenueID            uuid.UUID       `json:"venue_id"`
	VenueName          string          `json:"venue_name"`
	VenueAddress       string          `json:"venue_address"`
	MapURL             string          `json:"map_url"`
	CitySlug           string          `json:"city_slug"`
	ScreenName         *string         `json:"screen_name"`
	MinPricePaise      int64           `json:"min_price_paise"`
	Remaining          int32           `json:"remaining"`
	CancellationPolicy json.RawMessage `json:"cancellation_policy"`
}

// GET /api/v1/events/:slug?city=noida
func (h *Handler) GetPublicEvent(c *gin.Context) {
	ctx := c.Request.Context()
	ev, err := h.q.GetPublishedEventBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var cityID *uuid.UUID
	if slug := c.Query("city"); slug != "" {
		if city, err := h.q.GetCityBySlug(ctx, slug); err == nil {
			cityID = &city.ID
		}
	}
	rows, err := h.q.ListPublicSessions(ctx, db.ListPublicSessionsParams{EventID: ev.ID, CityID: cityID})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	sessions := make([]publicSession, len(rows))
	for i, r := range rows {
		sessions[i] = publicSession{ID: r.ID, StartsAt: r.StartsAt, EndsAt: r.EndsAt, SeatingMode: r.SeatingMode,
			VenueID: r.VenueID, VenueName: r.VenueName, VenueAddress: r.VenueAddress, MapURL: mapURL(r.VenueName, r.VenueAddress, r.Lat, r.Lng),
			CitySlug: r.CitySlug, ScreenName: r.ScreenName, MinPricePaise: r.MinPricePaise, Remaining: r.Remaining,
			CancellationPolicy: r.CancellationPolicy}
	}
	var lineup []LineupEntry
	_ = json.Unmarshal(ev.Lineup, &lineup)
	if lineup == nil {
		lineup = []LineupEntry{}
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"event": gin.H{
		"id": ev.ID, "slug": ev.Slug, "title": ev.Title, "category": ev.Category, "category_name": ev.CategoryName,
		"description": ev.Description, "lineup": lineup, "language": ev.Language, "age_limit": ev.AgeLimit,
		"duration_min": ev.DurationMin, "terms": ev.Terms, "poster_url": ev.PosterUrl, "banner_url": ev.BannerUrl,
	}, "sessions": sessions})
}

type publicTicketType struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	SeatCategory *string   `json:"seat_category"`
	PerOrderMax  int32     `json:"per_order_max"`
	OnSale       bool      `json:"on_sale"`
	SaleStartsAt time.Time `json:"sale_starts_at"`
	SaleEndsAt   time.Time `json:"sale_ends_at"`
	Remaining    int32     `json:"remaining"`
	pricing.PriceSplit
}

// GET /api/v1/sessions/:sessionId  (ticket types with remaining counts and the GST split)
func (h *Handler) GetPublicSession(c *gin.Context) {
	id, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	s, err := h.q.GetSessionDetail(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (s.PartnerStatus != "approved" || s.EventStatus != "published")) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	rows, err := h.q.ListPublicTicketTypes(ctx, id)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	types := make([]publicTicketType, len(rows))
	for i, r := range rows {
		t, g := pricing.Line{Price: r.PricePaise, GSTBps: int(r.GstRateBps)}.Split()
		types[i] = publicTicketType{ID: r.ID, Name: r.Name, Description: r.Description, SeatCategory: r.SeatCategory,
			PerOrderMax: r.PerOrderMax, OnSale: r.OnSale, SaleStartsAt: r.SaleStartsAt, SaleEndsAt: r.SaleEndsAt,
			Remaining:  max(r.Remaining, 0),
			PriceSplit: pricing.PriceSplit{Price: r.PricePaise, Taxable: t, GST: g, GSTRateBps: int(r.GstRateBps)}}
	}
	var policy booking.CancellationPolicy
	_ = json.Unmarshal(s.CancellationPolicy, &policy)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"session": gin.H{
		"id": s.ID, "event_id": s.EventID, "event_slug": s.EventSlug, "event_title": s.EventTitle, "category": s.Category,
		"age_limit": s.AgeLimit, "language": s.Language, "poster_url": s.PosterUrl, "terms": s.Terms,
		"starts_at": s.StartsAt, "ends_at": s.EndsAt, "seating_mode": s.SeatingMode, "status": s.Status,
		"bookable": s.Status == "scheduled" && s.StartsAt.After(time.Now()),
		"venue_id": s.VenueID, "venue_name": s.VenueName, "venue_address": s.VenueAddress,
		"map_url": mapURL(s.VenueName, s.VenueAddress, s.Lat, s.Lng), "screen_name": s.ScreenName,
		"city_slug": s.CitySlug, "city_name": s.CityName, "convenience_fee_paise": s.ConvenienceFeePaise,
		"cancellation_policy": gin.H{"tiers": policy.Sorted()},
	}, "ticket_types": types})
}
