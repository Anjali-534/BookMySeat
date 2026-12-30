package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

// ---------- helpers ----------

const busPassport = "K1234567" // invented; never in any response

type busPick struct {
	tripID             string
	seats              []map[string]any
	fare               int64
	boarding, dropping string
	layout             map[string]any
}

func (b *bookingEnv) busAdmin() session {
	b.t.Helper()
	phone := testutil.RandomPhone()
	_, err := db.New(b.pool).UpsertAdminByPhone(context.Background(), db.UpsertAdminByPhoneParams{Phone: phone})
	require.NoError(b.t, err)
	return b.login(phone)
}

// pickBus finds the last Bengaluru → Goa bus three days out and n free seats
// anyone may book (skip seats already in skip).
func (b *bookingEnv) pickBus(n int, skip ...string) busPick {
	b.t.Helper()
	day := time.Now().In(time.FixedZone("IST", 19800)).AddDate(0, 0, 3).Format(time.DateOnly)
	r := b.do("GET", "/api/v1/bus/search?from=bengaluru&to=goa&date="+day, nil, nil)
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	trips := r.Body["trips"].([]any)
	require.NotEmpty(b.t, trips)
	id := trips[len(trips)-1].(map[string]any)["id"].(string)
	t := b.do("GET", "/api/v1/bus/trips/"+id, nil, nil)
	require.Equal(b.t, 200, t.Code, string(t.Raw))
	l := t.Body["layout"].(map[string]any)
	trip := l["trip"].(map[string]any)
	p := busPick{tripID: id, layout: l,
		boarding: trip["boarding_points"].([]any)[0].(map[string]any)["id"].(string),
		dropping: trip["dropping_points"].([]any)[0].(map[string]any)["id"].(string)}
	for _, x := range l["seats"].([]any) {
		s := x.(map[string]any)
		if len(p.seats) < n && s["available"] == true && s["ladies_only"] == false && !contains(skip, s["id"].(string)) {
			p.seats = append(p.seats, s)
			p.fare += int64(s["fare_paise"].(float64))
		}
	}
	require.Len(b.t, p.seats, n)
	return p
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func (p busPick) body() map[string]any {
	var pax []map[string]any
	names := []string{"Asha Rao", "Ravi K. Menon", "Meera D'Souza", "Arjun Pillai"}
	for i, s := range p.seats {
		m := map[string]any{"seat_id": s["id"], "name": names[i%len(names)], "age": 30 + i, "gender": "M"}
		if i == 0 {
			m["gender"], m["id_type"], m["id_number"] = "F", "passport", busPassport
		}
		pax = append(pax, m)
	}
	return map[string]any{"trip_id": p.tripID, "boarding_point_id": p.boarding, "dropping_point_id": p.dropping,
		"expected_fare_paise": p.fare, "passengers": pax}
}

func (b *bookingEnv) busHold(s session, body map[string]any) (resp, held) {
	b.t.Helper()
	r := b.do("POST", "/api/v1/bus/holds", body, b.idem(s))
	if r.Code != 201 {
		return r, held{}
	}
	bk := r.Body["booking"].(map[string]any)
	co := r.Body["checkout"].(map[string]any)
	return r, held{bookingID: bk["id"].(string), orderID: co["order_id"].(string), total: bk["total_paise"].(float64), code: bk["code"].(string)}
}

type busOrder struct {
	ID, Status, BlockKey string
	Attempts, Checks     int
}

func (b *bookingEnv) busOrderOf(bookingID string) busOrder {
	b.t.Helper()
	var o busOrder
	require.NoError(b.t, b.pool.QueryRow(context.Background(), `SELECT o.id::text, o.status, o.block_key, o.confirm_attempts, o.status_checks
		FROM travel_orders o JOIN bookings bk ON bk.travel_order_id = o.id WHERE bk.id = $1`, bookingID).
		Scan(&o.ID, &o.Status, &o.BlockKey, &o.Attempts, &o.Checks))
	return o
}

// busBook holds, pays and tickets (all jobs run).
func (b *bookingEnv) busBook(s session, seats int) (held, busPick) {
	b.t.Helper()
	p := b.pickBus(seats)
	r, h := b.busHold(s, p.body())
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	b.pay(s, h)
	b.drainJobs()
	require.Equal(b.t, "confirmed", b.booking(s, h.bookingID)["status"])
	return h, p
}

func (b *bookingEnv) refunds(bookingID string) []string {
	b.t.Helper()
	rows, err := b.pool.Query(context.Background(), "SELECT reason || ':' || amount_paise FROM refunds WHERE booking_id = $1 ORDER BY created_at", bookingID)
	require.NoError(b.t, err)
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		require.NoError(b.t, rows.Scan(&s))
		out = append(out, s)
	}
	return out
}

