package flight_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/flight/flighttest"
)

func TestContractMock(t *testing.T) {
	m := flight.NewMock(testutil.Redis(t), "mockair-test:"+uuid.NewString()+":")
	flighttest.Run(t, flighttest.Env{
		Provider: m, From: "DEL", To: "BOM", Date: time.Now().AddDate(0, 0, 12),
		SetFaults: m.SetFaults, AirlineCancel: m.AirlineCancel, Reschedule: m.Reschedule, TicketCount: m.TicketCount,
	})
}
