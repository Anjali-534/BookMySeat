package server_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/restaurants"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
)

// ---------- restaurant fixtures ----------

var ist = time.FixedZone("IST", 19800)

type rFixture struct {
	fixture
	base    string // /api/v1/partner/:id
	venueID string
	id      string
	slug    string
}

// openAllDay: open 00:00-24:00 every day, so the hourly test rules make a
// slot every hour whatever time the tests run.
func openAllDay() map[string]any {
	h := map[string]any{}
	for _, d := range []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} {
		h[d] = []map[string]int{{"open": 0, "close": 1440}}
	}
	return h
}

func hourlyRules(covers int) []map[string]any {
	rules := make([]map[string]any, 7)
	for wd := range 7 {
		rules[wd] = map[string]any{"weekday": wd, "start_min": 0, "end_min": 1440, "interval_min": 60, "covers_per_slot": covers}
	}
	return rules
}

// restaurantBody: deposit restaurants take ₹500 a person; refunds 100% up to
// 24 h before, 50% up to 2 h before.
func restaurantBody(venueID, name, mode string, hours map[string]any) map[string]any {
	m := map[string]any{
		"venue_id": venueID, "name": name, "description": "Slow-cooked curries and coastal plates.",
		"cuisines": []string{"north-indian", "biryani"}, "photos": []string{"https://example.com/table-1.jpg"},
		"cost_for_two_paise": 120000, "veg_only": false, "amenities": []string{"Outdoor seating"},
		"opening_hours": hours, "reservation_mode": mode,
		"cancellation_policy": map[string]any{"tiers": []map[string]any{
			{"hours_before": 24, "refund_bps": 10000}, {"hours_before": 2, "refund_bps": 5000}}},
	}
	if mode == "deposit" {
		m["deposit_per_cover_paise"] = 50000
	}
	return m
}

