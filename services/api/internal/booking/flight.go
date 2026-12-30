package booking

// Flight bookings (Phase 3B): one-way, domestic. The order machinery is the
// bus one (bus.go); what differs:
//
//   - Some fares can be held (seats and fare kept while the customer pays),
//     others are bought only at ticketing ("instant") and can still move. A
//     lower fare is ticketed and the difference refunded; a higher one asks
//     the customer to pay the difference within TopUpWindow, or everything is
//     refunded.
//   - For an instant fare the airline first hears of our reference when it
//     tickets, so "not found" soon after a lost reply is not yet a "no".
//   - Cancelling costs at most min(the airline's charge, the rules shown at
//     booking, basic fare + fuel surcharge); airport fees and other statutory
//     charges always go back.
//   - The airline can move the flight: the customer is told every time.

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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/supplier"
)

const (
	VerticalFlight = "flight"

	JobFlightTicket    = "flight_ticket"     // payload booking_id
	JobFlightStatus    = "flight_status"     // payload booking_id, n (the check number)
	JobFlightFareLapse = "flight_fare_lapse" // payload booking_id

	// TopUpWindow: how long the customer has to pay a fare increase.
	TopUpWindow = 10 * time.Minute
	topUpGrace  = time.Minute // a payment made at the last second may arrive late

	flightCloses = 2 * time.Hour // booking closes this long before departure
	// An instant booking the airline can't find is a "no" only from this
	// status check on (with the default waits, about 3½ minutes).
	notFoundIsNo = 3
	maxReprices  = 3
)

// FlightConfig wires the flight vertical into the booking service.
type FlightConfig struct {
	Provider      flight.Provider
	Box           *travel.Box
	WalletMin     int64
	StatusBackoff []time.Duration // overrides DefaultStatusBackoff (tests)
}

func (c *FlightConfig) backoff() []time.Duration {
	if len(c.StatusBackoff) > 0 {
		return c.StatusBackoff
	}
	return DefaultStatusBackoff
}

func (s *Service) flightCfg() (*FlightConfig, error) {
	if s.cfg.Flight == nil || s.cfg.Flight.Provider == nil {
		return nil, errf(http.StatusNotFound, "feature_disabled", "Flight booking isn't available")
	}
	return s.cfg.Flight, nil
}

func flightCall[T any](ctx context.Context, s *Service, orderID *uuid.UUID, op, ref string, fn func() (T, error)) (T, error) {
	return callAs(ctx, s, s.cfg.Flight.Provider.Name(), orderID, op, ref, fn)
}

var (
	errFlightUnavailable = errf(http.StatusServiceUnavailable, "flight_unavailable", "Flight bookings are paused for a moment. Please try again shortly.")
	errFareGone          = errf(http.StatusConflict, "fare_unavailable", "This fare just sold out. Please pick another flight or fare.")
	errFlightGone        = errf(http.StatusNotFound, "offer_not_found", "This flight is no longer sold. Please search again.")
	errFlightClosed      = errf(http.StatusConflict, "flight_closed", "Booking has closed for this flight")
)

// ---------- hold ----------

type FlightPassengerReq struct {
	Type      string `json:"type" binding:"required,oneof=adult child infant"`
	Title     string `json:"title" binding:"required,oneof=Mr Mrs Ms Mstr Miss"`
	FirstName string `json:"first_name" binding:"required,max=40"`
	LastName  string `json:"last_name" binding:"required,max=40"`
	DOB       string `json:"dob" binding:"omitempty,datetime=2006-01-02"` // children and infants
}

type FlightHoldReq struct {
	OfferID           string               `json:"offer_id" binding:"required,max=300"`
	Passengers        []FlightPassengerReq `json:"passengers" binding:"required,min=1,max=18,dive"`
	ContactPhone      string               `json:"contact_phone" binding:"omitempty,max=20"`
	ContactEmail      string               `json:"contact_email" binding:"omitempty,email,max=120"`
	ExpectedFarePaise int64                `json:"expected_fare_paise" binding:"required,min=1"`
}

var flightNameRe = regexp.MustCompile(`^[A-Za-z]([A-Za-z .'-]*[A-Za-z.])?$`)

func paxLabel(kind string, n int) string {
	return strings.ToUpper(kind[:1]) + kind[1:] + fmt.Sprintf(" %d", n)
}

// paxLabels names the passengers without personal data: "Adult 1", "Child 1".
func paxLabels(fares []flight.Fare) []string {
	n := map[string]int{}
	out := make([]string, len(fares))
	for i, f := range fares {
		n[f.PaxType]++
		out[i] = paxLabel(f.PaxType, n[f.PaxType])
	}
	return out
}

