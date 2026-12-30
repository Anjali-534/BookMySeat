package flight

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/supplier"
)

// Mock is a development/test supplier: invented airlines, deterministic
// flights and fares (the same query always gives the same flights), and real
// reservations, tickets and wallet in Redis so the API and the worker see the
// same supplier, as they would a real one.
//
// Two of its airlines hold seats and fares while the customer pays; the
// other two sell only at ticketing. Faults make it misbehave.
type Mock struct {
	rdb    *redis.Client
	prefix string
	// Now is the supplier's clock (tests move it to expire holds).
	Now func() time.Time
	// DefaultBalance seeds the wallet the first time it is read.
	DefaultBalance int64
	// Shared: also obey faults set by ShareFaults (DEV_FAULT_INJECTION).
	Shared bool

	mu     sync.Mutex
	faults Faults
}

// Faults: see Mock.
type Faults struct {
	FareBumpPaise   int64  `json:"fare_bump_paise"`   // the first adult's basic fare moved by this much (+/-): Reprice, Hold and instant ticketing see it, a held fare doesn't
	Hold            string `json:"hold"`              // "" | "sold_out" | "reject" | "unknown"
	Ticket          string `json:"ticket"`            // "" | "reject" | "sold_out" | "unknown_before" (not ticketed) | "unknown_after" (ticketed, reply lost)
	StatusError     bool   `json:"status_error"`      // Status calls fail with ErrUnknownOutcome
	BalanceError    bool   `json:"balance_error"`     // Balance calls fail
	CancelCharge    int64  `json:"cancel_charge"`     // charge this much per passenger on cancellation, even above the DGCA cap
	CancelGSTSilent bool   `json:"cancel_gst_silent"` // cancellation answers don't say what happens to the GST
}

const (
	mockHoldTTL    = 25 * time.Minute
	mockCommission = 200 // bps of the basic fare kept by the agent
	offerPrefix    = "FK~"
)

var ist = time.FixedZone("IST", 5*3600+1800)

// NewMock: prefix namespaces the Redis keys (tests pass a unique one).
func NewMock(rdb *redis.Client, prefix string) *Mock {
	if prefix == "" {
		prefix = "mockair:"
	}
	return &Mock{rdb: rdb, prefix: prefix, Now: time.Now, DefaultBalance: 500_000_00}
}

func (m *Mock) SetFaults(f Faults) {
	m.mu.Lock()
	m.faults = f
	m.mu.Unlock()
}

// ShareFaults sets faults for every process using this mock (dev only).
func (m *Mock) ShareFaults(ctx context.Context, f Faults) error {
	raw, _ := json.Marshal(f)
	return m.rdb.Set(ctx, m.prefix+"faults", raw, time.Hour).Err()
}

func (m *Mock) f(ctx context.Context) Faults {
	m.mu.Lock()
	f := m.faults
	m.mu.Unlock()
	if f != (Faults{}) || !m.Shared {
		return f
	}
	if raw, err := m.rdb.Get(ctx, m.prefix+"faults").Bytes(); err == nil {
		_ = json.Unmarshal(raw, &f)
	}
	return f
}

func (m *Mock) Name() string               { return "mockair" }
func (m *Mock) Capabilities() Capabilities { return Capabilities{Holds: true} }

// ---------- invented inventory ----------

var mockCarriers = []struct {
	code, name string
	holds      bool
}{
	{"S0", "Saffron Air", true},
	{"N0", "Neelgiri Wings", false},
	{"K0", "Konkan Skyways", true},
	{"D0", "Dakshin Jet", false},
}

var mockAircraft = []string{"Airbus A320", "Airbus A321", "Boeing 737-800", "ATR 72"}

type mockFamily struct {
	key, name string
	factor    float64
	checkinKg int
	rules     Rules
}

var mockFamilies = []mockFamily{
	{"lite", "Lite", 1, 15, Rules{Refundable: false, Tiers: []ChargeTier{{HoursBefore: 2}}}},
	{"saver", "Saver", 1.15, 15, Rules{Refundable: true, Tiers: []ChargeTier{{96, 300000}, {2, 400000}}}},
	{"flex", "Flex", 1.45, 25, Rules{Refundable: true, Tiers: []ChargeTier{{24, 50000}, {2, 150000}}}},
}

