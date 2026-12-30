package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

// ReminderBefore is how long before the show the reminder push goes out.
const ReminderBefore = 2 * time.Hour

var ist = time.FixedZone("IST", 5*3600+1800)

func when(t time.Time) string { return t.In(ist).Format("Mon 2 Jan, 3:04 PM") }

func rupees(p int64) string {
	if p%100 == 0 {
		return fmt.Sprintf("₹%d", p/100)
	}
	return fmt.Sprintf("₹%d.%02d", p/100, p%100)
}

func ticketWord(vertical string) string {
	switch vertical {
	case VerticalEvent:
		return "Tickets"
	case VerticalRestaurant:
		return "Table"
	}
	return "Seats"
}

// All notify* helpers run inside the caller's transaction (q is tx-bound).

func notifyConfirmed(ctx context.Context, q *db.Queries, bookingID uuid.UUID) error {
	b, err := q.GetBookingNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	data := map[string]string{"booking_id": b.ID.String(), "url": "/booking/" + b.ID.String(), "phone": b.UserPhone}
	switch b.Vertical {
	case VerticalRestaurant:
		return notifyReservationConfirmed(ctx, q, b, data)
	case VerticalBus:
		return notifyBusConfirmed(ctx, q, b, data)
	case VerticalFlight:
		return notifyFlightConfirmed(ctx, q, b, data)
	}
	if err := notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindConfirmed, Key: "confirmed:" + b.ID.String(), Data: data,
		Title: "Booking confirmed: " + b.Title,
		Body:  fmt.Sprintf("%s · %s, %s · %s %s · Code %s", when(b.StartsAt), b.VenueName, b.HallName, ticketWord(b.Vertical), b.Seats, b.Code),
	}, notify.ChannelPush, notify.ChannelSMS); err != nil {
		return err
	}
	if at := b.StartsAt.Add(-ReminderBefore); at.After(time.Now().Add(5 * time.Minute)) {
		return notify.Enqueue(ctx, q, notify.Message{
			UserID: b.UserID, BookingID: b.ID, Kind: notify.KindReminder, Key: "reminder:" + b.ID.String(), Data: data,
			SendAfter: at,
			Title:     b.Title + " starts in 2 hours",
			Body:      fmt.Sprintf("%s at %s, %s. %s %s. Show your QR ticket at the entrance.", b.StartsAt.In(ist).Format("3:04 PM"), b.VenueName, b.HallName, ticketWord(b.Vertical), b.Seats),
		}, notify.ChannelPush)
	}
	return nil
}

var cancelText = map[string]string{
	"user":            "You cancelled this booking. Your refund of %s is on its way (5-7 working days).",
	"show_cancelled":  "The organiser cancelled this show. You'll get a full refund of %s.",
	"late_payment":    "Your payment arrived after the seats were released, so it's being refunded in full (%s).",
	"amount_mismatch": "There was a problem with the payment amount. It's being refunded in full (%s).",
	"admin":           "Support cancelled this booking. Refund: %s.",
	// bus
	"ticket_failed":      "The operator couldn't issue your ticket. Everything you paid (%s) is being refunded, convenience fee included.",
	"operator_cancelled": "The operator cancelled this trip. Everything you paid (%s) is being refunded, convenience fee included.",
}

var flightCancelText = map[string]string{
	"user":               "You cancelled this flight. Your refund of %s is on its way; it must reach you within 14 working days.",
	"schedule_change":    "You cancelled after the airline changed the schedule. Everything you paid (%s) is being refunded, convenience fee included.",
	"ticket_failed":      "The airline couldn't issue your ticket. Everything you paid (%s) is being refunded, convenience fee included.",
	"fare_changed":       "The fare went up and the difference wasn't paid, so no ticket was issued. Everything you paid (%s) is being refunded, convenience fee included.",
	"operator_cancelled": "The airline cancelled this flight. Everything you paid (%s) is being refunded, convenience fee included.",
	"late_payment":       "Your payment arrived after the fare could no longer be kept, so it's being refunded in full (%s).",
}

func notifyCancelled(ctx context.Context, q *db.Queries, bookingID uuid.UUID, reason string, refundPaise int64) error {
	b, err := q.GetBookingNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	if err := q.SkipPendingReminders(ctx, &b.ID); err != nil {
		return err
	}
	tmpl, ok := cancelText[reason]
	if !ok {
		tmpl = "Your booking was cancelled. Refund: %s."
	}
	if t := flightCancelText[reason]; t != "" && b.Vertical == VerticalFlight {
		tmpl = t
	}
	if b.Vertical == VerticalRestaurant {
		if err := notifyPartnerReservation(ctx, q, b.ID, notify.KindPartnerReservationCancelled, reason, refundPaise); err != nil {
			return err
		}
		tmpl = reservationCancelText(reason, refundPaise)
	}
	return notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindCancelled, Key: "cancelled:" + b.ID.String(),
		Data:  map[string]string{"booking_id": b.ID.String(), "url": "/booking/" + b.ID.String(), "phone": b.UserPhone},
		Title: "Booking cancelled: " + b.Title,
		Body:  fmt.Sprintf(tmpl, rupees(refundPaise)),
	}, notify.ChannelPush, notify.ChannelSMS)
}

