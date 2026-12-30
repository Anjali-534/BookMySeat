package booking

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/tickets"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Fail writes a service error (business rule) or a 500.
func Fail(c *gin.Context, err error) {
	var be *Error
	if errors.As(err, &be) {
		httpx.FailWith(c, be.Status, be.Code, be.Message, be.Details)
		return
	}
	httpx.Internal(c, err)
}

func uuidParam(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		httpx.NotFound(c)
		return uuid.Nil, false
	}
	return id, true
}

// ---------- views ----------

// ShowView is what the booking is for: a movie show or an event session.
// The movie_* names are kept for older clients; title/slug/rating/hall_name
// are the vertical-neutral names.
type ShowView struct {
	ID           uuid.UUID `json:"id"`
	Vertical     string    `json:"vertical"` // movie | event
	StartsAt     time.Time `json:"starts_at"`
	EndsAt       time.Time `json:"ends_at"`
	Language     string    `json:"language"`
	Format       string    `json:"format"`
	Status       string    `json:"status"`
	Title        string    `json:"title"`
	Slug         string    `json:"slug"`
	Rating       string    `json:"rating"`
	HallName     string    `json:"hall_name"`
	MovieTitle   string    `json:"movie_title"`
	MovieSlug    string    `json:"movie_slug"`
	PosterURL    *string   `json:"poster_url"`
	Certificate  string    `json:"certificate"`
	VenueID      uuid.UUID `json:"venue_id"`
	VenueName    string    `json:"venue_name"`
	VenueAddress string    `json:"venue_address"`
	ScreenName   string    `json:"screen_name"`
}

type SeatView struct {
	SeatID       *uuid.UUID `json:"seat_id"` // null for GA tickets
	Kind         string     `json:"kind"`    // seat | ga_ticket
	Label        string     `json:"label"`
	Category     string     `json:"category"`
	PricePaise   int64      `json:"price_paise"`   // GST-inclusive, as entered by the partner
	TaxablePaise int64      `json:"taxable_paise"` // value before GST
	GstPaise     int64      `json:"gst_paise"`
	GstRateBps   int        `json:"gst_rate_bps"`
}

// GSTLine groups ticket GST by rate (for the invoice breakdown).
type GSTLine struct {
	RateBps      int   `json:"rate_bps"`
	TaxablePaise int64 `json:"taxable_paise"`
	GstPaise     int64 `json:"gst_paise"`
}