func hash(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

func airKm(a, b Airport) float64 {
	const r = 6371.0
	la1, la2 := a.lat*math.Pi/180, b.lat*math.Pi/180
	dLat, dLon := la2-la1, (b.lon-a.lon)*math.Pi/180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(h))
}

func gstRate(cabin string) int {
	if cabin == Economy {
		return 500
	}
	return 1800
}

func pct(amount int64, bps int) int64 { return (amount*int64(bps) + 5000) / 10000 }

// itinerary is flight i of a day on a route.
type itinerary struct {
	carrier  int
	segments []Segment
	km       float64
	seats    int // the airline's own remaining seats, before our sales
	seed     uint64
}

func (m *Mock) itineraries(from, to Airport, day time.Time) []itinerary {
	km := airKm(from, to)
	if from.Code == to.Code || km < 80 {
		return nil
	}
	key := day.Format("20060102")
	n := 5 + int(hash(from.Code, to.Code, key)%4)
	var out []itinerary
	for i := range n {
		s := hash(from.Code, to.Code, key, strconv.Itoa(i))
		c := i % len(mockCarriers) // every airline flies every route
		it := itinerary{carrier: c, km: km, seed: s, seats: 9 + int((s/3)%30)}
		startMin := 330 + i*(1020/n) + int((s/11)%8)*5 // 05:30 to about 22:30
		dep := day.Add(time.Duration(startMin) * time.Minute)
		leg := func(a, b Airport, at time.Time, j int) Segment {
			mins := int(airKm(a, b)/700*60) + 40
			mins = (mins + 4) / 5 * 5
			return Segment{CarrierCode: mockCarriers[c].code, Carrier: mockCarriers[c].name,
				FlightNo: fmt.Sprintf("%s-%d", mockCarriers[c].code, 200+int((s/29)%700)+j),
				From:     a.Code, FromCity: a.City, FromAirport: a.Name, FromTerminal: terminal(a),
				To: b.Code, ToCity: b.City, ToAirport: b.Name, ToTerminal: terminal(b),
				DepartsAt: at, ArrivesAt: at.Add(time.Duration(mins) * time.Minute), Aircraft: mockAircraft[(s/31)%uint64(len(mockAircraft))]}
		}
		if hub, ok := viaHub(from, to, s); ok && i >= len(mockCarriers) {
			first := leg(from, hub, dep, 0)
			out = append(out, withSegments(it, first, leg(hub, to, first.ArrivesAt.Add(75*time.Minute), 1)))
			continue
		}
		out = append(out, withSegments(it, leg(from, to, dep, 0)))
	}
	return out
}

func withSegments(it itinerary, s ...Segment) itinerary {
	it.segments = s
	return it
}

func viaHub(from, to Airport, s uint64) (Airport, bool) {
	hubs := []string{"HYD", "BOM", "DEL"}
	h, _ := AirportByCode(hubs[s%uint64(len(hubs))])
	return h, h.Code != from.Code && h.Code != to.Code
}

func terminal(a Airport) string {
	if a.Popular {
		return "T" + strconv.Itoa(1+int(hash(a.Code)%2))
	}
	return ""
}

// fares prices the party on an itinerary and fare family.
func (m *Mock) fares(it itinerary, fam mockFamily, r SearchRequest, bump int64) []Fare {
	mult := map[string]float64{Economy: 1, PremiumEconomy: 1.8, Business: 3.6}[r.Cabin]
	base := int64((1500+it.km*2.2+float64(it.seed%900))*mult*fam.factor) * 100
	fuel := int64(300+it.km*0.25) * 100
	var airport int64
	for _, s := range it.segments[:1] { // paid where the journey starts
		airport = int64(250+hash(s.From, "udf")%600) * 100
	}
	rate := gstRate(r.Cabin)
	var out []Fare
	for i, t := range r.Types() {
		f := Fare{PaxType: t, BasePaise: base, FuelPaise: fuel, AirportPaise: airport, OtherPaise: 5000}
		if t == Infant {
			f = Fare{PaxType: t, BasePaise: 150000}
		}
		if i == 0 {
			f.BasePaise += bump
		}
		f.GSTPaise = pct(f.Chargeable(), rate)
		out = append(out, f)
	}
	return out
}

