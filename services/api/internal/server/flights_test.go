package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// ---------- helpers ----------

var flightIST = time.FixedZone("IST", 19800)

const flightChildDOB, flightInfantDOB = "2019-03-14", "2026-02-11" // invented; never in any response

func flightFee(pax int) int64 { return int64(pax) * (19900 + 3582) } // default ₹199 per traveller + 18% GST

func flightDay() time.Time { return time.Now().In(flightIST).AddDate(0, 0, 6) }

// pickFlight finds an offer three-quarters like a customer would: search,
// choose, open it (which re-prices).
func (b *bookingEnv) pickFlight(holdable bool, fare string, adults, children, infants int) map[string]any {
	b.t.Helper()
	r := b.do("GET", fmt.Sprintf("/api/v1/flights/search?from=DEL&to=BLR&date=%s&adults=%d&children=%d&infants=%d", flightDay().Format(time.DateOnly), adults, children, infants), nil, nil)
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	for _, x := range r.Body["offers"].([]any) {
		o := x.(map[string]any)
		if o["holdable"] == holdable && o["fare_name"] == fare {
			d := b.do("GET", "/api/v1/flights/offers/"+o["id"].(string), nil, nil)
			require.Equal(b.t, 200, d.Code, string(d.Raw))
			return d.Body["offer"].(map[string]any)
		}
	}
	b.t.Fatalf("no %s offer with holdable=%v", fare, holdable)
	return nil
}

func fareOf(o map[string]any) int64 { return int64(o["total_paise"].(float64)) }

func flightBody(o map[string]any) map[string]any {
	first := []string{"Asha", "Ravi", "Meera", "Arjun", "Leela", "Kabir", "Nila", "Dev", "Tara"}
	var pax []map[string]any
	for i, x := range o["fares"].([]any) {
		m := map[string]any{"type": x.(map[string]any)["pax_type"], "title": "Ms", "first_name": first[i%len(first)], "last_name": "Rao"}
		switch m["type"] {
		case "child":
			m["title"], m["dob"] = "Mstr", flightChildDOB
		case "infant":
			m["title"], m["dob"] = "Miss", flightInfantDOB
		}
		pax = append(pax, m)
	}
	return map[string]any{"offer_id": o["id"], "passengers": pax, "expected_fare_paise": fareOf(o)}
}

func (b *bookingEnv) flightHold(s session, body map[string]any) (resp, held) {
	b.t.Helper()
	r := b.do("POST", "/api/v1/flights/holds", body, b.idem(s))
	if r.Code != 201 {
		return r, held{}
	}
	bk := r.Body["booking"].(map[string]any)
	return r, held{bookingID: bk["id"].(string), orderID: r.Body["checkout"].(map[string]any)["order_id"].(string), total: bk["total_paise"].(float64), code: bk["code"].(string)}
}

// flightBook holds, pays and tickets one adult.
func (b *bookingEnv) flightBook(s session, holdable bool, fare string) (held, map[string]any) {
	b.t.Helper()
	o := b.pickFlight(holdable, fare, 1, 0, 0)
	r, h := b.flightHold(s, flightBody(o))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	b.pay(s, h)
	b.drainJobs()
	require.Equal(b.t, "confirmed", b.booking(s, h.bookingID)["status"])
	return h, o
}

func (b *bookingEnv) flightOf(s session, id string) (map[string]any, map[string]any) {
	v := b.booking(s, id)
	return v, v["flight"].(map[string]any)
}

func (b *bookingEnv) lapse(bookingID string) {
	b.t.Helper()
	raw, _ := json.Marshal(map[string]any{"booking_id": bookingID})
	require.NoError(b.t, b.svc.FlightFareLapseJob(context.Background(), raw))
}

// ---------- flags & search ----------

func TestFlightFeatureFlagOff(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.FeatureFlights = "false" })
	r := b.do("GET", "/api/v1/features", nil, nil)
	assert.Equal(t, true, r.Body["bus"])
	assert.Equal(t, false, r.Body["flights"])
	for _, p := range []string{"airports", "search?from=DEL&to=BLR&date=" + flightDay().Format(time.DateOnly), "offers/x"} {
		r = b.do("GET", "/api/v1/flights/"+p, nil, nil)
		assert.Equal(t, 404, r.Code, p)
		assert.Equal(t, "feature_disabled", r.errCode(), p)
	}
	r = b.do("POST", "/api/v1/flights/holds", map[string]any{"offer_id": "x"}, b.idem(b.login(testutil.RandomPhone())))
	assert.Equal(t, 404, r.Code)
}

