package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/brand"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// FlightPassengerView: the date of birth is never returned.
type FlightPassengerView struct {
	Type         string  `json:"type"`
	Title        string  `json:"title"`
	FirstName    string  `json:"first_name"`
	LastName     string  `json:"last_name"`
	FarePaise    int64   `json:"fare_paise"`
	TicketNumber *string `json:"ticket_number"`
}

// FlightFareChange: the fare rose after payment and the customer must pay the
// difference (or decline) before ExpiresAt.
type FlightFareChange struct {
	OldFarePaise int64     `json:"old_fare_paise"`
	NewFarePaise int64     `json:"new_fare_paise"`
	ExtraPaise   int64     `json:"extra_paise"`
	ExpiresAt    time.Time `json:"expires_at"`
	Checkout     Checkout  `json:"checkout"`
}

type FlightScheduleChange struct {
	ChangedAt  time.Time        `json:"changed_at"`
	Old        []flight.LegTime `json:"old"`
	New        []flight.LegTime `json:"new"`
	FreeCancel bool             `json:"free_cancel"`
}

// FlightView is the ticket part of a flight booking.
type FlightView struct {
	OrderID         uuid.UUID              `json:"order_id"`
	Status          string                 `json:"status"` // held | expired | ticketing | fare_changed | confirmed | failed | needs_attention | cancelled | operator_cancelled
	StatusNote      string                 `json:"status_note"`
	Carrier         string                 `json:"carrier"`
	CarrierCode     string                 `json:"carrier_code"`
	Cabin           string                 `json:"cabin"`
	FareName        string                 `json:"fare_name"`
	Segments        []flight.Segment       `json:"segments"`        // at the current times
	BookedSegments  []flight.Segment       `json:"booked_segments"` // as bought
	ScheduleChanges []FlightScheduleChange `json:"schedule_changes"`
	FreeCancel      bool                   `json:"free_cancel"`
	PNR             *string                `json:"pnr"`
	Passengers      []FlightPassengerView  `json:"passengers"`
	ContactPhone    *string                `json:"contact_phone_masked"`
	Fares           []flight.Fare          `json:"fares"`
	FarePaise       int64                  `json:"fare_paise"`
	Fee             travel.Fee             `json:"fee"`
	Baggage         flight.Baggage         `json:"baggage"`
	Rules           flight.Rules           `json:"rules"`
	FareChange      *FlightFareChange      `json:"fare_change"`
	Refund          *flight.Refund         `json:"refund"`    // how a cancellation refund is made up
	RefundBy        *string                `json:"refund_by"` // date by which an open refund must arrive
	NoShow          bool                   `json:"no_show"`
	PIIPurged       bool                   `json:"pii_purged"`
}

var flightStatusNotes = map[string]string{
	"held":               "Complete the payment to book this fare.",
	"expired":            "The time to pay ran out before payment.",
	"ticketing":          "Payment received. We're issuing your ticket with the airline: this usually takes under a minute.",
	"fare_changed":       "The airline raised the fare before your ticket was issued. Pay the difference to keep this flight, or decline and get everything back.",
	"needs_attention":    "Payment received. The airline is slow to confirm: our team is on it, and you'll be refunded in full if the ticket can't be issued.",
	"confirmed":          "Ticket confirmed. Check in with the airline using the PNR, and carry a photo ID matching the passenger names.",
	"failed":             "Your ticket wasn't issued. Everything you paid is being refunded, convenience fee included.",
	"cancelled":          "You cancelled this ticket.",
	"operator_cancelled": "The airline cancelled this flight. Everything you paid is being refunded, convenience fee included.",
}