func (b *bookingEnv) noteBodies(bookingID, kind string) string {
	b.t.Helper()
	var s *string
	require.NoError(b.t, b.pool.QueryRow(context.Background(),
		"SELECT string_agg(title || ' | ' || body, E'\\n') FROM notifications WHERE booking_id = $1 AND kind = $2", bookingID, kind).Scan(&s))
	if s == nil {
		return ""
	}
	return *s
}

func busTotal(fare int64) float64 { return float64(fare + 4900 + 882) } // default fee ₹49 per booking + 18% GST

// ---------- flags & search ----------

func TestBusFeatureFlagOff(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.FeatureBus, c.FeatureFlights = "false", "false" })
	r := b.do("GET", "/api/v1/features", nil, nil)
	require.Equal(t, 200, r.Code)
	assert.Equal(t, false, r.Body["bus"])
	assert.Equal(t, false, r.Body["flights"])
	r = b.do("GET", "/api/v1/bus/search?from=bengaluru&to=goa&date="+time.Now().Format(time.DateOnly), nil, nil)
	assert.Equal(t, 404, r.Code)
	assert.Equal(t, "feature_disabled", r.errCode())
	u := b.login(testutil.RandomPhone())
	r = b.do("POST", "/api/v1/bus/holds", map[string]any{"trip_id": "x"}, b.idem(u))
	assert.Equal(t, 404, r.Code)
}

func TestBusSearchAndTrip(t *testing.T) {
	b := newBookingEnv(t, nil)
	r := b.do("GET", "/api/v1/features", nil, nil)
	assert.Equal(t, true, r.Body["bus"], "on in dev/test by default")
	assert.Equal(t, true, r.Body["flights"])

	r = b.do("GET", "/api/v1/bus/cities", nil, nil)
	require.Equal(t, 200, r.Code)
	assert.Contains(t, string(r.Raw), `"id":"bengaluru"`)

	day := time.Now().AddDate(0, 0, 3).Format(time.DateOnly)
	for _, bad := range []string{"from=bengaluru&to=bengaluru&date=" + day, "from=bengaluru&to=goa&date=2020-01-01",
		"from=bengaluru&to=goa&date=" + time.Now().AddDate(0, 0, 90).Format(time.DateOnly), "from=&to=goa&date=" + day} {
		assert.Equal(t, 400, b.do("GET", "/api/v1/bus/search?"+bad, nil, nil).Code, bad)
	}
	p := b.pickBus(1)
	assert.NotContains(t, fmt.Sprint(p.layout), "OperatorEntity")
	tr := b.do("GET", "/api/v1/bus/trips/"+p.tripID, nil, nil)
	assert.NotContains(t, string(tr.Raw), "non_company", "the operator's entity type is internal")
	fs := tr.Body["fee_setting"].(map[string]any)
	assert.Equal(t, "per_booking", fs["fee_mode"])
	assert.EqualValues(t, 4900, fs["amount_paise"])
	assert.Contains(t, fs["note"], "not refunded if you cancel")
	assert.Equal(t, 404, b.do("GET", "/api/v1/bus/trips/MK~nowhere~goa~20260101~0", nil, nil).Code)
}