func TestFlightSearch(t *testing.T) {
	b := newBookingEnv(t, nil)
	r := b.do("GET", "/api/v1/flights/airports?q=bangalore", nil, nil)
	require.Equal(t, 200, r.Code)
	assert.Equal(t, "BLR", r.Body["airports"].([]any)[0].(map[string]any)["code"], "the old city name works")

	day := flightDay().Format(time.DateOnly)
	for q, code := range map[string]string{
		"from=DEL&to=DEL&date=" + day:                          "invalid_route",
		"from=DEL&to=XXX&date=" + day:                          "invalid_route",
		"from=DEL&to=BLR&date=2020-01-01":                      "invalid_date",
		"from=DEL&to=BLR&date=" + day + "&adults=0":            "invalid_party",
		"from=DEL&to=BLR&date=" + day + "&adults=6&children=4": "invalid_party",
		"from=DEL&to=BLR&date=" + day + "&adults=1&infants=2":  "invalid_party",
		"from=DEL&to=BLR&date=" + day + "&cabin=first":         "invalid_cabin",
	} {
		r = b.do("GET", "/api/v1/flights/search?"+q, nil, nil)
		assert.Equal(t, 400, r.Code, q)
		assert.Equal(t, code, r.errCode(), q)
	}
	r = b.do("GET", "/api/v1/flights/search?from=DEL&to=BLR&adults=2&children=1&infants=1&date="+day, nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	require.NotEmpty(t, r.Body["offers"])
	assert.EqualValues(t, 19900, r.Body["fee_setting"].(map[string]any)["amount_paise"], "the fee is shown with the results")
	o := b.pickFlight(true, "Saver", 2, 1, 1)
	assert.Len(t, o["fares"], 4)
	d := b.do("GET", "/api/v1/flights/offers/"+o["id"].(string), nil, nil)
	assert.EqualValues(t, fareOf(o)+flightFee(4), d.Body["total_paise"], "the fee covers infants too")
	r = b.do("GET", "/api/v1/flights/offers/nonsense", nil, nil)
	assert.Equal(t, 404, r.Code)
	assert.Equal(t, "offer_not_found", r.errCode())
}

// ---------- the happy path ----------

func TestFlightBookPayAndTicket(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	for _, holdable := range []bool{true, false} {
		o := b.pickFlight(holdable, "Saver", 2, 1, 1)
		r, h := b.flightHold(u, flightBody(o))
		require.Equal(t, 201, r.Code, string(r.Raw))
		assert.NotContains(t, string(r.Raw), flightChildDOB, "dates of birth are never returned")
		bk := r.Body["booking"].(map[string]any)
		assert.Equal(t, "flight", bk["vertical"])
		assert.EqualValues(t, 3, bk["seat_count"], "an infant has no seat")
		assert.EqualValues(t, fareOf(o)+flightFee(4), bk["total_paise"])
		assert.Len(t, bk["flight"].(map[string]any)["passengers"], 4)
		v := b.pay(u, h)
		assert.Equal(t, "processing", v["status"])
		b.drainJobs()
		v, f := b.flightOf(u, h.bookingID)
		assert.Equal(t, "confirmed", v["status"])
		assert.NotEmpty(t, f["pnr"])
		for _, p := range f["passengers"].([]any) {
			assert.NotEmpty(t, p.(map[string]any)["ticket_number"])
		}
		for _, tk := range v["tickets"].([]any) {
			assert.Nil(t, tk.(map[string]any)["qr_token"])
		}
		ord := b.busOrderOf(h.bookingID)
		assert.Equal(t, 1, b.airMock.TicketCount(context.Background(), ord.BlockKey))
		var debit, net int64
		require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT w.amount_paise, o.supplier_net_paise FROM wallet_ledger w JOIN travel_orders o ON o.id = w.order_id WHERE o.id = $1", ord.ID).Scan(&debit, &net))
		assert.Equal(t, -net, debit)
		assert.Less(t, net, fareOf(o), "the net fare the supplier charged, not our estimate")
		assert.Empty(t, b.refunds(h.bookingID))
		assert.Contains(t, b.noteBodies(h.bookingID, "booking_confirmed"), "PNR")

		other := b.login(testutil.RandomPhone())
		assert.Equal(t, 404, b.do("GET", "/api/v1/bookings/"+h.bookingID, nil, bearer(other.Access)).Code)
		assert.Equal(t, 404, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(other)).Code)
		assert.Equal(t, 404, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/fare-change/decline", nil, bearer(other.Access)).Code)
		ao := b.do("GET", "/api/v1/admin/travel/orders/"+ord.ID, nil, bearer(b.busAdmin().Access))
		require.Equal(t, 200, ao.Code, string(ao.Raw))
		assert.Equal(t, "flight", ao.Body["vertical"])
		assert.Contains(t, string(ao.Raw), `"op":"ticket"`)
		assert.NotContains(t, string(ao.Raw), flightChildDOB)
	}
	assert.NotContains(t, b.dbText("flight_passengers", "flight_orders", "travel_orders", "travel_calls", "booking_items", "notifications"), flightChildDOB, "sealed at rest, never logged")
	l := b.do("GET", "/api/v1/bookings", nil, bearer(u.Access))
	assert.Equal(t, 2, strings.Count(string(l.Raw), `"vertical":"flight"`))
}

func TestFlightPassengerRules(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	o := b.pickFlight(true, "Saver", 2, 1, 1)
	day := flightDay()
	try := func(want string, i int, edit map[string]any) {
		t.Helper()
		body := flightBody(o)
		for k, v := range edit {
			body["passengers"].([]map[string]any)[i][k] = v
		}
		r, _ := b.flightHold(u, body)
		assert.Equal(t, 422, r.Code, string(r.Raw))
		assert.Equal(t, want, r.errCode())
	}
	try("invalid_name", 0, map[string]any{"first_name": "Asha2"})
	try("invalid_title", 0, map[string]any{"title": "Miss"})
	try("invalid_title", 2, map[string]any{"title": "Mr"})
	try("duplicate_passenger", 1, map[string]any{"first_name": "asha"})
	try("dob_required", 2, map[string]any{"dob": ""})
	try("passenger_type", 1, map[string]any{"type": "child"})
	// Ages count on the day of travel.
	try("dob_mismatch", 2, map[string]any{"dob": day.AddDate(-12, 0, 0).Format(time.DateOnly)}) // 12 that day: adult fare
	try("dob_mismatch", 3, map[string]any{"dob": day.AddDate(-2, 0, 0).Format(time.DateOnly)})  // 2 that day: child fare
	body := flightBody(o)
	body["passengers"].([]map[string]any)[2]["dob"] = day.AddDate(-12, 0, 1).Format(time.DateOnly)
	body["passengers"].([]map[string]any)[3]["dob"] = day.AddDate(-2, 0, 1).Format(time.DateOnly)
	r, _ := b.flightHold(u, body)
	assert.Equal(t, 201, r.Code, "one day younger is fine: %s", r.Raw)
	body = flightBody(o)
	body["passengers"] = body["passengers"].([]map[string]any)[:3]
	r, _ = b.flightHold(u, body)
	assert.Equal(t, "passenger_count", r.errCode())
	r, _ = b.flightHold(u, map[string]any{})
	assert.Equal(t, 400, r.Code)
}

func TestFlightHoldRefusals(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	o := b.pickFlight(true, "Saver", 1, 0, 0)
	b.airMock.SetFaults(flight.Faults{FareBumpPaise: 50000})
	r, _ := b.flightHold(u, flightBody(o))
	require.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "fare_changed", r.errCode())
	assert.EqualValues(t, fareOf(o)+52500, r.Body["error"].(map[string]any)["details"].(map[string]any)["new_fare_paise"], "basic fare +₹500 and its 5% GST")
	for fault, code := range map[string]string{"sold_out": "fare_unavailable", "reject": "flight_rejected", "unknown": "flight_unavailable"} {
		b.airMock.SetFaults(flight.Faults{Hold: fault})
		r, _ = b.flightHold(u, flightBody(o))
		assert.Equal(t, code, r.errCode(), fault)
	}
	b.airMock.SetFaults(flight.Faults{})
	require.NoError(t, b.airMock.SetBalance(context.Background(), fareOf(o)-1))
	r, _ = b.flightHold(u, flightBody(o))
	assert.Equal(t, 503, r.Code)
	assert.Equal(t, 1, b.count("SELECT count(*) FROM ops_alerts WHERE kind = 'wallet_low' AND key = 'mockair'"))
	assert.Zero(t, b.count("SELECT count(*) FROM bookings"), "nothing was booked and no payment taken")
}