func offerID(r SearchRequest, day time.Time, i int, fam string) string {
	return fmt.Sprintf("%s%s~%s~%s~%s~%d~%d~%d~%d~%s", offerPrefix, r.From, r.To, day.Format("20060102"), r.Cabin, r.Adults, r.Children, r.Infants, i, fam)
}

func (m *Mock) offer(it itinerary, fam mockFamily, r SearchRequest, day time.Time, i int, bump int64) Offer {
	c := mockCarriers[it.carrier]
	o := Offer{ID: offerID(r, day, i, fam.key), CarrierCode: c.code, Carrier: c.name, Cabin: r.Cabin, FareName: fam.name,
		Segments: it.segments, Fares: m.fares(it, fam, r, bump), GSTRateBps: gstRate(r.Cabin), SeatsLeft: it.seats,
		Holdable: c.holds, Rules: fam.rules, Baggage: Baggage{CabinKg: 7, CheckinKg: fam.checkinKg}}
	for _, f := range o.Fares {
		o.TotalPaise += f.Total()
	}
	return o
}

func validParty(r SearchRequest) bool {
	return r.Adults >= 1 && r.Children >= 0 && r.Infants >= 0 && r.Infants <= r.Adults && r.Seated() <= MaxSeated && slices.Contains(Cabins, r.Cabin)
}

type parsedOffer struct {
	req  SearchRequest
	day  time.Time
	i    int
	it   itinerary
	fam  mockFamily
	from Airport
	to   Airport
}

func (m *Mock) parse(id string) (parsedOffer, error) {
	var p parsedOffer
	parts := strings.Split(strings.TrimPrefix(id, offerPrefix), "~")
	if !strings.HasPrefix(id, offerPrefix) || len(parts) != 9 {
		return p, ErrNotFound
	}
	var ok1, ok2 bool
	p.from, ok1 = AirportByCode(parts[0])
	p.to, ok2 = AirportByCode(parts[1])
	day, err := time.ParseInLocation("20060102", parts[2], ist)
	nums := make([]int, 4)
	for i := range nums {
		n, e := strconv.Atoi(parts[4+i])
		if e != nil {
			err = e
		}
		nums[i] = n
	}
	if !ok1 || !ok2 || err != nil {
		return p, ErrNotFound
	}
	p.day, p.i = day, nums[3]
	p.req = SearchRequest{From: p.from.Code, To: p.to.Code, Date: day, Cabin: parts[3], Adults: nums[0], Children: nums[1], Infants: nums[2]}
	if !validParty(p.req) {
		return p, ErrNotFound
	}
	its := m.itineraries(p.from, p.to, day)
	fi := slices.IndexFunc(mockFamilies, func(f mockFamily) bool { return f.key == parts[8] })
	if p.i < 0 || p.i >= len(its) || fi < 0 {
		return p, ErrNotFound
	}
	p.it, p.fam = its[p.i], mockFamilies[fi]
	return p, nil
}

// ---------- seats: a sorted set per flight of "key:seats", scored by expiry ----------

func (m *Mock) seatsKey(p parsedOffer) string {
	return fmt.Sprintf("%sseats:%s-%s-%s-%d", m.prefix, p.from.Code, p.to.Code, p.day.Format("20060102"), p.i)
}

func (m *Mock) sold(ctx context.Context, key string) (int, error) {
	ms, err := m.rdb.ZRangeByScore(ctx, key, &redis.ZRangeBy{Min: strconv.FormatInt(m.Now().Unix(), 10), Max: "+inf"}).Result()
	n := 0
	for _, x := range ms {
		_, c, _ := strings.Cut(x, ":")
		k, _ := strconv.Atoi(c)
		n += k
	}
	return n, err
}

// take reserves seats until exp, or ErrSoldOut.
func (m *Mock) take(ctx context.Context, p parsedOffer, key string, exp time.Time) error {
	k, member := m.seatsKey(p), fmt.Sprintf("%s:%d", key, p.req.Seated())
	if err := m.rdb.ZAdd(ctx, k, redis.Z{Score: float64(exp.Unix()), Member: member}).Err(); err != nil {
		return err
	}
	n, err := m.sold(ctx, k)
	if err == nil && n <= p.it.seats {
		return nil
	}
	m.rdb.ZRem(ctx, k, member)
	if err != nil {
		return err
	}
	return ErrSoldOut
}