func (s *Service) flightView(ctx context.Context, b db.Booking) (*FlightView, error) {
	o, err := s.q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return nil, err
	}
	f, err := s.q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	ps, err := s.q.ListFlightPassengers(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	changes, err := s.q.ListFlightScheduleChanges(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	refunds, err := s.q.ListRefundsForBooking(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	v := &FlightView{
		OrderID: o.ID, Status: o.Status, StatusNote: flightStatusNotes[o.Status], Carrier: o.OperatorName, CarrierCode: f.CarrierCode,
		Cabin: f.Cabin, FareName: f.FareName, Segments: currentSegments(f), PNR: o.Pnr, FarePaise: o.FarePaise,
		Fee:        travel.Fee{Mode: o.FeeMode, Paise: o.FeePaise, GST: o.FeeGstPaise, GSTBps: 1800, Note: travel.FeeNote},
		FreeCancel: f.FreeCancel && o.Status == "confirmed", NoShow: f.NoShowAt != nil, PIIPurged: o.PiiPurgedAt != nil,
		Passengers: make([]FlightPassengerView, len(ps)), ScheduleChanges: make([]FlightScheduleChange, len(changes)),
	}
	_ = json.Unmarshal(f.Segments, &v.BookedSegments)
	_ = json.Unmarshal(f.Baggage, &v.Baggage)
	v.Rules, v.Fares = decodeFlight(o, f)
	if o.ContactPhone != nil {
		m := auth.MaskPhone(*o.ContactPhone)
		v.ContactPhone = &m
	}
	for i, p := range ps {
		v.Passengers[i] = FlightPassengerView{Type: p.PaxType, Title: p.Title, FirstName: p.FirstName, LastName: p.LastName, FarePaise: p.FarePaise, TicketNumber: p.TicketNumber}
	}
	for i, c := range changes {
		sc := FlightScheduleChange{ChangedAt: c.CreatedAt, FreeCancel: c.FreeCancel}
		_, _ = json.Unmarshal(c.OldLegs, &sc.Old), json.Unmarshal(c.NewLegs, &sc.New)
		v.ScheduleChanges[i] = sc
	}
	if o.Status == "fare_changed" && f.TopupOrderID != nil && f.TopupPaise != nil && f.TopupExpiresAt != nil {
		var offer flight.Offer
		_ = json.Unmarshal(f.Requote, &offer)
		v.FareChange = &FlightFareChange{OldFarePaise: o.FarePaise, NewFarePaise: offer.TotalPaise, ExtraPaise: *f.TopupPaise, ExpiresAt: *f.TopupExpiresAt,
			Checkout: Checkout{Provider: s.gw.Name(), KeyID: s.gw.KeyID(), OrderID: *f.TopupOrderID, AmountPaise: *f.TopupPaise, Currency: "INR",
				Name: brand.Get().Name, Description: fmt.Sprintf("%s → %s · fare difference · %s", o.Origin, o.Destination, b.Code)}}
	}
	if f.RefundBreakdown != nil {
		v.Refund = &flight.Refund{}
		_ = json.Unmarshal(f.RefundBreakdown, v.Refund)
	}
	for _, r := range refunds { // the latest one still on its way
		if r.Status != "processed" {
			by := flight.AddWorkingDays(r.CreatedAt.In(ist), flight.RefundDays).Format(time.DateOnly)
			v.RefundBy = &by
		}
	}
	return v, nil
}

// FlightOrderAdminView adds the supplier side. No date of birth here either.
type FlightOrderAdminView struct {
	FlightView
	OrderAdmin
	Instant bool `json:"instant"`
}

// OrderAdmin is what admins see of any travel order.
type OrderAdmin struct {
	BookingID       uuid.UUID       `json:"booking_id"`
	Code            string          `json:"code"`
	BookingStatus   string          `json:"booking_status"`
	TotalPaise      int64           `json:"total_paise"`
	Supplier        string          `json:"supplier"`
	OfferID         string          `json:"offer_id"`
	BlockKey        string          `json:"block_key"`
	BlockExpiresAt  time.Time       `json:"block_expires_at"`
	TicketRef       *string         `json:"ticket_ref"`
	SupplierNet     int64           `json:"supplier_net_paise"`
	ConfirmAttempts int32           `json:"confirm_attempts"`
	StatusChecks    int32           `json:"status_checks"`
	AttentionReason *string         `json:"attention_reason"`
	LastError       *string         `json:"last_error"`
	ResolutionNote  *string         `json:"resolution_note"`
	CreatedAt       time.Time       `json:"created_at"`
	Calls           []db.TravelCall `json:"calls"`
	Refunds         []RefundView    `json:"refunds"`
}

func (s *Service) FlightOrderAdmin(ctx context.Context, orderID uuid.UUID) (*FlightOrderAdminView, error) {
	o, err := s.q.GetTravelOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	b, err := s.q.GetBookingForTravelOrder(ctx, &orderID)
	if err != nil {
		return nil, err
	}
	v, err := s.flightView(ctx, b)
	if err != nil {
		return nil, err
	}
	v.FareChange = nil // the payment order is the customer's
	f, err := s.q.GetFlightOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	calls, err := s.q.ListTravelCalls(ctx, &orderID)
	if err != nil {
		return nil, err
	}
	refunds, err := s.q.ListRefundsForBooking(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	a := &FlightOrderAdminView{FlightView: *v, Instant: f.Instant, OrderAdmin: OrderAdmin{BookingID: b.ID, Code: b.Code, BookingStatus: b.Status,
		TotalPaise: b.TotalPaise, Supplier: o.Supplier, OfferID: o.TripID, BlockKey: o.BlockKey, BlockExpiresAt: o.BlockExpiresAt, TicketRef: o.TicketRef,
		SupplierNet: o.SupplierNetPaise, ConfirmAttempts: o.ConfirmAttempts, StatusChecks: o.StatusChecks, AttentionReason: o.AttentionReason,
		LastError: o.LastError, ResolutionNote: o.ResolutionNote, CreatedAt: o.CreatedAt, Calls: calls, Refunds: make([]RefundView, len(refunds))}}
	for i, r := range refunds {
		a.Refunds[i] = RefundView{ID: r.ID, AmountPaise: r.AmountPaise, Reason: r.Reason, Status: r.Status, CreatedAt: r.CreatedAt, ProcessedAt: r.ProcessedAt}
	}
	return a, nil
}

// ---------- notifications ----------

// FlightReminderBefore: people leave for the airport long before departure.
const FlightReminderBefore = 4 * time.Hour

func flightNumbers(segs []flight.Segment) string {
	out := ""
	for i, s := range segs {
		if i > 0 {
			out += ", "
		}
		out += s.FlightNo
	}
	return out
}

func flightReminder(ctx context.Context, q *db.Queries, b db.GetBookingNotifyInfoRow, data map[string]string, o db.TravelOrder, segs []flight.Segment, key string) error {
	at := o.DepartsAt.Add(-FlightReminderBefore)
	if !at.After(time.Now().Add(5 * time.Minute)) {
		return nil
	}
	return notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindReminder, Key: key, Data: data, SendAfter: at,
		Title: "Your flight to " + o.Destination + " leaves in 4 hours",
		Body: fmt.Sprintf("%s departs %s from %s. Check in with the airline (PNR %s) and carry a photo ID.", flightNumbers(segs),
			o.DepartsAt.In(ist).Format("3:04 PM"), b.VenueName, deref(o.Pnr)),
	}, notify.ChannelPush)
}

func notifyFlightConfirmed(ctx context.Context, q *db.Queries, b db.GetBookingNotifyInfoRow, data map[string]string) error {
	o, err := q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	f, err := q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return err
	}
	segs := currentSegments(f)
	if err := notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindConfirmed, Key: "confirmed:" + b.ID.String(), Data: data,
		Title: "Flight ticket confirmed: " + b.Title,
		Body:  fmt.Sprintf("%s · %s %s from %s · PNR %s · Code %s", when(o.DepartsAt), o.OperatorName, flightNumbers(segs), b.VenueName, deref(o.Pnr), b.Code),
	}, notify.ChannelPush, notify.ChannelSMS); err != nil {
		return err
	}
	return flightReminder(ctx, q, b, data, o, segs, "reminder:"+b.ID.String())
}

