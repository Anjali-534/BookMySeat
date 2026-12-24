package restaurants

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
)

// Public handlers read only published restaurants (approved content): a
// pending revision is never visible here.

// GET /api/v1/cuisines
func (h *Handler) Cuisines(c *gin.Context) {
	rows, err := h.q.ListCuisines(c.Request.Context(), true)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=300")
	c.JSON(http.StatusOK, gin.H{"cuisines": rows})
}

// GET /api/v1/cities/:slug/restaurants?cuisine=&veg=1&cost_max=150000&tonight=1&party=2
// "tonight": a slot with room for the party today from 17:00 IST (or now)
// to midnight.
func (h *Handler) CityRestaurants(c *gin.Context) {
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
	p := db.ListCityRestaurantsParams{CityID: city.ID, VegOnly: c.Query("veg") == "1" || c.Query("veg") == "true",
		Tonight: c.Query("tonight") == "1" || c.Query("tonight") == "true", Party: 2}
	if s := c.Query("cuisine"); s != "" {
		p.Cuisine = &s
	}
	if s := c.Query("cost_max"); s != "" {
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil || v < 0 {
			httpx.Fail(c, http.StatusBadRequest, "cost_invalid", "cost_max is in paise")
			return
		}
		p.CostMax = &v
	}
	if s := c.Query("party"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 || v > 20 {
			httpx.Fail(c, http.StatusBadRequest, "party_size_invalid", "party must be 1-20")
			return
		}
		p.Party = int32(v)
	}
	n := h.now().In(IST)
	midnight := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, IST)
	p.TonightFrom, p.TonightTo = midnight.Add(17*time.Hour), midnight.AddDate(0, 0, 1)
	rows, err := h.q.ListCityRestaurants(ctx, p)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	cuisines, err := h.q.ListCuisines(ctx, true)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"city": city, "restaurants": rows, "cuisines": cuisines})
}

func mapURL(name, address string, lat, lng *float64) string {
	q := name + ", " + address
	if lat != nil && lng != nil {
		q = fmt.Sprintf("%.6f,%.6f", *lat, *lng)
	}
	return "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(q)
}

// GET /api/v1/restaurants/:slug
func (h *Handler) GetPublic(c *gin.Context) {
	r, err := h.q.GetPublishedRestaurantBySlug(c.Request.Context(), c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	var policy booking.CancellationPolicy
	_ = json.Unmarshal(r.CancellationPolicy, &policy)
	hours := ParseHours(r.OpeningHours)
	week := make([]gin.H, 7)
	for i := range 7 {
		wd := time.Weekday(i)
		week[i] = gin.H{"weekday": i, "day": weekdayNames[i], "periods": hours.Day(wd), "text": hours.Describe(wd)}
	}
	c.Header("Cache-Control", "public, max-age=30")
	c.JSON(http.StatusOK, gin.H{"restaurant": gin.H{
		"id": r.ID, "slug": r.Slug, "name": r.Name, "description": r.Description, "cuisines": r.Cuisines, "photos": r.Photos,
		"cost_for_two_paise": r.CostForTwoPaise, "veg_only": r.VegOnly, "amenities": r.Amenities, "opening_hours": week,
		"reservation_mode": r.ReservationMode, "deposit_per_cover_paise": r.DepositPerCoverPaise,
		"deposit_gst_rate_bps": r.DepositGstRateBps, "convenience_fee_paise": r.ConvenienceFeePaise,
		"cancellation_policy": gin.H{"tiers": policy.Sorted()},
		"free_cancel_minutes": int(booking.FreeCancelCutoff / time.Minute),
		"max_party_size":      r.MaxPartySize, "booking_lead_min": r.BookingLeadMin, "dining_duration_min": r.DiningDurationMin,
		"venue_id": r.VenueID, "venue_name": r.VenueName, "venue_address": r.VenueAddress,
		"map_url": mapURL(r.VenueName, r.VenueAddress, r.Lat, r.Lng), "city_slug": r.CitySlug, "city_name": r.CityName,
	}})
}

// GET /api/v1/restaurants/:slug/slots?date=YYYY-MM-DD&party=2
// Bookable slots of the day; each says whether it has room for the party.
func (h *Handler) PublicSlots(c *gin.Context) {
	ctx := c.Request.Context()
	r, err := h.q.GetPublishedRestaurantBySlug(ctx, c.Param("slug"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	from, to, ok := h.dayRange(c)
	if !ok {
		return
	}
	party := 2
	if s := c.Query("party"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 || v > 20 {
			httpx.Fail(c, http.StatusBadRequest, "party_size_invalid", "party must be 1-20")
			return
		}
		party = v
	}
	rows, err := h.q.ListPublicSlots(ctx, db.ListPublicSlotsParams{RestaurantID: r.ID, FromTs: from, ToTs: to, LeadMin: r.BookingLeadMin})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	type slot struct {
		ID        string    `json:"id"`
		StartsAt  time.Time `json:"starts_at"`
		EndsAt    time.Time `json:"ends_at"`
		OfferText *string   `json:"offer_text"`
		Available bool      `json:"available"` // room for the party
	}
	out := make([]slot, len(rows))
	for i, s := range rows {
		out[i] = slot{ID: s.ID.String(), StartsAt: s.StartsAt, EndsAt: s.EndsAt, OfferText: s.OfferText,
			Available: int(s.CoversLeft) >= party && party <= int(r.MaxPartySize)}
	}
	var deposit any
	if r.ReservationMode == "deposit" {
		amount := r.DepositPerCoverPaise * int64(party)
		fee := r.ConvenienceFeePaise
		deposit = gin.H{"amount_paise": amount, "split": DepositSplit(amount, r.DepositGstRateBps), "fee_paise": fee}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"date": from.Format(time.DateOnly), "party": party, "reservation_mode": r.ReservationMode,
		"deposit": deposit, "slots": out})
}

// POST /api/v1/restaurant-slots/:slotId/reservations  [Idempotency-Key]  {party_size, special_request}
// FREE: 201 with the confirmed booking and checkout null. DEPOSIT: 201 with
// the pending booking and the checkout for the deposit.
func (h *Handler) Reserve(c *gin.Context) {
	id, ok := uuidParam(c, "slotId")
	if !ok {
		return
	}
	var req booking.ReserveRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	res, err := h.bookings.Reserve(c.Request.Context(), uid, id, req)
	if err != nil {
		fail(c, err)
		return
	}
	v, err := h.bookings.View(c.Request.Context(), uid, res.Booking.ID)
	if err != nil {
		fail(c, err)
		return
	}
	var checkout any
	if res.Checkout.OrderID != "" {
		checkout = res.Checkout
	}
	c.JSON(http.StatusCreated, gin.H{"booking": v, "checkout": checkout})
}