// ---------- the fare moves between payment and ticketing ----------

func TestFlightFareFallsBeforeTicketing(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	o := b.pickFlight(false, "Saver", 1, 0, 0)
	r, h := b.flightHold(u, flightBody(o))
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.airMock.SetFaults(flight.Faults{FareBumpPaise: -20000})
	b.pay(u, h)
	b.drainJobs()
	v, f := b.flightOf(u, h.bookingID)
	assert.Equal(t, "confirmed", v["status"])
	assert.EqualValues(t, fareOf(o)-21000, f["fare_paise"], "₹200 less and 5% GST on it")
	assert.EqualValues(t, h.total-21000, v["total_paise"])
	assert.Equal(t, []string{"fare_drop:21000"}, b.refunds(h.bookingID))
	ord := b.busOrderOf(h.bookingID)
	assert.Equal(t, 2, ord.Attempts, "refused at the old fare, ticketed at the new one")
	assert.Equal(t, 1, b.airMock.TicketCount(context.Background(), ord.BlockKey))
}

func TestFlightFareRisesBeforeTicketing(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	rise := func() (held, map[string]any) {
		b.airMock.SetFaults(flight.Faults{})
		o := b.pickFlight(false, "Saver", 1, 0, 0)
		r, h := b.flightHold(u, flightBody(o))
		require.Equal(t, 201, r.Code, string(r.Raw))
		b.airMock.SetFaults(flight.Faults{FareBumpPaise: 40000})
		b.pay(u, h)
		b.drainJobs()
		v, f := b.flightOf(u, h.bookingID)
		require.Equal(t, "processing", v["status"])
		require.Equal(t, "fare_changed", f["status"])
		fc := f["fare_change"].(map[string]any)
		assert.EqualValues(t, fareOf(o), fc["old_fare_paise"])
		assert.EqualValues(t, fareOf(o)+42000, fc["new_fare_paise"])
		assert.EqualValues(t, 42000, fc["extra_paise"])
		assert.Contains(t, b.noteBodies(h.bookingID, "flight_fare_changed"), "₹420")
		return h, o
	}

	// Pays the difference: ticketed at the new fare. The deadline job is then a no-op.
	h, o := rise()
	b.pay(u, h)
	b.drainJobs()
	b.lapse(h.bookingID)
	v, f := b.flightOf(u, h.bookingID)
	assert.Equal(t, "confirmed", v["status"])
	assert.Nil(t, f["fare_change"])
	assert.EqualValues(t, h.total+42000, v["total_paise"])
	assert.Empty(t, b.refunds(h.bookingID))

	// Cancelling refunds over both payments, never more than each one took.
	b.airMock.SetFaults(flight.Faults{})
	want := int64(v["cancellation"].(map[string]any)["refund_paise"].(float64))
	r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	assert.EqualValues(t, want, b.count("SELECT sum(amount_paise)::bigint FROM refunds WHERE booking_id = $1", h.bookingID))
	assert.Zero(t, b.count(`SELECT count(*) FROM payments p WHERE p.booking_id = $1 AND
		(SELECT COALESCE(sum(amount_paise), 0) FROM refunds r WHERE r.provider_payment_id = p.provider_payment_id) > p.amount_paise`, h.bookingID))

	// Declines: everything back, and a second answer is refused.
	h, o = rise()
	all := fareOf(o) + flightFee(1)
	r = b.do("POST", "/api/v1/bookings/"+h.bookingID+"/fare-change/decline", nil, bearer(u.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "cancelled", r.Body["booking"].(map[string]any)["status"])
	assert.Equal(t, []string{fmt.Sprintf("fare_changed:%d", all)}, b.refunds(h.bookingID))
	assert.Equal(t, 409, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/fare-change/decline", nil, bearer(u.Access)).Code)

	// No answer: the deadline gives everything back; a payment after that is refunded too.
	h, _ = rise()
	b.lapse(h.bookingID)
	b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": h.bookingID, "event": "payment.captured"}, bearer(u.Access))
	b.drainJobs()
	assert.Equal(t, "cancelled", b.booking(u, h.bookingID)["status"])
	assert.Equal(t, []string{fmt.Sprintf("fare_changed:%d", all), "late_payment:42000"}, b.refunds(h.bookingID))

	// Rises again after the extra payment: not asked twice, both payments go back.
	h, _ = rise()
	b.airMock.SetFaults(flight.Faults{FareBumpPaise: 90000})
	b.pay(u, h)
	b.drainJobs()
	assert.Equal(t, "cancelled", b.booking(u, h.bookingID)["status"])
	assert.EqualValues(t, all+42000, b.count("SELECT sum(amount_paise)::bigint FROM refunds WHERE booking_id = $1", h.bookingID))
	assert.Zero(t, b.airMock.TicketCount(context.Background(), b.busOrderOf(h.bookingID).BlockKey))
}

// ---------- refusals and lost replies ----------

func TestFlightTicketRefusedAndUnknown(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	run := func(holdable bool, f flight.Faults) (held, map[string]any, busOrder) {
		b.airMock.SetFaults(flight.Faults{})
		o := b.pickFlight(holdable, "Saver", 1, 0, 0)
		r, h := b.flightHold(u, flightBody(o))
		require.Equal(t, 201, r.Code, string(r.Raw))
		b.airMock.SetFaults(f)
		b.pay(u, h)
		b.drainJobs()
		return h, b.booking(u, h.bookingID), b.busOrderOf(h.bookingID)
	}
	for _, holdable := range []bool{true, false} {
		for _, fault := range []string{"reject", "sold_out"} {
			h, v, _ := run(holdable, flight.Faults{Ticket: fault})
			assert.Equal(t, "ticket_failed", v["cancel_reason"], "%s %v", fault, holdable)
			assert.Equal(t, []string{fmt.Sprintf("ticket_failed:%d", int64(h.total))}, b.refunds(h.bookingID), "fee included")
		}
		// Ticketed, reply lost: found by a status check, never ticketed twice.
		_, v, o := run(holdable, flight.Faults{Ticket: "unknown_after"})
		assert.Equal(t, "confirmed", v["status"])
		assert.Equal(t, 1, o.Attempts)
		assert.Equal(t, 1, b.airMock.TicketCount(ctx, o.BlockKey))
		// No answer at all: an admin is asked.
		h, v, o := run(holdable, flight.Faults{Ticket: "unknown_before", StatusError: true})
		assert.Equal(t, "processing", v["status"])
		assert.Equal(t, "needs_attention", o.Status)
		assert.Equal(t, 1, b.count("SELECT count(*) FROM ops_alerts WHERE kind = 'needs_attention' AND key = $1", o.ID))
		b.airMock.SetFaults(flight.Faults{})
		rr := b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "refund", "note": "no ticket at the airline"}, bearer(b.busAdmin().Access))
		require.Equal(t, 200, rr.Code, string(rr.Raw))
		assert.Equal(t, []string{fmt.Sprintf("ticket_failed:%d", int64(h.total))}, b.refunds(h.bookingID))
	}
	// Not booked, instant fare: "not found" is only believed from the third check.
	h, v, o := run(false, flight.Faults{Ticket: "unknown_before"})
	assert.Equal(t, "ticket_failed", v["cancel_reason"])
	assert.Equal(t, 3, o.Checks)
	assert.Equal(t, 1, o.Attempts)
	assert.Len(t, b.refunds(h.bookingID), 1)
}