func (m *Mock) free(ctx context.Context, b mockBooking) {
	if p, err := m.parse(b.OfferID); err == nil {
		m.rdb.ZRem(ctx, m.seatsKey(p), fmt.Sprintf("%s:%d", b.Key, p.req.Seated()))
	}
}

// ---------- Provider ----------

func (m *Mock) Search(ctx context.Context, r SearchRequest) ([]Offer, error) {
	from, ok1 := AirportByCode(r.From)
	to, ok2 := AirportByCode(r.To)
	if !ok1 || !ok2 || !validParty(r) {
		return nil, ErrNotFound
	}
	r.From, r.To = from.Code, to.Code
	d := r.Date.In(ist)
	day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, ist)
	out := []Offer{}
	for i, it := range m.itineraries(from, to, day) {
		if !it.segments[0].DepartsAt.After(m.Now().Add(2 * time.Hour)) {
			continue
		}
		n, err := m.sold(ctx, m.seatsKey(parsedOffer{from: from, to: to, day: day, i: i}))
		if err != nil {
			return nil, err
		}
		if it.seats -= n; it.seats < r.Seated() {
			continue
		}
		for _, f := range mockFamilies {
			out = append(out, m.offer(it, f, r, day, i, 0))
		}
	}
	return out, nil
}

func (m *Mock) reprice(ctx context.Context, id string) (*Offer, parsedOffer, error) {
	p, err := m.parse(id)
	if err != nil {
		return nil, p, err
	}
	if !p.it.segments[0].DepartsAt.After(m.Now()) {
		return nil, p, ErrNotFound
	}
	n, err := m.sold(ctx, m.seatsKey(p))
	if err != nil {
		return nil, p, err
	}
	left := p.it
	left.seats -= n
	o := m.offer(left, p.fam, p.req, p.day, p.i, m.f(ctx).FareBumpPaise)
	return &o, p, nil
}

func (m *Mock) Reprice(ctx context.Context, id string) (*Offer, error) {
	o, p, err := m.reprice(ctx, id)
	if err != nil {
		return nil, err
	}
	if o.SeatsLeft < p.req.Seated() {
		return nil, ErrSoldOut
	}
	return o, nil
}

