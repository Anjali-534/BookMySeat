// Package travel holds the rules shared by the travel verticals (bus and
// flights): the visible convenience fee, the fare's GST
// component and who is liable for it, passenger validation and the sealing
// of passenger ID numbers.
package travel

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
)

// ---------- convenience fee ----------

const (
	FeePerBooking = "per_booking"
	FeePerPax     = "per_pax"
)

// FeeSetting is the admin-configured fee for a vertical.
type FeeSetting struct {
	Mode        string `json:"fee_mode"`
	AmountPaise int64  `json:"amount_paise"`
}

// Fee is the convenience fee on one booking: a separate, visible line (never
// a markup on the fare), with 18% GST on top. Not refunded when the customer
// cancels; refunded in full when the supplier or operator fails us.
type Fee struct {
	Mode   string `json:"fee_mode"`
	Paise  int64  `json:"fee_paise"`
	GST    int64  `json:"fee_gst_paise"`
	GSTBps int    `json:"fee_gst_rate_bps"`
	Note   string `json:"note"`
}

func ComputeFee(s FeeSetting, pax int) Fee {
	f := Fee{Mode: s.Mode, Paise: s.AmountPaise, GSTBps: pricing.FeeGSTBps}
	if s.Mode == FeePerPax {
		f.Paise = s.AmountPaise * int64(pax)
	}
	f.GST = pricing.PctOf(f.Paise, pricing.FeeGSTBps)
	f.Note = FeeNote
	return f
}

// FeeNote is stated on the review screen and the ticket.
const FeeNote = "The convenience fee and its GST are not refunded if you cancel. They are refunded in full if the operator cancels or we can't issue your ticket."

// ---------- fare GST (bus) ----------

// FareGST is the GST inside a GST-inclusive fare and who is liable for it.
// TODO(CA): the rate and the liable party (operator vs the platform as an
// e-commerce operator, depending on the operator's legal entity) must be
// confirmed with a chartered accountant. Nothing is assumed in code:
// BUS_GST_RATE_BPS and BUS_GST_LIABILITY decide, and until the liability
// switch is set the component is stored but not shown on tickets.
type FareGST struct {
	RateBps int    `json:"rate_bps"`
	Paise   int64  `json:"gst_paise"`
	Liable  string `json:"liable"` // operator | platform | undetermined
}

// InclusiveGST is the GST inside an amount that includes it.
func InclusiveGST(amount int64, rateBps int) int64 {
	if amount <= 0 || rateBps <= 0 {
		return 0
	}
	n, d := amount*int64(rateBps), int64(10000+rateBps)
	return (n + d/2) / d
}

// ComputeFareGST: liability maps entity type → liable party (nil = not
// decided: undetermined).
func ComputeFareGST(seatFares []int64, rateBps int, entity string, liability map[string]string) FareGST {
	g := FareGST{RateBps: rateBps, Liable: config.LiableUndetermined}
	for _, f := range seatFares {
		g.Paise += InclusiveGST(f, rateBps)
	}
	if liability != nil {
		if l, ok := liability[entity]; ok {
			g.Liable = l
		} else if l, ok := liability["unknown"]; ok {
			g.Liable = l
		}
	}
	return g
}

// ---------- passengers ----------

