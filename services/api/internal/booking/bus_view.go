package booking

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

// BusPassengerView: the ID number itself is never returned, only its type
// and last 4 characters.
type BusPassengerView struct {
	SeatLabel string  `json:"seat_label"`
	Name      string  `json:"name"`
	Age       int32   `json:"age"`
	Gender    string  `json:"gender"`
	Primary   bool    `json:"primary"`
	FarePaise int64   `json:"fare_paise"`
	IDType    *string `json:"id_type"`
	IDMasked  *string `json:"id_masked"`
}

// BusView is the ticket part of a bus booking.
type BusView struct {
	OrderID            uuid.UUID          `json:"order_id"`
	Status             string             `json:"status"` // held | expired | ticketing | confirmed | failed | needs_attention | cancelled | operator_cancelled
	StatusNote         string             `json:"status_note"`
	Operator           string             `json:"operator"`
	BusType            string             `json:"bus_type"`
	Origin             string             `json:"origin"`
	Destination        string             `json:"destination"`
	DepartsAt          time.Time          `json:"departs_at"`
	ArrivesAt          time.Time          `json:"arrives_at"`
	BoardingPoint      bus.Point          `json:"boarding_point"`
	DroppingPoint      bus.Point          `json:"dropping_point"`
	PNR                *string            `json:"pnr"`
	TicketRef          *string            `json:"ticket_ref"`
	Passengers         []BusPassengerView `json:"passengers"`
	ContactPhone       *string            `json:"contact_phone_masked"`
	FarePaise          int64              `json:"fare_paise"`
	Fee                travel.Fee         `json:"fee"`
	FareGST            *travel.FareGST    `json:"fare_gst"` // null until the GST liability is configured (TODO(CA))
	CancellationPolicy []bus.PolicyTier   `json:"cancellation_policy"`
	CancellationCharge *int64             `json:"cancellation_charge_paise"`
	RefundPaise        *int64             `json:"refund_paise"`
	PIIPurged          bool               `json:"pii_purged"`
}

var busStatusNotes = map[string]string{
	"held":               "Seats held. Complete the payment to book them.",
	"expired":            "The seat hold ended before payment.",
	"ticketing":          "Payment received. We're issuing your ticket with the operator: this usually takes under a minute.",
	"needs_attention":    "Payment received. The operator is slow to confirm: our team is on it, and you'll be refunded in full if the ticket can't be issued.",
	"confirmed":          "Ticket confirmed. Carry a photo ID matching the passenger names.",
	"failed":             "The operator couldn't issue this ticket. Everything you paid is being refunded, convenience fee included.",
	"cancelled":          "You cancelled this ticket.",
	"operator_cancelled": "The operator cancelled this trip. Everything you paid is being refunded, convenience fee included.",
}

func (s *Service) busView(ctx context.Context, orderID uuid.UUID) (*BusView, error) {
	o, err := s.q.GetTravelOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	ps, err := s.q.ListTravelPassengers(ctx, o.ID)
	if err != nil {
		return nil, err
	}
	v := &BusView{
		OrderID: o.ID, Status: o.Status, StatusNote: busStatusNotes[o.Status], Operator: o.OperatorName, BusType: o.BusType,
		Origin: o.Origin, Destination: o.Destination, DepartsAt: o.DepartsAt, ArrivesAt: o.ArrivesAt,
		PNR: o.Pnr, TicketRef: o.TicketRef, FarePaise: o.FarePaise,
		Fee:                travel.Fee{Mode: o.FeeMode, Paise: o.FeePaise, GST: o.FeeGstPaise, GSTBps: 1800, Note: travel.FeeNote},
		CancellationCharge: o.CancellationChargePaise, RefundPaise: o.RefundPaise, PIIPurged: o.PiiPurgedAt != nil,
		Passengers: make([]BusPassengerView, len(ps)),
	}
	_ = json.Unmarshal(o.BoardingPoint, &v.BoardingPoint)
	_ = json.Unmarshal(o.DroppingPoint, &v.DroppingPoint)
	var pol struct {
		Tiers []bus.PolicyTier `json:"tiers"`
	}
	_ = json.Unmarshal(o.CancellationPolicy, &pol)
	v.CancellationPolicy = pol.Tiers
	if v.CancellationPolicy == nil {
		v.CancellationPolicy = []bus.PolicyTier{}
	}
	if o.ContactPhone != nil {
		m := auth.MaskPhone(*o.ContactPhone)
		v.ContactPhone = &m
	}
	// TODO(CA): fare GST is shown only once BUS_GST_LIABILITY is set.
	if s.cfg.Bus != nil && s.cfg.Bus.GSTLiability != nil {
		v.FareGST = &travel.FareGST{RateBps: int(o.GstRateBps), Paise: o.GstPaise, Liable: o.GstLiable}
	}
	for i, p := range ps {
		v.Passengers[i] = BusPassengerView{SeatLabel: p.SeatLabel, Name: p.Name, Age: p.Age, Gender: p.Gender, Primary: p.IsPrimary,
			FarePaise: p.FarePaise, IDType: p.IDType, IDMasked: travel.MaskID(p.IDLast4)}
	}
	return v, nil
}

// BusOrderAdminView is the admin's view of an order: everything about the
// ticket and the supplier calls, never a full ID number.
type BusOrderAdminView struct {
	BusView
	BookingID       uuid.UUID       `json:"booking_id"`
	Code            string          `json:"code"`
	BookingStatus   string          `json:"booking_status"`
	TotalPaise      int64           `json:"total_paise"`
	Supplier        string          `json:"supplier"`
	TripID          string          `json:"trip_id"`
	BlockKey        string          `json:"block_key"`
	BlockExpiresAt  time.Time       `json:"block_expires_at"`
	OperatorEntity  string          `json:"operator_entity_type"`
	GST             travel.FareGST  `json:"gst"` // always shown to admins (TODO(CA))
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

func (s *Service) BusOrderAdmin(ctx context.Context, orderID uuid.UUID) (*BusOrderAdminView, error) {
	v, err := s.busView(ctx, orderID)
	if err != nil {
		return nil, err
	}
	o, err := s.q.GetTravelOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	b, err := s.q.GetBookingForTravelOrder(ctx, &orderID)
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
	a := &BusOrderAdminView{BusView: *v, BookingID: b.ID, Code: b.Code, BookingStatus: b.Status, TotalPaise: b.TotalPaise,
		Supplier: o.Supplier, TripID: o.TripID, BlockKey: o.BlockKey, BlockExpiresAt: o.BlockExpiresAt, OperatorEntity: o.OperatorEntityType,
		GST:         travel.FareGST{RateBps: int(o.GstRateBps), Paise: o.GstPaise, Liable: o.GstLiable},
		SupplierNet: o.SupplierNetPaise, ConfirmAttempts: o.ConfirmAttempts, StatusChecks: o.StatusChecks,
		AttentionReason: o.AttentionReason, LastError: o.LastError, ResolutionNote: o.ResolutionNote, CreatedAt: o.CreatedAt,
		Calls: calls, Refunds: make([]RefundView, len(refunds))}
	for i, r := range refunds {
		a.Refunds[i] = RefundView{ID: r.ID, AmountPaise: r.AmountPaise, Reason: r.Reason, Status: r.Status, CreatedAt: r.CreatedAt, ProcessedAt: r.ProcessedAt}
	}
	return a, nil
}