// ---------- cancellation ----------

func TestFlightCancellation(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	cancel := func(h held) (map[string]any, int64) {
		quote := int64(b.booking(u, h.bookingID)["cancellation"].(map[string]any)["refund_paise"].(float64))
		r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
		require.Equal(t, 200, r.Code, string(r.Raw))
		v, f := b.flightOf(u, h.bookingID)
		assert.Equal(t, "cancelled", v["status"])
		assert.NotEmpty(t, f["refund_by"])
		return f["refund"].(map[string]any), quote
	}
	fareLine := func(o map[string]any, k string) int64 {
		return int64(o["fares"].([]any)[0].(map[string]any)[k].(float64))
	}

	// Non-refundable: the charge is basic fare + fuel, the statutory charges still come back.
	h, o := b.flightBook(u, true, "Lite")
	rf, quote := cancel(h)
	statutory := fareLine(o, "airport_fees_paise") + fareLine(o, "other_taxes_paise")
	assert.EqualValues(t, statutory, rf["refund_paise"])
	assert.EqualValues(t, fareLine(o, "base_paise")+fareLine(o, "fuel_paise"), rf["charge_paise"])
	assert.Equal(t, []string{fmt.Sprintf("user_cancel:%d", quote)}, b.refunds(h.bookingID))

	// Refundable: fare − charge + GST on it + statutory; the convenience fee is kept.
	h, o = b.flightBook(u, true, "Saver")
	rf, quote = cancel(h)
	assert.EqualValues(t, 300000, rf["charge_paise"], "more than 96 hours before")
	assert.EqualValues(t, quote, rf["refund_paise"])
	assert.Less(t, quote, fareOf(o))

	// The airline asks more than the rules shown at booking: ours apply.
	h, _ = b.flightBook(u, false, "Flex")
	b.airMock.SetFaults(flight.Faults{CancelCharge: 900000})
	rf, quote = cancel(h)
	assert.EqualValues(t, 50000, rf["charge_paise"])
	assert.EqualValues(t, quote, rf["refund_paise"])
	b.airMock.SetFaults(flight.Faults{})
}

