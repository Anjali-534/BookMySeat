package booking

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// FlightHandler serves the public flight API. Admin operations are shared
// with buses (BusHandler).
type FlightHandler struct {
	svc *Service
	rdb *redis.Client
}

func NewFlightHandler(svc *Service, rdb *redis.Client) *FlightHandler {
	return &FlightHandler{svc: svc, rdb: rdb}
}

func (h *FlightHandler) on(c *gin.Context) (*FlightConfig, bool) {
	fc, err := h.svc.flightCfg()
	if err != nil {
		httpx.Fail(c, http.StatusNotFound, "feature_disabled", "Flight booking isn't available yet")
		return nil, false
	}
	return fc, true
}

// GET /api/v1/flights/airports?q=
func (h *FlightHandler) Airports(c *gin.Context) {
	if _, ok := h.on(c); !ok {
		return
	}
	c.Header("Cache-Control", "public, max-age=3600")
	q := c.Query("q")
	if len(q) > 60 {
		q = q[:60]
	}
	c.JSON(http.StatusOK, gin.H{"airports": flight.FindAirports(q, 12)})
}

func (h *FlightHandler) feeInfo(c *gin.Context) (travel.FeeSetting, gin.H, error) {
	fs, err := h.svc.q.GetTravelFee(c.Request.Context(), VerticalFlight)
	set := travel.FeeSetting{Mode: fs.FeeMode, AmountPaise: fs.AmountPaise}
	return set, gin.H{"fee_mode": set.Mode, "amount_paise": set.AmountPaise, "gst_rate_bps": pricing.FeeGSTBps, "note": travel.FeeNote}, err
}

// GET /api/v1/flights/search?from=&to=&date=&adults=&children=&infants=&cabin=
func (h *FlightHandler) Search(c *gin.Context) {
	fc, ok := h.on(c)
	if !ok {
		return
	}
	bad := func(code, msg string) { httpx.Fail(c, http.StatusBadRequest, code, msg) }
	from, ok1 := flight.AirportByCode(c.Query("from"))
	to, ok2 := flight.AirportByCode(c.Query("to"))
	if !ok1 || !ok2 {
		bad("invalid_route", "Pick where you're flying from and to")
		return
	}
	if from.Code == to.Code {
		bad("invalid_route", "Pick two different airports")
		return
	}
	now := h.svc.now().In(ist)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, ist)
	day, err := time.ParseInLocation(time.DateOnly, c.Query("date"), ist)
	if err != nil || day.Before(today) || day.After(today.AddDate(0, 0, 330)) {
		bad("invalid_date", "Pick a travel date from today to 11 months ahead")
		return
	}
	count := func(key string, def int) int {
		v := c.Query(key)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return -1
		}
		return n
	}
	r := flight.SearchRequest{From: from.Code, To: to.Code, Date: day, Adults: count("adults", 1), Children: count("children", 0), Infants: count("infants", 0),
		Cabin: c.DefaultQuery("cabin", flight.Economy)}
	switch {
	case r.Adults < 1 || r.Children < 0 || r.Infants < 0:
		bad("invalid_party", "At least one adult must travel")
		return
	case r.Adults > flight.MaxSeated || r.Children > flight.MaxSeated || r.Seated() > flight.MaxSeated:
		bad("invalid_party", fmt.Sprintf("You can book up to %d seats at a time", flight.MaxSeated))
		return
	case r.Infants > r.Adults:
		bad("invalid_party", "Each infant needs an adult to travel with")
		return
	case !slices.Contains(flight.Cabins, r.Cabin):
		bad("invalid_cabin", "Pick economy, premium economy or business")
		return
	}
	_, fee, err := h.feeInfo(c)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	ctx := c.Request.Context()
	key := fmt.Sprintf("flight:search:%s:%s:%s:%s:%s:%d:%d:%d", fc.Provider.Name(), r.From, r.To, day.Format(time.DateOnly), r.Cabin, r.Adults, r.Children, r.Infants)
	var offers []flight.Offer
	raw, err := h.rdb.Get(ctx, key).Bytes()
	if err != nil || json.Unmarshal(raw, &offers) != nil {
		offers, err = flightCall(ctx, h.svc, nil, "search", r.From+">"+r.To, func() ([]flight.Offer, error) { return fc.Provider.Search(ctx, r) })
		if errors.Is(err, flight.ErrNotFound) {
			offers, err = []flight.Offer{}, nil
		}
		if err != nil {
			h.svc.log.Error("flight search failed", "err", err)
			Fail(c, errFlightUnavailable)
			return
		}
		h.rdb.Set(ctx, key, mustJSON(offers), time.Minute)
	}
	if offers == nil {
		offers = []flight.Offer{}
	}
	c.Header("Cache-Control", "private, max-age=30")
	c.JSON(http.StatusOK, gin.H{"from": from, "to": to, "date": day.Format(time.DateOnly), "cabin": r.Cabin,
		"adults": r.Adults, "children": r.Children, "infants": r.Infants, "offers": offers, "fee_setting": fee})
}