func notifyRefunded(ctx context.Context, q *db.Queries, bookingID, refundID uuid.UUID, amount int64) error {
	b, err := q.GetBookingNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	if b.Vertical == VerticalRestaurant {
		if err := notifyPartnerReservation(ctx, q, b.ID, notify.KindPartnerReservationRefunded, refundID.String(), amount); err != nil {
			return err
		}
	}
	return notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindRefunded, Key: "refunded:" + refundID.String(),
		Data:  map[string]string{"booking_id": b.ID.String(), "url": "/booking/" + b.ID.String(), "phone": b.UserPhone},
		Title: "Refund processed: " + rupees(amount),
		Body:  fmt.Sprintf("%s for %s (%s) is on its way to your original payment method.", rupees(amount), b.Title, b.Code),
	}, notify.ChannelPush, notify.ChannelSMS)
}

// ReminderStillRelevant is the Dispatcher's veto: reminders go out only for
// tickets that are still valid and shows that haven't started.
func (s *Service) ReminderStillRelevant(ctx context.Context, n db.Notification) (bool, error) {
	if n.Kind != notify.KindReminder || n.BookingID == nil {
		return true, nil
	}
	b, err := s.q.GetBookingNotifyInfo(ctx, *n.BookingID)
	if err != nil {
		return false, err
	}
	return b.Status == "confirmed" && b.TicketStatus == "valid" && b.StartsAt.After(time.Now()), nil
}

// tdsBase maps config to pricing (empty → excl_gst).
func (c Config) tdsBase() pricing.TDSBase {
	if c.TDSBase == pricing.TDSBaseInclGST {
		return pricing.TDSBaseInclGST
	}
	return pricing.TDSBaseExclGST
}

// ---------- restaurants ----------

func notifyReservationConfirmed(ctx context.Context, q *db.Queries, b db.GetBookingNotifyInfoRow, data map[string]string) error {
	r, err := q.GetReservationNotifyInfo(ctx, b.ID)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("%s · %s · %s · Code %s. Show the QR at the restaurant.", when(b.StartsAt), b.VenueName, b.Seats, b.Code)
	if r.Mode == "deposit" {
		body += fmt.Sprintf(" Your %s deposit will be adjusted against the bill.", rupees(r.TicketAmountPaise))
	}
	if err := notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindConfirmed, Key: "confirmed:" + b.ID.String(), Data: data,
		Title: "Table booked: " + b.Title, Body: body,
	}, notify.ChannelPush, notify.ChannelSMS); err != nil {
		return err
	}
	if at := b.StartsAt.Add(-ReminderBefore); at.After(time.Now().Add(5 * time.Minute)) {
		if err := notify.Enqueue(ctx, q, notify.Message{
			UserID: b.UserID, BookingID: b.ID, Kind: notify.KindReminder, Key: "reminder:" + b.ID.String(), Data: data,
			SendAfter: at,
			Title:     "Your table at " + b.Title + " is in 2 hours",
			Body:      fmt.Sprintf("%s at %s, %s. %s. Show your QR at the restaurant.", b.StartsAt.In(ist).Format("3:04 PM"), b.Title, b.VenueAddress, b.Seats),
		}, notify.ChannelPush); err != nil {
			return err
		}
	}
	return notifyPartnerReservation(ctx, q, b.ID, notify.KindPartnerReservationNew, "", 0)
}

// ---------- bus ----------