// ---------- the happy path ----------

func TestBusBookPayAndTicket(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	p := b.pickBus(2)
	r, h := b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	assert.NotContains(t, string(r.Raw), busPassport, "the ID number is never returned")
	bk := r.Body["booking"].(map[string]any)
	assert.Equal(t, "bus", bk["vertical"])
	assert.Equal(t, "pending_payment", bk["status"])
	assert.Equal(t, busTotal(p.fare), bk["total_paise"], "fare + visible ₹49 fee + 18% GST on the fee")
	assert.EqualValues(t, 4900, bk["fee_paise"])
	assert.EqualValues(t, 882, bk["fee_gst_paise"])
	bv := bk["bus"].(map[string]any)
	assert.Equal(t, "held", bv["status"])
	assert.Nil(t, bv["fare_gst"], "fare GST isn't shown until BUS_GST_LIABILITY is set (TODO(CA))")
	assert.Contains(t, bv["fee"].(map[string]any)["note"], "not refunded if you cancel")
	ps := bv["passengers"].([]any)
	require.Len(t, ps, 2)
	assert.Equal(t, "Asha Rao", ps[0].(map[string]any)["name"])
	assert.Equal(t, "••••4567", ps[0].(map[string]any)["id_masked"])
	assert.NotContains(t, b.dbText("travel_passengers", "travel_orders", "travel_calls", "audit_log"), busPassport, "sealed at rest, never logged")
	var gstStored int64
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT gst_paise FROM travel_orders WHERE id = $1", bv["order_id"]).Scan(&gstStored))
	want := int64(0)
	for _, s := range p.seats {
		want += travel.InclusiveGST(int64(s["fare_paise"].(float64)), 500)
	}
	assert.Equal(t, want, gstStored, "the 5% fare GST component is computed and stored anyway")

	// Pay: processing until the supplier tickets.
	v := b.pay(u, h)
	assert.Equal(t, "processing", v["status"])
	assert.Equal(t, "ticketing", v["bus"].(map[string]any)["status"])
	b.drainJobs()
	v = b.booking(u, h.bookingID)
	assert.Equal(t, "confirmed", v["status"])
	bv = v["bus"].(map[string]any)
	assert.Equal(t, "confirmed", bv["status"])
	assert.NotEmpty(t, bv["pnr"])
	for _, tk := range v["tickets"].([]any) {
		assert.Nil(t, tk.(map[string]any)["qr_token"], "bus tickets use the operator's PNR, not a gate QR")
	}
	o := b.busOrderOf(h.bookingID)
	assert.Equal(t, 1, b.busMock.ConfirmCount(context.Background(), o.BlockKey))
	var debit int64
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT amount_paise FROM wallet_ledger WHERE order_id = $1 AND kind = 'ticket'", o.ID).Scan(&debit))
	assert.Equal(t, -(p.fare - p.fare/10), debit, "the wallet is debited the supplier's net fare")
	assert.Contains(t, b.noteBodies(h.bookingID, "booking_confirmed"), "PNR")

	// My Bookings lists it with the other verticals.
	l := b.do("GET", "/api/v1/bookings", nil, bearer(u.Access))
	assert.Contains(t, string(l.Raw), h.code)
	assert.Contains(t, string(l.Raw), `"vertical":"bus"`)

	// IDOR: another customer sees nothing.
	other := b.login(testutil.RandomPhone())
	assert.Equal(t, 404, b.do("GET", "/api/v1/bookings/"+h.bookingID, nil, bearer(other.Access)).Code)
	assert.Equal(t, 404, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(other)).Code)
	assert.Equal(t, 403, b.do("GET", "/api/v1/admin/travel/orders", nil, bearer(other.Access)).Code)

	// Admin: the whole order, the supplier calls, never the full ID.
	adm := b.busAdmin()
	ao := b.do("GET", "/api/v1/admin/travel/orders/"+o.ID, nil, bearer(adm.Access))
	require.Equal(t, 200, ao.Code, string(ao.Raw))
	assert.NotContains(t, string(ao.Raw), busPassport)
	assert.Contains(t, string(ao.Raw), "••••4567")
	assert.Contains(t, string(ao.Raw), `"op":"confirm"`)
	assert.Contains(t, string(ao.Raw), `"liable":"undetermined"`)
	list := b.do("GET", "/api/v1/admin/travel/orders?code="+h.code, nil, bearer(adm.Access))
	assert.Len(t, list.Body["orders"], 1)
}