func (b *bookingEnv) addRestaurantVenue(f fixture, name string) string {
	b.t.Helper()
	r := b.do("POST", "/api/v1/partner/"+f.partnerID+"/venues", map[string]any{
		"city_id": f.cityID, "name": name, "address": "Sector 18", "venue_type": "restaurant",
	}, bearer(f.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	return r.Body["venue"].(map[string]any)["id"].(string)
}

// newRestaurant creates a draft restaurant (open all day, a slot every hour
// with `covers` covers) for an existing partner.
func (b *bookingEnv) newRestaurant(f fixture, name, mode string, covers int) rFixture {
	b.t.Helper()
	rf := rFixture{fixture: f, base: "/api/v1/partner/" + f.partnerID}
	rf.venueID = b.addRestaurantVenue(f, name+" Building")
	r := b.do("POST", rf.base+"/restaurants", restaurantBody(rf.venueID, name, mode, openAllDay()), bearer(f.owner.Access))
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	rest := r.Body["restaurant"].(map[string]any)
	rf.id, rf.slug = rest["id"].(string), rest["slug"].(string)
	require.Equal(b.t, "draft", rest["status"])
	r = b.do("PUT", rf.base+"/restaurants/"+rf.id+"/slot-rules", map[string]any{"rules": hourlyRules(covers)}, bearer(f.owner.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	return rf
}

func (b *bookingEnv) publishRestaurant(rf rFixture) {
	b.t.Helper()
	r := b.do("POST", rf.base+"/restaurants/"+rf.id+"/submit", nil, bearer(rf.owner.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	r = b.do("POST", "/api/v1/admin/restaurants/"+rf.id+"/review", map[string]any{"action": "approve"}, bearer(rf.admin.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
}

// setupRestaurant: an approved partner with KYC and one published restaurant.
func (b *bookingEnv) setupRestaurant(mode string, covers int) rFixture {
	b.t.Helper()
	f := b.newPartner("Saffron Table Hospitality")
	b.approveKYC(f)
	rf := b.newRestaurant(f, "Saffron Table", mode, covers)
	b.publishRestaurant(rf)
	return rf
}

// slotsAfter returns n bookable slots starting at least d from now, in order.
func (b *bookingEnv) slotsAfter(restaurantID string, d time.Duration, n int) []string {
	b.t.Helper()
	rows, err := b.pool.Query(context.Background(), `SELECT id FROM restaurant_slots
		WHERE restaurant_id = $1 AND starts_at >= $2 AND status = 'scheduled' AND NOT retired AND NOT blocked
		ORDER BY starts_at LIMIT $3`, restaurantID, time.Now().Add(d), n)
	require.NoError(b.t, err)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id uuid.UUID
		require.NoError(b.t, rows.Scan(&id))
		ids = append(ids, id.String())
	}
	require.Len(b.t, ids, n)
	return ids
}

func (b *bookingEnv) slotAfter(restaurantID string, d time.Duration) string {
	return b.slotsAfter(restaurantID, d, 1)[0]
}

// moveSlot puts a slot at another time (as if the clock had moved on).
func (b *bookingEnv) moveSlot(slotID string, at time.Time) {
	b.t.Helper()
	b.exec("UPDATE restaurant_slots SET starts_at = $2, ends_at = $3 WHERE id = $1", slotID, at, at.Add(90*time.Minute))
}

func (b *bookingEnv) slotStart(slotID string) time.Time {
	b.t.Helper()
	var at time.Time
	require.NoError(b.t, b.pool.QueryRow(context.Background(), "SELECT starts_at FROM restaurant_slots WHERE id = $1", slotID).Scan(&at))
	return at
}

// covers returns a slot's total, reserved and booked covers.
func (b *bookingEnv) covers(slotID string) [3]int {
	b.t.Helper()
	var c [3]int
	require.NoError(b.t, b.pool.QueryRow(context.Background(),
		"SELECT covers_total, covers_reserved, covers_booked FROM restaurant_slots WHERE id = $1", slotID).Scan(&c[0], &c[1], &c[2]))
	return c
}

func (b *bookingEnv) reserve(s session, slotID string, party int) (resp, held) {
	b.t.Helper()
	r := b.do("POST", "/api/v1/restaurant-slots/"+slotID+"/reservations", map[string]any{"party_size": party}, b.idem(s))
	if r.Code != 201 {
		return r, held{}
	}
	bk := r.Body["booking"].(map[string]any)
	h := held{bookingID: bk["id"].(string), total: bk["total_paise"].(float64), code: bk["code"].(string)}
	if co, ok := r.Body["checkout"].(map[string]any); ok {
		h.orderID = co["order_id"].(string)
	}
	return r, h
}

type note struct{ kind, channel, userID, body string }

// partnerNotes lists the partner-side notifications queued for a booking.
func (b *bookingEnv) partnerNotes(bookingID string) []note {
	b.t.Helper()
	rows, err := b.pool.Query(context.Background(), `SELECT kind, channel, user_id::text, body FROM notifications
		WHERE booking_id = $1 AND kind LIKE 'partner_reservation_%' ORDER BY id`, bookingID)
	require.NoError(b.t, err)
	defer rows.Close()
	var out []note
	for rows.Next() {
		var n note
		require.NoError(b.t, rows.Scan(&n.kind, &n.channel, &n.userID, &n.body))
		out = append(out, n)
	}
	return out
}

func notesOfKind(ns []note, kind string) []note {
	var out []note
	for _, n := range ns {
		if n.kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func channels(ns []note) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.channel
	}
	return out
}

func (b *bookingEnv) search(q string) map[string]any {
	b.t.Helper()
	r := b.do("GET", "/api/v1/search?city=testcity&q="+strings.ReplaceAll(q, " ", "+"), nil, nil)
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	return r.Body
}

func titles(res map[string]any, group string) []string {
	var out []string
	for _, x := range res[group].([]any) {
		out = append(out, x.(map[string]any)["title"].(string))
	}
	return out
}

func (b *bookingEnv) materialiser() *restaurants.Materialiser {
	return restaurants.NewMaterialiser(b.pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func (b *bookingEnv) slotCount(restaurantID string) int {
	b.t.Helper()
	var n int
	require.NoError(b.t, b.pool.QueryRow(context.Background(), "SELECT count(*) FROM restaurant_slots WHERE restaurant_id = $1", restaurantID).Scan(&n))
	return n
}

// ---------- publishing, review, revisions, search ----------

func TestRestaurantPublishNeedsKYCAndReview(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.newPartner("Saffron Table Hospitality")
	rf := rFixture{fixture: f, base: "/api/v1/partner/" + f.partnerID}
	rf.venueID = b.addRestaurantVenue(f, "Saffron Building")

	// The venue must be a restaurant venue.
	other := b.addVenue(f, "Open Air Grounds", 100)
	r := b.do("POST", rf.base+"/restaurants", restaurantBody(other, "Saffron Table", "free", openAllDay()), bearer(f.owner.Access))
	assert.Equal(t, 400, r.Code)
	assert.Equal(t, "venue_invalid", r.errCode())
	// Photos must be https.
	body := restaurantBody(rf.venueID, "Saffron Table", "free", openAllDay())
	body["photos"] = []string{"http://example.com/a.jpg"}
	r = b.do("POST", rf.base+"/restaurants", body, bearer(f.owner.Access))
	assert.Equal(t, 400, r.Code, string(r.Raw))

	r = b.do("POST", rf.base+"/restaurants", restaurantBody(rf.venueID, "Saffron Table", "free", openAllDay()), bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	rf.id = r.Body["restaurant"].(map[string]any)["id"].(string)
	rf.slug = r.Body["restaurant"].(map[string]any)["slug"].(string)
	r = b.do("POST", rf.base+"/restaurants", restaurantBody(rf.venueID, "Second Table", "free", openAllDay()), bearer(f.owner.Access))
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "venue_taken", r.errCode())

	// No KYC: can't submit.
	r = b.do("POST", rf.base+"/restaurants/"+rf.id+"/submit", nil, bearer(f.owner.Access))
	assert.Equal(t, 403, r.Code, string(r.Raw))
	assert.Equal(t, "kyc_required", r.errCode())
	b.approveKYC(f)
	// No rules: can't submit.
	r = b.do("POST", rf.base+"/restaurants/"+rf.id+"/submit", nil, bearer(f.owner.Access))
	assert.Equal(t, 400, r.Code, string(r.Raw))
	assert.Equal(t, "rules_required", r.errCode())

	r = b.do("PUT", rf.base+"/restaurants/"+rf.id+"/slot-rules", map[string]any{"rules": hourlyRules(10)}, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Positive(t, b.slotCount(rf.id), "rules materialise slots at once")
	r = b.do("POST", rf.base+"/restaurants/"+rf.id+"/submit", nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "pending_review", r.Body["restaurant"].(map[string]any)["status"])

	// Not public, not reservable, not searchable until approved.
	assert.Equal(t, 404, b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil).Code)
	assert.Empty(t, b.search("saffron table")["restaurants"])
	u := b.login(testutil.RandomPhone())
	r, _ = b.reserve(u, b.slotAfter(rf.id, 3*time.Hour), 2)
	assert.Equal(t, 404, r.Code)

	q := b.do("GET", "/api/v1/admin/restaurants/review-queue", nil, bearer(f.admin.Access))
	require.Equal(t, 200, q.Code, string(q.Raw))
	assert.Contains(t, string(q.Raw), rf.id)

	r = b.do("POST", "/api/v1/admin/restaurants/"+rf.id+"/review", map[string]any{"action": "approve"}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "Saffron Table", r.Body["restaurant"].(map[string]any)["name"])
	assert.Equal(t, []string{"Saffron Table"}, titles(b.search("saffron table"), "restaurants"))
	list := b.do("GET", "/api/v1/cities/testcity/restaurants?cuisine=biryani", nil, nil)
	require.Equal(t, 200, list.Code, string(list.Raw))
	assert.Len(t, list.Body["restaurants"], 1)
	list = b.do("GET", "/api/v1/cities/testcity/restaurants?veg=1", nil, nil)
	assert.Empty(t, list.Body["restaurants"], "not veg-only")

	// Suspension takes it down at once.
	r = b.do("POST", "/api/v1/admin/restaurants/"+rf.id+"/suspend", map[string]any{"suspend": true, "reason": "Health inspection"}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, 404, b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil).Code)
	assert.Empty(t, b.search("saffron table")["restaurants"])
	r = b.do("POST", "/api/v1/admin/restaurants/"+rf.id+"/suspend", map[string]any{"suspend": false}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, 200, b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil).Code, "unsuspending publishes it again")
}

func TestRestaurantRevisionsAndSearchUseApprovedContentOnly(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("free", 10)
	edit := func(name, desc string) resp {
		body := restaurantBody(rf.venueID, name, "free", openAllDay())
		body["description"] = desc
		return b.do("PUT", rf.base+"/restaurants/"+rf.id, body, bearer(rf.owner.Access))
	}

	r := edit("Midnight Masala", "UNAPPROVED-TEXT")
	require.Equal(t, 202, r.Code, string(r.Raw))
	assert.Equal(t, "Saffron Table", r.Body["restaurant"].(map[string]any)["name"])
	rev := r.Body["latest_revision"].(map[string]any)
	assert.Equal(t, "pending", rev["status"])
	revID := rev["id"].(string)

	// Settings-only changes apply at once and don't touch the revision.
	pub := b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil)
	assert.NotContains(t, string(pub.Raw), "Midnight")
	assert.NotContains(t, string(pub.Raw), "UNAPPROVED")
	list := b.do("GET", "/api/v1/cities/testcity/restaurants", nil, nil)
	assert.NotContains(t, string(list.Raw), "Midnight")

	// Search is built from the approved row: the pending name isn't searchable.
	assert.Empty(t, b.search("midnight masala")["restaurants"])
	assert.Empty(t, b.search("midnight")["restaurants"])
	assert.Empty(t, b.search("unapproved")["restaurants"])
	assert.Equal(t, []string{"Saffron Table"}, titles(b.search("saffron"), "restaurants"))

	q := b.do("GET", "/api/v1/admin/restaurants/review-queue", nil, bearer(rf.admin.Access))
	assert.Contains(t, string(q.Raw), revID)
	r = b.do("POST", "/api/v1/admin/restaurant-revisions/"+revID+"/review", map[string]any{"action": "approve"}, bearer(rf.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))

	// Re-indexed on approval.
	assert.Equal(t, []string{"Midnight Masala"}, titles(b.search("midnight masala"), "restaurants"))
	assert.Empty(t, b.search("saffron")["restaurants"])
	pub = b.do("GET", "/api/v1/restaurants/"+rf.slug, nil, nil)
	assert.Equal(t, "UNAPPROVED-TEXT", pub.Body["restaurant"].(map[string]any)["description"])

	// Events: the same rule.
	ef := b.setupEvent(true)
	c := eventContent("Gigglefest Unplugged", "Pending description.")
	r = b.do("PUT", ef.base+"/events/"+ef.eventID, c, bearer(ef.owner.Access))
	require.Equal(t, 202, r.Code, string(r.Raw))
	assert.Empty(t, b.search("gigglefest")["events"], "a pending event title is not searchable")
	assert.Equal(t, []string{"Laugh Track Live"}, titles(b.search("laugh track"), "events"))
	evRev := r.Body["latest_revision"].(map[string]any)["id"].(string)
	r = b.do("POST", "/api/v1/admin/revisions/"+evRev+"/review", map[string]any{"action": "approve"}, bearer(ef.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, []string{"Gigglefest Unplugged"}, titles(b.search("gigglefest"), "events"))
}

// Typo (trigram) matches are only tried when full text finds nothing, at
// TrigramThreshold 0.4: cases from the 36-query check in TESTING.md.
func TestSearchTypoMatchesOnlyWhenFullTextFindsNothing(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow() // "The Paper Lantern" in testcity
	for _, name := range []string{"Chaat Gali Corner", "The Last Chai Stall", "Glass Courtyard Cafe", "Zafrani Biryani House", "Paneer Palace Dhaba"} {
		b.publishRestaurant(b.newRestaurant(f, name, "free", 10))
	}
	r := func(q string) []string { return titles(b.search(q), "restaurants") }

	assert.Equal(t, []string{"The Last Chai Stall"}, r("chai"), "a full-text hit: no fuzzy 'chaat'")
	assert.Equal(t, []string{"Chaat Gali Corner"}, r("chaat"), "a full-text hit: no fuzzy 'chai'")
	assert.Equal(t, []string{"Glass Courtyard Cafe"}, r("court"), "prefix hit; 'Corner' (0.33) not added")
	assert.ElementsMatch(t, []string{"Chaat Gali Corner", "The Last Chai Stall"}, r("chat"), "no full-text hit: both near spellings")
	assert.Empty(t, r("hotel"), "'House' is 0.33, below the threshold")
	assert.Equal(t, []string{"Zafrani Biryani House"}, r("biriyani"))
	assert.Equal(t, []string{"Paneer Palace Dhaba"}, r("panir"))
	assert.Equal(t, []string{"The Paper Lantern"}, titles(b.search("papr lanturn"), "movies"), "0.44, just above the threshold")
}

// Coming-soon movies (release date ahead) are searchable without shows and
// flagged coming_soon so the apps label them and show no booking button. A
// released movie with no shows in the city, or an archived one, is not.
func TestSearchComingSoonMovies(t *testing.T) {
	b := newBookingEnv(t, nil)
	b.setupShow() // "The Paper Lantern", released 3 days ago, a show in testcity
	ctx := context.Background()
	add := func(slug, title string, releaseInDays int, status string) {
		_, err := b.pool.Exec(ctx, `INSERT INTO movies (slug, title, duration_min, languages, genres, release_date, status)
			VALUES ($1, $2, 120, '{Hindi}', '{Drama}', current_date + $3::int, $4)`, slug, title, releaseInDays, status)
		require.NoError(t, err)
	}
	add("paper-kites", "The Paper Kites", 20, "active")    // coming soon, no shows
	add("paper-boats", "Paper Boats", -30, "active")       // released, no shows here: not searchable
	add("paper-planes", "Paper Planes", 40, "archived")    // archived: never
	add("monsoon-letters", "Monsoon Letters", 1, "active") // releases tomorrow

	res := b.search("paper")
	assert.Equal(t, []string{"The Paper Lantern", "The Paper Kites"}, titles(res, "movies"), "bookable first, then coming soon")
	ms := res["movies"].([]any)
	assert.Equal(t, false, ms[0].(map[string]any)["coming_soon"])
	kites := ms[1].(map[string]any)
	assert.Equal(t, true, kites["coming_soon"])
	var want string
	require.NoError(t, b.pool.QueryRow(ctx, `SELECT (current_date + 20)::text`).Scan(&want))
	assert.Equal(t, want, kites["release_date"])

	assert.Equal(t, []string{"Monsoon Letters"}, titles(b.search("monsoon"), "movies"))
	assert.Equal(t, []string{"Monsoon Letters"}, titles(b.search("monsun leters"), "movies"), "typo matching applies too")
	assert.Empty(t, b.search("boats")["movies"])
	assert.Empty(t, b.search("planes")["movies"])

	// The movie page has nothing to book: no dates, no shows.
	r := b.do("GET", "/api/v1/movies/paper-kites/shows?city=testcity", nil, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Empty(t, r.Body["dates"])
	assert.Empty(t, r.Body["venues"])

	// Coming-soon films are city-independent: another city finds it too.
	_, err := db.New(b.pool).UpsertCity(ctx, db.UpsertCityParams{Slug: "othercity", Name: "Other City", State: "TS"})
	require.NoError(t, err)
	r = b.do("GET", "/api/v1/search?city=othercity&q=paper", nil, nil)
	require.Equal(t, 200, r.Code)
	assert.Equal(t, []string{"The Paper Kites"}, titles(r.Body, "movies"), "the Paper Lantern shows are in testcity only")
}

func TestSearchRankingTyposAndScope(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow() // "The Paper Lantern", a show 3 h from now in testcity
	for _, name := range []string{"Spice Route Express", "The Spice Route Kitchen", "Spice Route"} {
		rf := b.newRestaurant(f, name, "free", 10)
		b.publishRestaurant(rf)
	}
	b.newRestaurant(f, "Spice Route Draft", "free", 10) // never submitted

	res := b.search("spice route")
	got := titles(res, "restaurants")
	require.NotEmpty(t, got)
	assert.Equal(t, "Spice Route", got[0], "the exact title comes first")
	assert.Equal(t, "Spice Route Express", got[1], "then a title that starts with the query")
	assert.NotContains(t, got, "Spice Route Draft", "drafts are never searchable")
	assert.Len(t, got, 3)
	assert.Equal(t, true, res["restaurants"].([]any)[0].(map[string]any)["exact"])

	// Typos (trigram) and prefixes (full text).
	assert.Contains(t, titles(b.search("spise rout"), "restaurants"), "Spice Route")
	assert.Contains(t, titles(b.search("spic"), "restaurants"), "Spice Route")
	assert.Equal(t, []string{"The Paper Lantern"}, titles(b.search("paper lantern"), "movies"))
	assert.Equal(t, []string{"The Paper Lantern"}, titles(b.search("papr lanturn"), "movies"))

	// Another city sees nothing; bad queries are refused.
	ctx := context.Background()
	_, err := db.New(b.pool).UpsertCity(ctx, db.UpsertCityParams{Slug: "othercity", Name: "Other City", State: "TS"})
	require.NoError(t, err)
	r := b.do("GET", "/api/v1/search?city=othercity&q=spice", nil, nil)
	require.Equal(t, 200, r.Code)
	assert.EqualValues(t, 0, r.Body["total"])
	assert.Equal(t, 400, b.do("GET", "/api/v1/search?city=testcity&q=a", nil, nil).Code)
	assert.Equal(t, 400, b.do("GET", "/api/v1/search?city=testcity&q=%27%3B%3A*%7C", nil, nil).Code, "punctuation only")
	assert.Equal(t, 400, b.do("GET", "/api/v1/search?city=nowhere&q=spice", nil, nil).Code)
}

// ---------- slot rules vs opening hours ----------

func TestSlotRulesMustSitInsideOpeningHours(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.newPartner("Saffron Table Hospitality")
	base := "/api/v1/partner/" + f.partnerID
	venue := b.addRestaurantVenue(f, "Saffron Building")
	lunchDinner := []map[string]int{{"open": 720, "close": 930}, {"open": 1140, "close": 1410}} // 12:00-15:30, 19:00-23:30
	hours := map[string]any{}
	for _, d := range []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} {
		hours[d] = lunchDinner
	}
	hours["tue"] = []map[string]int{} // closed on Tuesdays
	r := b.do("POST", base+"/restaurants", restaurantBody(venue, "Saffron Table", "free", hours), bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	id := r.Body["restaurant"].(map[string]any)["id"].(string)
	rules := func(rs ...map[string]any) map[string]any { return map[string]any{"rules": rs} }
	rule := func(wd, start, end int) map[string]any {
		return map[string]any{"weekday": wd, "start_min": start, "end_min": end, "interval_min": 30, "covers_per_slot": 8}
	}

	r = b.do("PUT", base+"/restaurants/"+id+"/slot-rules", rules(rule(1, 1080, 1410)), bearer(f.owner.Access))
	require.Equal(t, 422, r.Code, string(r.Raw))
	assert.Equal(t, "rule_outside_hours", r.errCode())
	assert.Contains(t, string(r.Raw), "Monday 18:00-23:30 is outside the opening hours for Monday (12:00-15:30, 19:00-23:30)")
	r = b.do("PUT", base+"/restaurants/"+id+"/slot-rules", rules(rule(2, 720, 900)), bearer(f.owner.Access))
	assert.Equal(t, 422, r.Code)
	assert.Contains(t, string(r.Raw), "Tuesday (closed)")
	r = b.do("PUT", base+"/restaurants/"+id+"/slot-rules", rules(rule(1, 840, 1200)), bearer(f.owner.Access))
	assert.Equal(t, 422, r.Code, "a rule can't span the afternoon gap")
	assert.Equal(t, 0, b.slotCount(id), "nothing saved")

	var all []map[string]any
	for wd := range 7 {
		if wd != 2 {
			all = append(all, rule(wd, 720, 900), rule(wd, 1140, 1380))
		}
	}
	r = b.do("PUT", base+"/restaurants/"+id+"/slot-rules", rules(all...), bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))

	// Every slot sits inside the hours; none on a Tuesday.
	var outside, tuesdays int
	require.NoError(t, b.pool.QueryRow(context.Background(), `SELECT
		count(*) FILTER (WHERE NOT ((m >= 720 AND m < 900) OR (m >= 1140 AND m < 1380))),
		count(*) FILTER (WHERE extract(dow FROM starts_at AT TIME ZONE 'Asia/Kolkata') = 2)
		FROM (SELECT starts_at, (extract(hour FROM starts_at AT TIME ZONE 'Asia/Kolkata') * 60 + extract(minute FROM starts_at AT TIME ZONE 'Asia/Kolkata'))::int AS m
		      FROM restaurant_slots WHERE restaurant_id = $1) s`, id).Scan(&outside, &tuesdays))
	assert.Zero(t, outside)
	assert.Zero(t, tuesdays)

	// Changing the hours so a rule falls outside is refused too.
	body := restaurantBody(venue, "Saffron Table", "free", map[string]any{"mon": []map[string]int{{"open": 720, "close": 930}}})
	r = b.do("PUT", base+"/restaurants/"+id, body, bearer(f.owner.Access))
	assert.Equal(t, 422, r.Code, string(r.Raw))
	assert.Equal(t, "rule_outside_hours", r.errCode())

	// An override can close a day or change capacity, but never add a slot:
	// on a Tuesday (closed) a capacity override makes nothing.
	now := time.Now().In(ist)
	off := (int(time.Tuesday) - int(now.Weekday()) + 7) % 7
	if off < 2 {
		off += 7 // 2-8 days out, so the Wednesday after is inside the 14-day horizon
	}
	nextTue := now.AddDate(0, 0, off)
	nextWed := nextTue.AddDate(0, 0, 1)
	before := b.slotCount(id)
	r = b.do("PUT", base+"/restaurants/"+id+"/overrides/"+nextTue.Format(time.DateOnly), map[string]any{"covers_per_slot": 40}, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, before, b.slotCount(id))

	r = b.do("PUT", base+"/restaurants/"+id+"/overrides/"+nextWed.Format(time.DateOnly), map[string]any{"covers_per_slot": 3}, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	var wedCovers []int
	rows, err := b.pool.Query(context.Background(), `SELECT DISTINCT covers_total FROM restaurant_slots
		WHERE restaurant_id = $1 AND (starts_at AT TIME ZONE 'Asia/Kolkata')::date = $2::date`, id, nextWed.Format(time.DateOnly))
	require.NoError(t, err)
	for rows.Next() {
		var c int
		require.NoError(t, rows.Scan(&c))
		wedCovers = append(wedCovers, c)
	}
	rows.Close()
	assert.Equal(t, []int{3}, wedCovers)

	r = b.do("PUT", base+"/restaurants/"+id+"/overrides/"+nextWed.Format(time.DateOnly), map[string]any{"closed": true}, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, before-14, b.slotCount(id), "a closed Wednesday drops its 14 unbooked slots (6 lunch + 8 dinner)")
	r = b.do("PUT", base+"/restaurants/"+id+"/overrides/"+nextWed.Format(time.DateOnly), map[string]any{}, bearer(f.owner.Access))
	assert.Equal(t, 400, r.Code)
	assert.Equal(t, "override_invalid", r.errCode())
	r = b.do("DELETE", base+"/restaurants/"+id+"/overrides/"+nextWed.Format(time.DateOnly), nil, bearer(f.owner.Access))
	require.Less(t, r.Code, 300, string(r.Raw))
	b.drainJobs()
	assert.Equal(t, before, b.slotCount(id), "deleting the override brings the slots back")
}

// ---------- materialisation ----------

func TestMaterialiseIdempotentAndKeepsReservedSlots(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("free", 10)
	ctx := context.Background()
	mat := b.materialiser()
	rid := uuid.MustParse(rf.id)

	n := b.slotCount(rf.id)
	assert.InDelta(t, 14*24, n, 25, "a slot every hour for 14 days")
	res, err := mat.One(ctx, rid)
	require.NoError(t, err)
	assert.Equal(t, restaurants.Result{}, res, "a second run changes nothing")
	require.NoError(t, mat.All(ctx))
	assert.Equal(t, n, b.slotCount(rf.id))

	// Concurrent runs (worker tick + a rule change) are serialised.
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = mat.One(ctx, rid)
		}(i)
	}
	wg.Wait()
	for _, e := range errs {
		require.NoError(t, e)
	}
	assert.Equal(t, n, b.slotCount(rf.id))

	// A reservation on a slot the new rules don't make: the slot is kept
	// (retired) with its reservation, never deleted.
	u := b.login(testutil.RandomPhone())
	slot := b.slotAfter(rf.id, 5*time.Hour)
	r, h := b.reserve(u, slot, 4)
	require.Equal(t, 201, r.Code, string(r.Raw))
	at := b.slotStart(slot)
	offWeekday := int(at.In(ist).Weekday()+1) % 7
	r = b.do("PUT", rf.base+"/restaurants/"+rf.id+"/slot-rules", map[string]any{"rules": []map[string]any{
		{"weekday": offWeekday, "start_min": 600, "end_min": 720, "interval_min": 60, "covers_per_slot": 2},
	}}, bearer(rf.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	var retired bool
	var status string
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT retired, status FROM restaurant_slots WHERE id = $1", slot).Scan(&retired, &status))
	assert.True(t, retired)
	assert.Equal(t, "scheduled", status)
	assert.Equal(t, [3]int{10, 0, 4}, b.covers(slot))
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])
	var unbooked int
	require.NoError(t, b.pool.QueryRow(ctx, `SELECT count(*) FROM restaurant_slots rs WHERE restaurant_id = $1 AND retired
		AND NOT EXISTS (SELECT 1 FROM reservations r WHERE r.slot_id = rs.id)`, rf.id).Scan(&unbooked))
	assert.Zero(t, unbooked, "slots without reservations are deleted, not retired")
	// Retired slots take no new reservations and aren't listed publicly.
	r, _ = b.reserve(b.login(testutil.RandomPhone()), slot, 1)
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "slot_not_bookable", r.errCode())

	// Back to the hourly rules with 2 covers: the reserved slot comes back,
	// its capacity clamped to what's already booked (never below).
	r = b.do("PUT", rf.base+"/restaurants/"+rf.id+"/slot-rules", map[string]any{"rules": hourlyRules(2)}, bearer(rf.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT retired FROM restaurant_slots WHERE id = $1", slot).Scan(&retired))
	assert.False(t, retired)
	assert.Equal(t, [3]int{4, 0, 4}, b.covers(slot))
	res, err = mat.One(ctx, rid)
	require.NoError(t, err)
	assert.Equal(t, restaurants.Result{}, res)
	b.drainJobs() // the queued materialise jobs are no-ops now
}

// ---------- reserving ----------

func TestRestaurantSlotConcurrencyNeverOverbooks(t *testing.T) {
	b := newBookingEnv(t, nil)
	for _, mode := range []string{"free", "deposit"} {
		t.Run(mode, func(t *testing.T) {
			f := b.newPartner("Hospitality " + mode)
			b.approveKYC(f)
			rf := b.newRestaurant(f, "Concurrency "+mode, mode, 7)
			b.publishRestaurant(rf)
			slot := b.slotAfter(rf.id, 3*time.Hour)
			const guests = 20
			users := make([]session, guests)
			for i := range users {
				users[i] = b.login(testutil.RandomPhone())
			}
			codes := make([]int, guests)
			errCodes := make([]string, guests)
			holds := make([]held, guests)
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range users {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					r, h := b.reserve(users[i], slot, 2)
					codes[i], errCodes[i], holds[i] = r.Code, r.errCode(), h
				}(i)
			}
			close(start)
			wg.Wait()
			wins := 0
			for i, c := range codes {
				if c == 201 {
					wins++
					if mode == "deposit" {
						b.pay(users[i], holds[i])
					}
				} else {
					assert.Equal(t, 409, c)
					assert.Equal(t, "slot_full", errCodes[i])
				}
			}
			assert.Equal(t, 3, wins, "7 covers fit three parties of 2: %v", codes)
			assert.Equal(t, [3]int{7, 0, 6}, b.covers(slot))
			// One cover left: a party of 1 fits, a party of 2 doesn't.
			r, _ := b.reserve(b.login(testutil.RandomPhone()), slot, 2)
			assert.Equal(t, "slot_full", r.errCode())
			r, h := b.reserve(b.login(testutil.RandomPhone()), slot, 1)
			require.Equal(t, 201, r.Code, string(r.Raw))
			if mode == "free" {
				assert.Nil(t, r.Body["checkout"], "free reservations need no payment")
				assert.Equal(t, "confirmed", r.Body["booking"].(map[string]any)["status"])
				assert.EqualValues(t, 0, h.total)
			} else {
				assert.EqualValues(t, [3]int{7, 1, 6}, b.covers(slot))
				// An abandoned deposit releases its cover.
				b.expire(h.bookingID)
				assert.EqualValues(t, [3]int{7, 0, 6}, b.covers(slot))
			}
		})
	}
}

func TestFreeReservationLimitAndCancelCutoff(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("free", 10)
	u := b.login(testutil.RandomPhone())
	slots := b.slotsAfter(rf.id, 3*time.Hour, 5)
	var hs []held
	for _, s := range slots[:3] {
		r, h := b.reserve(u, s, 2)
		require.Equal(t, 201, r.Code, string(r.Raw))
		hs = append(hs, h)
	}
	r, _ := b.reserve(u, slots[3], 2)
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "free_reservation_limit", r.errCode())

	// Parallel requests from one user can't get past the limit either.
	u2 := b.login(testutil.RandomPhone())
	var wg sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, _ := b.reserve(u2, slots[i%5], 1)
			codes[i] = r.Code
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, c := range codes {
		if c == 201 {
			wins++
		}
	}
	assert.Equal(t, 3, wins, "codes %v", codes)

	// Cancel until 30 minutes before; the covers come back, nothing to refund.
	r = b.do("POST", "/api/v1/bookings/"+hs[0].bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "cancelled", r.Body["booking"].(map[string]any)["status"])
	b.drainJobs()
	assert.Empty(t, b.booking(u, hs[0].bookingID)["refunds"])
	r, _ = b.reserve(u, slots[3], 2)
	assert.Equal(t, 201, r.Code, "a cancelled reservation frees a place in the limit")

	b.moveSlot(slots[1], time.Now().Add(20*time.Minute))
	bk := b.booking(u, hs[1].bookingID)
	assert.Equal(t, false, bk["cancellation"].(map[string]any)["cancellable"])
	r = b.do("POST", "/api/v1/bookings/"+hs[1].bookingID+"/cancel", nil, b.idem(u))
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "not_cancellable", r.errCode())
	assert.Contains(t, string(r.Raw), "30 minutes")

	// Too close to the slot to book (30-minute lead time), party limits.
	r, _ = b.reserve(b.login(testutil.RandomPhone()), slots[1], 2)
	assert.Equal(t, "slot_too_soon", r.errCode())
	r = b.do("POST", "/api/v1/restaurant-slots/"+slots[4]+"/reservations", map[string]any{"party_size": 21}, b.idem(u2))
	assert.Equal(t, 400, r.Code)
}

func TestNoShowMarkingAndLimit(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("free", 10)
	u := b.login(testutil.RandomPhone())
	slots := b.slotsAfter(rf.id, 3*time.Hour, 4)
	var hs []held
	for _, s := range slots[:3] {
		r, h := b.reserve(u, s, 2)
		require.Equal(t, 201, r.Code, string(r.Raw))
		hs = append(hs, h)
	}
	status := func(id, st string) resp {
		return b.do("POST", rf.base+"/reservations/"+id+"/status", map[string]any{"status": st}, bearer(rf.owner.Access))
	}

	// Not yet 15 minutes past the start: too early.
	b.moveSlot(slots[0], time.Now().Add(-5*time.Minute))
	r := status(hs[0].bookingID, "no_show")
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "too_early", r.errCode())

	for i := range 3 {
		b.moveSlot(slots[i], time.Now().Add(-time.Duration(20+i)*time.Minute))
		r = status(hs[i].bookingID, "no_show")
		require.Equal(t, 200, r.Code, string(r.Raw))
		assert.Equal(t, "no_show", r.Body["reservation"].(map[string]any)["status"])
	}
	assert.Equal(t, 200, status(hs[0].bookingID, "no_show").Code, "idempotent")
	assert.Equal(t, "no_show", b.booking(u, hs[0].bookingID)["reservation"].(map[string]any)["status"])

	// Three no-shows in 90 days: FREE reservations are blocked...
	r, _ = b.reserve(u, slots[3], 2)
	assert.Equal(t, 403, r.Code, string(r.Raw))
	assert.Equal(t, "free_reservations_blocked", r.errCode())
	// ...deposit reservations are not.
	f2 := b.newPartner("Deposit Hospitality")
	b.approveKYC(f2)
	dep := b.newRestaurant(f2, "Deposit Diner", "deposit", 10)
	b.publishRestaurant(dep)
	r, _ = b.reserve(u, b.slotAfter(dep.id, 3*time.Hour), 2)
	assert.Equal(t, 201, r.Code, string(r.Raw))

	// The restaurant can undo a mistaken no-show the same day; then the guest
	// isn't blocked any more.
	r = status(hs[2].bookingID, "booked")
	require.Equal(t, 200, r.Code, string(r.Raw))
	r, _ = b.reserve(u, slots[3], 2)
	assert.Equal(t, 201, r.Code, string(r.Raw))

	// Arrived → seated; seated can't go back to no-show.
	r = status(hs[2].bookingID, "arrived")
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = status(hs[2].bookingID, "seated")
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = status(hs[2].bookingID, "no_show")
	assert.Equal(t, 409, r.Code)
	assert.Equal(t, "status_invalid", r.errCode())
	bk := b.booking(u, hs[2].bookingID)
	assert.Equal(t, "seated", bk["reservation"].(map[string]any)["status"])
	assert.Equal(t, "used", bk["ticket_status"])
}

func TestDepositRefundFollowsPolicyAndAlertsThePartner(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("deposit", 10)
	u := b.login(testutil.RandomPhone())

	reservePaid := func(after time.Duration) (string, held) {
		slot := b.slotAfter(rf.id, after)
		r, h := b.reserve(u, slot, 2)
		require.Equal(t, 201, r.Code, string(r.Raw))
		require.NotEmpty(t, h.orderID, "deposit reservations go to checkout")
		bk := r.Body["booking"].(map[string]any)
		assert.EqualValues(t, 100000, bk["ticket_amount_paise"], "2 × ₹500")
		assert.Equal(t, "Table for 2", bk["seats"].([]any)[0].(map[string]any)["label"])
		b.pay(u, h)
		return slot, h
	}

	// > 24 h before: the whole deposit back (the convenience fee is kept).
	_, h1 := reservePaid(30 * time.Hour)
	ns := b.partnerNotes(h1.bookingID)
	newOnes := notesOfKind(ns, "partner_reservation_new")
	require.Len(t, newOnes, 3, "owner gets push + SMS + email")
	assert.ElementsMatch(t, []string{"push", "sms", "email"}, channels(newOnes))
	assert.Equal(t, rf.owner.UserID, newOnes[0].userID)
	assert.Contains(t, newOnes[0].body, "Guest paid ₹1000 deposit; deduct ₹1000 from the bill; you receive ₹")
	assert.Contains(t, newOnes[0].body, "after commission")

	r := b.do("POST", "/api/v1/bookings/"+h1.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	bk := b.booking(u, h1.bookingID)
	assert.EqualValues(t, 100000, bk["refunds"].([]any)[0].(map[string]any)["amount_paise"])
	ns = b.partnerNotes(h1.bookingID)
	assert.Len(t, notesOfKind(ns, "partner_reservation_cancelled"), 3)
	assert.Len(t, notesOfKind(ns, "partner_reservation_refunded"), 3)

	// Between 2 h and 24 h: half.
	_, h2 := reservePaid(5 * time.Hour)
	r = b.do("POST", "/api/v1/bookings/"+h2.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	assert.EqualValues(t, 50000, b.booking(u, h2.bookingID)["refunds"].([]any)[0].(map[string]any)["amount_paise"])

	// Inside 2 h: still cancellable (frees the table) but nothing back.
	slot3, h3 := reservePaid(5 * time.Hour)
	b.moveSlot(slot3, time.Now().Add(90*time.Minute))
	q := b.booking(u, h3.bookingID)["cancellation"].(map[string]any)
	assert.Equal(t, true, q["cancellable"])
	assert.EqualValues(t, 0, q["refund_paise"])
	r = b.do("POST", "/api/v1/bookings/"+h3.bookingID+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	assert.Empty(t, b.booking(u, h3.bookingID)["refunds"])
	assert.Equal(t, [3]int{10, 0, 0}, b.covers(slot3))
}

func TestDepositLatePaymentAndSlotCancellation(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("deposit", 4)
	slot := b.slotAfter(rf.id, 5*time.Hour)

	// Paid after the hold expired, the table still free: confirmed.
	u1 := b.login(testutil.RandomPhone())
	r, h1 := b.reserve(u1, slot, 2)
	require.Equal(t, 201, r.Code, string(r.Raw))
	b.expire(h1.bookingID)
	assert.Equal(t, [3]int{4, 0, 0}, b.covers(slot))
	b.simulate(u1, h1.bookingID, "payment.captured")
	assert.Equal(t, "confirmed", b.booking(u1, h1.bookingID)["status"])
	assert.Equal(t, [3]int{4, 0, 2}, b.covers(slot))

	// Paid late but the slot filled up meanwhile: refunded in full.
	u2 := b.login(testutil.RandomPhone())
	_, h2 := b.reserve(u2, slot, 2)
	b.expire(h2.bookingID)
	u3 := b.login(testutil.RandomPhone())
	_, h3 := b.reserve(u3, slot, 2)
	b.pay(u3, h3)
	b.simulate(u2, h2.bookingID, "payment.captured")
	b.drainJobs()
	bk2 := b.booking(u2, h2.bookingID)
	assert.NotEqual(t, "confirmed", bk2["status"])
	require.Len(t, bk2["refunds"], 1)
	assert.EqualValues(t, h2.total, bk2["refunds"].([]any)[0].(map[string]any)["amount_paise"])
	assert.Equal(t, [3]int{4, 0, 4}, b.covers(slot))

	// The partner cancels the slot: everyone refunded in full, fee included.
	r = b.do("POST", rf.base+"/restaurant-slots/"+slot+"/cancel", map[string]any{"reason": "Private event"}, b.idem(rf.owner))
	require.Equal(t, 202, r.Code, string(r.Raw))
	b.drainJobs()
	for _, x := range []struct {
		u session
		h held
	}{{u1, h1}, {u3, h3}} {
		bk := b.booking(x.u, x.h.bookingID)
		assert.Equal(t, "cancelled", bk["status"])
		assert.EqualValues(t, x.h.total, bk["refunds"].([]any)[0].(map[string]any)["amount_paise"])
		assert.Len(t, notesOfKind(b.partnerNotes(x.h.bookingID), "partner_reservation_cancelled"), 3)
	}
	r, _ = b.reserve(u2, slot, 1)
	assert.Equal(t, "slot_not_bookable", r.errCode())
}

// ---------- partner side ----------

func TestPartnerTodayViewAlertsAndMyBookings(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	rf := b.newRestaurant(f, "Saffron Table", "free", 10)
	b.publishRestaurant(rf)
	u := b.login(testutil.RandomPhone())
	r := b.do("PATCH", "/api/v1/me", map[string]any{"name": "Asha Verma"}, bearer(u.Access))
	require.Less(t, r.Code, 300, string(r.Raw))

	// A movie booking and a table, together in My Bookings.
	_, mh := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, mh)
	slot := b.slotAfter(rf.id, 4*time.Hour)
	r = b.do("POST", "/api/v1/restaurant-slots/"+slot+"/reservations", map[string]any{"party_size": 3, "special_request": "Window seat"}, b.idem(u))
	require.Equal(t, 201, r.Code, string(r.Raw))
	bk := r.Body["booking"].(map[string]any)
	id := bk["id"].(string)
	assert.Equal(t, "restaurant", bk["vertical"])
	res := bk["reservation"].(map[string]any)
	assert.EqualValues(t, 3, res["party_size"])
	assert.Equal(t, "free", res["mode"])
	assert.Equal(t, "Window seat", res["special_request"])
	assert.NotEmpty(t, ticketsOf(t, bk)[0]["qr_token"], "one QR per reservation")
	assert.Len(t, ticketsOf(t, bk), 1)

	list := b.do("GET", "/api/v1/bookings", nil, bearer(u.Access))
	require.Equal(t, 200, list.Code, string(list.Raw))
	verticals := map[string]string{}
	for _, x := range list.Body["bookings"].([]any) {
		m := x.(map[string]any)
		verticals[m["vertical"].(string)] = m["seats"].(string)
	}
	assert.Equal(t, "Table for 3", verticals["restaurant"])
	assert.Contains(t, verticals, "movie")

	// FREE bookings alert the partner too, and the guest gets a 2 h reminder.
	ns := notesOfKind(b.partnerNotes(id), "partner_reservation_new")
	assert.ElementsMatch(t, []string{"push", "sms", "email"}, channels(ns))
	assert.Contains(t, ns[0].body, "Table for 3")
	assert.Contains(t, ns[0].body, "Request: Window seat")
	var remindAt time.Time
	require.NoError(t, b.pool.QueryRow(context.Background(),
		"SELECT send_after FROM notifications WHERE booking_id = $1 AND kind = 'show_reminder'", id).Scan(&remindAt))
	assert.WithinDuration(t, b.slotStart(slot).Add(-2*time.Hour), remindAt, time.Second)

	// The day view: grouped by slot, a "new" badge, polled every 10 s.
	day := b.slotStart(slot).In(ist).Format(time.DateOnly)
	path := rf.base + "/restaurants/" + rf.id + "/reservations?date=" + day
	v := b.do("GET", path, nil, bearer(f.owner.Access))
	require.Equal(t, 200, v.Code, string(v.Raw))
	assert.EqualValues(t, 10, v.Body["poll_seconds"])
	assert.EqualValues(t, 1, v.Body["new_count"])
	var found map[string]any
	for _, s := range v.Body["slots"].([]any) {
		sm := s.(map[string]any)
		if sm["id"] == slot {
			assert.EqualValues(t, 7, sm["covers_left"])
			found = sm["reservations"].([]any)[0].(map[string]any)
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, true, found["new"])
	assert.Equal(t, "Asha", found["guest_name"], "first name only")
	assert.Len(t, found["phone_last4"], 4)
	assert.NotContains(t, string(v.Raw), "Verma")
	assert.Equal(t, "Free reservation: no deposit collected.", found["money_note"])

	r = b.do("POST", rf.base+"/restaurants/"+rf.id+"/reservations/seen", nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	v = b.do("GET", path, nil, bearer(f.owner.Access))
	assert.EqualValues(t, 0, v.Body["new_count"])

	// A cancellation alerts the partner.
	r = b.do("POST", "/api/v1/bookings/"+id+"/cancel", nil, b.idem(u))
	require.Equal(t, 200, r.Code, string(r.Raw))
	ns = notesOfKind(b.partnerNotes(id), "partner_reservation_cancelled")
	assert.ElementsMatch(t, []string{"push", "sms", "email"}, channels(ns))
	v = b.do("GET", path, nil, bearer(f.owner.Access))
	assert.Contains(t, string(v.Raw), `"booking_status":"cancelled"`)

	// Blocking a slot stops new reservations.
	other := b.slotAfter(rf.id, 6*time.Hour)
	r = b.do("PUT", rf.base+"/restaurant-slots/"+other, map[string]any{"blocked": true}, bearer(f.owner.Access))
	require.Equal(t, 204, r.Code, string(r.Raw))
	r, _ = b.reserve(u, other, 2)
	assert.Equal(t, "slot_not_bookable", r.errCode())
}

func TestReservationAtTheGate(t *testing.T) {
	b := newBookingEnv(t, nil)
	rf := b.setupRestaurant("free", 10)
	u := b.login(testutil.RandomPhone())
	slot := b.slotAfter(rf.id, 3*time.Hour)
	r, h := b.reserve(u, slot, 3)
	require.Equal(t, 201, r.Code, string(r.Raw))
	tok := ticketsOf(t, r.Body["booking"].(map[string]any))[0]["qr_token"].(string)

	// Wrong day.
	b.moveSlot(slot, time.Now().Add(26*time.Hour))
	out := b.checkin(rf.owner, rf.partnerID, map[string]any{"code": tok})
	assert.Equal(t, "wrong_show_date", out["result"])
	b.moveSlot(slot, time.Now().Add(5*time.Minute))

	out = b.checkin(rf.owner, rf.partnerID, map[string]any{"code": tok, "venue_id": rf.venueID})
	assert.Equal(t, "valid", out["result"], out)
	assert.Contains(t, out["message"], "Table for 3")
	resv := out["booking"].(map[string]any)["reservation"].(map[string]any)
	assert.EqualValues(t, 3, resv["party_size"])
	assert.Equal(t, "arrived", b.booking(u, h.bookingID)["reservation"].(map[string]any)["status"])
	out = b.checkin(rf.owner, rf.partnerID, map[string]any{"code": tok})
	assert.Equal(t, "already_used", out["result"])

	r = b.do("POST", rf.base+"/reservations/"+h.bookingID+"/status", map[string]any{"status": "seated"}, bearer(rf.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	bk := b.booking(u, h.bookingID)
	assert.Equal(t, "seated", bk["reservation"].(map[string]any)["status"])
	assert.Equal(t, false, bk["cancellation"].(map[string]any)["cancellable"])

	// A typed code works too.
	r2, h2 := b.reserve(b.login(testutil.RandomPhone()), b.slotAfter(rf.id, 3*time.Hour), 2)
	require.Equal(t, 201, r2.Code, string(r2.Raw))
	b.moveSlot(b.slotOfBooking(h2.bookingID), time.Now().Add(10*time.Minute))
	out = b.checkin(rf.owner, rf.partnerID, map[string]any{"code": h2.code})
	assert.Equal(t, "confirm", out["result"], out)
}

func (b *bookingEnv) slotOfBooking(bookingID string) string {
	b.t.Helper()
	var id uuid.UUID
	require.NoError(b.t, b.pool.QueryRow(context.Background(), "SELECT slot_id FROM reservations WHERE booking_id = $1", bookingID).Scan(&id))
	return id.String()
}

func TestRestaurantIDORAcrossPartners(t *testing.T) {
	b := newBookingEnv(t, nil)
	a := b.setupRestaurant("free", 10)
	u := b.login(testutil.RandomPhone())
	slot := b.slotAfter(a.id, 3*time.Hour)
	_, h := b.reserve(u, slot, 2)

	other := b.newPartner("Rival Kitchens")
	ob := "/api/v1/partner/" + other.partnerID
	tok := bearer(other.owner.Access)
	day := b.slotStart(slot).In(ist).Format(time.DateOnly)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", ob + "/restaurants/" + a.id, nil},
		{"PUT", ob + "/restaurants/" + a.id, restaurantBody(a.venueID, "Hijacked", "free", openAllDay())},
		{"PUT", ob + "/restaurants/" + a.id + "/slot-rules", map[string]any{"rules": hourlyRules(1)}},
		{"PUT", ob + "/restaurants/" + a.id + "/overrides/" + day, map[string]any{"closed": true}},
		{"GET", ob + "/restaurants/" + a.id + "/slots?date=" + day, nil},
		{"GET", ob + "/restaurants/" + a.id + "/reservations?date=" + day, nil},
		{"PUT", ob + "/restaurant-slots/" + slot, map[string]any{"blocked": true}},
		{"POST", ob + "/reservations/" + h.bookingID + "/status", map[string]any{"status": "arrived"}},
	} {
		r := b.do(c.method, c.path, c.body, tok)
		assert.Equal(t, 404, r.Code, "%s %s: %s", c.method, c.path, r.Raw)
	}
	r := b.do("POST", ob+"/restaurant-slots/"+slot+"/cancel", map[string]any{"reason": "nope nope"}, b.idem(other.owner))
	assert.Equal(t, 404, r.Code, string(r.Raw))
	// Using A's id under B's partner path, with A's venue, also fails.
	r = b.do("POST", ob+"/restaurants", restaurantBody(a.venueID, "Hijacked", "free", openAllDay()), tok)
	assert.Equal(t, 400, r.Code)
	assert.Equal(t, "venue_invalid", r.errCode())

	assert.Equal(t, [3]int{10, 0, 2}, b.covers(slot))
	var name string
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT name FROM restaurants WHERE id = $1", a.id).Scan(&name))
	assert.Equal(t, "Saffron Table", name)
}