func (b *bookingEnv) reconcile() {
	b.t.Helper()
	sum, err := b.svc.ReconcileTravel(context.Background())
	require.NoError(b.t, err)
	require.Zero(b.t, sum.Errors)
}

func TestFlightScheduleChanges(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	notes := func(id string) int {
		return b.count("SELECT count(*) FROM notifications WHERE booking_id = $1 AND kind = 'flight_schedule_changed' AND channel = 'sms'", id)
	}
	h, o := b.flightBook(u, true, "Saver")
	key := b.busOrderOf(h.bookingID).BlockKey
	b.reconcile()
	assert.Zero(t, notes(h.bookingID), "nothing moved")

	// Five minutes: told, no free cancellation.
	require.NoError(t, b.airMock.Reschedule(ctx, key, 5*time.Minute, false))
	b.reconcile()
	b.reconcile()
	assert.Equal(t, 1, notes(h.bookingID), "told once per change")
	v, f := b.flightOf(u, h.bookingID)
	assert.Equal(t, false, f["free_cancel"])
	assert.NotContains(t, b.noteBodies(h.bookingID, "flight_schedule_changed"), "full refund")
	dep, _ := time.Parse(time.RFC3339, o["segments"].([]any)[0].(map[string]any)["departs_at"].(string))
	now, _ := time.Parse(time.RFC3339, f["segments"].([]any)[0].(map[string]any)["departs_at"].(string))
	assert.Equal(t, 5*time.Minute, now.Sub(dep))
	assert.Less(t, int64(v["cancellation"].(map[string]any)["refund_paise"].(float64)), int64(h.total))

	// Small moves add up to two hours from what was bought: full refund offered.
	require.NoError(t, b.airMock.Reschedule(ctx, key, 115*time.Minute, false))
	b.reconcile()
	assert.Equal(t, 2, notes(h.bookingID))
	assert.Contains(t, b.noteBodies(h.bookingID, "flight_schedule_changed"), "full refund")
	assert.Equal(t, 1, b.count("SELECT count(*) FROM notifications WHERE booking_id = $1 AND kind = 'show_reminder' AND status = 'pending'", h.bookingID), "one reminder, at the new time")
	v, f = b.flightOf(u, h.bookingID)
	assert.Equal(t, true, f["free_cancel"])
	assert.Len(t, f["schedule_changes"], 2)
	assert.EqualValues(t, h.total, v["cancellation"].(map[string]any)["refund_paise"])
	r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "schedule_change", r.Body["booking"].(map[string]any)["cancel_reason"])
	assert.Equal(t, []string{fmt.Sprintf("schedule_change:%d", int64(h.total))}, b.refunds(h.bookingID), "fee included")

	// The airline allows it for a 10-minute move: its policy wins.
	h, _ = b.flightBook(u, false, "Lite")
	require.NoError(t, b.airMock.Reschedule(ctx, b.busOrderOf(h.bookingID).BlockKey, 10*time.Minute, true))
	b.reconcile()
	_, f = b.flightOf(u, h.bookingID)
	assert.Equal(t, true, f["free_cancel"])
}