// flightPassengers checks the travellers against the offer's party and the
// age rules on the travel date.
func flightPassengers(in []FlightPassengerReq, o *flight.Offer, now time.Time) ([]flight.Passenger, error) {
	if len(in) != len(o.Fares) {
		return nil, invalid("passenger_count", fmt.Sprintf("This fare is for %d travellers", len(o.Fares)), "passengers")
	}
	travelDay := o.DepartsAt().In(ist)
	out := make([]flight.Passenger, len(in))
	seen := map[string]bool{}
	for i, p := range in {
		field := fmt.Sprintf("passengers[%d]", i)
		if p.Type != o.Fares[i].PaxType {
			return nil, invalid("passenger_type", "List adults first, then children, then infants, as you searched", field+".type")
		}
		first, last := travel.NormaliseName(p.FirstName), travel.NormaliseName(p.LastName)
		if !flightNameRe.MatchString(first) {
			return nil, invalid("invalid_name", "Enter the first name exactly as on the ID (letters only)", field+".first_name")
		}
		if !flightNameRe.MatchString(last) {
			return nil, invalid("invalid_name", "Enter the last name exactly as on the ID (letters only). With a single name, enter it in both boxes.", field+".last_name")
		}
		if k := strings.ToLower(first + "|" + last); seen[k] {
			return nil, invalid("duplicate_passenger", "Two travellers have the same name. Airlines refuse this in one booking: book them separately.", field+".first_name")
		} else {
			seen[k] = true
		}
		adultTitle := p.Title == "Mr" || p.Title == "Mrs" || p.Title == "Ms"
		if adultTitle != (p.Type == flight.Adult) {
			return nil, invalid("invalid_title", "Use Mr, Mrs or Ms for adults, Mstr or Miss for children and infants", field+".title")
		}
		fp := flight.Passenger{Type: p.Type, Title: p.Title, FirstName: first, LastName: last, Gender: "F"}
		if p.Title == "Mr" || p.Title == "Mstr" {
			fp.Gender = "M"
		}
		if p.Type != flight.Adult {
			dob, err := time.ParseInLocation(time.DateOnly, p.DOB, ist)
			if err != nil || dob.After(now) {
				return nil, invalid("dob_required", "Enter the date of birth", field+".dob")
			}
			if flight.PaxTypeOn(dob, travelDay) != p.Type {
				msg := "A child must be 2 to 11 years old on the day of travel"
				if p.Type == flight.Infant {
					msg = "An infant must be under 2 years old on the day of travel"
				}
				return nil, invalid("dob_mismatch", msg, field+".dob")
			}
			fp.DOB = dob
		}
		out[i] = fp
	}
	return out, nil
}

func offerGST(o *flight.Offer) int64 {
	var n int64
	for _, f := range o.Fares {
		n += f.GSTPaise
	}
	return n
}

func mustJSON(v any) []byte {
	raw, _ := json.Marshal(v)
	return raw
}

// airportPoint is an airport in the shape of a bus boarding point.
func airportPoint(name, terminal, city string, at time.Time) []byte {
	if terminal != "" {
		name += " (" + terminal + ")"
	}
	return mustJSON(map[string]any{"name": name, "address": city, "time": at})
}

func cabinName(c string) string {
	switch c {
	case flight.PremiumEconomy:
		return "Premium economy"
	case flight.Business:
		return "Business"
	}
	return "Economy"
}

