package bus_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus/bustest"
)

func TestContractMock(t *testing.T) {
	m := bus.NewMock(testutil.Redis(t), "mockbus-test:"+uuid.NewString()+":")
	bustest.Run(t, bustest.Env{
		Provider: m, From: "bengaluru", To: "goa", Date: time.Now().AddDate(0, 0, 3),
		SetFaults: m.SetFaults, OperatorCancel: m.OperatorCancel, ConfirmCount: m.ConfirmCount,
	})
}

// TestContractSandbox runs the same suite against a supplier sandbox when
// BUS_CONTRACT_PROVIDER names one (Phase 3A.2: seatseller | tbo, with their
// sandbox credentials in the environment).
func TestContractSandbox(t *testing.T) {
	switch p := os.Getenv("BUS_CONTRACT_PROVIDER"); p {
	case "":
		t.Skip("BUS_CONTRACT_PROVIDER not set (sandbox contract runs need supplier credentials)")
	default:
		t.Skipf("provider %q is not built yet (Phase 3A.2)", p)
	}
}
