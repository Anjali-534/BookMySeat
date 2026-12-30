package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/booking"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
	"github.com/Anjali-534/bookmyseat/services/api/internal/restaurants"
	"github.com/Anjali-534/bookmyseat/services/api/internal/seatevents"
	"github.com/Anjali-534/bookmyseat/services/api/internal/server"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// ---------- harness ----------

type bookingEnv struct {
	*env
	fake    *razorpay.Fake
	busMock *bus.Mock        // the bus supplier (shared by the API and the job runner, like Redis)
	airMock *flight.Mock     // the flight supplier, shared the same way
	svc     *booking.Service // same pool + fake: used to run worker jobs
	stop    chan struct{}    // close to end SSE streams, like the API's shutdown signal
}

const bffSecret = "test-bff-secret-test-bff-secret-xx"

func newBookingEnv(t *testing.T, mutate func(*config.Config)) *bookingEnv {
	t.Helper()
	pool := testutil.DB(t)
	rdb := testutil.Redis(t)
	cfg := config.Config{
		AppEnv: "test", JWTSecret: strings.Repeat("k", 40), JWTIssuer: "bookmyseat-api",
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: 720 * time.Hour,
		OTPPepper: strings.Repeat("p", 20), OTPTTL: 5 * time.Minute, OTPMaxAttempts: 5,
		OTPLockout: 15 * time.Minute, OTPResendCooldown: 30 * time.Second, OTPMaxSendsPerHour: 5,
		PaymentProvider: "fake", DevWebhookSim: true, BFFSharedSecret: bffSecret,
		HoldTTL: 10 * time.Minute, CancelCutoff: 2 * time.Hour, MaxSeatsPerBooking: 10,
		ShowCleanupGap: 15 * time.Minute, SSEMaxPerIP: 6, SSEMaxDuration: time.Minute,
		BusGSTRateBps: 500, // envDefault in config
	}
	if mutate != nil {
		mutate(&cfg)
	}
	fake := razorpay.NewFake(config.FakeKeySecret)
	stop := make(chan struct{})
	sms := &captureSMS{codes: map[string]string{}}
	var logOut io.Writer = io.Discard
	if os.Getenv("TEST_LOG") == "1" { // TEST_LOG=1 shows the API's logs (500s and all)
		logOut = os.Stderr
	}
	log := slog.New(slog.NewTextHandler(logOut, nil))
	busMock := bus.NewMock(rdb, "mockbus-test:"+uuid.NewString()+":")
	airMock := flight.NewMock(rdb, "mockair-test:"+uuid.NewString()+":")
	e, err := server.New(server.Deps{Cfg: cfg, Log: log, Pool: pool, Redis: rdb, SMS: sms, Gateway: fake, Stop: stop, Bus: busMock, Flight: airMock}, relaxed)
	require.NoError(t, err)
	bcfg := server.BookingConfig(cfg)
	bcfg.Bus, err = server.BusConfig(cfg, rdb, busMock)
	require.NoError(t, err)
	bcfg.Flight, err = server.FlightConfig(cfg, rdb, airMock)
	require.NoError(t, err)
	svc := booking.NewService(pool, fake, seatevents.NewPublisher(rdb, log), bcfg, log)
	return &bookingEnv{env: &env{t: t, engine: e, pool: pool, sms: sms, cfg: cfg}, fake: fake, busMock: busMock, airMock: airMock, svc: svc, stop: stop}
}

func (b *bookingEnv) idem(s session) map[string]string {
	return map[string]string{"Authorization": "Bearer " + s.Access, "Idempotency-Key": uuid.NewString()}
}

// drainJobs runs every queued job the way cmd/worker would, without waiting
// for run_at (except the fare-change deadline, which tests run themselves).
func (b *bookingEnv) drainJobs() {
	b.t.Helper()
	ctx := context.Background()
	handlers := map[string]func(context.Context, json.RawMessage) error{
		booking.JobRefund: b.svc.RefundJob, booking.JobShowCancelled: b.svc.ShowCancelledJob,
		booking.JobRouteTransfer: b.svc.RouteTransferJob, booking.JobSettleShow: b.svc.SettleShowJob,
		booking.JobRouteRelease: b.svc.RouteReleaseJob,
		booking.JobBusConfirm:   b.svc.BusConfirmJob, booking.JobBusStatus: b.svc.BusStatusJob,
		booking.JobFlightTicket: b.svc.FlightTicketJob, booking.JobFlightStatus: b.svc.FlightStatusJob,
		restaurants.JobMaterialise: restaurants.NewMaterialiser(b.pool, slog.New(slog.NewTextHandler(io.Discard, nil))).Job,
	}
	for range 10 {
		rows, err := b.pool.Query(ctx, "SELECT id, kind, payload FROM jobs WHERE done_at IS NULL AND kind <> 'flight_fare_lapse' ORDER BY id")
		require.NoError(b.t, err)
		type job struct {
			id      int64
			kind    string
			payload json.RawMessage
		}
		var js []job
		for rows.Next() {
			var j job
			require.NoError(b.t, rows.Scan(&j.id, &j.kind, &j.payload))
			js = append(js, j)
		}
		rows.Close()
		if len(js) == 0 {
			return
		}
		for _, j := range js {
			h, ok := handlers[j.kind]
			require.True(b.t, ok, "no handler for %s", j.kind)
			require.NoError(b.t, h(ctx, j.payload), "job %s", j.kind)
			_, err := b.pool.Exec(ctx, "UPDATE jobs SET done_at = now() WHERE id = $1", j.id)
			require.NoError(b.t, err)
		}
	}
	b.t.Fatal("jobs keep enqueuing more jobs")
}