type mockBooking struct {
	Key          string    `json:"key"`
	OfferID      string    `json:"offer_id"`
	Fares        []Fare    `json:"fares"`
	Total        int64     `json:"total"`
	Net          int64     `json:"net"`
	Rules        Rules     `json:"rules"`
	Legs         []LegTime `json:"legs"`
	ExpiresAt    time.Time `json:"expires_at"`
	State        string    `json:"state"` // held | ticketed | failed | cancelled
	Ref          string    `json:"ref,omitempty"`
	PNR          string    `json:"pnr"`
	Numbers      []string  `json:"numbers,omitempty"`
	CancelledBy  string    `json:"cancelled_by,omitempty"`
	Charge       int64     `json:"charge,omitempty"`
	GSTBack      *int64    `json:"gst_back,omitempty"`
	WalletCredit int64     `json:"wallet_credit,omitempty"`
	FreeCancel   bool      `json:"free_cancel,omitempty"` // after a schedule change
	NoShow       bool      `json:"no_show,omitempty"`
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func net(fares []Fare) int64 {
	var total, base int64
	for _, f := range fares {
		total += f.Total()
		base += f.BasePaise
	}
	return total - base*mockCommission/10000
}

// checkPassengers is the airline's own validation.
func checkPassengers(ps []Passenger, o *Offer) error {
	if len(ps) != len(o.Fares) {
		return &RejectedError{Reason: "passenger count doesn't match the fare"}
	}
	for i, p := range ps {
		if p.Type != o.Fares[i].PaxType {
			return &RejectedError{Reason: "passenger types don't match the fare"}
		}
		if p.FirstName == "" || p.LastName == "" || p.Title == "" {
			return &RejectedError{Reason: "passenger name missing"}
		}
		if p.Type != Adult && (p.DOB.IsZero() || PaxTypeOn(p.DOB, o.DepartsAt().In(ist)) != p.Type) {
			return &RejectedError{Reason: "date of birth doesn't match the " + p.Type + " fare"}
		}
	}
	return nil
}

func (m *Mock) newBooking(key string, o *Offer) mockBooking {
	b := mockBooking{Key: key, OfferID: o.ID, Fares: o.Fares, Total: o.TotalPaise, Net: net(o.Fares), Rules: o.Rules, PNR: randHex(3), State: "held"}
	b.Legs = Legs(o.Segments)
	return b
}

func (m *Mock) Hold(ctx context.Context, r HoldRequest) (*Held, error) {
	o, p, err := m.reprice(ctx, r.OfferID)
	if err != nil {
		return nil, err
	}
	if !o.Holdable {
		return nil, &RejectedError{Reason: "this airline doesn't hold fares"}
	}
	if err := checkPassengers(r.Passengers, o); err != nil {
		return nil, err
	}
	switch m.f(ctx).Hold {
	case "sold_out":
		return nil, ErrSoldOut
	case "reject":
		return nil, &RejectedError{Reason: "the airline refused the reservation"}
	case "unknown":
		return nil, ErrUnknownOutcome
	}
	if o.TotalPaise != r.ExpectedPaise {
		return nil, &FareChangedError{OldPaise: r.ExpectedPaise, NewPaise: o.TotalPaise}
	}
	b := m.newBooking("MAH"+randHex(8), o)
	b.ExpiresAt = m.Now().Add(mockHoldTTL)
	if err := m.take(ctx, p, b.Key, b.ExpiresAt); err != nil {
		return nil, err
	}
	if err := m.save(ctx, b); err != nil {
		return nil, err
	}
	return &Held{Key: b.Key, PNR: b.PNR, ExpiresAt: b.ExpiresAt, NetPaise: b.Net}, nil
}

func (m *Mock) save(ctx context.Context, b mockBooking) error {
	raw, _ := json.Marshal(b)
	return m.rdb.Set(ctx, m.prefix+"booking:"+b.Key, raw, 90*24*time.Hour).Err()
}

func (m *Mock) load(ctx context.Context, key string) (mockBooking, error) {
	var b mockBooking
	raw, err := m.rdb.Get(ctx, m.prefix+"booking:"+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, err
	}
	return b, json.Unmarshal(raw, &b)
}

// lock serialises Ticket/Cancel on one booking across processes.
func (m *Mock) lock(ctx context.Context, key string) (func(), error) {
	k := m.prefix + "lock:" + key
	ok, err := m.rdb.SetNX(ctx, k, "1", 5*time.Second).Result()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrUnknownOutcome // another call is in flight
	}
	return func() { m.rdb.Del(context.WithoutCancel(ctx), k) }, nil
}

func ticketOf(b mockBooking) *Ticket {
	return &Ticket{Ref: b.Ref, PNR: b.PNR, TicketNumbers: b.Numbers, NetPaise: b.Net}
}