// HoldFlight re-prices the offer, holds it at the airline when the fare
// allows it, writes the order and the pending booking, and creates the
// payment order.
func (s *Service) HoldFlight(ctx context.Context, userID uuid.UUID, r FlightHoldReq) (*HoldResult, error) {
	fc, err := s.flightCfg()
	if err != nil {
		return nil, err
	}
	p := fc.Provider
	user, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	phone := user.Phone
	if r.ContactPhone != "" {
		if phone, err = auth.NormalizeIndianPhone(r.ContactPhone); err != nil {
			return nil, invalid("invalid_phone", "Enter a valid Indian mobile number", "contact_phone")
		}
	}
	email := strings.TrimSpace(r.ContactEmail)
	if email == "" && user.Email != nil {
		email = *user.Email
	}

	o, err := flightCall(ctx, s, nil, "reprice", r.OfferID, func() (*flight.Offer, error) { return p.Reprice(ctx, r.OfferID) })
	switch {
	case errors.Is(err, flight.ErrSoldOut):
		return nil, errFareGone
	case errors.Is(err, flight.ErrNotFound):
		return nil, errFlightGone
	case err != nil:
		return nil, errFlightUnavailable
	}
	if !o.DepartsAt().After(s.now().Add(flightCloses)) {
		return nil, errFlightClosed
	}
	people, err := flightPassengers(r.Passengers, o, s.now())
	if err != nil {
		return nil, err
	}
	if o.TotalPaise != r.ExpectedFarePaise {
		return nil, fareChanged(r.ExpectedFarePaise, o.TotalPaise)
	}

	// The wallet must cover the ticket and keep its minimum: otherwise nothing
	// is held and no payment taken. The full fare is an upper bound of the net.
	bal, err := flightCall(ctx, s, nil, "balance", "", func() (int64, error) { return p.Balance(ctx) })
	if err != nil {
		return nil, errFlightUnavailable
	}
	if bal-o.TotalPaise < fc.WalletMin {
		s.log.Error("supplier wallet low: flight bookings refused until it is topped up", "supplier", p.Name(),
			"balance_paise", bal, "needed_paise", o.TotalPaise, "min_paise", fc.WalletMin)
		if err := s.walletSeen(ctx, p.Name(), fc.WalletMin, bal, o.TotalPaise); err != nil {
			s.log.Error("wallet alert", "err", err)
		}
		return nil, errFlightUnavailable
	}

	until := s.now().Add(s.cfg.HoldTTL)
	key, blockEnds, net := "BKS-"+uuid.NewString(), until.Add(5*time.Minute), o.TotalPaise
	var pnr *string
	if o.Holdable {
		h, err := flightCall(ctx, s, nil, "hold", r.OfferID, func() (*flight.Held, error) {
			return p.Hold(ctx, flight.HoldRequest{OfferID: r.OfferID, Passengers: people, ContactPhone: phone, ContactEmail: email, ExpectedPaise: o.TotalPaise})
		})
		var moved *flight.FareChangedError
		var rj *flight.RejectedError
		switch {
		case errors.As(err, &moved):
			return nil, fareChanged(r.ExpectedFarePaise, moved.NewPaise)
		case errors.Is(err, flight.ErrSoldOut):
			return nil, errFareGone
		case errors.Is(err, flight.ErrNotFound):
			return nil, errFlightGone
		case errors.As(err, &rj):
			return nil, errf(http.StatusConflict, "flight_rejected", "The airline couldn't hold this fare: "+rj.Reason)
		case err != nil:
			return nil, errFlightUnavailable
		}
		key, blockEnds, net = h.Key, h.ExpiresAt, h.NetPaise
		pnr = strPtr(h.PNR)
		if lim := h.ExpiresAt.Add(-blockMargin); lim.Before(until) {
			until = lim
		}
		if until.Before(s.now().Add(time.Minute)) {
			return nil, errFlightUnavailable
		}
	}

	setting, err := s.q.GetTravelFee(ctx, VerticalFlight)
	if err != nil {
		return nil, err
	}
	fee := travel.ComputeFee(travel.FeeSetting{Mode: setting.FeeMode, AmountPaise: setting.AmountPaise}, len(people))
	total := o.TotalPaise + fee.Paise + fee.GST
	party := map[string]int32{}
	for _, f := range o.Fares {
		party[f.PaxType]++
	}
	first, last := o.Segments[0], o.Segments[len(o.Segments)-1]
	labels := paxLabels(o.Fares)

	var bk db.Booking
	err = retryOnCodeClash(func() error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			ord, err := q.InsertTravelOrder(ctx, db.InsertTravelOrderParams{
				Vertical: VerticalFlight, UserID: userID, Supplier: p.Name(), TripID: r.OfferID, BlockKey: key, BlockExpiresAt: blockEnds,
				OperatorName: o.Carrier, OperatorEntityType: "company", BusType: cabinName(o.Cabin) + ", " + o.FareName,
				Origin: first.FromCity, Destination: last.ToCity, DepartsAt: o.DepartsAt(), ArrivesAt: o.ArrivesAt(),
				BoardingPoint:      airportPoint(first.FromAirport, first.FromTerminal, first.FromCity, first.DepartsAt),
				DroppingPoint:      airportPoint(last.ToAirport, last.ToTerminal, last.ToCity, last.ArrivesAt),
				CancellationPolicy: mustJSON(o.Rules),
				FarePaise:          o.TotalPaise, GstRateBps: int32(o.GSTRateBps), GstPaise: offerGST(o), GstLiable: "operator", // the airline
				FeeMode: fee.Mode, FeePaise: fee.Paise, FeeGstPaise: fee.GST, SupplierNetPaise: net,
				ContactPhone: &phone, ContactEmail: strPtr(email),
			})
			if err != nil {
				return err
			}
			if err := q.InsertFlightOrder(ctx, db.InsertFlightOrderParams{
				OrderID: ord.ID, Instant: !o.Holdable, Cabin: o.Cabin, FareName: o.FareName, CarrierCode: o.CarrierCode,
				FromCode: first.From, ToCode: last.To, Adults: party[flight.Adult], Children: party[flight.Child], Infants: party[flight.Infant],
				Segments: mustJSON(o.Segments), Legs: mustJSON(flight.Legs(o.Segments)), Baggage: mustJSON(o.Baggage), Fares: mustJSON(o.Fares),
			}); err != nil {
				return err
			}
			if pnr != nil {
				if err := q.SetTravelOrderPNR(ctx, db.SetTravelOrderPNRParams{ID: ord.ID, Pnr: pnr}); err != nil {
					return err
				}
			}
			for i, fp := range people {
				id := uuid.New()
				prm := db.InsertFlightPassengerParams{ID: id, OrderID: ord.ID, Position: int32(i), PaxType: fp.Type, Title: fp.Title,
					FirstName: fp.FirstName, LastName: fp.LastName, FarePaise: o.Fares[i].Total()}
				if !fp.DOB.IsZero() {
					if prm.DobEnc, err = fc.Box.SealDOB(id, fp.DOB.Format(time.DateOnly)); err != nil {
						return err
					}
				}
				if err := q.InsertFlightPassenger(ctx, prm); err != nil {
					return err
				}
			}
			if bk, err = q.InsertBooking(ctx, db.InsertBookingParams{
				Code: NewCode(), UserID: userID, Vertical: VerticalFlight, TravelOrderID: &ord.ID,
				SeatCount:         party[flight.Adult] + party[flight.Child], // infants sit on a lap
				TicketAmountPaise: o.TotalPaise, TicketGstPaise: offerGST(o), FeePaise: fee.Paise, FeeGstPaise: fee.GST,
				TotalPaise: total, HoldExpiresAt: until,
			}); err != nil {
				return err
			}
			for i, f := range o.Fares {
				rate, gst := int32(o.GSTRateBps), f.GSTPaise
				if err := q.InsertBookingItem(ctx, db.InsertBookingItemParams{BookingID: bk.ID, ItemType: "flight_pax", SeatLabel: labels[i],
					Category: cabinName(o.Cabin), PricePaise: f.Total(), GstRateBps: &rate, GstPaise: &gst}); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	co, err := s.createOrder(ctx, userID, bk, total, fmt.Sprintf("%s → %s · %d traveller(s) · %s", first.FromCity, last.ToCity, len(people), bk.Code))
	if err != nil {
		return nil, err
	}
	return &HoldResult{Booking: bk, Checkout: *co}, nil
}

// ---------- payment ----------

// flightPaid handles a captured payment (inside ApplyCapturedPayment's
// transaction): the first one, or the top-up after a fare rise.
func (s *Service) flightPaid(ctx context.Context, q *db.Queries, b db.Booking, pay db.Payment, paymentID string, amount int64) error {
	o, err := q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	f, err := q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return err
	}
	if f.TopupOrderID != nil && *f.TopupOrderID == pay.ProviderOrderID {
		if b.Status != "processing" || o.Status != "fare_changed" {
			return s.refundOnly(ctx, q, b.ID, paymentID, amount, "late_payment")
		}
		if amount != pay.AmountPaise {
			s.log.Error("top-up amount mismatch", "booking_id", b.ID, "expected", pay.AmountPaise, "got", amount)
			if err := s.refundOnly(ctx, q, b.ID, paymentID, amount, "amount_mismatch"); err != nil {
				return err
			}
			return s.giveUpAll(ctx, q, b, "amount_mismatch", "amount_mismatch")
		}
		var offer flight.Offer
		if err := json.Unmarshal(f.Requote, &offer); err != nil {
			return err
		}
		if err := s.applyFlightFare(ctx, q, b.ID, o.ID, &offer); err != nil {
			return err
		}
		if _, err := q.ResumeFlightTicketing(ctx, o.ID); err != nil {
			return err
		}
		return enqueue(ctx, q, JobFlightTicket, map[string]any{"booking_id": b.ID}, "flight_ticket:"+b.ID.String()+":topup", time.Now())
	}

	switch b.Status {
	case "processing", "confirmed":
		return s.refundOnly(ctx, q, b.ID, paymentID, amount, "duplicate_payment")
	case "cancelled":
		return s.refundOnly(ctx, q, b.ID, paymentID, amount, "late_payment")
	}
	if amount != pay.AmountPaise {
		s.log.Error("payment amount mismatch", "booking_id", b.ID, "expected", pay.AmountPaise, "got", amount)
		_, err := s.giveUp(ctx, q, b, "amount_mismatch", paymentID, amount, "amount_mismatch")
		return err
	}
	if (o.Status != "held" && o.Status != "expired") || !o.BlockExpiresAt.After(s.now().Add(30*time.Second)) {
		s.log.Warn("flight payment after the hold lapsed: refunding", "booking_id", b.ID)
		_, err := s.giveUp(ctx, q, b, "late_payment", paymentID, amount, "late_payment")
		return err
	}
	if _, err := q.SetBookingProcessing(ctx, b.ID); err != nil {
		return err
	}
	if _, err := q.SetTravelOrderTicketing(ctx, o.ID); err != nil {
		return err
	}
	return enqueue(ctx, q, JobFlightTicket, map[string]any{"booking_id": b.ID}, "flight_ticket:"+b.ID.String(), time.Now())
}

// applyFlightFare makes offer's fare the one this booking is bought at.
func (s *Service) applyFlightFare(ctx context.Context, q *db.Queries, bookingID, orderID uuid.UUID, offer *flight.Offer) error {
	gst := offerGST(offer)
	if err := q.SetTravelOrderFare(ctx, db.SetTravelOrderFareParams{ID: orderID, FarePaise: offer.TotalPaise, GstRateBps: int32(offer.GSTRateBps),
		GstPaise: gst, SupplierNetPaise: offer.TotalPaise, CancellationPolicy: mustJSON(offer.Rules)}); err != nil {
		return err
	}
	if err := q.SetFlightFare(ctx, db.SetFlightFareParams{OrderID: orderID, Fares: mustJSON(offer.Fares)}); err != nil {
		return err
	}
	for i, label := range paxLabels(offer.Fares) {
		f := offer.Fares[i]
		rate := int32(offer.GSTRateBps)
		if err := q.SetFlightPassengerFare(ctx, db.SetFlightPassengerFareParams{OrderID: orderID, Position: int32(i), FarePaise: f.Total()}); err != nil {
			return err
		}
		if err := q.SetFlightItemFare(ctx, db.SetFlightItemFareParams{BookingID: bookingID, Label: label, PricePaise: f.Total(), GstRateBps: &rate, GstPaise: &f.GSTPaise}); err != nil {
			return err
		}
	}
	return q.SetBookingFare(ctx, db.SetBookingFareParams{ID: bookingID, TicketAmountPaise: offer.TotalPaise, TicketGstPaise: gst})
}

// ---------- ticketing jobs ----------

// FlightTicketJob tickets a paid booking. Like BusConfirmJob, an attempt is
// counted before the call; if an earlier one may have gone through, Status
// is asked first and nothing is booked blind.
func (s *Service) FlightTicketJob(ctx context.Context, payload json.RawMessage) error {
	fc, err := s.flightCfg()
	if err != nil {
		return err
	}
	var p busPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	for {
		again, err := s.flightTicketOnce(ctx, fc, p.BookingID)
		if err != nil || !again {
			return err
		}
	}
}

// flightTicketOnce makes one attempt. again: the fare fell, try at the new one.
func (s *Service) flightTicketOnce(ctx context.Context, fc *FlightConfig, bookingID uuid.UUID) (again bool, err error) {
	var (
		o        db.TravelOrder
		f        db.FlightOrder
		attempts int32
		skip     bool
	)
	if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		if o, err = q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID); err != nil {
			return err
		}
		if o.Status != "ticketing" {
			skip = true
			return nil
		}
		if f, err = q.GetFlightOrder(ctx, o.ID); err != nil {
			return err
		}
		attempts, err = q.ClaimConfirmAttempt(ctx, o.ID)
		return err
	}); err != nil || skip {
		return false, err
	}
	if attempts > f.RefusedAttempts+1 {
		st, err := s.supplierStatus(ctx, o)
		if err != nil {
			return false, s.flightScheduleCheck(ctx, bookingID, 0)
		}
		// Never ticketed again from here: a hold that is only pending goes
		// through the status checks and ends with an admin.
		return false, s.flightSettle(ctx, bookingID, o, f, st, 0)
	}
	rows, err := s.q.ListFlightPassengersForTicketing(ctx, o.ID)
	if err != nil {
		return false, err
	}
	req := flight.TicketRequest{Key: o.BlockKey, Instant: f.Instant, ExpectedPaise: o.FarePaise}
	if f.Instant {
		req.OfferID, req.ContactPhone, req.ContactEmail = o.TripID, deref(o.ContactPhone), deref(o.ContactEmail)
		for _, r := range rows {
			fp := flight.Passenger{Type: r.PaxType, Title: r.Title, FirstName: r.FirstName, LastName: r.LastName, Gender: "F"}
			if r.Title == "Mr" || r.Title == "Mstr" {
				fp.Gender = "M"
			}
			if r.DobEnc != nil {
				raw, err := fc.Box.OpenDOB(r.ID, r.DobEnc)
				if err != nil {
					return false, s.ticketFailed(ctx, bookingID, "a stored date of birth can't be read", nil, "")
				}
				if fp.DOB, err = time.ParseInLocation(time.DateOnly, raw, ist); err != nil {
					return false, err
				}
			}
			req.Passengers = append(req.Passengers, fp)
		}
	}
	t, err := flightCall(ctx, s, &o.ID, "ticket", o.BlockKey, func() (*flight.Ticket, error) { return fc.Provider.Ticket(ctx, req) })
	var moved *flight.FareChangedError
	var rj *flight.RejectedError
	switch {
	case err == nil:
		return false, s.flightTicketed(ctx, bookingID, t.Ref, t.PNR, t.TicketNumbers, t.NetPaise, nil, "")
	case errors.As(err, &moved):
		return s.flightFareMoved(ctx, fc, bookingID, o, f)
	case errors.As(err, &rj):
		return false, s.ticketFailed(ctx, bookingID, rj.Reason, nil, "")
	case errors.Is(err, flight.ErrSoldOut), errors.Is(err, flight.ErrNotFound):
		return false, s.ticketFailed(ctx, bookingID, "the fare sold out before ticketing", nil, "")
	}
	msg := err.Error()
	_ = s.q.NoteTravelOrderError(ctx, db.NoteTravelOrderErrorParams{ID: o.ID, LastError: &msg})
	return false, s.flightScheduleCheck(ctx, bookingID, 0)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// flightFareMoved: the airline refused because the fare changed, so nothing
