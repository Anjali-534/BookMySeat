package server_test

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
)

// ---------- event fixtures ----------

// newPartner creates an approved partner (owner + admin sessions) in the test
// city, without KYC.
func (b *bookingEnv) newPartner(name string) fixture {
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
	r := b.do("POST", "/api/v1/partners", partnerBody(name), b.idem(f.owner))
	require.Equal(t, 201, r.Code, string(r.Raw))
	f.partnerID = r.Body["partner"].(map[string]any)["id"].(string)
	r = b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/status", map[string]any{"status": "approved"}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	return f
}

type evFixture struct {
	fixture
	base      string // /api/v1/partner/:id
	venueID   string
	eventID   string
	slug      string
	sessionID string
	early     string // GA "Early Bird": ₹590, GST 18% (category default), quota 5, max 4 per order
	vip       string // GA "VIP": ₹2,000, GST 40%, quota 10
}

func eventContent(title, desc string) map[string]any {
	return map[string]any{
		"title": title, "category": "comedy", "description": desc, "duration_min": 120, "language": "Hindi",
		"lineup": []map[string]any{{"name": "A. Performer", "role": "Headliner"}}, "terms": "Gates open 30 minutes early.",
		"poster_url": "https://example.com/poster-original.jpg",
	}
}

func (b *bookingEnv) addVenue(f fixture, name string, capacity int) string {
	b.t.Helper()
	r := b.do("POST", "/api/v1/partner/"+f.partnerID+"/venues", map[string]any{
		"city_id": f.cityID, "name": name, "address": "Sector 9", "venue_type": "event_venue", "capacity": capacity,
	}, bearer(f.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	return r.Body["venue"].(map[string]any)["id"].(string)
}

func (b *bookingEnv) addGASession(ef evFixture, at time.Time) string {
	b.t.Helper()
	r := b.do("POST", ef.base+"/events/"+ef.eventID+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "ga", "starts_at": at.UTC().Format(time.RFC3339),
		"cancellation_policy": map[string]any{"tiers": []map[string]any{{"hours_before": 24, "refund_bps": 10000}}},
	}, bearer(ef.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	return r.Body["session"].(map[string]any)["id"].(string)
}

func (b *bookingEnv) addTicketType(ef evFixture, sessionID string, body map[string]any) string {
	b.t.Helper()
	r := b.do("POST", ef.base+"/sessions/"+sessionID+"/ticket-types", body, bearer(ef.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	return r.Body["ticket_type"].(map[string]any)["id"].(string)
}

func (b *bookingEnv) publishEvent(ef evFixture) {
	b.t.Helper()
	r := b.do("POST", ef.base+"/events/"+ef.eventID+"/submit", nil, bearer(ef.owner.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	r = b.do("POST", "/api/v1/admin/events/"+ef.eventID+"/review", map[string]any{"action": "approve"}, bearer(ef.admin.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
}

// setupEvent builds a comedy event with one GA session 3 days out and two
// ticket types. With publish, KYC is approved and the event goes live.
func (b *bookingEnv) setupEvent(publish bool) evFixture {
	t := b.t
	t.Helper()
	ef := evFixture{fixture: b.newPartner("Stagecraft")}
	ef.base = "/api/v1/partner/" + ef.partnerID
	ef.venueID = b.addVenue(ef.fixture, "Open Air Grounds", 100)

	r := b.do("POST", ef.base+"/events", eventContent("Laugh Track Live", "Original approved description."), bearer(ef.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	ev := r.Body["event"].(map[string]any)
	ef.eventID, ef.slug = ev["id"].(string), ev["slug"].(string)
	assert.Equal(t, "draft", ev["status"])

	ef.sessionID = b.addGASession(ef, time.Now().Add(72*time.Hour))
	ef.early = b.addTicketType(ef, ef.sessionID, map[string]any{"name": "Early Bird", "price_paise": 59000, "quota": 5, "per_order_max": 4})
	ef.vip = b.addTicketType(ef, ef.sessionID, map[string]any{"name": "VIP", "price_paise": 200000, "gst_rate_bps": 4000, "quota": 10})
	if publish {
		b.approveKYC(ef.fixture)
		b.publishEvent(ef)
	}
	return ef
}

func (b *bookingEnv) holdGA(s session, sessionID string, items map[string]int) (resp, held) {
	b.t.Helper()
	list := []map[string]any{}
	for id, n := range items {
		list = append(list, map[string]any{"ticket_type_id": id, "quantity": n})
	}
	r := b.do("POST", "/api/v1/sessions/"+sessionID+"/holds", map[string]any{"items": list}, b.idem(s))
	if r.Code != 201 {
		return r, held{}
	}
	bk := r.Body["booking"].(map[string]any)
	co := r.Body["checkout"].(map[string]any)
	return r, held{bookingID: bk["id"].(string), orderID: co["order_id"].(string), total: bk["total_paise"].(float64), code: bk["code"].(string)}
}

// counters returns a ticket type's quota, reserved and sold.
func (b *bookingEnv) counters(ticketTypeID string) [3]int {
	b.t.Helper()
	var c [3]int
	require.NoError(b.t, b.pool.QueryRow(context.Background(),
		"SELECT quota, reserved, sold FROM ticket_types WHERE id = $1", ticketTypeID).Scan(&c[0], &c[1], &c[2]))
	return c
}

func (b *bookingEnv) expire(bookingID string) {
	b.t.Helper()
	b.exec("UPDATE bookings SET hold_expires_at = now() - interval '1 second' WHERE id = $1", bookingID)
	b.exec("UPDATE show_seats SET held_until = now() - interval '1 second' WHERE booking_id = $1", bookingID)
	_, err := b.svc.ExpireHolds(context.Background())
	require.NoError(b.t, err)
}

func (b *bookingEnv) simulate(s session, bookingID, event string) {
	b.t.Helper()
	r := b.do("POST", "/api/v1/dev/razorpay/simulate", map[string]any{"booking_id": bookingID, "event": event}, bearer(s.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	require.EqualValues(b.t, 200, r.Body["webhook_status"], string(r.Raw))
}

// publicText is everything a customer can read about the event.
func (b *bookingEnv) publicText(ef evFixture) string {
	b.t.Helper()
	var sb strings.Builder
	for _, p := range []string{
		"/api/v1/events/" + ef.slug, "/api/v1/events/" + ef.slug + "?city=testcity", "/api/v1/sessions/" + ef.sessionID,
		"/api/v1/cities/testcity/events", "/api/v1/cities/testcity/events?category=comedy", "/api/v1/cities/testcity/home",
	} {
		r := b.do("GET", p, nil, nil)
		require.Equal(b.t, 200, r.Code, "%s: %s", p, r.Raw)
		sb.Write(r.Raw)
	}
	return sb.String()
}

// ---------- publishing & review ----------

func TestEventPublishNeedsKYCAndReview(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(false)
	submit := ef.base + "/events/" + ef.eventID + "/submit"

	assert.Equal(t, 404, b.do("GET", "/api/v1/events/"+ef.slug, nil, nil).Code, "drafts aren't public")
	assert.Equal(t, 404, b.do("GET", "/api/v1/sessions/"+ef.sessionID, nil, nil).Code)
	u := b.login(testutil.RandomPhone())
	r, _ := b.holdGA(u, ef.sessionID, map[string]int{ef.early: 1})
	assert.Equal(t, 404, r.Code, "unpublished sessions can't be booked")

	r = b.do("POST", submit, nil, bearer(ef.owner.Access))
	require.Equal(t, 403, r.Code, string(r.Raw))
	assert.Equal(t, "kyc_required", r.errCode())

	// Submitted KYC isn't enough: it must be approved.
	r = b.do("PUT", ef.base+"/kyc", map[string]any{"legal_name": "Stagecraft Pvt Ltd", "pan": testPAN, "legal_address": "Plot 9, Sector 9, Test City"}, bearer(ef.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "kyc_required", b.do("POST", submit, nil, bearer(ef.owner.Access)).errCode())
	r = b.do("POST", "/api/v1/admin/partners/"+ef.partnerID+"/kyc", map[string]any{"action": "approve"}, bearer(ef.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))

	r = b.do("POST", submit, nil, bearer(ef.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "pending_review", r.Body["event"].(map[string]any)["status"])
	assert.Equal(t, 404, b.do("GET", "/api/v1/events/"+ef.slug, nil, nil).Code, "not public while in review")

	q := b.do("GET", "/api/v1/admin/events/review-queue", nil, bearer(ef.admin.Access))
	require.Equal(t, 200, q.Code, string(q.Raw))
	assert.Contains(t, string(q.Raw), ef.eventID)

	r = b.do("POST", "/api/v1/admin/events/"+ef.eventID+"/review", map[string]any{"action": "reject"}, bearer(ef.admin.Access))
	assert.Equal(t, 400, r.Code, "a rejection needs a reason")
	r = b.do("POST", "/api/v1/admin/events/"+ef.eventID+"/review", map[string]any{"action": "reject", "reason": "Add the venue rules to the terms"}, bearer(ef.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	g := b.do("GET", ef.base+"/events/"+ef.eventID, nil, bearer(ef.owner.Access))
	require.Equal(t, 200, g.Code)
	ev := g.Body["event"].(map[string]any)
	assert.Equal(t, "rejected", ev["status"])
	assert.Equal(t, "Add the venue rules to the terms", ev["review_reason"])

	b.publishEvent(ef)
	r = b.do("GET", "/api/v1/events/"+ef.slug, nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "Laugh Track Live", r.Body["event"].(map[string]any)["title"])
	require.Len(t, r.Body["sessions"], 1)

	// Listing and filters: the session is 3 days out (IST).
	day := time.Now().Add(72 * time.Hour).In(time.FixedZone("IST", 19800)).Format(time.DateOnly)
	listed := func(query string) bool {
		r := b.do("GET", "/api/v1/cities/testcity/events"+query, nil, nil)
		require.Equal(t, 200, r.Code, string(r.Raw))
		return strings.Contains(string(r.Raw), ef.slug)
	}
	assert.True(t, listed(""))
	assert.True(t, listed("?category=comedy"))
	assert.False(t, listed("?category=concert"))
	assert.False(t, listed("?when=today"))
	assert.True(t, listed("?when=date&date="+day))
	assert.Equal(t, 400, b.do("GET", "/api/v1/cities/testcity/events?when=someday", nil, nil).Code)

	// Shows are blocked before KYC too (covered in setupShow); a partner whose
	// KYC was later rejected can't add sessions to a live event.
	b.exec("UPDATE partner_kyc SET status = 'rejected' WHERE partner_id = $1", ef.partnerID)
	r = b.do("POST", ef.base+"/events/"+ef.eventID+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "ga", "starts_at": time.Now().Add(96 * time.Hour).UTC().Format(time.RFC3339),
	}, bearer(ef.owner.Access))
	assert.Equal(t, "kyc_required", r.errCode())
}

func TestEventRevisionsStayPrivateUntilApproved(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	edit := func(title, desc, poster string) resp {
		c := eventContent(title, desc)
		c["poster_url"] = poster
		c["terms"] = desc + " terms"
		c["lineup"] = []map[string]any{{"name": desc + " lineup"}}
		return b.do("PUT", ef.base+"/events/"+ef.eventID, c, bearer(ef.owner.Access))
	}

	r := edit("Unapproved New Title", "UNAPPROVED-TEXT", "https://example.com/unapproved.jpg")
	require.Equal(t, 202, r.Code, string(r.Raw))
	assert.Equal(t, "Laugh Track Live", r.Body["event"].(map[string]any)["title"], "the live row keeps the approved title")
	rev := r.Body["latest_revision"].(map[string]any)
	assert.Equal(t, "pending", rev["status"])
	assert.Equal(t, "Unapproved New Title", rev["content"].(map[string]any)["title"])

	// A second edit before review replaces the pending revision (one per event).
	r = edit("Unapproved Newer Title", "UNAPPROVED-TEXT-2", "https://example.com/unapproved-2.jpg")
	require.Equal(t, 202, r.Code, string(r.Raw))
	rev = r.Body["latest_revision"].(map[string]any)
	revID := rev["id"].(string)
	var pending int
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT count(*) FROM event_revisions WHERE event_id = $1 AND status = 'pending'", ef.eventID).Scan(&pending))
	assert.Equal(t, 1, pending)

	pub := b.publicText(ef)
	for _, s := range []string{"UNAPPROVED", "Unapproved", "unapproved.jpg", "unapproved-2.jpg"} {
		assert.NotContains(t, pub, s, "public API leaked unapproved text")
	}
	assert.Contains(t, pub, "Original approved description.")

	// The admin sees it in the queue, and both versions side by side.
	q := b.do("GET", "/api/v1/admin/events/review-queue", nil, bearer(ef.admin.Access))
	require.Equal(t, 200, q.Code)
	assert.Contains(t, string(q.Raw), revID)
	q = b.do("GET", "/api/v1/admin/events/"+ef.eventID, nil, bearer(ef.admin.Access))
	require.Equal(t, 200, q.Code, string(q.Raw))
	assert.Equal(t, "Laugh Track Live", q.Body["event"].(map[string]any)["title"])
	assert.Equal(t, "Unapproved Newer Title", q.Body["latest_revision"].(map[string]any)["content"].(map[string]any)["title"])

	// New sessions and ticket types go live without review.
	s2 := b.addGASession(ef, time.Now().Add(96*time.Hour))
	b.addTicketType(ef, s2, map[string]any{"name": "Standard", "price_paise": 49900, "quota": 20})
	r = b.do("GET", "/api/v1/events/"+ef.slug, nil, nil)
	require.Equal(t, 200, r.Code)
	assert.Len(t, r.Body["sessions"], 2)
	assert.Equal(t, 200, b.do("GET", "/api/v1/sessions/"+s2, nil, nil).Code)

	// Reject: the old version stays live and the partner sees why.
	r = b.do("POST", "/api/v1/admin/revisions/"+revID+"/review", map[string]any{"action": "reject", "reason": "Title doesn't match the act"}, bearer(ef.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	g := b.do("GET", ef.base+"/events/"+ef.eventID, nil, bearer(ef.owner.Access))
	rev = g.Body["latest_revision"].(map[string]any)
	assert.Equal(t, "rejected", rev["status"])
	assert.Equal(t, "Title doesn't match the act", rev["reason"])
	assert.NotContains(t, b.publicText(ef), "UNAPPROVED")
	r = b.do("POST", "/api/v1/admin/revisions/"+revID+"/review", map[string]any{"action": "approve"}, bearer(ef.admin.Access))
	assert.Equal(t, 409, r.Code, "a reviewed revision can't be reviewed again")

	// Approve a new edit: now it's public.
	r = edit("Laugh Track Live: Encore", "APPROVED-TEXT", "https://example.com/approved.jpg")
	require.Equal(t, 202, r.Code, string(r.Raw))
	revID = r.Body["latest_revision"].(map[string]any)["id"].(string)
	assert.NotContains(t, b.publicText(ef), "APPROVED-TEXT")
	r = b.do("POST", "/api/v1/admin/revisions/"+revID+"/review", map[string]any{"action": "approve"}, bearer(ef.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = b.do("GET", "/api/v1/events/"+ef.slug, nil, nil)
	require.Equal(t, 200, r.Code)
	ev := r.Body["event"].(map[string]any)
	assert.Equal(t, "Laugh Track Live: Encore", ev["title"])
	assert.Equal(t, "APPROVED-TEXT", ev["description"])
	assert.Equal(t, "https://example.com/approved.jpg", ev["poster_url"])
	assert.Equal(t, "APPROVED-TEXT terms", ev["terms"])
}

// ---------- GA inventory ----------

func TestGAConcurrentBuyersGetExactlyTheLastFive(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	const buyers = 50
	users := make([]session, buyers)
	for i := range users {
		users[i] = b.login(testutil.RandomPhone())
	}
	codes := make([]int, buyers)
	errs := make([]string, buyers)
	holds := make([]held, buyers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range users {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			r, h := b.holdGA(users[i], ef.sessionID, map[string]int{ef.early: 1})
			codes[i], errs[i], holds[i] = r.Code, r.errCode(), h
		}(i)
	}
	close(start)
	wg.Wait()

	wins := 0
	for i, c := range codes {
		if c == 201 {
			wins++
			b.pay(users[i], holds[i])
		} else {
			assert.Equal(t, 409, c)
			assert.Equal(t, "sold_out", errs[i])
		}
	}
	assert.Equal(t, 5, wins, "codes: %v", codes)
	assert.Equal(t, [3]int{5, 0, 5}, b.counters(ef.early), "quota, reserved, sold")
	var items int
	require.NoError(t, b.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM booking_items bi JOIN bookings bk ON bk.id = bi.booking_id WHERE bi.ticket_type_id = $1 AND bk.status = 'confirmed'", ef.early).Scan(&items))
	assert.Equal(t, 5, items)

	r := b.do("GET", "/api/v1/sessions/"+ef.sessionID, nil, nil)
	for _, tt := range r.Body["ticket_types"].([]any) {
		m := tt.(map[string]any)
		if m["id"] == ef.early {
			assert.EqualValues(t, 0, m["remaining"])
		}
	}
}

func TestGASaleWindowAndPerOrderMax(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	u := b.login(testutil.RandomPhone())

	r, _ := b.holdGA(u, ef.sessionID, map[string]int{ef.early: 5})
	assert.Equal(t, "per_order_max", r.errCode(), string(r.Raw))

	b.exec("UPDATE ticket_types SET sale_starts_at = now() + interval '1 hour' WHERE id = $1", ef.early)
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{ef.early: 1})
	assert.Equal(t, "sale_not_started", r.errCode(), string(r.Raw))
	b.exec("UPDATE ticket_types SET sale_starts_at = now() - interval '2 hours', sale_ends_at = now() - interval '1 hour' WHERE id = $1", ef.early)
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{ef.early: 1})
	assert.Equal(t, "sale_ended", r.errCode(), string(r.Raw))
	b.exec("UPDATE ticket_types SET sale_ends_at = (SELECT starts_at FROM event_sessions WHERE id = session_id) WHERE id = $1", ef.early)

	// A ticket type from another session.
	s2 := b.addGASession(ef, time.Now().Add(96*time.Hour))
	other := b.addTicketType(ef, s2, map[string]any{"name": "Standard", "price_paise": 49900, "quota": 20})
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{other: 1})
	assert.Equal(t, "ticket_type_invalid", r.errCode(), string(r.Raw))
	b.exec("UPDATE ticket_types SET status = 'hidden' WHERE id = $1", ef.vip)
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{ef.vip: 1})
	assert.Equal(t, "ticket_type_invalid", r.errCode(), string(r.Raw))

	// Asking for more than is left says how many remain.
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{ef.early: 4})
	require.Equal(t, 201, r.Code, string(r.Raw))
	u2 := b.login(testutil.RandomPhone())
	r, _ = b.holdGA(u2, ef.sessionID, map[string]int{ef.early: 2})
	assert.Equal(t, "sold_out", r.errCode())
	assert.EqualValues(t, 1, r.Body["error"].(map[string]any)["details"].(map[string]any)["remaining"])
	assert.Equal(t, [3]int{5, 4, 0}, b.counters(ef.early))

	// Ticket sales close when the session starts.
	b.exec("UPDATE event_sessions SET starts_at = now() - interval '1 minute' WHERE id = $1", ef.sessionID)
	r, _ = b.holdGA(u2, ef.sessionID, map[string]int{ef.early: 1})
	assert.Equal(t, 409, r.Code, string(r.Raw))
}

func TestGAReservationsAcrossFailureExpiryAndLatePayments(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)

	// A payment failure keeps the reservation (the customer can retry in the window).
	a := b.login(testutil.RandomPhone())
	_, ha := b.holdGA(a, ef.sessionID, map[string]int{ef.early: 2})
	assert.Equal(t, [3]int{5, 2, 0}, b.counters(ef.early))
	b.simulate(a, ha.bookingID, "payment.failed")
	assert.Equal(t, "pending_payment", b.booking(a, ha.bookingID)["status"])
	assert.Equal(t, [3]int{5, 2, 0}, b.counters(ef.early), "reservation survives a failed attempt")
	// Closing the payment window releases it.
	r := b.do("POST", "/api/v1/bookings/"+ha.bookingID+"/release", nil, bearer(a.Access))
	require.Contains(t, []int{200, 204}, r.Code, string(r.Raw))
	assert.Equal(t, "released", b.booking(a, ha.bookingID)["status"])
	assert.Equal(t, [3]int{5, 0, 0}, b.counters(ef.early))

	// Expiry releases it; a late payment re-reserves when tickets are left.
	bu := b.login(testutil.RandomPhone())
	_, hb := b.holdGA(bu, ef.sessionID, map[string]int{ef.early: 3})
	assert.Equal(t, [3]int{5, 3, 0}, b.counters(ef.early))
	b.expire(hb.bookingID)
	assert.Equal(t, "expired", b.booking(bu, hb.bookingID)["status"])
	assert.Equal(t, [3]int{5, 0, 0}, b.counters(ef.early))
	got := b.pay(bu, hb)
	assert.Equal(t, "confirmed", got["status"])
	assert.Equal(t, [3]int{5, 0, 3}, b.counters(ef.early))

	// A late payment when the tickets went to someone else is refunded in full.
	c := b.login(testutil.RandomPhone())
	_, hc := b.holdGA(c, ef.sessionID, map[string]int{ef.early: 2})
	b.expire(hc.bookingID)
	d := b.login(testutil.RandomPhone())
	_, hd := b.holdGA(d, ef.sessionID, map[string]int{ef.early: 2})
	b.pay(d, hd)
	assert.Equal(t, [3]int{5, 0, 5}, b.counters(ef.early))
	b.simulate(c, hc.bookingID, "payment.captured")
	b.drainJobs()
	gc := b.booking(c, hc.bookingID)
	assert.Equal(t, "cancelled", gc["status"])
	assert.Equal(t, "late_payment", gc["cancel_reason"])
	rf := gc["refunds"].([]any)
	require.Len(t, rf, 1)
	assert.EqualValues(t, hc.total, rf[0].(map[string]any)["amount_paise"])
	assert.Equal(t, [3]int{5, 0, 5}, b.counters(ef.early), "nothing oversold")

	// Customer cancel of a confirmed booking returns the tickets to sale.
	r = b.do("POST", "/api/v1/bookings/"+hd.bookingID+"/cancel", nil, b.idem(d))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, [3]int{5, 0, 3}, b.counters(ef.early))
}

func TestSessionCancelRefundsEveryoneInFull(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	u1, u2, u3 := b.login(testutil.RandomPhone()), b.login(testutil.RandomPhone()), b.login(testutil.RandomPhone())
	_, h1 := b.holdGA(u1, ef.sessionID, map[string]int{ef.early: 2})
	b.pay(u1, h1)
	_, h2 := b.holdGA(u2, ef.sessionID, map[string]int{ef.vip: 1, ef.early: 1})
	b.pay(u2, h2)
	_, h3 := b.holdGA(u3, ef.sessionID, map[string]int{ef.vip: 1}) // still paying

	cancel := ef.base + "/sessions/" + ef.sessionID + "/cancel"
	r := b.do("POST", cancel, map[string]any{"reason": "Artist unwell"}, b.idem(u1))
	assert.Equal(t, 404, r.Code, "non-members can't cancel sessions (or learn they exist)")
	r = b.do("POST", cancel, map[string]any{"reason": "Artist unwell"}, b.idem(ef.owner))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()

	for _, c := range []struct {
		s session
		h held
	}{{u1, h1}, {u2, h2}} {
		g := b.booking(c.s, c.h.bookingID)
		assert.Equal(t, "cancelled", g["status"])
		assert.Equal(t, "show_cancelled", g["cancel_reason"])
		rf := g["refunds"].([]any)
		require.Len(t, rf, 1)
		assert.EqualValues(t, c.h.total, rf[0].(map[string]any)["amount_paise"], "full refund incl. fee")
		assert.Equal(t, "processed", rf[0].(map[string]any)["status"])
	}
	assert.Equal(t, "released", b.booking(u3, h3.bookingID)["status"])
	assert.Equal(t, 0, b.counters(ef.vip)[1], "no reservation left behind")

	// Late payment after the cancel: refunded in full.
	b.simulate(u3, h3.bookingID, "payment.captured")
	b.drainJobs()
	g3 := b.booking(u3, h3.bookingID)
	assert.Equal(t, "cancelled", g3["status"])
	require.Len(t, g3["refunds"], 1)

	r, _ = b.holdGA(u1, ef.sessionID, map[string]int{ef.vip: 1})
	assert.NotEqual(t, 201, r.Code, "cancelled sessions can't be booked")
	r = b.do("GET", "/api/v1/events/"+ef.slug, nil, nil)
	if r.Code == 200 {
		assert.Empty(t, r.Body["sessions"])
	}
}

func TestEventIDORAcrossPartners(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	rival := b.newPartner("Rival Live")
	b.approveKYC(rival)
	rb := "/api/v1/partner/" + rival.partnerID
	h := bearer(rival.owner.Access)
	content := eventContent("Hijacked", "x")

	for _, c := range []struct{ method, path string }{
		{"GET", rb + "/events/" + ef.eventID},
		{"PUT", rb + "/events/" + ef.eventID},
		{"POST", rb + "/events/" + ef.eventID + "/submit"},
		{"POST", rb + "/events/" + ef.eventID + "/sessions"},
		{"GET", rb + "/sessions/" + ef.sessionID},
		{"POST", rb + "/sessions/" + ef.sessionID + "/ticket-types"},
		{"GET", rb + "/sessions/" + ef.sessionID + "/attendees.csv"},
		{"PUT", rb + "/ticket-types/" + ef.early},
	} {
		var body any
		switch {
		case strings.HasSuffix(c.path, "/sessions"):
			body = map[string]any{"venue_id": ef.venueID, "seating_mode": "ga", "starts_at": time.Now().Add(80 * time.Hour).UTC().Format(time.RFC3339)}
		case strings.Contains(c.path, "ticket-types"):
			body = map[string]any{"name": "Free", "price_paise": 100, "quota": 1}
		case c.method == "PUT":
			body = content
		}
		r := b.do(c.method, c.path, body, h)
		assert.Equal(t, 404, r.Code, "%s %s: %s", c.method, c.path, r.Raw)
	}
	r := b.do("POST", rb+"/sessions/"+ef.sessionID+"/cancel", map[string]any{"reason": "Not mine"}, b.idem(rival.owner))
	assert.Equal(t, 404, r.Code, string(r.Raw))

	// Using the victim's partner path: not a member (404, nothing revealed).
	r = b.do("GET", ef.base+"/events/"+ef.eventID, nil, h)
	assert.Equal(t, 404, r.Code)
	assert.NotContains(t, string(r.Raw), "Laugh Track")

	// Its own event can't use the other partner's venue.
	r = b.do("POST", rb+"/events", eventContent("Rival Night", "Rival"), h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	rivalEvent := r.Body["event"].(map[string]any)["id"].(string)
	r = b.do("POST", rb+"/events/"+rivalEvent+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "ga", "starts_at": time.Now().Add(80 * time.Hour).UTC().Format(time.RFC3339),
	}, h)
	assert.Equal(t, "venue_invalid", r.errCode())

	// Nothing changed.
	g := b.do("GET", ef.base+"/events/"+ef.eventID, nil, bearer(ef.owner.Access))
	assert.Equal(t, "Laugh Track Live", g.Body["event"].(map[string]any)["title"])
	assert.Nil(t, g.Body["latest_revision"])
	assert.Equal(t, [3]int{5, 0, 0}, b.counters(ef.early))
}

// ---------- GST & price edits ----------

func TestGSTSplitPerTicketType(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	student := b.addTicketType(ef, ef.sessionID, map[string]any{"name": "Student", "price_paise": 30000, "gst_rate_bps": 0, "quota": 5})
	r := b.do("POST", ef.base+"/sessions/"+ef.sessionID+"/ticket-types", map[string]any{"name": "Odd", "price_paise": 30000, "gst_rate_bps": 1200, "quota": 5}, bearer(ef.owner.Access))
	assert.Equal(t, "gst_rate_invalid", r.errCode(), "only rates on the admin list")

	// Public prices show each type's split.
	r = b.do("GET", "/api/v1/sessions/"+ef.sessionID, nil, nil)
	require.Equal(t, 200, r.Code)
	splits := map[string]map[string]any{}
	for _, tt := range r.Body["ticket_types"].([]any) {
		m := tt.(map[string]any)
		splits[m["name"].(string)] = m
	}
	assert.EqualValues(t, 1800, splits["Early Bird"]["gst_rate_bps"])
	assert.EqualValues(t, 50000, splits["Early Bird"]["taxable_paise"])
	assert.EqualValues(t, 9000, splits["Early Bird"]["gst_paise"])
	assert.EqualValues(t, 4000, splits["VIP"]["gst_rate_bps"])
	assert.EqualValues(t, 0, splits["Student"]["gst_paise"])

	u := b.login(testutil.RandomPhone())
	_, h := b.holdGA(u, ef.sessionID, map[string]int{ef.early: 2, ef.vip: 1, student: 1})
	bk := b.pay(u, h)
	assert.Equal(t, "event", bk["vertical"])

	vipTax, vipGST := pricing.Line{Price: 200000, GSTBps: 4000}.Split()
	assert.Equal(t, int64(200000), vipTax+vipGST)
	assert.InDelta(t, 57143, vipGST, 1, "40 percent GST inside Rs 2,000")
	byRate := map[int]int64{}
	var ticketGST int64
	for _, s := range bk["seats"].([]any) {
		m := s.(map[string]any)
		assert.Equal(t, "ga_ticket", m["kind"])
		assert.Nil(t, m["seat_id"])
		byRate[int(m["gst_rate_bps"].(float64))] += int64(m["gst_paise"].(float64))
		ticketGST += int64(m["gst_paise"].(float64))
	}
	assert.Equal(t, map[int]int64{0: 0, 1800: 18000, 4000: vipGST}, byRate)
	assert.EqualValues(t, ticketGST, bk["ticket_gst_paise"])
	assert.EqualValues(t, 59000*2+200000+30000, bk["ticket_amount_paise"])
	lines := bk["ticket_gst"].([]any)
	require.Len(t, lines, 3, "one invoice line per rate")
	for _, l := range lines {
		m := l.(map[string]any)
		rate := int(m["rate_bps"].(float64))
		assert.EqualValues(t, byRate[rate], m["gst_paise"], "rate %d", rate)
	}
	assert.Len(t, bk["tickets"], 4, "one QR per person")
}

func TestTicketTypeEditsOnlyAffectNewHolds(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	edit := func(price int64, gst int) {
		r := b.do("PUT", ef.base+"/ticket-types/"+ef.early, map[string]any{
			"name": "Early Bird", "price_paise": price, "gst_rate_bps": gst, "quota": 5, "per_order_max": 4,
		}, bearer(ef.owner.Access))
		require.Equal(t, 200, r.Code, string(r.Raw))
	}
	line := func(s session, id string) map[string]any {
		bk := b.booking(s, id)
		return bk["seats"].([]any)[0].(map[string]any)
	}

	u1 := b.login(testutil.RandomPhone())
	_, h1 := b.holdGA(u1, ef.sessionID, map[string]int{ef.early: 1})
	edit(70000, 4000)

	u2 := b.login(testutil.RandomPhone())
	_, h2 := b.holdGA(u2, ef.sessionID, map[string]int{ef.early: 1})
	assert.EqualValues(t, 70000, line(u2, h2.bookingID)["price_paise"])
	assert.EqualValues(t, 4000, line(u2, h2.bookingID)["gst_rate_bps"])

	// The earlier hold keeps its copied price and rate, through payment.
	bk1 := b.pay(u1, h1)
	assert.EqualValues(t, h1.total, bk1["total_paise"])
	l1 := line(u1, h1.bookingID)
	assert.EqualValues(t, 59000, l1["price_paise"])
	assert.EqualValues(t, 1800, l1["gst_rate_bps"])
	assert.EqualValues(t, 9000, l1["gst_paise"])

	// Sold tickets don't change either.
	b.pay(u2, h2)
	edit(80000, 0)
	l2 := line(u2, h2.bookingID)
	assert.EqualValues(t, 70000, l2["price_paise"])
	assert.EqualValues(t, 4000, l2["gst_rate_bps"])
	assert.EqualValues(t, h2.total, b.booking(u2, h2.bookingID)["total_paise"])
	assert.EqualValues(t, 59000, line(u1, h1.bookingID)["price_paise"])

	// Quota can't drop below what's sold or held.
	r := b.do("PUT", ef.base+"/ticket-types/"+ef.early, map[string]any{"name": "Early Bird", "price_paise": 80000, "quota": 1}, bearer(ef.owner.Access))
	assert.Equal(t, "quota_below_sold", r.errCode(), string(r.Raw))

	var audits int
	require.NoError(t, b.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM audit_log WHERE action = 'ticket_type.update' AND entity_id = $1 AND data ? 'price_paise'", ef.early).Scan(&audits))
	assert.Equal(t, 2, audits, "price changes are audited with from/to")
}

// ---------- seated sessions & layout categories ----------

func TestSeatedSessionUsesLayoutCategories(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := evFixture{fixture: b.newPartner("Hall Co")}
	ef.base = "/api/v1/partner/" + ef.partnerID
	b.approveKYC(ef.fixture)
	ef.venueID = b.addVenue(ef.fixture, "Town Hall", 200)
	h := bearer(ef.owner.Access)
	cats := []map[string]any{
		{"id": "gold", "name": "Gold", "colour": "#D4AF37", "sort": 0},
		{"id": "silver", "name": "Silver", "colour": "#9ca3af", "sort": 1},
	}
	layout := func(rows []map[string]any, cats any) resp {
		return b.do("POST", ef.base+"/venues/"+ef.venueID+"/screens", map[string]any{"name": "Main Hall", "rows": rows, "categories": cats}, h)
	}
	rows := []map[string]any{{"label": "A", "seats": 4, "category": "gold"}, {"label": "B", "seats": 4, "category": "silver"}}

	r := layout([]map[string]any{{"label": "A", "seats": 4, "category": "classic"}}, cats)
	assert.Equal(t, 400, r.Code, "rows must use the layout's own categories")
	nine := []map[string]any{}
	for i := range 9 {
		nine = append(nine, map[string]any{"id": fmt.Sprintf("c%d", i), "name": fmt.Sprintf("C%d", i), "colour": "#000000", "sort": i})
	}
	assert.Equal(t, 400, layout(rows, nine).Code, "at most 8 categories")
	r = layout(rows, cats)
	require.Equal(t, 201, r.Code, string(r.Raw))
	screenID := r.Body["screen"].(map[string]any)["id"].(string)

	// Ticket types price a category of the layout.
	r = b.do("POST", ef.base+"/events", eventContent("The Lantern Play", "A seated play"), h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	ef.eventID = r.Body["event"].(map[string]any)["id"].(string)
	ef.slug = r.Body["event"].(map[string]any)["slug"].(string)
	r = b.do("POST", ef.base+"/events/"+ef.eventID+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "seated", "starts_at": time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339),
	}, h)
	assert.Equal(t, "layout_required", r.errCode())
	r = b.do("POST", ef.base+"/events/"+ef.eventID+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "seated", "screen_id": screenID, "starts_at": time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339),
	}, h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	ef.sessionID = r.Body["session"].(map[string]any)["id"].(string)

	tt := ef.base + "/sessions/" + ef.sessionID + "/ticket-types"
	assert.Equal(t, "seat_category_required", b.do("POST", tt, map[string]any{"name": "Any", "price_paise": 50000}, h).errCode())
	assert.Equal(t, "seat_category_invalid", b.do("POST", tt, map[string]any{"name": "Bronze", "seat_category": "bronze", "price_paise": 50000}, h).errCode())
	gold := b.addTicketType(ef, ef.sessionID, map[string]any{"name": "Gold", "seat_category": "gold", "price_paise": 150000, "per_order_max": 3})
	b.addTicketType(ef, ef.sessionID, map[string]any{"name": "Silver", "seat_category": "silver", "price_paise": 90000})
	assert.Equal(t, 4, b.counters(gold)[0], "seated quota = seats in the category")
	b.publishEvent(ef)

	// Public seat map carries the layout's categories (names and colours).
	r = b.do("GET", "/api/v1/sessions/"+ef.sessionID+"/seats", nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	raw := string(r.Raw)
	assert.Contains(t, raw, `"gold"`)
	assert.Contains(t, raw, "#d4af37", "colours are stored lower case")
	seats := map[string]string{}
	for _, s := range r.Body["seats"].([]any) {
		m := s.(map[string]any)
		seats[fmt.Sprintf("%s%v", m["row_label"], m["seat_number"])] = m["seat_id"].(string)
	}
	require.Len(t, seats, 8)

	u := b.login(testutil.RandomPhone())
	hold := func(s session, ids ...string) (resp, held) {
		r := b.do("POST", "/api/v1/sessions/"+ef.sessionID+"/holds", map[string]any{"seat_ids": ids}, b.idem(s))
		if r.Code != 201 {
			return r, held{}
		}
		bk := r.Body["booking"].(map[string]any)
		co := r.Body["checkout"].(map[string]any)
		return r, held{bookingID: bk["id"].(string), orderID: co["order_id"].(string), total: bk["total_paise"].(float64)}
	}
	r, _ = hold(u, seats["A1"], seats["A2"], seats["A3"], seats["A4"])
	assert.Equal(t, "per_order_max", r.errCode())
	r, _ = b.holdGA(u, ef.sessionID, map[string]int{gold: 1})
	assert.Equal(t, "seats_required", r.errCode())
	r, hs := hold(u, seats["A1"], seats["B1"])
	require.Equal(t, 201, r.Code, string(r.Raw))
	bk := b.pay(u, hs)
	prices := map[string]float64{}
	for _, s := range bk["seats"].([]any) {
		m := s.(map[string]any)
		assert.Equal(t, "seat", m["kind"])
		prices[m["category"].(string)] = m["price_paise"].(float64)
	}
	assert.Equal(t, map[string]float64{"gold": 150000, "silver": 90000}, prices)
	assert.Equal(t, "event", bk["show"].(map[string]any)["vertical"])
	assert.Equal(t, "The Lantern Play", bk["show"].(map[string]any)["title"])
	ps := b.do("GET", ef.base+"/sessions/"+ef.sessionID, nil, h)
	require.Equal(t, 200, ps.Code, string(ps.Raw))
	for _, x := range ps.Body["ticket_types"].([]any) {
		m := x.(map[string]any)
		if m["id"] == gold {
			assert.EqualValues(t, 1, m["tickets_sold"], "sales per ticket type")
			assert.EqualValues(t, 150000, m["revenue_paise"])
		}
	}

	u2 := b.login(testutil.RandomPhone())
	r, _ = hold(u2, seats["A1"])
	assert.Equal(t, 409, r.Code, "seat already sold")

	// Editing the layout's categories: rename and add are fine; a category
	// that seats use can't be removed.
	put := func(c []map[string]any) resp {
		return b.do("PUT", ef.base+"/screens/"+screenID+"/categories", map[string]any{"categories": c}, h)
	}
	r = put([]map[string]any{
		{"id": "gold", "name": "Gold Circle", "colour": "#d4af37", "sort": 0},
		{"id": "silver", "name": "Silver", "colour": "#9ca3af", "sort": 1},
		{"id": "box", "name": "Box", "colour": "#7c3aed", "sort": 2},
	})
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Contains(t, string(r.Raw), "Gold Circle")
	r = put([]map[string]any{{"id": "gold", "name": "Gold Circle", "colour": "#d4af37", "sort": 0}, {"id": "box", "name": "Box", "colour": "#7c3aed", "sort": 1}})
	assert.Equal(t, 409, r.Code, string(r.Raw))
	assert.Equal(t, "category_in_use", r.errCode())
	r = put([]map[string]any{{"id": "gold", "name": "Gold Circle", "colour": "#d4af37", "sort": 0}, {"id": "silver", "name": "Silver", "colour": "#9ca3af", "sort": 1}})
	require.Equal(t, 200, r.Code, "an unused category can be removed: %s", r.Raw)
	r = b.do("GET", "/api/v1/sessions/"+ef.sessionID+"/seats", nil, nil)
	assert.Contains(t, string(r.Raw), "Gold Circle", "renames show on the seat map")

	// The DB enforces seat categories too (composite FK to layout_categories).
	_, err := b.pool.Exec(context.Background(), "UPDATE seats SET category = 'box' WHERE screen_id = $1", screenID)
	assert.Error(t, err)
}

func TestMovieLayoutsKeepTheClassicCategories(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	r := b.do("GET", "/api/v1/partner/"+f.partnerID+"/screens/"+f.screenID, nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	ids := []string{}
	for _, c := range r.Body["categories"].([]any) {
		ids = append(ids, c.(map[string]any)["id"].(string))
	}
	assert.Equal(t, []string{"classic", "premium", "recliner"}, ids)
	// Show prices are checked against the layout's categories in the service layer.
	r = b.do("POST", "/api/v1/partner/"+f.partnerID+"/shows", map[string]any{
		"screen_id": f.screenID, "movie_id": f.movieID, "starts_at": time.Now().Add(30 * time.Hour).UTC().Format(time.RFC3339),
		"language": "Hindi", "format": "2D", "prices": map[string]int64{"classic": 20000, "premium": 30000, "gold": 50000},
	}, bearer(f.owner.Access))
	assert.Equal(t, "price_invalid", r.errCode(), string(r.Raw))
}

// ---------- gate ----------

func TestEventTicketsAtTheGate(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := b.setupEvent(true)
	u := b.login(testutil.RandomPhone())
	_, h := b.holdGA(u, ef.sessionID, map[string]int{ef.early: 2})
	b.pay(u, h)
	tks := ticketsOf(t, b.booking(u, h.bookingID))
	require.Len(t, tks, 2, "one QR per person")
	for i, tk := range tks {
		assert.Equal(t, "ga_ticket", tk["kind"])
		assert.Equal(t, fmt.Sprintf("Early Bird %d", i+1), tk["seat_label"])
		assert.NotEmpty(t, tk["qr_token"])
	}
	tok := tks[0]["qr_token"].(string)

	r := b.checkin(ef.owner, ef.partnerID, map[string]any{"code": tok})
	assert.Equal(t, "wrong_show_date", r["result"], "the session is 3 days out")
	b.exec(`UPDATE event_sessions SET starts_at = date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata' + interval '23 hours',
	        ends_at = date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata' + interval '23 hours 50 minutes' WHERE id = $1`, ef.sessionID)

	other := b.addVenue(ef.fixture, "Second Stage", 50)
	r = b.checkin(ef.owner, ef.partnerID, map[string]any{"code": tok, "venue_id": other})
	assert.Equal(t, "wrong_venue", r["result"])
	assert.Contains(t, r["message"], "Open Air Grounds")

	r = b.checkin(ef.owner, ef.partnerID, map[string]any{"code": tok, "venue_id": ef.venueID})
	require.Equal(t, "valid", r["result"], "%v", r)
	r = b.checkin(ef.owner, ef.partnerID, map[string]any{"code": tok, "venue_id": ef.venueID})
	assert.Equal(t, "already_used", r["result"])

	st := b.do("GET", ef.base+"/checkin/stats?venue_id="+ef.venueID, nil, bearer(ef.owner.Access))
	require.Equal(t, 200, st.Code, string(st.Raw))
	rows := st.Body["sessions"].([]any)
	require.Len(t, rows, 1)
	row := rows[0].(map[string]any)
	assert.Equal(t, "event", row["vertical"])
	assert.EqualValues(t, 1, row["admitted"])
	assert.EqualValues(t, 2, row["total"])

	// Attendee CSV: phone masked except the last 4.
	var phone string
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT phone FROM users WHERE id = $1", u.UserID).Scan(&phone))
	csv := b.do("GET", ef.base+"/sessions/"+ef.sessionID+"/attendees.csv", nil, bearer(ef.owner.Access))
	require.Equal(t, 200, csv.Code, string(csv.Raw))
	body := string(csv.Raw)
	assert.True(t, strings.HasPrefix(body, "booking_code,ticket,ticket_type,name,phone,status,checked_in_at"))
	assert.NotContains(t, body, phone)
	assert.Contains(t, body, phone[len(phone)-4:])
	assert.Contains(t, body, h.code)
	assert.Equal(t, 3, strings.Count(strings.TrimSpace(body), "\n")+1, "header + one row per ticket")

	// Mixed My Bookings, newest first.
	f := b.setupShow()
	_, hm := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, hm)
	list := b.do("GET", "/api/v1/bookings", nil, bearer(u.Access))
	require.Equal(t, 200, list.Code)
	bks := list.Body["bookings"].([]any)
	require.Len(t, bks, 2)
	assert.Equal(t, "movie", bks[0].(map[string]any)["vertical"])
	assert.Equal(t, "event", bks[1].(map[string]any)["vertical"])
}

func TestSeatedSessionLiveStream(t *testing.T) {
	b := newBookingEnv(t, nil)
	ef := evFixture{fixture: b.newPartner("Stream Hall")}
	ef.base = "/api/v1/partner/" + ef.partnerID
	b.approveKYC(ef.fixture)
	ef.venueID = b.addVenue(ef.fixture, "Little Theatre", 50)
	h := bearer(ef.owner.Access)
	// No categories given: the layout gets the default classic/premium/recliner.
	r := b.do("POST", ef.base+"/venues/"+ef.venueID+"/screens", map[string]any{
		"name": "Studio", "rows": []map[string]any{{"label": "A", "seats": 3, "category": "classic"}},
	}, h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	screenID := r.Body["screen"].(map[string]any)["id"].(string)
	r = b.do("POST", ef.base+"/events", eventContent("Studio Hour", "A small seated show"), h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	ef.eventID = r.Body["event"].(map[string]any)["id"].(string)
	r = b.do("POST", ef.base+"/events/"+ef.eventID+"/sessions", map[string]any{
		"venue_id": ef.venueID, "seating_mode": "seated", "screen_id": screenID, "starts_at": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339),
	}, h)
	require.Equal(t, 201, r.Code, string(r.Raw))
	ef.sessionID = r.Body["session"].(map[string]any)["id"].(string)
	b.addTicketType(ef, ef.sessionID, map[string]any{"name": "Classic", "seat_category": "classic", "price_paise": 50000})
	b.publishEvent(ef)

	srv := httptest.NewServer(b.engine)
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest("GET", srv.URL+"/api/v1/sessions/"+ef.sessionID+"/seats/stream", nil)
	req.Header.Set("X-BFF-Secret", bffSecret)
	req.Header.Set("X-Client-IP", "198.51.100."+fmt.Sprint(time.Now().UnixNano()%250+1))
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	require.Equal(t, 200, res.StatusCode)
	rd := bufio.NewReader(res.Body)
	for {
		line, err := rd.ReadString('\n')
		require.NoError(t, err)
		if strings.HasPrefix(line, ": connected") {
			break
		}
	}

	m := b.do("GET", "/api/v1/sessions/"+ef.sessionID+"/seats", nil, nil)
	require.Equal(t, 200, m.Code)
	seatID := m.Body["seats"].([]any)[0].(map[string]any)["seat_id"].(string)
	u := b.login(testutil.RandomPhone())
	r = b.do("POST", "/api/v1/sessions/"+ef.sessionID+"/holds", map[string]any{"seat_ids": []string{seatID}}, b.idem(u))
	require.Equal(t, 201, r.Code, string(r.Raw))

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
		assert.JSONEq(t, fmt.Sprintf(`{"seat_id":%q,"status":"held"}`, seatID), data, "payload is only seat_id + status")
	case <-time.After(5 * time.Second):
		t.Fatal("no seat event for the seated session")
	}
}