func TestFlightAirlineCancelAndNoShow(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	h, _ := b.flightBook(u, true, "Lite")
	require.NoError(t, b.airMock.AirlineCancel(ctx, b.busOrderOf(h.bookingID).BlockKey))
	b.reconcile()
	assert.Equal(t, "operator_cancelled", b.booking(u, h.bookingID)["cancel_reason"])
	assert.Equal(t, []string{fmt.Sprintf("operator_cancelled:%d", int64(h.total))}, b.refunds(h.bookingID))
	assert.Contains(t, b.noteBodies(h.bookingID, "booking_cancelled"), "The airline cancelled this flight")

	h, o := b.flightBook(u, true, "Lite")
	require.NoError(t, b.airMock.ReportNoShow(ctx, b.busOrderOf(h.bookingID).BlockKey))
	b.reconcile()
	b.reconcile()
	x := o["fares"].([]any)[0].(map[string]any)
	assert.Equal(t, []string{fmt.Sprintf("no_show:%d", int64(x["airport_fees_paise"].(float64)+x["other_taxes_paise"].(float64)))}, b.refunds(h.bookingID), "once")
	v, f := b.flightOf(u, h.bookingID)
	assert.Equal(t, "confirmed", v["status"])
	assert.Equal(t, true, f["no_show"])
}