// was booked. Covered by what was paid: ticket at the new fare. More: ask the
// customer, once.
func (s *Service) flightFareMoved(ctx context.Context, fc *FlightConfig, bookingID uuid.UUID, o db.TravelOrder, f db.FlightOrder) (again bool, err error) {
	if err := s.q.NoteFlightRefusal(ctx, o.ID); err != nil {
		return false, err
	}
	offer, err := flightCall(ctx, s, &o.ID, "reprice", o.TripID, func() (*flight.Offer, error) { return fc.Provider.Reprice(ctx, o.TripID) })
	switch {
	case errors.Is(err, flight.ErrSoldOut), errors.Is(err, flight.ErrNotFound):
		return false, s.ticketFailed(ctx, bookingID, "the fare changed and then sold out", nil, "")
	case err != nil:
		return false, err // nothing is booked: the job retries
	}
	if f.Reprices >= maxReprices {
		return false, s.ticketFailed(ctx, bookingID, "the fare kept changing", nil, "")
	}
	b, err := s.q.GetBookingByID(ctx, bookingID)
	if err != nil {
		return false, err
	}
	pays, err := s.q.ListRefundablePayments(ctx, bookingID)
	if err != nil {
		return false, err
	}
	paid := -(b.FeePaise + b.FeeGstPaise)
	for _, p := range pays {
		paid += p.LeftPaise
	}
	if offer.TotalPaise > paid {
		if f.TopupOrderID != nil {
			return false, s.ticketFailed(ctx, bookingID, "the fare rose again after the extra payment", nil, "")
		}
		return false, s.flightAskTopUp(ctx, b, o, offer, offer.TotalPaise-paid)
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.GetBookingForUpdate(ctx, bookingID); err != nil {
			return err
		}
		cur, err := q.GetTravelOrderForUpdate(ctx, o.ID)
		if err != nil || cur.Status != "ticketing" {
			return err
		}
		return s.applyFlightFare(ctx, q, bookingID, o.ID, offer)
	})
	return err == nil, err
}