func (b *bookingEnv) exec(sql string, args ...any) {
	b.t.Helper()
	_, err := b.pool.Exec(context.Background(), sql, args...)
	require.NoError(b.t, err)
}

type fixture struct {
	admin, owner session
	partnerID    string
	cityID       string
	movieID      string
	screenID     string
	showID       string
	seats        map[string]string // "A1" → seat id
}

// setupShow creates an approved partner with one venue, a 2-row screen
// (A: classic ₹236, B: premium ₹354) and one show 3 hours from now, all via the API.
func (b *bookingEnv) setupShow() fixture {
	t := b.t
	t.Helper()
	ctx := context.Background()
	q := db.New(b.pool)
	f := fixture{seats: map[string]string{}}

	cityID, err := q.UpsertCity(ctx, db.UpsertCityParams{Slug: "testcity", Name: "Test City", State: "TS"})
	require.NoError(t, err)
	f.cityID = cityID.String()

	adminPhone := testutil.RandomPhone()
	_, err = q.UpsertAdminByPhone(ctx, db.UpsertAdminByPhoneParams{Phone: adminPhone})
	require.NoError(t, err)
	f.admin = b.login(adminPhone)
	f.owner = b.login(testutil.RandomPhone())

	r := b.do("POST", "/api/v1/partners", partnerBody("Testplex"), b.idem(f.owner))
	require.Equal(t, 201, r.Code, string(r.Raw))
	f.partnerID = r.Body["partner"].(map[string]any)["id"].(string)
	base := "/api/v1/partner/" + f.partnerID

	// Pending partners can't create venues.
	r = b.do("POST", base+"/venues", map[string]any{"city_id": f.cityID, "name": "Testplex Mall"}, bearer(f.owner.Access))
	require.Equal(t, 403, r.Code)
	require.Equal(t, "partner_not_approved", r.errCode())

	r = b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/status", map[string]any{"status": "approved"}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))

	r = b.do("POST", "/api/v1/admin/movies", map[string]any{
		"slug": "the-paper-lantern-" + uuid.NewString()[:6], "title": "The Paper Lantern", "duration_min": 120,
		"certificate": "UA", "languages": []string{"Hindi", "English"}, "genres": []string{"Drama"},
		"release_date": time.Now().AddDate(0, 0, -3).Format(time.DateOnly),
	}, bearer(f.admin.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	f.movieID = r.Body["movie"].(map[string]any)["id"].(string)

	r = b.do("POST", base+"/venues", map[string]any{"city_id": f.cityID, "name": "Testplex Mall", "address": "Sector 1"}, bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	venueID := r.Body["venue"].(map[string]any)["id"].(string)

	r = b.do("POST", base+"/venues/"+venueID+"/screens", map[string]any{
		"name": "Screen 1",
		"rows": []map[string]any{
			{"label": "A", "seats": 5, "category": "classic"},
			{"label": "B", "seats": 5, "category": "premium", "aisles_after": []int{2}},
		},
	}, bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	f.screenID = r.Body["screen"].(map[string]any)["id"].(string)

	// Shows can't be published before KYC is approved.
	r = b.do("POST", base+"/shows", map[string]any{
		"screen_id": f.screenID, "movie_id": f.movieID, "starts_at": time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339),
		"language": "Hindi", "format": "2D", "prices": map[string]int64{"classic": 23600, "premium": 35400},
	}, bearer(f.owner.Access))
	require.Equal(t, 403, r.Code, string(r.Raw))
	require.Equal(t, "kyc_required", r.errCode())
	b.approveKYC(f)

	f.showID = b.createShow(f, time.Now().Add(3*time.Hour))
	r = b.do("GET", "/api/v1/shows/"+f.showID+"/seats", nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	for _, s := range r.Body["seats"].([]any) {
		m := s.(map[string]any)
		f.seats[fmt.Sprintf("%s%v", m["row_label"], m["seat_number"])] = m["seat_id"].(string)
	}
	require.Len(t, f.seats, 10)
	return f
}

// Invented test values: a well-formed PAN and account number, never real ones.
const (
	testPAN     = "AAACT1234K"
	testAccount = "000111222333"
)

// approveKYC submits KYC as the owner and approves it as the admin.
func (b *bookingEnv) approveKYC(f fixture) {
	b.t.Helper()
	r := b.do("PUT", "/api/v1/partner/"+f.partnerID+"/kyc", map[string]any{
		"legal_name": "Testplex Entertainment Pvt Ltd", "pan": testPAN, "legal_address": "Plot 1, Sector 1, Test City",
	}, bearer(f.owner.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	r = b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/kyc", map[string]any{"action": "approve"}, bearer(f.admin.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
}

func (b *bookingEnv) createShow(f fixture, at time.Time) string {
	b.t.Helper()
	r := b.do("POST", "/api/v1/partner/"+f.partnerID+"/shows", map[string]any{
		"screen_id": f.screenID, "movie_id": f.movieID, "starts_at": at.UTC().Format(time.RFC3339),
		"language": "Hindi", "format": "2D", "prices": map[string]int64{"classic": 23600, "premium": 35400},
	}, bearer(f.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	return r.Body["show"].(map[string]any)["id"].(string)
}

type held struct {
	bookingID string
	orderID   string
	total     float64
	code      string
}

func (b *bookingEnv) hold(s session, showID string, seatIDs ...string) (resp, held) {
	b.t.Helper()
	r := b.do("POST", "/api/v1/shows/"+showID+"/holds", map[string]any{"seat_ids": seatIDs}, b.idem(s))
	if r.Code != 201 {
		return r, held{}
	}
	bk := r.Body["booking"].(map[string]any)
	co := r.Body["checkout"].(map[string]any)
	return r, held{bookingID: bk["id"].(string), orderID: co["order_id"].(string), total: bk["total_paise"].(float64), code: bk["code"].(string)}
}

// pay simulates a successful payment: the signed webhook, then the Checkout verify call.
func (b *bookingEnv) pay(s session, h held) map[string]any {
	b.t.Helper()
	r := b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": h.bookingID, "event": "payment.captured"}, bearer(s.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	require.EqualValues(b.t, 200, r.Body["webhook_status"])
	co := r.Body["checkout"].(map[string]any)
	v := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/verify", map[string]any{
		"razorpay_payment_id": co["razorpay_payment_id"], "razorpay_signature": co["razorpay_signature"],
	}, bearer(s.Access))
	require.Equal(b.t, 200, v.Code, string(v.Raw))
	return v.Body["booking"].(map[string]any)
}

func (b *bookingEnv) booking(s session, id string) map[string]any {
	b.t.Helper()
	r := b.do("GET", "/api/v1/bookings/"+id, nil, bearer(s.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	return r.Body["booking"].(map[string]any)
}

func (b *bookingEnv) seatStatus(showID, seatID string) string {
	b.t.Helper()
	r := b.do("GET", "/api/v1/shows/"+showID+"/seats", nil, nil)
	require.Equal(b.t, 200, r.Code)
	for _, s := range r.Body["seats"].([]any) {
		m := s.(map[string]any)
		if m["seat_id"] == seatID {
			return m["status"].(string)
		}
	}
	b.t.Fatalf("seat %s not in map", seatID)
	return ""
}

// ---------- tests ----------

func TestBookingHappyPath(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	user := b.login(testutil.RandomPhone())

	// Catalogue shows the movie and its showtime.
	r := b.do("GET", "/api/v1/cities/testcity/movies", nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	require.Len(t, r.Body["now_showing"], 1)
	slug := r.Body["now_showing"].([]any)[0].(map[string]any)["slug"].(string)
	r = b.do("GET", "/api/v1/movies/"+slug+"/shows?city=testcity", nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	venues := r.Body["venues"].([]any)
	require.Len(t, venues, 1)
	st := venues[0].(map[string]any)["shows"].([]any)[0].(map[string]any)
	assert.Equal(t, f.showID, st["id"])
	assert.EqualValues(t, 10, st["seats_available"])

	r, h := b.hold(user, f.showID, f.seats["A1"], f.seats["B1"])
	require.Equal(t, 201, r.Code, string(r.Raw))
	assert.True(t, strings.HasPrefix(h.code, "BKS"), "booking code %q uses the brand prefix", h.code)
	assert.False(t, strings.HasPrefix(h.code, "BMS"))
	bk := r.Body["booking"].(map[string]any)
	// ₹236 (18% GST: taxable ₹200) + ₹354, fee 2 × ₹30 + 18% GST
	assert.EqualValues(t, 59000, bk["ticket_amount_paise"])
	assert.EqualValues(t, 6000, bk["fee_paise"])
	assert.EqualValues(t, 1080, bk["fee_gst_paise"])
	assert.EqualValues(t, 66080, bk["total_paise"])
	assert.Equal(t, "pending_payment", bk["status"])
	assert.Equal(t, "fake", r.Body["checkout"].(map[string]any)["provider"])
	assert.Equal(t, "held", b.seatStatus(f.showID, f.seats["A1"]))

	// Someone else can't take a held seat.
	other := b.login(testutil.RandomPhone())
	r2, _ := b.hold(other, f.showID, f.seats["A1"], f.seats["A2"])
	assert.Equal(t, 409, r2.Code)
	assert.Equal(t, "seats_unavailable", r2.errCode())
	assert.Equal(t, "available", b.seatStatus(f.showID, f.seats["A2"]), "failed hold must not keep A2")

	got := b.pay(user, h)
	assert.Equal(t, "confirmed", got["status"])
	assert.Equal(t, "booked", b.seatStatus(f.showID, f.seats["A1"]))
	assert.Equal(t, true, got["cancellation"].(map[string]any)["cancellable"])
	assert.EqualValues(t, 59000, got["cancellation"].(map[string]any)["refund_paise"], "fee is not refunded on customer cancel")

	// Settlement lines were fixed at confirmation: new partners default to 5%
	// commission; TCS 0.5% and TDS 0.1% (TDS_BASE=excl_gst) of the taxable ₹500.
	var commission, tcs, tds, net int64
	require.NoError(t, b.pool.QueryRow(context.Background(),
		"SELECT commission_paise, tcs_paise, tds_paise, partner_net_paise FROM bookings WHERE id = $1", h.bookingID).
		Scan(&commission, &tcs, &tds, &net))
	assert.EqualValues(t, 2500, commission) // 5% of taxable ₹500
	assert.EqualValues(t, 250, tcs)         // 0.5% of taxable ₹500
	assert.EqualValues(t, 50, tds)          // 0.1% of taxable ₹500
	assert.EqualValues(t, 59000-2500-450-250-50, net)

	// GST split per seat for display/invoices: ₹236 = ₹200 + 18%, ₹354 = ₹300 + 18%.
	seats := got["seats"].([]any)
	s0 := seats[0].(map[string]any)
	assert.EqualValues(t, 1800, s0["gst_rate_bps"])
	assert.EqualValues(t, s0["price_paise"].(float64), s0["taxable_paise"].(float64)+s0["gst_paise"].(float64))
	// One ticket, with its own QR, per seat.
	tks := got["tickets"].([]any)
	require.Len(t, tks, len(seats))
	for _, tk := range tks {
		tm := tk.(map[string]any)
		assert.Equal(t, "valid", tm["status"])
		assert.Len(t, tm["qr_token"], 114)
	}
	assert.Equal(t, "valid", got["ticket_status"])

	// My bookings lists it.
	r = b.do("GET", "/api/v1/bookings", nil, bearer(user.Access))
	require.Equal(t, 200, r.Code)
	require.Len(t, r.Body["bookings"], 1)

	// Nobody else can read it.
	assert.Equal(t, 404, b.do("GET", "/api/v1/bookings/"+h.bookingID, nil, bearer(other.Access)).Code)

	// Gate check-in by typed code (lower case is fine): confirm step, then it works once
	// (show moved to today IST first).
	b.showToday(f.showID)
	r = b.do("POST", "/api/v1/partner/"+f.partnerID+"/checkin", map[string]any{"code": strings.ToLower(h.code)}, bearer(f.owner.Access))
	assert.Equal(t, 200, r.Code, string(r.Raw))
	require.Equal(t, "confirm", r.Body["result"], string(r.Raw))
	r = b.do("POST", "/api/v1/partner/"+f.partnerID+"/checkin", map[string]any{"code": strings.ToLower(h.code), "ticket_ids": ticketIDs(r.Body)}, bearer(f.owner.Access))
	assert.Equal(t, "valid", r.Body["result"], string(r.Raw))
	r = b.do("POST", "/api/v1/partner/"+f.partnerID+"/checkin", map[string]any{"code": h.code}, bearer(f.owner.Access))
	assert.Equal(t, "already_used", r.Body["result"])
	assert.Contains(t, r.Body["message"], "Already used at")
}

// showToday moves a show to later today in IST (keeps check-in date checks deterministic).
func (b *bookingEnv) showToday(showID string) {
	b.exec(`UPDATE shows SET starts_at = date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata' + interval '23 hours',
	        ends_at = date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata' + interval '23 hours 50 minutes' WHERE id = $1`, showID)
}

func TestConcurrentHoldsOnlyOneWins(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	const n = 12
	users := make([]session, n)
	for i := range users {
		users[i] = b.login(testutil.RandomPhone())
	}
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			// Overlapping sets in different orders: also proves there's no deadlock.
			seats := []string{f.seats["A3"], f.seats["A4"]}
			if i%2 == 1 {
				seats = []string{f.seats["A4"], f.seats["A3"]}
			}
			r, _ := b.hold(users[i], f.showID, seats...)
			codes[i] = r.Code
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, c := range codes {
		if c == 201 {
			wins++
		} else {
			assert.Equal(t, 409, c)
		}
	}
	assert.Equal(t, 1, wins, "codes: %v", codes)
}

func TestHoldExpiryAndLatePaymentRefund(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	slow := b.login(testutil.RandomPhone())
	_, h := b.hold(slow, f.showID, f.seats["A5"])

	b.exec("UPDATE bookings SET hold_expires_at = now() - interval '1 second' WHERE id = $1", h.bookingID)
	b.exec("UPDATE show_seats SET held_until = now() - interval '1 second' WHERE booking_id = $1", h.bookingID)
	n, err := b.svc.ExpireHolds(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, "expired", b.booking(slow, h.bookingID)["status"])
	assert.Equal(t, "available", b.seatStatus(f.showID, f.seats["A5"]))

	// Another customer takes the seat; then the slow payment arrives.
	fast := b.login(testutil.RandomPhone())
	r, _ := b.hold(fast, f.showID, f.seats["A5"])
	require.Equal(t, 201, r.Code)

	sim := b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": h.bookingID, "event": "payment.captured"}, bearer(slow.Access))
	require.EqualValues(t, 200, sim.Body["webhook_status"], string(sim.Raw))
	got := b.booking(slow, h.bookingID)
	assert.Equal(t, "cancelled", got["status"])
	assert.Equal(t, "late_payment", got["cancel_reason"])

	b.drainJobs()
	got = b.booking(slow, h.bookingID)
	refunds := got["refunds"].([]any)
	require.Len(t, refunds, 1)
	rf := refunds[0].(map[string]any)
	assert.Equal(t, "processed", rf["status"])
	assert.EqualValues(t, h.total, rf["amount_paise"], "late payment is refunded in full")
	assert.Equal(t, "held", b.seatStatus(f.showID, f.seats["A5"]), "the new customer keeps the seat")
}

func TestLatePaymentRebooksFreeSeats(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["B5"])
	b.exec("UPDATE bookings SET hold_expires_at = now() - interval '1 second' WHERE id = $1", h.bookingID)
	b.exec("UPDATE show_seats SET held_until = now() - interval '1 second' WHERE booking_id = $1", h.bookingID)
	_, err := b.svc.ExpireHolds(context.Background())
	require.NoError(t, err)

	got := b.pay(u, h)
	assert.Equal(t, "confirmed", got["status"])
	assert.Equal(t, "booked", b.seatStatus(f.showID, f.seats["B5"]))
}

func TestWebhookSecurityAndDedup(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])

	pay, _, err := b.fake.SimulatePayment(h.orderID, -1)
	require.NoError(t, err)
	body := fmt.Sprintf(`{"entity":"event","event":"payment.captured","payload":{"payment":{"entity":{"id":%q,"order_id":%q,"amount":%d,"status":"captured","method":"upi"}}}}`,
		pay.ID, h.orderID, int64(h.total))
	post := func(sig, eventID string) resp {
		req := httptest.NewRequest("POST", "/api/v1/webhooks/razorpay", strings.NewReader(body))
		req.Header.Set("X-Razorpay-Signature", sig)
		req.Header.Set("X-Razorpay-Event-Id", eventID)
		w := httptest.NewRecorder()
		b.engine.ServeHTTP(w, req)
		out := resp{Code: w.Code, Raw: w.Body.Bytes()}
		_ = json.Unmarshal(out.Raw, &out.Body)
		return out
	}
	assert.Equal(t, 400, post("deadbeef", "evt_1").Code, "bad signature rejected")
	assert.Equal(t, "pending_payment", b.booking(u, h.bookingID)["status"])
	assert.Equal(t, 400, post(razorpay.Sign("wrong-secret", []byte(body)), "evt_1").Code)

	sig := razorpay.Sign(config.FakeWebhookSecret, []byte(body))
	r := post(sig, "evt_1")
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])
	r = post(sig, "evt_1")
	assert.Equal(t, "duplicate", r.Body["status"])
	// Same payment under a new event id is still a no-op (no stray refund).
	assert.Equal(t, 200, post(sig, "evt_2").Code)
	b.drainJobs()
	refunds, _, _, _ := b.fake.Snapshot()
	assert.Empty(t, refunds)

	// Forged Checkout signature is rejected.
	v := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/verify", map[string]any{
		"razorpay_payment_id": pay.ID, "razorpay_signature": razorpay.Sign("nope", []byte(h.orderID+"|"+pay.ID)),
	}, bearer(u.Access))
	assert.Equal(t, 400, v.Code)
	assert.Equal(t, "signature_invalid", v.errCode())
}

func TestCustomerCancelRefundsTicketsOnly(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	b.fake.RefundStatus = "pending" // exercise the refund.processed webhook path
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A2"], f.seats["A3"])
	b.pay(u, h)

	r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	got := r.Body["booking"].(map[string]any)
	assert.Equal(t, "cancelled", got["status"])
	assert.Equal(t, "available", b.seatStatus(f.showID, f.seats["A2"]))

	b.drainJobs()
	got = b.booking(u, h.bookingID)
	rf := got["refunds"].([]any)[0].(map[string]any)
	assert.EqualValues(t, 47200, rf["amount_paise"], "2 × ₹236; convenience fee kept")
	assert.Equal(t, "processing", rf["status"])

	sim := b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": h.bookingID, "event": "refund.processed"}, bearer(u.Access))
	require.EqualValues(t, 200, sim.Body["webhook_status"], string(sim.Raw))
	rf = b.booking(u, h.bookingID)["refunds"].([]any)[0].(map[string]any)
	assert.Equal(t, "processed", rf["status"])

	// Cancelling again is a no-op, not a second refund.
	r = b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	assert.Equal(t, 200, r.Code)
	b.drainJobs()
	refunds, _, _, _ := b.fake.Snapshot()
	assert.Len(t, refunds, 1)
}

func TestCancelClosesBeforeShow(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h)
	b.exec("UPDATE shows SET starts_at = now() + interval '90 minutes' WHERE id = $1", f.showID)
	got := b.booking(u, h.bookingID)
	assert.Equal(t, false, got["cancellation"].(map[string]any)["cancellable"])
	r := b.do("POST", "/api/v1/bookings/"+h.bookingID+"/cancel", nil, b.idem(u))
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "not_cancellable", r.errCode())
}

func TestShowCancellationRefundsEveryoneInFull(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	u1, u2 := b.login(testutil.RandomPhone()), b.login(testutil.RandomPhone())
	_, h1 := b.hold(u1, f.showID, f.seats["A1"])
	b.pay(u1, h1)
	_, h2 := b.hold(u2, f.showID, f.seats["A2"]) // still paying

	// Another partner can't cancel it.
	stranger := b.login(testutil.RandomPhone())
	r := b.do("POST", "/api/v1/partners", partnerBody("Elsewhere"), b.idem(stranger))
	other := r.Body["partner"].(map[string]any)["id"].(string)
	r = b.do("POST", "/api/v1/partner/"+other+"/shows/"+f.showID+"/cancel", map[string]any{"reason": "nope"}, b.idem(stranger))
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, 404, b.do("POST", "/api/v1/partner/"+f.partnerID+"/shows/"+f.showID+"/cancel", map[string]any{"reason": "x y z"}, b.idem(stranger)).Code)

	r = b.do("POST", "/api/v1/partner/"+f.partnerID+"/shows/"+f.showID+"/cancel", map[string]any{"reason": "Projector failure"}, b.idem(f.owner))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()

	g1 := b.booking(u1, h1.bookingID)
	assert.Equal(t, "cancelled", g1["status"])
	assert.Equal(t, "show_cancelled", g1["cancel_reason"])
	rf := g1["refunds"].([]any)[0].(map[string]any)
	assert.EqualValues(t, h1.total, rf["amount_paise"], "show cancellation refunds the fee too")
	assert.Equal(t, "processed", rf["status"])
	assert.Equal(t, "released", b.booking(u2, h2.bookingID)["status"])

	// A payment that lands after the show was cancelled is refunded in full.
	sim := b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": h2.bookingID, "event": "payment.captured"}, bearer(u2.Access))
	require.EqualValues(t, 200, sim.Body["webhook_status"])
	b.drainJobs()
	g2 := b.booking(u2, h2.bookingID)
	assert.Equal(t, "cancelled", g2["status"])
	require.Len(t, g2["refunds"], 1)

	// The show is no longer bookable.
	r, _ = b.hold(u1, f.showID, f.seats["A5"])
	assert.Equal(t, 409, r.Code)
}