// GET /api/v1/flights/offers/:offerId: today's fare, rules and the fee, for
// the traveller and review screen.
func (h *FlightHandler) Offer(c *gin.Context) {
	fc, ok := h.on(c)
	if !ok {
		return
	}
	id := c.Param("offerId")
	if len(id) > 300 {
		Fail(c, errFlightGone)
		return
	}
	ctx := c.Request.Context()
	o, err := flightCall(ctx, h.svc, nil, "reprice", id, func() (*flight.Offer, error) { return fc.Provider.Reprice(ctx, id) })
	switch {
	case errors.Is(err, flight.ErrNotFound):
		Fail(c, errFlightGone)
		return
	case errors.Is(err, flight.ErrSoldOut):
		Fail(c, errFareGone)
		return
	case err != nil:
		Fail(c, errFlightUnavailable)
		return
	}
	set, fee, err := h.feeInfo(c)
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	f := travel.ComputeFee(set, len(o.Fares))
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"offer": o, "fee": f, "fee_setting": fee, "total_paise": o.TotalPaise + f.Paise + f.GST,
		"hold_minutes": int(h.svc.cfg.HoldTTL / time.Minute), "top_up_minutes": int(TopUpWindow / time.Minute)})
}

// POST /api/v1/flights/holds  [Idempotency-Key]
func (h *FlightHandler) Hold(c *gin.Context) {
	if _, ok := h.on(c); !ok {
		return
	}
	var req FlightHoldReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	res, err := h.svc.HoldFlight(c.Request.Context(), uid, req)
	if err != nil {
		Fail(c, err)
		return
	}
	v, err := h.svc.View(c.Request.Context(), uid, res.Booking.ID)
	if err != nil {
		Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"booking": v, "checkout": res.Checkout})
}

// POST /api/v1/bookings/:bookingId/fare-change/decline
func (h *FlightHandler) DeclineFare(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	uid := httpx.UserID(c)
	if err := h.svc.DeclineFare(c.Request.Context(), uid, id); err != nil {
		Fail(c, err)
		return
	}
	v, err := h.svc.View(c.Request.Context(), uid, id)
	if err != nil {
		Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"booking": v})
}

// POST /api/v1/dev/flights/faults: make the mock airline misbehave (dev only;
// the route exists only with DEV_FAULT_INJECTION).
func (h *FlightHandler) DevFaults(c *gin.Context) {
	fc, ok := h.on(c)
	if !ok {
		return
	}
	m, ok := fc.Provider.(*flight.Mock)
	if !ok {
		httpx.NotFound(c)
		return
	}
	var req struct {
		flight.Faults
		BalancePaise    *int64     `json:"balance_paise"`
		BookingID       *uuid.UUID `json:"booking_id"` // one of the caller's bookings, for the next three
		AirlineCancel   bool       `json:"airline_cancel"`
		ShiftMinutes    int        `json:"shift_minutes" binding:"min=-1440,max=1440"`
		AirlineFreeExit bool       `json:"airline_free_cancel"`
		NoShow          bool       `json:"no_show"`
	}
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	err := m.ShareFaults(ctx, req.Faults)
	if err == nil && req.BalancePaise != nil {
		err = m.SetBalance(ctx, *req.BalancePaise)
	}
	if err == nil && req.BookingID != nil {
		b, e := h.svc.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: *req.BookingID, UserID: httpx.UserID(c)})
		if e != nil || b.TravelOrderID == nil {
			httpx.NotFound(c)
			return
		}
		o, e := h.svc.q.GetTravelOrder(ctx, *b.TravelOrderID)
		err = e
		if err == nil && (req.ShiftMinutes != 0 || req.AirlineFreeExit) {
			err = m.Reschedule(ctx, o.BlockKey, time.Duration(req.ShiftMinutes)*time.Minute, req.AirlineFreeExit)
		}
		if err == nil && req.NoShow {
			err = m.ReportNoShow(ctx, o.BlockKey)
		}
		if err == nil && req.AirlineCancel {
			err = m.AirlineCancel(ctx, o.BlockKey)
		}
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"faults": req.Faults})
}

func verticalOr(v, def string) string {
	if v = strings.TrimSpace(v); v == "" {
		return def
	}
	return v
}