// flightAskTopUp creates a payment for the difference and tells the customer.
func (s *Service) flightAskTopUp(ctx context.Context, b db.Booking, o db.TravelOrder, offer *flight.Offer, extra int64) error {
	order, err := s.gw.CreateOrder(ctx, extra, b.Code+"-2", map[string]string{"booking_id": b.ID.String(), "booking_code": b.Code})
	if err != nil {
		s.log.Error("create top-up order failed", "err", err, "booking_id", b.ID)
		return s.ticketFailed(ctx, b.ID, "the fare rose and the extra payment couldn't be set up", nil, "")
	}
	until := s.now().Add(TopUpWindow)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.GetBookingForUpdate(ctx, b.ID); err != nil {
			return err
		}
		n, err := q.AskFlightTopUp(ctx, db.AskFlightTopUpParams{OrderID: o.ID, TopupOrderID: &order.ID, TopupPaise: &extra, TopupExpiresAt: &until, Requote: mustJSON(offer)})
		if err != nil || n == 0 {
			return err
		}
		if _, err := q.InsertPayment(ctx, db.InsertPaymentParams{BookingID: b.ID, Provider: s.gw.Name(), ProviderOrderID: order.ID, AmountPaise: extra}); err != nil {
			return err
		}
		if err := enqueue(ctx, q, JobFlightFareLapse, map[string]any{"booking_id": b.ID}, "flight_fare_lapse:"+b.ID.String(), until.Add(topUpGrace)); err != nil {
			return err
		}
		return notifyFareChanged(ctx, q, b.ID, extra, until)
	})
}