func TestRouteDelayedPayoutAndSettlement(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.RazorpayRouteEnabled = true })
	f := b.setupShow()
	r := b.do("PUT", "/api/v1/admin/partners/"+f.partnerID+"/payout", map[string]any{"razorpay_account_id": "acc_TestLinked0001"}, bearer(f.admin.Access))
	require.Equal(t, 204, r.Code, string(r.Raw))

	u := b.login(testutil.RandomPhone())
	_, h1 := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h1)
	u2 := b.login(testutil.RandomPhone())
	_, h2 := b.hold(u2, f.showID, f.seats["B1"], f.seats["B2"])
	b.pay(u2, h2)
	b.drainJobs()

	_, transfers, _, _ := b.fake.Snapshot()
	require.Len(t, transfers, 2)
	for _, tr := range transfers {
		assert.True(t, tr.OnHold, "transfers are created on hold")
	}

	// Cancelling before the show reverses that booking's transfer before refunding.
	r = b.do("POST", "/api/v1/bookings/"+h2.bookingID+"/cancel", nil, b.idem(u2))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	_, _, released, reversed := b.fake.Snapshot()
	assert.Len(t, reversed, 1)
	assert.Empty(t, released)

	// Show ends → settlement → held transfers released.
	b.exec("UPDATE shows SET starts_at = now() - interval '3 hours', ends_at = now() - interval '30 minutes' WHERE id = $1", f.showID)
	require.NoError(t, b.svc.CompleteShows(context.Background()))
	b.drainJobs()
	_, _, released, _ = b.fake.Snapshot()
	assert.Len(t, released, 1)

	r = b.do("GET", "/api/v1/partner/"+f.partnerID+"/settlements", nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	sts := r.Body["settlements"].([]any)
	require.Len(t, sts, 1)
	st := sts[0].(map[string]any)
	assert.Equal(t, "route", st["payout_mode"])
	assert.Equal(t, "released", st["status"])
	assert.EqualValues(t, 1, st["booking_count"])
	assert.EqualValues(t, 23600, st["ticket_gross_paise"])
	assert.EqualValues(t, 20000, st["taxable_value_paise"])
	assert.EqualValues(t, 100, st["tcs_paise"])         // 0.5% of ₹200 taxable
	assert.EqualValues(t, 20, st["tds_paise"])          // 0.1% of ₹200 taxable (TDS_BASE=excl_gst)
	assert.EqualValues(t, 1000, st["commission_paise"]) // 5% default
	assert.EqualValues(t, 23600-1000-180-100-20, st["net_payable_paise"])
}