func (m *Mock) Ticket(ctx context.Context, r TicketRequest) (*Ticket, error) {
	unlock, err := m.lock(ctx, r.Key)
	if err != nil {
		return nil, err
	}
	defer unlock()
	b, err := m.load(ctx, r.Key)
	fresh := errors.Is(err, ErrNotFound)
	if err != nil && !fresh {
		return nil, err
	}
	if fresh && !r.Instant {
		return nil, &RejectedError{Reason: "unknown hold"}
	}
	switch b.State {
	case "ticketed":
		return ticketOf(b), nil // idempotent
	case "failed", "cancelled":
		return nil, &RejectedError{Reason: "the reservation is " + b.State}
	}
	var p parsedOffer
	if fresh {
		var o *Offer
		if o, p, err = m.reprice(ctx, r.OfferID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, &RejectedError{Reason: "this flight is no longer sold"}
			}
			return nil, err
		}
		if err := checkPassengers(r.Passengers, o); err != nil {
			return nil, err
		}
		if o.TotalPaise != r.ExpectedPaise {
			return nil, &FareChangedError{OldPaise: r.ExpectedPaise, NewPaise: o.TotalPaise}
		}
		b = m.newBooking(r.Key, o)
	} else {
		if m.Now().After(b.ExpiresAt) {
			b.State = "failed"
			_ = m.save(ctx, b)
			return nil, &RejectedError{Reason: "the hold expired"}
		}
		if p, err = m.parse(b.OfferID); err != nil {
			return nil, err
		}
		if b.Total != r.ExpectedPaise {
			return nil, &FareChangedError{OldPaise: r.ExpectedPaise, NewPaise: b.Total}
		}
	}
	f := m.f(ctx)
	switch f.Ticket {
	case "reject", "sold_out":
		if !fresh {
			b.State = "failed"
			m.free(ctx, b)
			_ = m.save(ctx, b)
		}
		if f.Ticket == "sold_out" {
			return nil, ErrSoldOut
		}
		return nil, &RejectedError{Reason: "the airline refused the ticket"}
	case "unknown_before":
		return nil, ErrUnknownOutcome
	}
	bal, err := m.Balance(ctx)
	if err != nil {
		return nil, ErrUnknownOutcome
	}
	if bal < b.Net {
		return nil, &RejectedError{Reason: "insufficient wallet balance"}
	}
	// Ticketed seats stay taken until after the flight.
	if err := m.take(ctx, p, b.Key, b.Legs[0].DepartsAt.Add(48*time.Hour)); err != nil {
		return nil, err
	}
	b.State, b.Ref = "ticketed", "MAT"+randHex(5)
	for range b.Fares {
		b.Numbers = append(b.Numbers, fmt.Sprintf("000-%010d", hash(randHex(8))%1e10))
	}
	m.rdb.DecrBy(ctx, m.prefix+"wallet", b.Net)
	m.rdb.Incr(ctx, m.prefix+"tickets:"+b.Key)
	m.rdb.Set(ctx, m.prefix+"ref:"+b.Ref, b.Key, 90*24*time.Hour)
	if err := m.save(ctx, b); err != nil {
		return nil, err
	}
	if f.Ticket == "unknown_after" {
		return nil, ErrUnknownOutcome // ticketed, but the reply was lost
	}
	return ticketOf(b), nil
}

func (m *Mock) Status(ctx context.Context, key string) (*Status, error) {
	if m.f(ctx).StatusError {
		return nil, ErrUnknownOutcome
	}
	b, err := m.load(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return &Status{State: supplier.StateNotFound}, nil
	}
	if err != nil {
		return nil, err
	}
	switch b.State {
	case "ticketed":
		return &Status{State: supplier.StateConfirmed, Ref: b.Ref, PNR: b.PNR, TicketNumbers: b.Numbers, Legs: b.Legs, NoShow: b.NoShow, FreeCancel: b.FreeCancel, NetPaise: b.Net}, nil
	case "cancelled":
		return &Status{State: supplier.StateCancelled, Ref: b.Ref, PNR: b.PNR, CancelledBy: b.CancelledBy}, nil
	case "failed":
		return &Status{State: supplier.StateFailed}, nil
	}
	if m.Now().After(b.ExpiresAt) {
		return &Status{State: supplier.StateFailed}, nil
	}
	return &Status{State: supplier.StatePending, PNR: b.PNR}, nil
}

func (m *Mock) byRef(ctx context.Context, ref string) (mockBooking, error) {
	key, err := m.rdb.Get(ctx, m.prefix+"ref:"+ref).Result()
	if errors.Is(err, redis.Nil) {
		return mockBooking{}, ErrNotFound
	}
	if err != nil {
		return mockBooking{}, err
	}
	return m.load(ctx, key)
}

// quote is the airline's charge now, and the GST that goes back with it.
func (m *Mock) quote(ctx context.Context, b mockBooking) (charge int64, gst *int64, ok bool) {
	f := m.f(ctx)
	if b.FreeCancel {
		charge, ok = 0, b.Legs[0].DepartsAt.After(m.Now()) // the airline moved the flight: free to cancel
	} else if charge, ok = b.Rules.Charge(b.Fares, b.Legs[0].DepartsAt, m.Now()); f.CancelCharge > 0 {
		charge = f.CancelCharge * int64(len(b.Fares))
	}
	if !f.CancelGSTSilent {
		g := RefundFor(b.Fares, charge, nil).GSTPaise
		gst = &g
	}
	return charge, gst, ok
}

func (m *Mock) CancelQuote(ctx context.Context, ref string) (*CancelQuote, error) {
	b, err := m.byRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	if b.State != "ticketed" {
		return &CancelQuote{Reason: "This ticket is already cancelled"}, nil
	}
	charge, gst, ok := m.quote(ctx, b)
	if !ok {
		return &CancelQuote{Reason: "Too close to departure to cancel"}, nil
	}
	return &CancelQuote{Cancellable: true, ChargePaise: charge, GSTRefundPaise: gst}, nil
}