func notifyBusConfirmed(ctx context.Context, q *db.Queries, b db.GetBookingNotifyInfoRow, data map[string]string) error {
	o, err := q.GetTravelOrder(ctx, *b.TravelOrderID)
	if err != nil {
		return err
	}
	var bp bus.Point
	_ = json.Unmarshal(o.BoardingPoint, &bp)
	board := b.StartsAt
	if !bp.Time.IsZero() {
		board = bp.Time
	}
	pnr := ""
	if o.Pnr != nil {
		pnr = " · PNR " + *o.Pnr
	}
	if err := notify.Enqueue(ctx, q, notify.Message{
		UserID: b.UserID, BookingID: b.ID, Kind: notify.KindConfirmed, Key: "confirmed:" + b.ID.String(), Data: data,
		Title: "Bus ticket confirmed: " + b.Title,
		Body:  fmt.Sprintf("%s · %s · Board at %s, %s · Seats %s%s · Code %s", when(b.StartsAt), o.OperatorName, bp.Name, board.In(ist).Format("3:04 PM"), b.Seats, pnr, b.Code),
	}, notify.ChannelPush, notify.ChannelSMS); err != nil {
		return err
	}
	if at := board.Add(-ReminderBefore); at.After(time.Now().Add(5 * time.Minute)) {
		return notify.Enqueue(ctx, q, notify.Message{
			UserID: b.UserID, BookingID: b.ID, Kind: notify.KindReminder, Key: "reminder:" + b.ID.String(), Data: data,
			SendAfter: at,
			Title:     "Your bus to " + o.Destination + " leaves in 2 hours",
			Body:      fmt.Sprintf("Board at %s by %s%s. Seats %s. Carry a photo ID.", bp.Name, board.In(ist).Format("3:04 PM"), pnr, b.Seats),
		}, notify.ChannelPush)
	}
	return nil
}

func reservationCancelText(reason string, refund int64) string {
	switch reason {
	case "user":
		if refund > 0 {
			return "You cancelled your table. Your refund of %s is on its way (5-7 working days)."
		}
		return "You cancelled your table reservation.%.0s"
	case "show_cancelled":
		if refund > 0 {
			return "The restaurant cancelled this time slot. You'll get a full refund of %s."
		}
		return "The restaurant cancelled this time slot. Sorry for the trouble: please pick another time.%.0s"
	}
	if t, ok := cancelText[reason]; ok {
		return t
	}
	return "Your reservation was cancelled. Refund: %s."
}

// notifyPartnerReservation alerts the restaurant's owners and managers
// (push to their devices if any, SMS and email; dev loggers for now). ref
// makes the dedupe key unique per refund.
func notifyPartnerReservation(ctx context.Context, q *db.Queries, bookingID uuid.UUID, kind, ref string, amount int64) error {
	r, err := q.GetReservationNotifyInfo(ctx, bookingID)
	if err != nil {
		return err
	}
	if r.PartnerID == nil {
		return nil
	}
	people, err := q.ListPartnerAlertRecipients(ctx, *r.PartnerID)
	if err != nil {
		return err
	}
	slot := r.StartsAt.In(ist).Format("Mon 2 Jan, 3:04 PM")
	guest := r.GuestName
	if guest == "" {
		guest = "A guest"
	}
	var title, body string
	switch kind {
	case notify.KindPartnerReservationNew:
		title = fmt.Sprintf("New reservation: %s, %s", tableLabel(int(r.PartySize)), slot)
		body = fmt.Sprintf("%s booked %s at %s for %s (code %s).", guest, tableLabel(int(r.PartySize)), r.RestaurantName, slot, r.Code)
		if r.Mode == "deposit" {
			body += fmt.Sprintf(" Guest paid %s deposit; deduct %s from the bill; you receive %s after commission.",
				rupees(r.TicketAmountPaise), rupees(r.TicketAmountPaise), rupees(r.PartnerNetPaise))
		}
		if r.SpecialRequest != "" {
			body += " Request: " + r.SpecialRequest
		}
	case notify.KindPartnerReservationCancelled:
		title = fmt.Sprintf("Reservation cancelled: %s, %s", tableLabel(int(r.PartySize)), slot)
		by := "The guest cancelled"
		if ref == "show_cancelled" {
			by = "Cancelled with the slot"
		}
		body = fmt.Sprintf("%s %s at %s for %s (code %s).", by, tableLabel(int(r.PartySize)), r.RestaurantName, slot, r.Code)
		if amount > 0 {
			body += fmt.Sprintf(" Refund to the guest: %s.", rupees(amount))
		}
	case notify.KindPartnerReservationRefunded:
		title = fmt.Sprintf("Deposit refunded: %s", rupees(amount))
		body = fmt.Sprintf("%s of the deposit for %s at %s (%s, code %s) was refunded to the guest.", rupees(amount), tableLabel(int(r.PartySize)), r.RestaurantName, slot, r.Code)
	}
	for _, p := range people {
		key := kind + ":" + r.ID.String() + ":" + p.ID.String()
		if ref != "" {
			key += ":" + ref
		}
		if err := notify.Enqueue(ctx, q, notify.Message{
			UserID: p.ID, BookingID: r.ID, Kind: kind, Key: key, Title: title, Body: body,
			Data: map[string]string{"phone": p.Phone, "email": p.Email, "partner_id": r.PartnerID.String(),
				"restaurant_id": r.RestaurantID.String(), "booking_id": r.ID.String()},
		}, notify.ChannelPush, notify.ChannelSMS, notify.ChannelEmail); err != nil {
			return err
		}
	}
	return nil
}