func TestRouteDisabledRecordsManualPayout(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	b.exec("UPDATE partners SET razorpay_account_id = 'acc_TestLinked0001' WHERE id = $1", f.partnerID)
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h)
	b.exec("UPDATE shows SET starts_at = now() - interval '3 hours', ends_at = now() - interval '30 minutes' WHERE id = $1", f.showID)
	require.NoError(t, b.svc.CompleteShows(context.Background()))
	b.drainJobs()
	_, transfers, released, _ := b.fake.Snapshot()
	assert.Empty(t, transfers, "RAZORPAY_ROUTE_ENABLED=false: no Route calls")
	assert.Empty(t, released)
	var mode, status string
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT payout_mode, status FROM settlements WHERE show_id = $1", f.showID).Scan(&mode, &status))
	assert.Equal(t, "manual", mode)
	assert.Equal(t, "pending", status)
}

func TestShowSchedulingRules(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	base := "/api/v1/partner/" + f.partnerID + "/shows"
	at := time.Now().Add(3 * time.Hour)
	body := func(start time.Time, prices map[string]int64) map[string]any {
		return map[string]any{"screen_id": f.screenID, "movie_id": f.movieID, "starts_at": start.UTC().Format(time.RFC3339),
			"language": "Hindi", "format": "2D", "prices": prices}
	}
	full := map[string]int64{"classic": 20000, "premium": 30000}
	r := b.do("POST", base, body(at.Add(time.Hour), full), bearer(f.owner.Access))
	assert.Equal(t, "show_overlap", r.errCode())
	r = b.do("POST", base, body(at.Add(10*time.Hour), map[string]int64{"classic": 20000}), bearer(f.owner.Access))
	assert.Equal(t, "price_missing", r.errCode())
	r = b.do("POST", base, body(time.Now().Add(10*time.Minute), full), bearer(f.owner.Access))
	assert.Equal(t, "start_invalid", r.errCode())
	r = b.do("POST", base, body(at.Add(10*time.Hour), full), bearer(f.owner.Access))
	assert.Equal(t, 201, r.Code, string(r.Raw))
}