func (m *Mock) Cancel(ctx context.Context, ref string) (*Cancelled, error) {
	b, err := m.byRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	unlock, err := m.lock(ctx, b.Key)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if b, err = m.load(ctx, b.Key); err != nil {
		return nil, err
	}
	if b.State == "cancelled" && b.CancelledBy == supplier.ByCustomer {
		return &Cancelled{ChargePaise: b.Charge, GSTRefundPaise: b.GSTBack, WalletCreditPaise: b.WalletCredit}, nil // idempotent
	}
	if b.State != "ticketed" {
		return nil, &RejectedError{Reason: "ticket is not active"}
	}
	charge, gst, ok := m.quote(ctx, b)
	if !ok {
		return nil, &RejectedError{Reason: "too close to departure to cancel"}
	}
	b.State, b.CancelledBy, b.Charge, b.GSTBack = "cancelled", supplier.ByCustomer, charge, gst
	b.WalletCredit = max(0, b.Net-(b.Total-RefundFor(b.Fares, charge, gst).TotalPaise))
	m.free(ctx, b)
	m.rdb.IncrBy(ctx, m.prefix+"wallet", b.WalletCredit)
	if err := m.save(ctx, b); err != nil {
		return nil, err
	}
	return &Cancelled{ChargePaise: b.Charge, GSTRefundPaise: b.GSTBack, WalletCreditPaise: b.WalletCredit}, nil
}

func (m *Mock) Balance(ctx context.Context) (int64, error) {
	if m.f(ctx).BalanceError {
		return 0, ErrUnknownOutcome
	}
	k := m.prefix + "wallet"
	m.rdb.SetNX(ctx, k, m.DefaultBalance, 0)
	return m.rdb.Get(ctx, k).Int64()
}

// ---------- mock-only controls (tests and the dev endpoint) ----------

// SetBalance sets the wallet balance.
func (m *Mock) SetBalance(ctx context.Context, paise int64) error {
	return m.rdb.Set(ctx, m.prefix+"wallet", paise, 0).Err()
}

// TopUp credits the wallet.
func (m *Mock) TopUp(ctx context.Context, paise int64) error {
	_, err := m.Balance(ctx)
	if err == nil {
		err = m.rdb.IncrBy(ctx, m.prefix+"wallet", paise).Err()
	}
	return err
}

func (m *Mock) edit(ctx context.Context, key string, fn func(*mockBooking)) error {
	b, err := m.load(ctx, key)
	if err != nil {
		return err
	}
	if b.State != "ticketed" {
		return &RejectedError{Reason: "not ticketed"}
	}
	fn(&b)
	return m.save(ctx, b)
}

// AirlineCancel cancels a ticketed flight as the airline would.
func (m *Mock) AirlineCancel(ctx context.Context, key string) error {
	return m.edit(ctx, key, func(b *mockBooking) {
		b.State, b.CancelledBy, b.WalletCredit = "cancelled", supplier.ByOperator, b.Net
		m.free(ctx, *b)
		m.rdb.IncrBy(ctx, m.prefix+"wallet", b.Net)
	})
}

// Reschedule moves every segment by shift, as the airline would. freeCancel:
// the airline lets passengers cancel free of charge whatever the shift.
func (m *Mock) Reschedule(ctx context.Context, key string, shift time.Duration, freeCancel bool) error {
	return m.edit(ctx, key, func(b *mockBooking) {
		for i := range b.Legs {
			b.Legs[i].DepartsAt = b.Legs[i].DepartsAt.Add(shift)
			b.Legs[i].ArrivesAt = b.Legs[i].ArrivesAt.Add(shift)
		}
		b.FreeCancel = b.FreeCancel || freeCancel || shift.Abs() >= MajorChange
	})
}

// ReportNoShow marks the passengers as not boarded.
func (m *Mock) ReportNoShow(ctx context.Context, key string) error {
	return m.edit(ctx, key, func(b *mockBooking) { b.NoShow = true })
}

// TicketCount is how many times a booking was actually ticketed (tests assert 1).
func (m *Mock) TicketCount(ctx context.Context, key string) int {
	n, _ := m.rdb.Get(ctx, m.prefix+"tickets:"+key).Int()
	return n
}