// ---------- fares, seats, passengers ----------

func TestBusFareChangesSeatContentionAndValidation(t *testing.T) {
	b := newBookingEnv(t, nil)
	u, v := b.login(testutil.RandomPhone()), b.login(testutil.RandomPhone())
	p := b.pickBus(1)

	body := p.body()
	body["expected_fare_paise"] = p.fare - 100
	r, _ := b.busHold(u, body)
	require.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "fare_changed", r.errCode())
	assert.EqualValues(t, p.fare, r.Body["error"].(map[string]any)["details"].(map[string]any)["new_fare_paise"])

	// The supplier re-quotes at block time.
	b.busMock.SetFaults(bus.Faults{FareBumpPaise: 1000})
	r, _ = b.busHold(u, p.body())
	require.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "fare_changed", r.errCode())
	assert.EqualValues(t, p.fare+1000, r.Body["error"].(map[string]any)["details"].(map[string]any)["new_fare_paise"])

	// Accepting the re-quote books at the operator's new fare (and only that fare).
	rq := b.pickBus(1, p.seats[0]["id"].(string))
	rqBody := rq.body()
	rqBody["expected_fare_paise"] = rq.fare + 500
	r, _ = b.busHold(u, rqBody)
	require.Equal(t, 409, r.Code, string(r.Raw))
	assert.EqualValues(t, rq.fare+1000, r.Body["error"].(map[string]any)["details"].(map[string]any)["new_fare_paise"])
	rqBody["expected_fare_paise"] = rq.fare + 1000
	r, h := b.busHold(u, rqBody)
	require.Equal(t, 201, r.Code, string(r.Raw))
	assert.EqualValues(t, rq.fare+1000, r.Body["booking"].(map[string]any)["ticket_amount_paise"])
	require.Equal(t, 204, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/release", nil, bearer(u.Access)).Code)
	b.busMock.SetFaults(bus.Faults{})

	// Two customers, one seat.
	r, _ = b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	r, _ = b.busHold(v, p.body())
	require.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "seats_unavailable", r.errCode())

	q := b.pickBus(2, p.seats[0]["id"].(string))
	bad := func(edit func(m map[string]any)) resp {
		body := q.body()
		edit(body["passengers"].([]map[string]any)[0])
		r, _ := b.busHold(v, body)
		return r
	}
	r = bad(func(m map[string]any) { m["name"] = "Asha2" })
	assert.Equal(t, 422, r.Code)
	assert.Equal(t, "invalid_name", r.errCode())
	r = bad(func(m map[string]any) { m["id_number"] = "12345" })
	assert.Equal(t, 422, r.Code)
	assert.Equal(t, "invalid_id", r.errCode())
	assert.NotContains(t, string(r.Raw), "12345")
	r = bad(func(m map[string]any) { m["seat_id"] = q.seats[1]["id"] })
	assert.Equal(t, 422, r.Code, "the same seat twice")
	r = bad(func(m map[string]any) { m["gender"] = "X" })
	assert.Equal(t, 400, r.Code)

	// A ladies-only seat needs a woman on it.
	for _, x := range q.layout["seats"].([]any) {
		s := x.(map[string]any)
		if s["ladies_only"] == true && s["available"] == true {
			body := map[string]any{"trip_id": q.tripID, "boarding_point_id": q.boarding, "dropping_point_id": q.dropping,
				"expected_fare_paise": s["fare_paise"], "passengers": []map[string]any{{"seat_id": s["id"], "name": "Ravi Kumar", "age": 40, "gender": "M"}}}
			r, _ := b.busHold(v, body)
			assert.Equal(t, 422, r.Code, string(r.Raw))
			assert.Equal(t, "seat_ladies_only", r.errCode())
			break
		}
	}
}