// FlightFareLapseJob: the extra payment didn't come in time.
func (s *Service) FlightFareLapseJob(ctx context.Context, payload json.RawMessage) error {
	var p busPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	_, err := s.flightDropFare(ctx, p.BookingID)
	return err
}

// flightDropFare gives up on a booking waiting for the extra payment:
// everything paid goes back. false: it wasn't waiting any more.
func (s *Service) flightDropFare(ctx context.Context, bookingID uuid.UUID) (bool, error) {
	done := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		o, err := q.GetTravelOrderForUpdate(ctx, *b.TravelOrderID)
		if err != nil || o.Status != "fare_changed" || b.Status != "processing" {
			return err
		}
		done = true
		return s.giveUpAll(ctx, q, b, "fare_changed", "fare_changed")
	})
	return done, err
}

// DeclineFare is the customer refusing the higher fare.
func (s *Service) DeclineFare(ctx context.Context, userID, bookingID uuid.UUID) error {
	b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && b.Vertical != VerticalFlight) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	done, err := s.flightDropFare(ctx, bookingID)
	if err == nil && !done {
		return errf(http.StatusConflict, "no_fare_change", "There is no fare change to answer on this booking")
	}
	return err
}

func (s *Service) flightScheduleCheck(ctx context.Context, bookingID uuid.UUID, n int) error {
	bo := s.cfg.Flight.backoff()
	if n >= len(bo) {
		b, err := s.q.GetBookingByID(ctx, bookingID)
		if err != nil {
			return err
		}
		return s.needsAttention(ctx, *b.TravelOrderID, fmt.Sprintf(
			"The supplier hasn't confirmed or refused after %d checks. Check the supplier's panel, then confirm the ticket (with its PNR) or refund.", n))
	}
	return enqueue(ctx, s.q, JobFlightStatus, busPayload{BookingID: bookingID, N: n},
		fmt.Sprintf("flight_status:%s:%d", bookingID, n), time.Now().Add(bo[n]))
}

// FlightStatusJob asks the supplier what happened to an unknown ticketing.
func (s *Service) FlightStatusJob(ctx context.Context, payload json.RawMessage) error {
	if _, err := s.flightCfg(); err != nil {
		return err
	}
	var p busPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	b, err := s.q.GetBookingByID(ctx, p.BookingID)
	if err != nil {
		return err
	}
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil || o.Status != "ticketing" {
		return err
	}
	f, err := s.q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return err
	}
	st, err := s.supplierStatus(ctx, o)
	var last *string
	if err != nil {
		m := err.Error()
		last = &m
	}
	_ = s.q.NoteTravelOrderError(ctx, db.NoteTravelOrderErrorParams{ID: o.ID, LastError: last, Checks: 1})
	if err != nil {
		return s.flightScheduleCheck(ctx, p.BookingID, p.N+1)
	}
	return s.flightSettle(ctx, p.BookingID, o, f, st, p.N+1)
}

// flightSettle acts on a Status answer; next is the check to queue if it
// isn't definite yet.
func (s *Service) flightSettle(ctx context.Context, bookingID uuid.UUID, o db.TravelOrder, f db.FlightOrder, st *flight.Status, next int) error {
	switch st.State {
	case supplier.StateConfirmed:
		return s.ticketedFrom(ctx, bookingID, o, st, nil, "")
	case supplier.StateFailed:
		return s.ticketFailed(ctx, bookingID, "supplier: not ticketed (failed)", nil, "")
	case supplier.StateNotFound:
		if !f.Instant || next >= min(notFoundIsNo, len(s.cfg.Flight.backoff())) {
			return s.ticketFailed(ctx, bookingID, "supplier: not ticketed (not_found)", nil, "")
		}
	case supplier.StateCancelled:
		return s.needsAttention(ctx, o.ID, "The supplier reports this ticket cancelled before we recorded it")
	}
	return s.flightScheduleCheck(ctx, bookingID, next)
}

// flightTicketed records the issued ticket. net 0: the supplier didn't say
// what it charged, the estimate stands.
func (s *Service) flightTicketed(ctx context.Context, bookingID uuid.UUID, ref, pnr string, numbers []string, net int64, by *uuid.UUID, note string, after ...txHook) error {
	b, err := s.q.GetBookingByID(ctx, bookingID)
	if err != nil {
		return err
	}
	oid := *b.TravelOrderID
	if net > 0 && b.Status == "processing" {
		if err := s.q.SetTravelOrderNet(ctx, db.SetTravelOrderNetParams{ID: oid, SupplierNetPaise: net}); err != nil {
			return err
		}
	}
	return s.ticketed(ctx, bookingID, ref, pnr, by, note, append([]txHook{func(ctx context.Context, q *db.Queries) error {
		for i, n := range numbers {
			if err := q.SetFlightTicketNumber(ctx, db.SetFlightTicketNumberParams{OrderID: oid, Position: int32(i), TicketNumber: &n}); err != nil {
				return err
			}
		}
		// The fare fell before ticketing: the difference goes back.
		b, err := q.GetBookingForUpdate(ctx, bookingID)
		if err != nil {
			return err
		}
		pays, err := q.ListRefundablePayments(ctx, bookingID)
		if err != nil {
			return err
		}
		over := -b.TotalPaise
		for _, p := range pays {
			over += p.LeftPaise
		}
		if over <= 0 {
			return nil
		}
		_, err = s.refundUpTo(ctx, q, bookingID, over, "fare_drop")
		return err
	}}, after...)...)
}

