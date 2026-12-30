package bus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Mock is a development/test supplier: invented operators, deterministic
// trips and seat maps (the same query always gives the same buses), and
// real seat state (blocks, tickets, the wallet) in Redis so the API and the
// worker see the same supplier, as they would a real one.
//
// Faults lets tests (and the contract suite) make it misbehave: fares that
// change between layout and block, confirms that are refused or whose
// outcome is lost, failing status checks.
type Mock struct {
	rdb    *redis.Client
	prefix string
	// Now is the supplier's clock (tests move it to expire blocks).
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
	FareBumpPaise int64  `json:"fare_bump_paise"` // Block quotes every seat this much dearer than Layout showed
	Confirm       string `json:"confirm"`         // "" | "reject" | "unknown_before" (not booked) | "unknown_after" (booked, reply lost)
	StatusError   bool   `json:"status_error"`    // Status calls fail with ErrUnknownOutcome
	BalanceError  bool   `json:"balance_error"`   // Balance calls fail
}

const (
	mockBlockTTL   = 12 * time.Minute
	mockMaxSeats   = 6
	mockCommission = 1000 // bps of the fare kept by the agent (the wallet is debited fare minus this)
)

var ist = time.FixedZone("IST", 5*3600+1800)

// NewMock: prefix namespaces the Redis keys (tests pass a unique one).
func NewMock(rdb *redis.Client, prefix string) *Mock {
	if prefix == "" {
		prefix = "mockbus:"
	}
	return &Mock{rdb: rdb, prefix: prefix, Now: time.Now, DefaultBalance: 200_000_00}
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

func (m *Mock) f() Faults {
	m.mu.Lock()
	f := m.faults
	m.mu.Unlock()
	if f != (Faults{}) || !m.Shared {
		return f
	}
	// Set over HTTP in dev (POST /dev/bus/faults): the API and the worker are
	// separate processes, so these live in Redis.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if raw, err := m.rdb.Get(ctx, m.prefix+"faults").Bytes(); err == nil {
		_ = json.Unmarshal(raw, &f)
	}
	return f
}

func (m *Mock) Name() string { return "mock" }

func (m *Mock) Capabilities() Capabilities {
	return Capabilities{BlockTTL: mockBlockTTL, MaxSeats: mockMaxSeats}
}

// ---------- invented inventory ----------

type mockCity struct {
	City
	lat, lon float64
}

var mockCities = []mockCity{
	{City{"bengaluru", "Bengaluru", "Karnataka", true}, 12.97, 77.59},
	{City{"chennai", "Chennai", "Tamil Nadu", true}, 13.08, 80.27},
	{City{"hyderabad", "Hyderabad", "Telangana", true}, 17.39, 78.49},
	{City{"mumbai", "Mumbai", "Maharashtra", true}, 19.08, 72.88},
	{City{"pune", "Pune", "Maharashtra", true}, 18.52, 73.86},
	{City{"goa", "Goa (Panaji)", "Goa", true}, 15.49, 73.83},
	{City{"mysuru", "Mysuru", "Karnataka", false}, 12.30, 76.64},
	{City{"coimbatore", "Coimbatore", "Tamil Nadu", false}, 11.02, 76.96},
	{City{"kochi", "Kochi", "Kerala", false}, 9.93, 76.27},
	{City{"mangaluru", "Mangaluru", "Karnataka", false}, 12.91, 74.86},
	{City{"vijayawada", "Vijayawada", "Andhra Pradesh", false}, 16.51, 80.65},
	{City{"delhi", "Delhi", "Delhi", true}, 28.61, 77.21},
	{City{"jaipur", "Jaipur", "Rajasthan", false}, 26.91, 75.79},
	{City{"ahmedabad", "Ahmedabad", "Gujarat", false}, 23.02, 72.57},
}

func cityByID(id string) (mockCity, bool) {
	for _, c := range mockCities {
		if c.ID == id {
			return c, true
		}
	}
	return mockCity{}, false
}