func TestGateStaffCanOnlyCheckIn(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	staff := b.login(testutil.RandomPhone())
	q := db.New(b.pool)
	require.NoError(t, q.AddPartnerUser(context.Background(), db.AddPartnerUserParams{
		PartnerID: uuid.MustParse(f.partnerID), UserID: uuid.MustParse(staff.UserID), Role: "gate_staff",
	}))
	assert.Equal(t, 403, b.do("GET", "/api/v1/partner/"+f.partnerID+"/shows", nil, bearer(staff.Access)).Code)
	r := b.do("POST", "/api/v1/partner/"+f.partnerID+"/checkin", map[string]any{"code": "BKSNOPE1234"}, bearer(staff.Access))
	assert.Equal(t, "invalid", r.Body["result"])
}

// ---------- SSE ----------

func openStream(t *testing.T, srvURL, showID, ip string) (*http.Response, *bufio.Reader) {
	t.Helper()
	req, _ := http.NewRequest("GET", srvURL+"/api/v1/shows/"+showID+"/seats/stream", nil)
	req.Header.Set("X-BFF-Secret", bffSecret)
	req.Header.Set("X-Client-IP", ip)
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	return res, bufio.NewReader(res.Body)
}

func TestSeatStreamPayloadAndPerIPLimit(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.SSEMaxPerIP = 2 })
	f := b.setupShow()
	srv := httptest.NewServer(b.engine)
	t.Cleanup(srv.Close) // registered first, so it runs after the stream bodies are closed
	ip := "203.0.113." + fmt.Sprint(time.Now().UnixNano()%250+1)
	// Runs after every stream body is closed (cleanups are LIFO) and before
	// srv.Close: each server-side stream must have returned and released its
	// per-IP slot, or this fails (and srv.Close would block on it).
	rdb := testutil.Redis(t)
	t.Cleanup(func() {
		assert.Eventually(t, func() bool {
			n, _ := rdb.Exists(context.Background(), "sse:ip:"+ip, "sse:ip:"+ip+"0").Result()
			return n == 0
		}, 5*time.Second, 50*time.Millisecond, "SSE streams did not release their per-IP slots")
	})

	res, rd := openStream(t, srv.URL, f.showID, ip)
	require.Equal(t, 200, res.StatusCode)
	assert.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))
	for {
		line, err := rd.ReadString('\n')
		require.NoError(t, err)
		if strings.HasPrefix(line, ": connected") {
			break
		}
	}

	res2, _ := openStream(t, srv.URL, f.showID, ip)
	require.Equal(t, 200, res2.StatusCode)
	res3, _ := openStream(t, srv.URL, f.showID, ip)
	assert.Equal(t, 429, res3.StatusCode, "third stream from the same IP is refused")
	res4, _ := openStream(t, srv.URL, f.showID, ip+"0")
	assert.Equal(t, 200, res4.StatusCode, "other IPs unaffected")

	u := b.login(testutil.RandomPhone())
	r, _ := b.hold(u, f.showID, f.seats["A4"])
	require.Equal(t, 201, r.Code)

	deadline := time.After(5 * time.Second)
	got := make(chan string, 1)
	go func() {
		for {
			line, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(line, "data: ") {
				got <- strings.TrimSpace(strings.TrimPrefix(line, "data: "))
				return
			}
		}
	}()
	select {
	case data := <-got:
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(data), &m))
		assert.Equal(t, map[string]any{"seat_id": f.seats["A4"], "status": "held"}, m, "payload is exactly seat_id + status")
		for _, leak := range []string{"booking", "hold", "user", u.UserID} {
			assert.NotContains(t, data, leak)
		}
	case <-deadline:
		t.Fatal("no seat event received")
	}

	// Closing a stream frees its slot.
	_ = res2.Body.Close()
	require.Eventually(t, func() bool {
		res5, _ := openStream(t, srv.URL, f.showID, ip)
		if res5.StatusCode == 200 {
			return true
		}
		_ = res5.Body.Close()
		return false
	}, 3*time.Second, 100*time.Millisecond)

	assert.Equal(t, 404, b.do("GET", "/api/v1/shows/"+uuid.NewString()+"/seats/stream", nil, nil).Code)
}

// An open seat map must not hold up an API shutdown (deploys, Ctrl+C).
func TestShutdownClosesOpenSeatStreams(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	srv := httptest.NewServer(b.engine)
	t.Cleanup(srv.Close)
	res, rd := openStream(t, srv.URL, f.showID, "198.51.100."+fmt.Sprint(time.Now().UnixNano()%250+1))
	require.Equal(t, 200, res.StatusCode)
	_, err := rd.ReadString('\n')
	require.NoError(t, err)

	close(b.stop)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	require.NoError(t, srv.Config.Shutdown(ctx), "shutdown waited on an open SSE stream")
	t.Logf("shutdown with an open stream took %s", time.Since(start).Round(time.Millisecond))
}