// ---------- holds and late payments ----------

func TestBusHoldExpiryReleaseAndLatePayment(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())

	// Released when the customer closes the payment window.
	r, h := b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	require.Equal(t, 204, b.do("POST", "/api/v1/bookings/"+h.bookingID+"/release", nil, bearer(u.Access)).Code)
	assert.Equal(t, "expired", b.busOrderOf(h.bookingID).Status)

	// Expired, then paid while the supplier still holds the seats: ticketed.
	r, h = b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.expire(h.bookingID)
	assert.Equal(t, "expired", b.booking(u, h.bookingID)["status"])
	assert.Equal(t, "expired", b.busOrderOf(h.bookingID).Status)
	b.simulate(u, h.bookingID, "payment.captured")
	b.drainJobs()
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])

	// Paid after the supplier's block lapsed: refunded in full, fee included.
	p := b.pickBus(1)
	r, h = b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.expire(h.bookingID)
	b.exec("UPDATE travel_orders SET block_expires_at = now() - interval '1 minute' FROM bookings bk WHERE bk.travel_order_id = travel_orders.id AND bk.id = $1", h.bookingID)
	b.simulate(u, h.bookingID, "payment.captured")
	b.drainJobs()
	v := b.booking(u, h.bookingID)
	assert.Equal(t, "cancelled", v["status"])
	assert.Equal(t, "late_payment", v["cancel_reason"])
	assert.Equal(t, []string{fmt.Sprintf("late_payment:%d", int64(busTotal(p.fare)))}, b.refunds(h.bookingID))
	assert.Equal(t, "failed", b.busOrderOf(h.bookingID).Status)
}

// ---------- ticketing failures ----------

func TestBusTicketRefusedRefundsEverything(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	p := b.pickBus(2)
	r, h := b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.busMock.SetFaults(bus.Faults{Confirm: "reject"})
	b.pay(u, h)
	b.drainJobs()
	v := b.booking(u, h.bookingID)
	assert.Equal(t, "cancelled", v["status"])
	assert.Equal(t, "ticket_failed", v["cancel_reason"])
	assert.Equal(t, "failed", v["bus"].(map[string]any)["status"])
	assert.Equal(t, []string{fmt.Sprintf("ticket_failed:%d", int64(busTotal(p.fare)))}, b.refunds(h.bookingID), "fee included")
	assert.Contains(t, b.noteBodies(h.bookingID, "booking_cancelled"), "convenience fee included")
	var n int
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT count(*) FROM wallet_ledger WHERE order_id = $1", b.busOrderOf(h.bookingID).ID).Scan(&n))
	assert.Zero(t, n, "nothing debited")
}