// Invented operators. Entity types are mixed on purpose (bus GST).
var mockOperators = []struct{ name, entity string }{
	{"Saffron Line Travels", EntityCompany},
	{"Neelgiri Express", EntityNonCompany},
	{"Konkan Breeze Coaches", EntityCompany},
	{"Deccan Starliner", EntityUnknown},
	{"Ganga Night Riders", EntityNonCompany},
	{"Malabar Moonlight Tours", EntityCompany},
}

var mockBusTypes = []struct {
	name        string
	ac, sleeper bool
	perKm       float64 // ₹ per road km, seater/upper berth
}{
	{"AC Sleeper (2+1)", true, true, 2.3},
	{"Non-AC Seater (2+2)", false, false, 1.2},
	{"AC Seater Push-back (2+2)", true, false, 1.7},
	{"Multi-axle AC Semi-sleeper (2+2)", true, false, 2.0},
	{"Non-AC Sleeper (2+1)", false, true, 1.6},
}

var mockPolicies = [][]PolicyTier{
	{{48, 1000}, {24, 2500}, {12, 5000}, {4, 7500}},
	{{24, 1500}, {12, 3000}, {6, 5000}},
	{{72, 500}, {24, 2000}, {8, 5000}, {2, 9000}},
}

func hash(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

func roadKm(a, b mockCity) float64 {
	const r = 6371.0
	la1, la2 := a.lat*math.Pi/180, b.lat*math.Pi/180
	dLat, dLon := la2-la1, (b.lon-a.lon)*math.Pi/180
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(h)) * 1.3
}

const tripPrefix = "MK~"

func tripID(from, to string, day time.Time, i int) string {
	return fmt.Sprintf("%s%s~%s~%s~%d", tripPrefix, from, to, day.Format("20060102"), i)
}

// trips generates the day's buses for a route (no seat state).
func (m *Mock) trips(from, to mockCity, day time.Time) []Trip {
	km := roadKm(from, to)
	if from.ID == to.ID || km > 1500 {
		return nil
	}
	key := day.Format("20060102")
	seed := hash(from.ID, to.ID, key)
	n := 4 + int(seed%5)
	var out []Trip
	for i := range n {
		s := hash(from.ID, to.ID, key, strconv.Itoa(i))
		op := mockOperators[s%uint64(len(mockOperators))]
		bt := mockBusTypes[(s/7)%uint64(len(mockBusTypes))]
		// Departures spread from 06:00 to ~23:00 IST, with jitter.
		startMin := 360 + i*(1020/n) + int((s/11)%40)
		dep := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, ist).Add(time.Duration(startMin) * time.Minute)
		hours := km / 48
		arr := dep.Add(time.Duration(hours*60)*time.Minute + time.Duration((s/13)%30)*time.Minute)
		base := int64(math.Max(300, km*bt.perKm)) / 10 * 10 * 100 // whole ₹10
		t := Trip{
			ID: tripID(from.ID, to.ID, day, i), Operator: op.name, OperatorEntity: op.entity, BusType: bt.name,
			AC: bt.ac, Sleeper: bt.sleeper, Origin: from.Name, Destination: to.Name,
			DepartsAt: dep, ArrivesAt: arr, FarePaiseFrom: base, Rating: 3.5 + float64((s/17)%15)/10,
			Policy: mockPolicies[(s/19)%uint64(len(mockPolicies))],
		}
		t.Amenities = []string{"Charging point", "Water bottle"}
		if bt.ac {
			t.Amenities = append(t.Amenities, "Reading light")
		}
		if bt.sleeper {
			t.Amenities = append(t.Amenities, "Blanket")
		}
		for j, name := range []string{"Central Bus Stand", "Railway Station East Gate", "Ring Road Junction"} {
			t.Boarding = append(t.Boarding, Point{ID: fmt.Sprintf("b%d", j+1), Name: from.Name + " " + name,
				Address: fmt.Sprintf("Bay %d, %s, %s", j+3, name, from.Name), Landmark: "Near the main gate",
				Time: dep.Add(time.Duration(j*20) * time.Minute)})
		}
		for j, name := range []string{"Bypass Flyover", "City Bus Terminal"} {
			t.Dropping = append(t.Dropping, Point{ID: fmt.Sprintf("d%d", j+1), Name: to.Name + " " + name,
				Address: fmt.Sprintf("%s, %s", name, to.Name), Time: arr.Add(time.Duration(j*20-20) * time.Minute)})
		}
		out = append(out, t)
	}
	return out
}