type RefundView struct {
	ID          uuid.UUID  `json:"id"`
	AmountPaise int64      `json:"amount_paise"`
	Reason      string     `json:"reason"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	ProcessedAt *time.Time `json:"processed_at"`
}

type BookingView struct {
	ID                uuid.UUID        `json:"id"`
	Code              string           `json:"code"`
	Vertical          string           `json:"vertical"`
	Status            string           `json:"status"`
	SeatCount         int32            `json:"seat_count"`
	TicketAmountPaise int64            `json:"ticket_amount_paise"`
	TicketGstPaise    int64            `json:"ticket_gst_paise"`
	FeePaise          int64            `json:"fee_paise"`
	FeeGstPaise       int64            `json:"fee_gst_paise"`
	TotalPaise        int64            `json:"total_paise"`
	HoldExpiresAt     time.Time        `json:"hold_expires_at"`
	ConfirmedAt       *time.Time       `json:"confirmed_at"`
	CancelledAt       *time.Time       `json:"cancelled_at"`
	CancelReason      *string          `json:"cancel_reason"`
	CheckedInAt       *time.Time       `json:"checked_in_at"`
	CreatedAt         time.Time        `json:"created_at"`
	Show              ShowView         `json:"show"`
	Seats             []SeatView       `json:"seats"` // every ticket line (seats and GA tickets)
	Refunds           []RefundView     `json:"refunds"`
	Cancellation      RefundQuote      `json:"cancellation"`
	TicketStatus      string           `json:"ticket_status"` // none | valid | used (every ticket scanned) | void
	Tickets           []TicketView     `json:"tickets"`       // one per admitted person, each with its own QR
	TicketGST         []GSTLine        `json:"ticket_gst"`
	Reservation       *ReservationView `json:"reservation"` // restaurant bookings only
	Bus               *BusView         `json:"bus"`         // bus bookings only
	Flight            *FlightView      `json:"flight"`      // flight bookings only
}

// ReservationView is the table part of a restaurant booking. The deposit is
// paid to BookMySeat on the restaurant's behalf and deducted from the bill.
type ReservationView struct {
	PartySize            int32           `json:"party_size"`
	Mode                 string          `json:"mode"`   // free | deposit
	Status               string          `json:"status"` // booked | arrived | seated | no_show
	SpecialRequest       string          `json:"special_request"`
	DepositPerCoverPaise int64           `json:"deposit_per_cover_paise"`
	DepositPaise         int64           `json:"deposit_paise"`
	CancellationPolicy   json.RawMessage `json:"cancellation_policy"`
	ArrivedAt            *time.Time      `json:"arrived_at"`
	SeatedAt             *time.Time      `json:"seated_at"`
	NoShowAt             *time.Time      `json:"no_show_at"`
	RestaurantID         uuid.UUID       `json:"restaurant_id"`
	SlotID               uuid.UUID       `json:"slot_id"`
}

// TicketView is one person's ticket (a seat or a GA admission). QRToken is
// set only while it is valid or used.
type TicketView struct {
	TicketID    uuid.UUID  `json:"ticket_id"`
	Kind        string     `json:"kind"` // seat | ga_ticket
	SeatLabel   string     `json:"seat_label"`
	Status      string     `json:"status"` // none | valid | used | void
	CheckedInAt *time.Time `json:"checked_in_at"`
	QRToken     *string    `json:"qr_token"`
}

// itemSplit uses the GST rate copied onto the ticket at hold time; movie seats
// booked before Phase 2 have none and use the movie slab.
func itemSplit(price int64, rate *int32, gst *int64) pricing.PriceSplit {
	if rate == nil || gst == nil {
		return pricing.SplitSeatPrice(price)
	}
	return pricing.PriceSplit{Price: price, Taxable: price - *gst, GST: *gst, GSTRateBps: int(*rate)}
}

// View loads the customer-facing booking (only the owner's).
func (s *Service) View(ctx context.Context, userID, bookingID uuid.UUID) (BookingView, error) {
	b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return BookingView{}, ErrNotFound
	}
	if err != nil {
		return BookingView{}, err
	}
	items, err := s.q.ListBookingItems(ctx, b.ID)
	if err != nil {
		return BookingView{}, err
	}
	refunds, err := s.q.ListRefundsForBooking(ctx, b.ID)
	if err != nil {
		return BookingView{}, err
	}
	v := BookingView{
		ID: b.ID, Code: b.Code, Vertical: b.Vertical, Status: b.Status, SeatCount: b.SeatCount,
		TicketAmountPaise: b.TicketAmountPaise, TicketGstPaise: b.TicketGstPaise, FeePaise: b.FeePaise,
		FeeGstPaise: b.FeeGstPaise, TotalPaise: b.TotalPaise, HoldExpiresAt: b.HoldExpiresAt,
		ConfirmedAt: b.ConfirmedAt, CancelledAt: b.CancelledAt, CancelReason: b.CancelReason,
		CheckedInAt: b.CheckedInAt, CreatedAt: b.CreatedAt,
		Show: ShowView{
			ID: b.TargetID, Vertical: b.Vertical, StartsAt: b.StartsAt, EndsAt: b.EndsAt, Language: b.Language, Format: b.Format,
			Status: b.TargetStatus, Title: b.Title, Slug: b.Slug, Rating: b.Rating, HallName: b.HallName,
			MovieTitle: b.Title, MovieSlug: b.Slug, PosterURL: b.PosterUrl, Certificate: b.Rating,
			VenueID: b.VenueID, VenueName: b.VenueName, VenueAddress: b.VenueAddress, ScreenName: b.HallName,
		},
		Seats:   make([]SeatView, len(items)),
		Refunds: make([]RefundView, len(refunds)),
	}
	byRate := map[int]*GSTLine{}
	for i, it := range items {
		sp := itemSplit(it.PricePaise, it.GstRateBps, it.GstPaise)
		v.Seats[i] = SeatView{SeatID: it.SeatID, Kind: it.ItemType, Label: it.SeatLabel, Category: it.Category, PricePaise: it.PricePaise,
			TaxablePaise: sp.Taxable, GstPaise: sp.GST, GstRateBps: sp.GSTRateBps}
		l := byRate[sp.GSTRateBps]
		if l == nil {
			l = &GSTLine{RateBps: sp.GSTRateBps}
			byRate[sp.GSTRateBps] = l
		}
		l.TaxablePaise += sp.Taxable
		l.GstPaise += sp.GST
	}
	v.TicketGST = []GSTLine{}
	for _, l := range byRate {
		v.TicketGST = append(v.TicketGST, *l)
	}
	slices.SortFunc(v.TicketGST, func(a, b GSTLine) int { return a.RateBps - b.RateBps })
	v.TicketStatus = b.TicketStatus
	v.Tickets = make([]TicketView, len(items))
	allUsed := len(items) > 0
	for i, it := range items {
		t := TicketView{TicketID: it.ID, Kind: it.ItemType, SeatLabel: it.SeatLabel, Status: it.TicketStatus, CheckedInAt: it.CheckedInAt}
		// Travel tickets are shown with the operator's PNR, not a gate QR.
		if s.cfg.Signer != nil && b.TravelOrderID == nil && b.Status == "confirmed" && (it.TicketStatus == "valid" || it.TicketStatus == "used") {
			tok := s.cfg.Signer.Sign(it.ID, tickets.ExpiryFor(b.EndsAt))
			t.QRToken = &tok
		}
		allUsed = allUsed && it.TicketStatus == "used"
		v.Tickets[i] = t
	}
	if b.Status == "confirmed" && allUsed {
		v.TicketStatus = "used"
	}
	for i, r := range refunds {
		v.Refunds[i] = RefundView{ID: r.ID, AmountPaise: r.AmountPaise, Reason: r.Reason, Status: r.Status, CreatedAt: r.CreatedAt, ProcessedAt: r.ProcessedAt}
	}
	if b.Vertical == VerticalRestaurant {
		r, err := s.q.GetReservationForBooking(ctx, b.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return BookingView{}, err
		}
		if err == nil {
			v.Reservation = &ReservationView{PartySize: r.PartySize, Mode: r.Mode, Status: r.Status, SpecialRequest: r.SpecialRequest,
				DepositPerCoverPaise: r.DepositPerCoverPaise, DepositPaise: b.TicketAmountPaise, CancellationPolicy: r.CancellationPolicy,
				ArrivedAt: r.ArrivedAt, SeatedAt: r.SeatedAt, NoShowAt: r.NoShowAt, RestaurantID: r.RestaurantID, SlotID: r.SlotID}
		}
	}
	if b.Vertical == VerticalBus && b.TravelOrderID != nil {
		if v.Bus, err = s.busView(ctx, *b.TravelOrderID); err != nil {
			return BookingView{}, err
		}
	}
	if b.Vertical == VerticalFlight && b.TravelOrderID != nil {
		if v.Flight, err = s.flightView(ctx, db.Booking{ID: b.ID, Code: b.Code, TravelOrderID: b.TravelOrderID}); err != nil {
			return BookingView{}, err
		}
	}
	v.Cancellation, err = s.cancelQuote(ctx, s.q, db.Booking{ID: b.ID, Status: b.Status, Vertical: b.Vertical, TargetID: b.TargetID,
		CheckedInAt: b.CheckedInAt, TicketAmountPaise: b.TicketAmountPaise}, b.StartsAt)
	return v, err
}

// ---------- handlers ----------

type holdReq struct {
	SeatIDs []uuid.UUID `json:"seat_ids" binding:"required,min=1,max=10"`
}

// POST /api/v1/shows/:showId/holds  [Idempotency-Key]
func (h *Handler) Hold(c *gin.Context) {
	showID, ok := uuidParam(c, "showId")
	if !ok {
		return
	}
	var req holdReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	res, err := h.svc.Hold(c.Request.Context(), uid, showID, req.SeatIDs)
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

type sessionHoldReq struct {
	SeatIDs []uuid.UUID `json:"seat_ids" binding:"omitempty,max=10"`
	Items   []GAItem    `json:"items" binding:"omitempty,max=10,dive"`
}

// POST /api/v1/sessions/:sessionId/holds  [Idempotency-Key]
// Seated sessions send seat_ids; GA sessions send items (ticket type + quantity).
func (h *Handler) HoldSession(c *gin.Context) {
	id, ok := uuidParam(c, "sessionId")
	if !ok {
		return
	}
	var req sessionHoldReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	res, err := h.svc.HoldSession(c.Request.Context(), uid, id, req.SeatIDs, req.Items)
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

// GET /api/v1/bookings
func (h *Handler) List(c *gin.Context) {
	rows, err := h.svc.q.ListUserBookings(c.Request.Context(), httpx.UserID(c))
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"bookings": rows})
}

// GET /api/v1/bookings/:bookingId
func (h *Handler) Get(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	v, err := h.svc.View(c.Request.Context(), httpx.UserID(c), id)
	if err != nil {
		Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"booking": v})
}

// POST /api/v1/bookings/:bookingId/release
func (h *Handler) Release(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	if err := h.svc.Release(c.Request.Context(), httpx.UserID(c), id); err != nil {
		Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type verifyReq struct {
	PaymentID string `json:"razorpay_payment_id" binding:"required,max=64"`
	Signature string `json:"razorpay_signature" binding:"required,max=128"`
}

// POST /api/v1/bookings/:bookingId/verify  (Checkout success handler fields)
func (h *Handler) Verify(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	var req verifyReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	uid := httpx.UserID(c)
	if _, err := h.svc.VerifyCheckout(c.Request.Context(), uid, id, req.PaymentID, req.Signature); err != nil {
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

// POST /api/v1/bookings/:bookingId/cancel  [Idempotency-Key]
func (h *Handler) Cancel(c *gin.Context) {
	id, ok := uuidParam(c, "bookingId")
	if !ok {
		return
	}
	uid := httpx.UserID(c)
	if _, err := h.svc.CancelByUser(c.Request.Context(), uid, id); err != nil {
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