// ---------- after ticketing ----------

func decodeFlight(o db.TravelOrder, f db.FlightOrder) (rules flight.Rules, fares []flight.Fare) {
	_ = json.Unmarshal(o.CancellationPolicy, &rules)
	_ = json.Unmarshal(f.Fares, &fares)
	return rules, fares
}

// flightQuote is what the customer gets back if they cancel now, by the
// rules shown at booking. The airline's own quote can only make it better.
func (s *Service) flightQuote(ctx context.Context, q *db.Queries, b db.Booking) (RefundQuote, error) {
	o, err := q.GetTravelOrder(ctx, b.TargetID)
	if err != nil {
		return RefundQuote{}, err
	}
	f, err := q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return RefundQuote{}, err
	}
	rules, fares := decodeFlight(o, f)
	rq := RefundQuote{Deadline: rules.Deadline(o.DepartsAt).Format(time.RFC3339)}
	if b.Status != "confirmed" || o.Status != "confirmed" {
		rq.Reason = "Only confirmed tickets can be cancelled"
		return rq, nil
	}
	if f.FreeCancel {
		rq.FreeCancel, rq.Deadline = true, o.DepartsAt.Format(time.RFC3339)
		if !s.now().Before(o.DepartsAt) {
			rq.Reason = "The flight has departed"
			return rq, nil
		}
		rq.Cancellable, rq.RefundPaise = true, o.FarePaise+o.FeePaise+o.FeeGstPaise
		return rq, nil
	}
	charge, ok := rules.Charge(fares, o.DepartsAt, s.now())
	if !ok {
		rq.Reason = "Too close to departure to cancel online"
		return rq, nil
	}
	r := flight.RefundFor(fares, charge, nil)
	rq.Cancellable, rq.RefundPaise, rq.Breakdown = true, r.TotalPaise, &r
	return rq, nil
}

// cancelFlight: the airline cancels first (outside our transaction), then
// the booking is cancelled and refunded.
func (s *Service) cancelFlight(ctx context.Context, userID, bookingID uuid.UUID) (db.Booking, error) {
	fc, err := s.flightCfg()
	if err != nil {
		return db.Booking{}, err
	}
	b, err := s.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: bookingID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Booking{}, ErrNotFound
	}
	if err != nil {
		return db.Booking{}, err
	}
	if b.Status == "cancelled" {
		return s.bookingRow(ctx, b.ID)
	}
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return db.Booking{}, err
	}
	f, err := s.q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return db.Booking{}, err
	}
	rq, err := s.flightQuote(ctx, s.q, db.Booking{Status: b.Status, TargetID: b.TargetID})
	if err != nil {
		return db.Booking{}, err
	}
	if !rq.Cancellable || o.TicketRef == nil {
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", rq.Reason)
	}
	unreachable := errf(http.StatusBadGateway, "flight_unavailable", "We couldn't reach the airline. Please try again.")
	ref := *o.TicketRef
	cq, err := flightCall(ctx, s, &o.ID, "cancel_quote", ref, func() (*flight.CancelQuote, error) { return fc.Provider.CancelQuote(ctx, ref) })
	if err != nil {
		return db.Booking{}, unreachable
	}
	// Not cancellable at the quote also means "already cancelled": an earlier
	// Cancel whose reply was lost. Cancel is idempotent and tells the two apart.
	c, err := flightCall(ctx, s, &o.ID, "cancel", ref, func() (*flight.Cancelled, error) { return fc.Provider.Cancel(ctx, ref) })
	var rj *flight.RejectedError
	if errors.As(err, &rj) {
		reason := cq.Reason
		if reason == "" {
			reason = "The airline refused: " + rj.Reason
		}
		return db.Booking{}, errf(http.StatusConflict, "not_cancellable", reason)
	}
	if err != nil {
		return db.Booking{}, unreachable
	}
	_, fares := decodeFlight(o, f)
	reason, refundReason := "user", "user_cancel"
	r := flight.RefundFor(fares, c.ChargePaise, c.GSTRefundPaise)
	if own := rq.Breakdown; own != nil && own.TotalPaise > r.TotalPaise {
		r = *own // never less than what we showed
	}
	refund := r.TotalPaise
	if rq.FreeCancel {
		reason, refundReason = "schedule_change", "schedule_change"
		r = flight.RefundFor(fares, 0, nil)
		refund = rq.RefundPaise
	}
	var out db.Booking
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		bk, err := q.GetBookingForUpdate(ctx, b.ID)
		if err != nil {
			return err
		}
		if bk.Status == "cancelled" {
			out = bk
			return nil
		}
		if _, err := q.MarkTravelOrderCancelled(ctx, db.MarkTravelOrderCancelledParams{ID: o.ID, Status: "cancelled", ChargePaise: &r.ChargePaise, RefundPaise: &refund}); err != nil {
			return err
		}
		if err := q.SetFlightRefund(ctx, db.SetFlightRefundParams{OrderID: o.ID, RefundBreakdown: mustJSON(r)}); err != nil {
			return err
		}
		if out, err = q.CancelBooking(ctx, db.CancelBookingParams{ID: bk.ID, Reason: &reason}); err != nil {
			return err
		}
		if err := notifyCancelled(ctx, q, bk.ID, reason, refund); err != nil {
			return err
		}
		if _, err := q.InsertWalletEntry(ctx, db.InsertWalletEntryParams{Supplier: o.Supplier, Kind: "refund", AmountPaise: c.WalletCreditPaise,
			OrderID: &o.ID, Note: bk.Code + " cancelled by customer"}); err != nil {
			return err
		}
		_, err = s.refundUpTo(ctx, q, bk.ID, refund, refundReason)
		return err
	})
	return out, err
}