func TestBusUnknownOutcomeIsCheckedNeverRetried(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()

	// The reply was lost after the supplier ticketed: status finds the ticket.
	r, h := b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.busMock.SetFaults(bus.Faults{Confirm: "unknown_after"})
	b.pay(u, h)
	b.drainJobs()
	b.busMock.SetFaults(bus.Faults{})
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])
	o := b.busOrderOf(h.bookingID)
	assert.Equal(t, 1, b.busMock.ConfirmCount(ctx, o.BlockKey))
	assert.Equal(t, 1, o.Attempts, "confirm was called once; the rest were status checks")

	// No answer at all: every check fails, then an admin is asked.
	p := b.pickBus(1)
	r, h = b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.busMock.SetFaults(bus.Faults{Confirm: "unknown_before", StatusError: true})
	b.pay(u, h)
	b.drainJobs()
	b.busMock.SetFaults(bus.Faults{})
	v := b.booking(u, h.bookingID)
	assert.Equal(t, "processing", v["status"])
	bv := v["bus"].(map[string]any)
	assert.Equal(t, "needs_attention", bv["status"])
	assert.Contains(t, bv["status_note"], "refunded in full if the ticket can't be issued")
	o = b.busOrderOf(h.bookingID)
	assert.Equal(t, 1, o.Attempts)
	assert.Equal(t, len(booking.DefaultStatusBackoff), o.Checks)

	adm := b.busAdmin()
	q := b.do("GET", "/api/v1/admin/travel/orders?status=needs_attention", nil, bearer(adm.Access))
	assert.Contains(t, string(q.Raw), h.code)
	rr := b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "confirm", "note": "checked"}, bearer(adm.Access))
	assert.Equal(t, 422, rr.Code, "confirm needs the supplier's ticket number")
	rr = b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "refund", "note": "supplier panel shows no ticket"}, bearer(adm.Access))
	require.Equal(t, 200, rr.Code, string(rr.Raw))
	b.drainJobs()
	v = b.booking(u, h.bookingID)
	assert.Equal(t, "cancelled", v["status"])
	assert.Equal(t, []string{fmt.Sprintf("ticket_failed:%d", int64(busTotal(p.fare)))}, b.refunds(h.bookingID))
	assert.Contains(t, b.dbText("audit_log"), "travel_order.resolve")
	rr = b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "refund", "note": "again"}, bearer(adm.Access))
	assert.Equal(t, 409, rr.Code, "already resolved")

	// Resolved as confirmed with the PNR from the supplier's panel.
	r, h = b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.busMock.SetFaults(bus.Faults{Confirm: "unknown_before", StatusError: true})
	b.pay(u, h)
	b.drainJobs()
	b.busMock.SetFaults(bus.Faults{})
	o = b.busOrderOf(h.bookingID)
	rr = b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve",
		map[string]any{"action": "confirm", "ticket_ref": "MKTMANUAL1", "pnr": "PNRMAN", "note": "confirmed by phone"}, bearer(adm.Access))
	require.Equal(t, 200, rr.Code, string(rr.Raw))
	v = b.booking(u, h.bookingID)
	assert.Equal(t, "confirmed", v["status"])
	assert.Equal(t, "PNRMAN", v["bus"].(map[string]any)["pnr"])
}

// A worker that dies after the supplier ticketed but before we recorded it:
// the retried job asks Status and never confirms twice.
func TestBusWorkerCrashNeverTicketsTwice(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	r, h := b.busHold(u, b.pickBus(2).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.pay(u, h)
	o := b.busOrderOf(h.bookingID)
	// The crashed attempt: counted, sent, ticketed at the supplier, never recorded.
	b.exec("UPDATE travel_orders SET confirm_attempts = 1 WHERE id = $1", o.ID)
	_, err := b.busMock.Confirm(ctx, o.BlockKey)
	require.NoError(t, err)

	b.drainJobs() // the job runs again
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])
	assert.Equal(t, 1, b.busMock.ConfirmCount(ctx, o.BlockKey))
	payload, _ := json.Marshal(map[string]any{"booking_id": h.bookingID})
	require.NoError(t, b.svc.BusConfirmJob(ctx, payload), "a duplicate job is a no-op")
	assert.Equal(t, 1, b.busMock.ConfirmCount(ctx, o.BlockKey))
	var n int
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT count(*) FROM wallet_ledger WHERE order_id = $1", o.ID).Scan(&n))
	assert.Equal(t, 1, n, "one debit")
	var pushes int
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE booking_id = $1 AND kind = 'booking_confirmed' AND channel = 'push'", h.bookingID).Scan(&pushes))
	assert.Equal(t, 1, pushes, "told once")
}

// ---------- reconciliation ----------