func (m *Mock) parseTrip(id string) (Trip, error) {
	parts := strings.Split(strings.TrimPrefix(id, tripPrefix), "~")
	if !strings.HasPrefix(id, tripPrefix) || len(parts) != 4 {
		return Trip{}, ErrNotFound
	}
	from, ok1 := cityByID(parts[0])
	to, ok2 := cityByID(parts[1])
	day, err := time.ParseInLocation("20060102", parts[2], ist)
	i, err2 := strconv.Atoi(parts[3])
	if !ok1 || !ok2 || err != nil || err2 != nil {
		return Trip{}, ErrNotFound
	}
	ts := m.trips(from, to, day)
	if i < 0 || i >= len(ts) {
		return Trip{}, ErrNotFound
	}
	return ts[i], nil
}

// seats is the bus's seat map with fares and the supplier's own sales
// (deterministic); live blocks and tickets come from Redis.
func seatsFor(t Trip) (decks, rows, cols int, seats []Seat) {
	ladies := func(id string) bool { return hash(t.ID, id, "ladies")%100 < 6 }
	if t.Sleeper {
		// 2+1 sleeper, two decks, 6 rows: col 0 single, col 1 aisle, cols 2-3 double.
		for d, deck := range []string{"lower", "upper"} {
			n := 0
			for r := range 6 {
				for _, c := range []int{0, 2, 3} {
					n++
					label := strings.ToUpper(deck[:1]) + strconv.Itoa(n)
					fare := t.FarePaiseFrom
					if d == 0 {
						fare = fare * 11 / 10 / 1000 * 1000
					}
					seats = append(seats, Seat{ID: label, Label: label, Deck: deck, Row: r, Col: c, Kind: "sleeper", FarePaise: fare, LadiesOnly: ladies(label)})
				}
			}
		}
		return 2, 6, 4, seats
	}
	// 2+2 seater, 10 rows: cols 0-1, aisle 2, cols 3-4.
	n := 0
	for r := range 10 {
		for _, c := range []int{0, 1, 3, 4} {
			n++
			label := strconv.Itoa(n)
			fare := t.FarePaiseFrom
			if c == 0 || c == 4 {
				fare += 5000 // window
			}
			seats = append(seats, Seat{ID: label, Label: label, Deck: "lower", Row: r, Col: c, Kind: "seater", FarePaise: fare, LadiesOnly: ladies(label)})
		}
	}
	return 1, 10, 5, seats
}

func soldBySupplier(tripID, seatID string) bool { return hash(tripID, seatID, "sold")%100 < 30 }

func (m *Mock) seatKey(tripID, seatID string) string {
	return m.prefix + "seat:" + tripID + ":" + seatID
}
func (m *Mock) blockKey(key string) string { return m.prefix + "block:" + key }

// liveSeats marks seats taken by live blocks or tickets.
func (m *Mock) liveSeats(ctx context.Context, t Trip, seats []Seat) error {
	keys := make([]string, len(seats))
	for i, s := range seats {
		keys[i] = m.seatKey(t.ID, s.ID)
	}
	vals, err := m.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return err
	}
	for i := range seats {
		seats[i].Available = vals[i] == nil && !soldBySupplier(t.ID, seats[i].ID)
	}
	return nil
}

// ---------- Provider ----------

func (m *Mock) Cities(ctx context.Context) ([]City, error) {
	out := make([]City, len(mockCities))
	for i, c := range mockCities {
		out[i] = c.City
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *Mock) Search(ctx context.Context, from, to string, date time.Time) ([]Trip, error) {
	f, ok1 := cityByID(from)
	t, ok2 := cityByID(to)
	if !ok1 || !ok2 {
		return nil, ErrNotFound
	}
	day := date.In(ist)
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, ist)
	out := []Trip{}
	now := m.Now()
	for _, trip := range m.trips(f, t, day) {
		if !trip.DepartsAt.After(now) {
			continue
		}
		_, _, _, seats := seatsFor(trip)
		if err := m.liveSeats(ctx, trip, seats); err != nil {
			return nil, err
		}
		for _, s := range seats {
			if s.Available {
				trip.SeatsAvailable++
			}
		}
		out = append(out, trip)
	}
	return out, nil
}