// flightUpdates applies what the airline reports about a live ticket: a new
// schedule, or passengers who didn't board. It returns what changed, or "".
func (s *Service) flightUpdates(ctx context.Context, b db.Booking, o db.TravelOrder, st *flight.Status) (string, error) {
	changed := ""
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		bk, err := q.GetBookingForUpdate(ctx, b.ID)
		if err != nil {
			return err
		}
		cur, err := q.GetTravelOrderForUpdate(ctx, o.ID)
		if err != nil || cur.Status != "confirmed" || bk.Status != "confirmed" {
			return err
		}
		f, err := q.GetFlightOrder(ctx, o.ID)
		if err != nil {
			return err
		}
		var segs []flight.Segment
		var legs []flight.LegTime
		if err := errors.Join(json.Unmarshal(f.Segments, &segs), json.Unmarshal(f.Legs, &legs)); err != nil {
			return err
		}
		if len(st.Legs) > 0 {
			free := flight.FreeCancelAfterChange(flight.Legs(segs), st.Legs, st.FreeCancel)
			moved := flight.ScheduleChanged(legs, st.Legs)
			if moved || free != f.FreeCancel {
				if err := q.SetFlightSchedule(ctx, db.SetFlightScheduleParams{OrderID: o.ID, DepartsAt: st.Legs[0].DepartsAt,
					ArrivesAt: st.Legs[len(st.Legs)-1].ArrivesAt, Legs: mustJSON(st.Legs), FreeCancel: free}); err != nil {
					return err
				}
				// Also when only the offer to cancel is new: it's worth a message.
				if moved || free {
					id, err := q.InsertFlightScheduleChange(ctx, db.InsertFlightScheduleChangeParams{OrderID: o.ID, OldLegs: f.Legs, NewLegs: mustJSON(st.Legs), FreeCancel: free})
					if err != nil {
						return err
					}
					if err := notifyScheduleChanged(ctx, q, b.ID, id, legs, st.Legs, free); err != nil {
						return err
					}
				}
				changed = "Schedule changed by the airline"
				if free {
					changed += ": full refund offered"
				}
			}
		}
		if !st.NoShow || f.NoShowAt != nil {
			return nil
		}
		// Not boarded: the fare is lost, airport fees and other statutory
		// charges are not.
		if n, err := q.MarkFlightNoShow(ctx, o.ID); err != nil || n == 0 {
			return err
		}
		_, fares := decodeFlight(cur, f)
		var back int64
		for _, x := range fares {
			back += x.Statutory()
		}
		changed = strings.TrimPrefix(changed+"; no-show: airport fees and taxes refunded", "; ")
		_, err = s.refundUpTo(ctx, q, b.ID, back, "no_show")
		return err
	})
	if err != nil {
		return "", err
	}
	return changed, nil
}

// CheckFlightRefunds alerts admins about flight refunds the customer still
// doesn't have: at once when the gateway refused, otherwise on working day
// RefundAlertDay of the RefundDays the airline rules allow.
func (s *Service) CheckFlightRefunds(ctx context.Context) error {
	now := s.now().In(ist)
	rows, err := s.q.ListUnpaidFlightRefunds(ctx, now.AddDate(0, 0, -11))
	if err != nil {
		return err
	}
	for _, r := range rows {
		created := r.CreatedAt.In(ist)
		due := flight.AddWorkingDays(created, flight.RefundDays).Format("2 Jan 2006")
		title, body := "Refund not processed: "+r.Code, fmt.Sprintf("%s has been waiting since %s and must reach the customer by %s. Check it in the payment gateway.",
			rupees(r.AmountPaise), created.Format("2 Jan 2006"), due)
		if r.Status == "failed" {
			title, body = "Refund refused: "+r.Code, fmt.Sprintf("The payment gateway refused the refund of %s. Pay it from the gateway's dashboard by %s, then close this alert.", rupees(r.AmountPaise), due)
		} else if now.Before(flight.AddWorkingDays(created, flight.RefundAlertDay)) {
			continue
		}
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := s.q.WithTx(tx)
			key := r.ID.String()
			seen, err := q.OpsAlertExists(ctx, db.OpsAlertExistsParams{Kind: AlertRefund, Key: key})
			if err != nil || seen {
				return err // open already, or closed by an admin
			}
			return raiseAlert(ctx, q, db.RaiseOpsAlertParams{Kind: AlertRefund, Key: key, OrderID: r.TravelOrderID, Title: title, Body: body})
		}); err != nil {
			return err
		}
	}
	_, err = s.q.CloseProcessedRefundAlerts(ctx)
	return err
}

// currentSegments is the itinerary at its current times.
func currentSegments(f db.FlightOrder) []flight.Segment {
	var segs []flight.Segment
	var legs []flight.LegTime
	_, _ = json.Unmarshal(f.Segments, &segs), json.Unmarshal(f.Legs, &legs)
	out := slices.Clone(segs)
	if len(legs) == len(segs) {
		for i := range out {
			out[i].DepartsAt, out[i].ArrivesAt = legs[i].DepartsAt, legs[i].ArrivesAt
		}
	}
	return out
}