// ---------- refund deadline ----------

func TestFlightRefundDeadlineAlerts(t *testing.T) {
	b := newBookingEnv(t, nil)
	b.busAdmin()
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	open := func() int {
		return b.count("SELECT count(*) FROM ops_alerts WHERE kind = 'refund_overdue' AND resolved_at IS NULL")
	}
	h, _ := b.flightBook(u, true, "Saver")
	require.Equal(t, 200, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u)).Code)
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Zero(t, open(), "just requested")

	// The latest creation day whose 10th working day is today, and the day after it.
	today := time.Now().In(flightIST)
	first := today
	for flight.AddWorkingDays(first, flight.RefundAlertDay).After(today) {
		first = first.AddDate(0, 0, -1)
	}
	b.exec("UPDATE refunds SET created_at = $1 WHERE booking_id = $2", first.AddDate(0, 0, 1), h.bookingID)
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Zero(t, open(), "working day 9 or earlier")
	b.exec("UPDATE refunds SET created_at = $1 WHERE booking_id = $2", first, h.bookingID)
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Equal(t, 1, open())
	b.exec("UPDATE refunds SET status = 'processed', processed_at = now() WHERE booking_id = $1", h.bookingID)
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Zero(t, open(), "closes itself once paid")

	// Refused by the gateway: at once. An admin can close it.
	h, _ = b.flightBook(u, true, "Saver")
	require.Equal(t, 200, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u)).Code)
	b.exec("UPDATE refunds SET status = 'failed' WHERE booking_id = $1", h.bookingID)
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Equal(t, 1, open())
	var id uuid.UUID
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT id FROM ops_alerts WHERE resolved_at IS NULL AND kind = 'refund_overdue'").Scan(&id))
	r := b.do("POST", "/api/v1/admin/alerts/"+id.String()+"/resolve", map[string]any{"note": "paid by hand"}, bearer(b.busAdmin().Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	require.NoError(t, b.svc.CheckFlightRefunds(ctx))
	assert.Zero(t, open(), "stays closed")
}

func TestFlightPIIPurge(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	o := b.pickFlight(true, "Saver", 1, 1, 1)
	r, h := b.flightHold(u, flightBody(o))
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.exec("UPDATE travel_orders SET departs_at = now() - interval '91 days', arrives_at = now() - interval '91 days'")
	n, err := b.svc.PurgeTravelPII(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Zero(t, b.count("SELECT count(*) FROM flight_passengers WHERE dob_enc IS NOT NULL OR first_name <> 'Removed' OR last_name <> 'Removed'"))
	_, f := b.flightOf(u, h.bookingID)
	assert.Equal(t, true, f["pii_purged"])
}
