package travel

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

func TestComputeFee(t *testing.T) {
	f := ComputeFee(FeeSetting{Mode: FeePerBooking, AmountPaise: 4900}, 3)
	assert.Equal(t, int64(4900), f.Paise, "per booking: once, whatever the party size")
	assert.Equal(t, int64(882), f.GST, "18% of ₹49 = ₹8.82")
	f = ComputeFee(FeeSetting{Mode: FeePerPax, AmountPaise: 2500}, 3)
	assert.Equal(t, int64(7500), f.Paise)
	assert.Equal(t, int64(1350), f.GST)
	assert.Equal(t, 1800, f.GSTBps)
	assert.Contains(t, f.Note, "not refunded if you cancel")
	assert.Zero(t, ComputeFee(FeeSetting{Mode: FeePerBooking}, 2).GST)
}

func TestFareGST(t *testing.T) {
	assert.Equal(t, int64(5000), InclusiveGST(105000, 500), "₹1,050 incl. 5% → ₹50 GST")
	assert.Equal(t, int64(0), InclusiveGST(105000, 0))

	g := ComputeFareGST([]int64{105000, 52500}, 500, bus.EntityCompany, nil)
	assert.Equal(t, int64(7500), g.Paise)
	assert.Equal(t, config.LiableUndetermined, g.Liable, "no switch: undetermined, nothing assumed")

	lia, err := config.ParseGSTLiability("company=operator,non_company=platform,unknown=platform")
	require.NoError(t, err)
	assert.Equal(t, "operator", ComputeFareGST([]int64{1000}, 500, bus.EntityCompany, lia).Liable)
	assert.Equal(t, "platform", ComputeFareGST([]int64{1000}, 500, bus.EntityNonCompany, lia).Liable)
	assert.Equal(t, "platform", ComputeFareGST([]int64{1000}, 500, bus.EntityUnknown, lia).Liable)
}

func TestPassengerValidation(t *testing.T) {
	assert.Equal(t, "Asha K. D'Souza-Rao", NormaliseName("  Asha   K. D'Souza-Rao "))
	for _, ok := range []string{"Asha Rao", "R. K. Narayan", "Mary-Jane O'Neil", "Li"} {
		assert.Empty(t, NameError(ok), ok)
	}
	for _, bad := range []string{"", "A", "Asha2", "Asha <b>", strings.Repeat("a", 61), " Asha", "-Asha"} {
		assert.NotEmpty(t, NameError(bad), bad)
	}
	assert.Equal(t, "ABCDE1234F", NormaliseID(" abcde-1234 f"))
	assert.Empty(t, IDError("pan", "ABCPE1234F"))
	assert.NotEmpty(t, IDError("pan", "1234"))
	assert.Empty(t, IDError("aadhaar", "234567890123"))
	assert.NotEmpty(t, IDError("aadhaar", "123456789012"), "Aadhaar never starts with 0 or 1")
	assert.Empty(t, IDError("passport", "K1234567"))
	assert.Empty(t, IDError("voter_id", "ABC1234567"))
	assert.Empty(t, IDError("driving_licence", "MH1220110012345"))
	assert.NotEmpty(t, IDError("ration_card", "X"))
	l4 := "4567"
	assert.Equal(t, "••••4567", *MaskID(&l4))
	assert.Nil(t, MaskID(nil))
}

func TestBoxBindsToPassenger(t *testing.T) {
	box, err := NewBox([]byte(strings.Repeat("k", 32)))
	require.NoError(t, err)
	a, b := uuid.New(), uuid.New()
	sealed, err := box.Seal(a, "K1234567")
	require.NoError(t, err)
	assert.NotContains(t, string(sealed), "K1234567")
	got, err := box.Open(a, sealed)
	require.NoError(t, err)
	assert.Equal(t, "K1234567", got)
	_, err = box.Open(b, sealed)
	assert.Error(t, err, "a sealed ID moved to another passenger doesn't open")
}

func TestPolicyCharge(t *testing.T) {
	tiers := []bus.PolicyTier{{HoursBefore: 48, ChargeBps: 1000}, {HoursBefore: 24, ChargeBps: 2500}, {HoursBefore: 4, ChargeBps: 7500}}
	dep := time.Date(2026, 12, 30, 21, 0, 0, 0, time.UTC)
	c, ok := bus.PolicyCharge(tiers, dep, dep.Add(-72*time.Hour), 100000)
	assert.True(t, ok)
	assert.Equal(t, int64(10000), c)
	c, ok = bus.PolicyCharge(tiers, dep, dep.Add(-30*time.Hour), 100000)
	assert.True(t, ok)
	assert.Equal(t, int64(25000), c)
	_, ok = bus.PolicyCharge(tiers, dep, dep.Add(-3*time.Hour), 100000)
	assert.False(t, ok, "inside the last tier: not cancellable")
}