func TestBusReconciliation(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	adm := b.busAdmin()
	ctx := context.Background()

	// The operator cancels a ticketed trip: full refund, fee included.
	h, p := b.busBook(u, 2)
	o := b.busOrderOf(h.bookingID)
	require.NoError(t, b.busMock.OperatorCancel(ctx, o.BlockKey))
	rr := b.do("POST", "/api/v1/admin/travel/reconcile", nil, bearer(adm.Access))
	require.Equal(t, 200, rr.Code, string(rr.Raw))
	assert.EqualValues(t, 1, rr.Body["run"].(map[string]any)["changed"])
	b.drainJobs()
	v := b.booking(u, h.bookingID)
	assert.Equal(t, "cancelled", v["status"])
	assert.Equal(t, "operator_cancelled", v["cancel_reason"])
	assert.Equal(t, "operator_cancelled", v["bus"].(map[string]any)["status"])
	assert.Equal(t, []string{fmt.Sprintf("operator_cancelled:%d", int64(busTotal(p.fare)))}, b.refunds(h.bookingID))
	assert.Contains(t, b.noteBodies(h.bookingID, "booking_cancelled"), "operator cancelled")
	var credit int64
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT amount_paise FROM wallet_ledger WHERE order_id = $1 AND kind = 'refund'", o.ID).Scan(&credit))
	assert.Positive(t, credit)

	// An order stuck between payment and ticket, which the supplier did ticket.
	r, h2 := b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.pay(u, h2)
	o2 := b.busOrderOf(h2.bookingID)
	_, err := b.busMock.Confirm(ctx, o2.BlockKey)
	require.NoError(t, err)
	b.exec("UPDATE jobs SET done_at = now() WHERE kind = 'bus_confirm'") // the job was lost
	b.exec("UPDATE travel_orders SET updated_at = now() - interval '11 minutes' WHERE id = $1", o2.ID)
	sum, err := b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, sum.Changed, "%+v", sum.Notes)
	assert.Equal(t, "confirmed", b.booking(u, h2.bookingID)["status"])
	assert.Equal(t, 1, b.busMock.ConfirmCount(ctx, o2.BlockKey))

	// Nothing left to change.
	sum, err = b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Zero(t, sum.Changed)
	runs := b.do("GET", "/api/v1/admin/travel/reconciliation", nil, bearer(adm.Access))
	assert.Len(t, runs.Body["runs"], 3)
}

// ---------- customer cancellation ----------

func TestBusCustomerCancellation(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	h, p := b.busBook(u, 2)
	v := b.booking(u, h.bookingID)
	cq := v["cancellation"].(map[string]any)
	require.Equal(t, true, cq["cancellable"], cq["reason"])
	refund := int64(cq["refund_paise"].(float64))
	assert.Less(t, refund, p.fare, "the operator's charge is kept")
	assert.Positive(t, refund)

	r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	bk := r.Body["booking"].(map[string]any)
	assert.Equal(t, "cancelled", bk["status"])
	assert.Equal(t, "cancelled", bk["bus"].(map[string]any)["status"])
	assert.EqualValues(t, p.fare-refund, bk["bus"].(map[string]any)["cancellation_charge_paise"])
	b.drainJobs()
	assert.Equal(t, []string{fmt.Sprintf("user_cancel:%d", refund)}, b.refunds(h.bookingID), "fare minus charge; the fee is not refunded")
	r = b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	assert.Equal(t, 200, r.Code, "idempotent")
	assert.Len(t, b.refunds(h.bookingID), 1)

	// Too close to departure (the policy frozen at booking).
	h2, _ := b.busBook(u, 1)
	b.exec("UPDATE travel_orders SET departs_at = now() + interval '1 hour' FROM bookings bk WHERE bk.travel_order_id = travel_orders.id AND bk.id = $1", h2.bookingID)
	assert.Equal(t, false, b.booking(u, h2.bookingID)["cancellation"].(map[string]any)["cancellable"])
	r = b.do("POST", "/api/v1/bookings/"+h2.bookingID+"/cancel", nil, b.idem(u))
	assert.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "not_cancellable", r.errCode())
}

// ---------- wallet, fees, GST, PII ----------