func (m *Mock) Layout(ctx context.Context, id string) (*Layout, error) {
	t, err := m.parseTrip(id)
	if err != nil {
		return nil, err
	}
	decks, rows, cols, seats := seatsFor(t)
	if err := m.liveSeats(ctx, t, seats); err != nil {
		return nil, err
	}
	for _, s := range seats {
		if s.Available {
			t.SeatsAvailable++
		}
	}
	return &Layout{Trip: t, Decks: decks, Rows: rows, Cols: cols, Seats: seats}, nil
}

type mockBlock struct {
	TripID       string        `json:"trip_id"`
	Seats        []BlockedSeat `json:"seats"`
	Fare         int64         `json:"fare"`
	Net          int64         `json:"net"`
	DepartsAt    time.Time     `json:"departs_at"`
	ExpiresAt    time.Time     `json:"expires_at"`
	State        string        `json:"state"` // blocked | booked | failed | cancelled
	Ref          string        `json:"ref,omitempty"`
	PNR          string        `json:"pnr,omitempty"`
	CancelledBy  string        `json:"cancelled_by,omitempty"`
	Charge       int64         `json:"charge,omitempty"`
	Refund       int64         `json:"refund,omitempty"`
	WalletCredit int64         `json:"wallet_credit,omitempty"`
	Policy       []PolicyTier  `json:"policy"`
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func (m *Mock) Block(ctx context.Context, r BlockRequest) (*Block, error) {
	l, err := m.Layout(ctx, r.TripID)
	if err != nil {
		return nil, err
	}
	if !l.Trip.DepartsAt.After(m.Now()) {
		return nil, &RejectedError{Reason: "trip has departed"}
	}
	if len(r.Passengers) == 0 || len(r.Passengers) > mockMaxSeats {
		return nil, &RejectedError{Reason: fmt.Sprintf("1 to %d seats per booking", mockMaxSeats)}
	}
	if _, ok := l.Trip.Point(l.Trip.Boarding, r.BoardingID); !ok {
		return nil, &RejectedError{Reason: "unknown boarding point"}
	}
	if _, ok := l.Trip.Point(l.Trip.Dropping, r.DroppingID); !ok {
		return nil, &RejectedError{Reason: "unknown dropping point"}
	}
	bump := m.f().FareBumpPaise
	b := &Block{Key: "MKB" + randHex(8), ExpiresAt: m.Now().Add(mockBlockTTL)}
	seen := map[string]bool{}
	for _, p := range r.Passengers {
		s, ok := l.Seat(p.SeatID)
		if !ok || seen[p.SeatID] {
			return nil, &RejectedError{Reason: "unknown seat " + p.SeatID}
		}
		seen[p.SeatID] = true
		if !s.Available {
			return nil, ErrSoldOut
		}
		if s.LadiesOnly && p.Gender != "F" {
			return nil, &RejectedError{Reason: "seat " + s.Label + " is reserved for women"}
		}
		b.Seats = append(b.Seats, BlockedSeat{SeatID: s.ID, Label: s.Label, FarePaise: s.FarePaise + bump})
		b.FarePaise += s.FarePaise + bump
	}
	if r.ExpectedFarePaise != b.FarePaise {
		return nil, &FareChangedError{OldPaise: r.ExpectedFarePaise, NewPaise: b.FarePaise}
	}
	b.NetPaise = b.FarePaise - b.FarePaise*mockCommission/10000
	// Take every seat or none.
	var taken []string
	for _, s := range b.Seats {
		ok, err := m.rdb.SetNX(ctx, m.seatKey(r.TripID, s.SeatID), b.Key, mockBlockTTL).Result()
		if err != nil || !ok {
			for _, k := range taken {
				m.rdb.Del(ctx, k)
			}
			if err != nil {
				return nil, err
			}
			return nil, ErrSoldOut
		}
		taken = append(taken, m.seatKey(r.TripID, s.SeatID))
	}
	mb := mockBlock{TripID: r.TripID, Seats: b.Seats, Fare: b.FarePaise, Net: b.NetPaise, DepartsAt: l.Trip.DepartsAt,
		ExpiresAt: b.ExpiresAt, State: "blocked", Policy: l.Trip.Policy}
	if err := m.save(ctx, b.Key, mb); err != nil {
		return nil, err
	}
	return b, nil
}

func (m *Mock) save(ctx context.Context, key string, b mockBlock) error {
	raw, _ := json.Marshal(b)
	return m.rdb.Set(ctx, m.blockKey(key), raw, 30*24*time.Hour).Err()
}

func (m *Mock) load(ctx context.Context, key string) (mockBlock, error) {
	var b mockBlock
	raw, err := m.rdb.Get(ctx, m.blockKey(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, err
	}
	return b, json.Unmarshal(raw, &b)
}

// lock serialises Confirm/Cancel on one block across processes.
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

func (m *Mock) Confirm(ctx context.Context, key string) (*Ticket, error) {
	unlock, err := m.lock(ctx, key)
	if err != nil {
		return nil, err
	}
	defer unlock()
	b, err := m.load(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return nil, &RejectedError{Reason: "unknown block"}
	}
	if err != nil {
		return nil, err
	}
	switch b.State {
	case "booked":
		return &Ticket{Ref: b.Ref, PNR: b.PNR}, nil // idempotent
	case "failed", "cancelled":
		return nil, &RejectedError{Reason: "block is " + b.State}
	}
	f := m.f()
	if m.Now().After(b.ExpiresAt) {
		b.State = "failed"
		_ = m.save(ctx, key, b)
		return nil, &RejectedError{Reason: "block expired"}
	}
	switch f.Confirm {
	case "reject":
		b.State = "failed"
		m.release(ctx, b)
		_ = m.save(ctx, key, b)
		return nil, &RejectedError{Reason: "operator refused the booking"}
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
	b.State, b.Ref, b.PNR = "booked", "MKT"+randHex(5), "PNR"+randHex(3)
	ttl := time.Until(b.DepartsAt) + 48*time.Hour
	for _, s := range b.Seats {
		m.rdb.Set(ctx, m.seatKey(b.TripID, s.SeatID), key, ttl)
	}
	m.rdb.DecrBy(ctx, m.prefix+"wallet", b.Net)
	m.rdb.Incr(ctx, m.prefix+"confirms:"+key)
	m.rdb.Set(ctx, m.prefix+"ref:"+b.Ref, key, 30*24*time.Hour)
	if err := m.save(ctx, key, b); err != nil {
		return nil, err
	}
	if f.Confirm == "unknown_after" {
		return nil, ErrUnknownOutcome // booked, but the reply was lost
	}
	return &Ticket{Ref: b.Ref, PNR: b.PNR}, nil
}

func (m *Mock) release(ctx context.Context, b mockBlock) {
	for _, s := range b.Seats {
		m.rdb.Del(ctx, m.seatKey(b.TripID, s.SeatID))
	}
}

func (m *Mock) Status(ctx context.Context, key string) (*Status, error) {
	if m.f().StatusError {
		return nil, ErrUnknownOutcome
	}
	b, err := m.load(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return &Status{State: StateNotFound}, nil
	}
	if err != nil {
		return nil, err
	}
	switch b.State {
	case "booked":
		return &Status{State: StateConfirmed, Ref: b.Ref, PNR: b.PNR}, nil
	case "cancelled":
		return &Status{State: StateCancelled, Ref: b.Ref, PNR: b.PNR, CancelledBy: b.CancelledBy}, nil
	case "failed":
		return &Status{State: StateFailed}, nil
	}
	if m.Now().After(b.ExpiresAt) {
		return &Status{State: StateFailed}, nil
	}
	return &Status{State: StatePending}, nil
}

func (m *Mock) byRef(ctx context.Context, ref string) (string, mockBlock, error) {
	key, err := m.rdb.Get(ctx, m.prefix+"ref:"+ref).Result()
	if errors.Is(err, redis.Nil) {
		return "", mockBlock{}, ErrNotFound
	}
	if err != nil {
		return "", mockBlock{}, err
	}
	b, err := m.load(ctx, key)
	return key, b, err
}

// PolicyCharge applies a cancellation policy: the charge for cancelling at
// now, or ok=false when it's too late.
func PolicyCharge(tiers []PolicyTier, departs, now time.Time, fare int64) (charge int64, ok bool) {
	left := departs.Sub(now)
	for _, t := range tiers {
		if left >= time.Duration(t.HoursBefore)*time.Hour {
			return (fare*int64(t.ChargeBps) + 5000) / 10000, true
		}
	}
	return 0, false
}

func (m *Mock) CancelQuote(ctx context.Context, ref string) (*CancelQuote, error) {
	_, b, err := m.byRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	if b.State != "booked" {
		return &CancelQuote{Reason: "This ticket is already cancelled"}, nil
	}
	charge, ok := PolicyCharge(b.Policy, b.DepartsAt, m.Now(), b.Fare)
	if !ok {
		return &CancelQuote{Reason: "Too close to departure to cancel"}, nil
	}
	return &CancelQuote{Cancellable: true, ChargePaise: charge, RefundPaise: b.Fare - charge}, nil
}

func (m *Mock) Cancel(ctx context.Context, ref string) (*Cancelled, error) {
	key, b, err := m.byRef(ctx, ref)
	if err != nil {
		return nil, err
	}
	unlock, err := m.lock(ctx, key)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if b, err = m.load(ctx, key); err != nil {
		return nil, err
	}
	if b.State == "cancelled" && b.CancelledBy == "customer" {
		return &Cancelled{ChargePaise: b.Charge, RefundPaise: b.Refund, WalletCreditPaise: b.WalletCredit}, nil // idempotent
	}
	if b.State != "booked" {
		return nil, &RejectedError{Reason: "ticket is not active"}
	}
	charge, ok := PolicyCharge(b.Policy, b.DepartsAt, m.Now(), b.Fare)
	if !ok {
		return nil, &RejectedError{Reason: "too close to departure to cancel"}
	}
	b.State, b.CancelledBy, b.Charge, b.Refund = "cancelled", "customer", charge, b.Fare-charge
	b.WalletCredit = b.Refund - b.Refund*mockCommission/10000
	m.release(ctx, b)
	m.rdb.IncrBy(ctx, m.prefix+"wallet", b.WalletCredit)
	if err := m.save(ctx, key, b); err != nil {
		return nil, err
	}
	return &Cancelled{ChargePaise: b.Charge, RefundPaise: b.Refund, WalletCreditPaise: b.WalletCredit}, nil
}

func (m *Mock) Balance(ctx context.Context) (int64, error) {
	if m.f().BalanceError {
		return 0, ErrUnknownOutcome
	}
	k := m.prefix + "wallet"
	m.rdb.SetNX(ctx, k, m.DefaultBalance, 0)
	return m.rdb.Get(ctx, k).Int64()
}

// ---------- mock-only controls (tests and the dev admin) ----------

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

// OperatorCancel cancels a ticketed block as the operator would (the full
// fare goes back to the wallet).
func (m *Mock) OperatorCancel(ctx context.Context, key string) error {
	b, err := m.load(ctx, key)
	if err != nil {
		return err
	}
	if b.State != "booked" {
		return &RejectedError{Reason: "not ticketed"}
	}
	b.State, b.CancelledBy, b.WalletCredit = "cancelled", "operator", b.Net
	m.release(ctx, b)
	m.rdb.IncrBy(ctx, m.prefix+"wallet", b.Net)
	return m.save(ctx, key, b)
}

// ConfirmCount is how many times a block was actually ticketed (tests assert 1).
func (m *Mock) ConfirmCount(ctx context.Context, key string) int {
	n, _ := m.rdb.Get(ctx, m.prefix+"confirms:"+key).Int()
	return n
}