var (
	panRe      = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
	nameRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z .'-]{0,58}[A-Za-z.]$`)
	spaceRe    = regexp.MustCompile(`\s+`)
	aadhaarRe  = regexp.MustCompile(`^[2-9][0-9]{11}$`)
	passportRe = regexp.MustCompile(`^[A-Z][0-9]{7}$`)
	dlRe       = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[0-9A-Z]{7,14}$`)
	voterRe    = regexp.MustCompile(`^[A-Z]{3}[0-9]{7}$`)
)

// ID types accepted for travellers.
var IDTypes = []string{"aadhaar", "pan", "passport", "driving_licence", "voter_id"}

// NormaliseName trims and collapses spaces. Names are kept as typed (case
// included): they must match the traveller's ID exactly.
func NormaliseName(s string) string { return strings.TrimSpace(spaceRe.ReplaceAllString(s, " ")) }

// NameError explains why a name can't be used, or "".
func NameError(name string) string {
	if !nameRe.MatchString(name) {
		return "Enter the name exactly as on the traveller's ID: letters, spaces, dots, apostrophes and hyphens, 2 to 60 characters"
	}
	return ""
}

// NormaliseID removes spaces and hyphens and upper-cases.
func NormaliseID(s string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(s)))
}

// IDError checks an ID number against its type, or returns "".
func IDError(idType, number string) string {
	ok := false
	switch idType {
	case "aadhaar":
		ok = aadhaarRe.MatchString(number)
	case "pan":
		ok = panRe.MatchString(number)
	case "passport":
		ok = passportRe.MatchString(number)
	case "driving_licence":
		ok = dlRe.MatchString(number)
	case "voter_id":
		ok = voterRe.MatchString(number)
	default:
		return "Unknown ID type"
	}
	if !ok {
		return fmt.Sprintf("That doesn't look like a valid %s number", strings.ReplaceAll(idType, "_", " "))
	}
	return ""
}

// MaskID shows only the last 4 characters: "••••1234".
func MaskID(last4 *string) *string {
	if last4 == nil || *last4 == "" {
		return nil
	}
	s := "••••" + *last4
	return &s
}

// ---------- ID sealing ----------

// Box seals traveller ID numbers and dates of birth with TRAVEL_PII_KEY (AES-256-GCM). The
// passenger id is the associated data, so a sealed value moved to another
// passenger row doesn't open. (The same construction as the KYC box, with
// its own key and label.)
type Box struct{ aead cipher.AEAD }

const boxVersion = 1

var ErrOpen = errors.New("travel: value can't be decrypted")

func NewBox(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("travel: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func boxAAD(passengerID uuid.UUID, field string) []byte {
	return []byte("bookmyseat-travel:v1:" + passengerID.String() + ":" + field)
}

func (x *Box) Seal(passengerID uuid.UUID, number string) ([]byte, error) {
	return x.seal(passengerID, "id_number", number)
}

func (x *Box) Open(passengerID uuid.UUID, sealed []byte) (string, error) {
	return x.open(passengerID, "id_number", sealed)
}

// SealDOB / OpenDOB: a child's or infant's date of birth (YYYY-MM-DD).
func (x *Box) SealDOB(passengerID uuid.UUID, dob string) ([]byte, error) {
	return x.seal(passengerID, "dob", dob)
}

func (x *Box) OpenDOB(passengerID uuid.UUID, sealed []byte) (string, error) {
	return x.open(passengerID, "dob", sealed)
}

func (x *Box) seal(passengerID uuid.UUID, field, value string) ([]byte, error) {
	nonce := make([]byte, x.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{boxVersion}, nonce...)
	return x.aead.Seal(out, nonce, []byte(value), boxAAD(passengerID, field)), nil
}

func (x *Box) open(passengerID uuid.UUID, field string, sealed []byte) (string, error) {
	ns := x.aead.NonceSize()
	if len(sealed) < 1+ns+x.aead.Overhead() || sealed[0] != boxVersion {
		return "", ErrOpen
	}
	pt, err := x.aead.Open(nil, sealed[1:1+ns], sealed[1+ns:], boxAAD(passengerID, field))
	if err != nil {
		return "", ErrOpen
	}
	return string(pt), nil
}

// ---------- wiring ----------

// BusFromConfig builds the configured bus supplier. Config validation only
// lets "mock" through (dev/test on a local machine); seatseller and tbo are
// Phase 3A.2.
func BusFromConfig(cfg config.Config, rdb *redis.Client) (bus.Provider, error) {
	switch cfg.BusProvider {
	case "", "mock":
		m := bus.NewMock(rdb, "mockbus:")
		m.Shared = cfg.DevFaultInjection
		return m, nil
	}
	return nil, fmt.Errorf("BUS_PROVIDER %q is not built yet (Phase 3A.2)", cfg.BusProvider)
}

// FlightFromConfig builds the configured flight supplier: only "mock" exists.
func FlightFromConfig(cfg config.Config, rdb *redis.Client) (flight.Provider, error) {
	switch cfg.FlightProvider {
	case "", "mock":
		m := flight.NewMock(rdb, "mockair:")
		m.Shared = cfg.DevFaultInjection
		return m, nil
	}
	return nil, fmt.Errorf("FLIGHT_PROVIDER %q is not built yet", cfg.FlightProvider)
}