func TestBusLowWalletTakesNoPayment(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.WalletMinBalancePaise = 500000 })
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	require.NoError(t, b.busMock.SetBalance(ctx, 500000+1000))
	r, _ := b.busHold(u, b.pickBus(1).body())
	require.Equal(t, 503, r.Code, string(r.Raw))
	assert.Equal(t, "bus_unavailable", r.errCode())
	var n int
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT count(*) FROM bookings WHERE user_id = $1", u.UserID).Scan(&n))
	assert.Zero(t, n, "no booking, no payment order")

	adm := b.busAdmin()
	w := b.do("GET", "/api/v1/admin/travel/wallet", nil, bearer(adm.Access))
	require.Equal(t, 200, w.Code, string(w.Raw))
	assert.Equal(t, false, w.Body["low"], "above the minimum, but not by a ticket's worth")
	w = b.do("POST", "/api/v1/admin/travel/wallet/topups", map[string]any{"amount_paise": 10000000, "note": "NEFT ref TEST1"}, bearer(adm.Access))
	require.Equal(t, 200, w.Code, string(w.Raw))
	assert.EqualValues(t, 500000+1000+10000000, w.Body["balance_paise"])
	r, _ = b.busHold(u, b.pickBus(1).body())
	assert.Equal(t, 201, r.Code, string(r.Raw))
}

func TestBusFeeSettingsAndGSTSwitch(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.BusGSTLiability = "company=operator,non_company=platform,unknown=platform" })
	u := b.login(testutil.RandomPhone())
	adm := b.busAdmin()
	assert.Equal(t, 403, b.do("PUT", "/api/v1/admin/travel/fees/bus", map[string]any{"fee_mode": "per_pax", "amount_paise": 2500}, bearer(u.Access)).Code)
	assert.Equal(t, 400, b.do("PUT", "/api/v1/admin/travel/fees/bus", map[string]any{"fee_mode": "hidden", "amount_paise": 2500}, bearer(adm.Access)).Code)
	r := b.do("PUT", "/api/v1/admin/travel/fees/bus", map[string]any{"fee_mode": "per_pax", "amount_paise": 2500}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))

	p := b.pickBus(2)
	r, _ = b.busHold(u, p.body())
	require.Equal(t, 201, r.Code, string(r.Raw))
	bk := r.Body["booking"].(map[string]any)
	assert.EqualValues(t, 5000, bk["fee_paise"], "₹25 per traveller")
	assert.EqualValues(t, 900, bk["fee_gst_paise"])
	assert.EqualValues(t, p.fare+5900, bk["total_paise"])
	g := bk["bus"].(map[string]any)["fare_gst"].(map[string]any)
	assert.EqualValues(t, 500, g["rate_bps"])
	assert.Contains(t, []any{"operator", "platform"}, g["liable"], "decided by the switch, by operator entity type")
	assert.Contains(t, b.dbText("audit_log"), "travel_fee.update")
}

func TestBusPassengerDataPurgedAfter90Days(t *testing.T) {
	b := newBookingEnv(t, nil)
	u := b.login(testutil.RandomPhone())
	h, _ := b.busBook(u, 1)
	ctx := context.Background()
	n, err := b.svc.PurgeTravelPII(ctx)
	require.NoError(t, err)
	assert.Zero(t, n, "not yet")
	b.exec("UPDATE travel_orders SET departs_at = now() - interval '92 days', arrives_at = now() - interval '91 days' FROM bookings bk WHERE bk.travel_order_id = travel_orders.id AND bk.id = $1", h.bookingID)
	n, err = b.svc.PurgeTravelPII(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	v := b.booking(u, h.bookingID)["bus"].(map[string]any)
	assert.Equal(t, true, v["pii_purged"])
	p := v["passengers"].([]any)[0].(map[string]any)
	assert.Equal(t, "Removed", p["name"])
	assert.Nil(t, p["id_masked"])
	assert.Nil(t, v["contact_phone_masked"])
	assert.NotContains(t, b.dbText("travel_passengers"), "Asha Rao")
}