func bookingData(b db.GetBookingNotifyInfoRow) map[string]string {
	return map[string]string{"booking_id": b.ID.String(), "url": "/booking/" + b.ID.String(), "phone": b.UserPhone}
}

func notifyFareChanged(ctx context.Context, q *db.Queries, bookingID uuid.UUID, extra int64, until time.Time) error {
	b, err := q.GetBookingNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	data, by := bookingData(b), until.In(ist).Format("3:04 PM")
	data["fare_extra"], data["fare_by"], data["fare_code"] = rupees(extra), by, b.Code
	return notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindFlightFareChanged, Key: "fare_changed:" + b.ID.String(), Data: data,
		Title: "Fare changed: " + b.Title,
		Body:  fmt.Sprintf("The airline raised the fare by %s before issuing your ticket (%s). Pay the difference by %s to keep it, or everything you paid is refunded.", rupees(extra), b.Code, by),
	}, notify.ChannelPush, notify.ChannelSMS)
}

func notifyScheduleChanged(ctx context.Context, q *db.Queries, bookingID uuid.UUID, changeID int64, old, now []flight.LegTime, free bool) error {
	b, err := q.GetBookingNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	o, err := q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	f, err := q.GetFlightOrder(ctx, o.ID)
	if err != nil {
		return err
	}
	data := bookingData(b)
	dep, arr := now[0].DepartsAt, now[len(now)-1].ArrivesAt
	data["flight_code"], data["flight_departs"] = b.Code, dep.In(ist).Format("2 Jan, 3:04 PM")
	body := fmt.Sprintf("The airline changed your flight (%s). It now departs %s and arrives %s", b.Code, when(dep), when(arr))
	if len(old) > 0 && !old[0].DepartsAt.Equal(dep) {
		body += " (departure was " + when(old[0].DepartsAt) + ")"
	}
	body += "."
	if free {
		body += " If it no longer suits you, cancel in the app for a full refund, convenience fee included."
	}
	id := fmt.Sprint(changeID)
	if err := notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindFlightScheduleChanged, Key: "schedule:" + id, Data: data,
		Title: "Flight time changed: " + b.Title, Body: body,
	}, notify.ChannelPush, notify.ChannelSMS); err != nil {
		return err
	}
	// The old reminder has the old time.
	if err := q.SkipPendingReminders(ctx, &b.ID); err != nil {
		return err
	}
	return flightReminder(ctx, q, b, bookingData(b), o, currentSegments(f), "reminder:"+b.ID.String()+":"+id)
}

func orderVertical(ctx context.Context, q *db.Queries, orderID uuid.UUID) (string, error) {
	o, err := q.GetTravelOrder(ctx, orderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return o.Vertical, err
}
