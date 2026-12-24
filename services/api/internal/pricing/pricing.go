// Package pricing holds every money calculation: the customer's price
// breakdown and the partner settlement lines (commission, TCS, TDS).
//
// All amounts are int64 paise and all rates are basis points (1 bps = 0.01%).
// Each line is rounded half-up to the paisa once, then totals are sums of
// rounded lines, so a breakdown always adds up exactly.
//
// Tax rates here are the ones in force when this was written (GST 2.0,
// 22 Sep 2025). Confirm them with your CA before going live; they are
// constants on purpose so a change is one reviewed diff.
package pricing

const (
	// Ticket GST depends on the ticket's value excluding GST.
	TicketGSTLowBps         = 500   // 5% when the taxable value is ≤ ₹100
	TicketGSTHighBps        = 1800  // 18% above ₹100
	TicketLowThresholdPaise = 10000 // ₹100, compared against the taxable value

	FeeGSTBps        = 1800 // GST on the platform's convenience fee
	CommissionGSTBps = 1800 // GST on the platform's commission (charged to the partner)
)

// roundDiv returns n/d rounded half-up. n must be ≥ 0 and d > 0.
func roundDiv(n, d int64) int64 { return (n + d/2) / d }

// PctOf returns amount × bps / 10000, rounded half-up to the paisa.
func PctOf(amount int64, bps int) int64 {
	if amount <= 0 || bps <= 0 {
		return 0
	}
	return roundDiv(amount*int64(bps), 10000)
}

// SplitInclusive splits a GST-inclusive amount into taxable value and GST.
func SplitInclusive(gross int64, gstBps int) (taxable, gst int64) {
	if gross <= 0 {
		return 0, 0
	}
	taxable = roundDiv(gross*10000, 10000+int64(gstBps))
	return taxable, gross - taxable
}

// TicketGSTBps picks the GST rate for a GST-inclusive seat price: 5% if the
// value before GST at 5% is at most ₹100 (i.e. price ≤ ₹105), otherwise 18%.
func TicketGSTBps(pricePaise int64) int {
	if t, _ := SplitInclusive(pricePaise, TicketGSTLowBps); t <= TicketLowThresholdPaise {
		return TicketGSTLowBps
	}
	return TicketGSTHighBps
}

// PriceSplit is a GST-inclusive seat price split for display and invoices.
type PriceSplit struct {
	Price      int64 `json:"price_paise"`   // what the customer pays, GST-inclusive
	Taxable    int64 `json:"taxable_paise"` // value before GST
	GST        int64 `json:"gst_paise"`
	GSTRateBps int   `json:"gst_rate_bps"` // 500 or 1800
}

// SplitSeatPrice splits a partner-entered (GST-inclusive) seat price.
func SplitSeatPrice(price int64) PriceSplit {
	rate := TicketGSTBps(price)
	t, g := SplitInclusive(price, rate)
	return PriceSplit{Price: price, Taxable: t, GST: g, GSTRateBps: rate}
}

// Quote is the customer-facing breakdown of one booking.
type Quote struct {
	Seats         int   `json:"seats"`
	TicketAmount  int64 `json:"ticket_amount_paise"`  // sum of seat prices, GST-inclusive
	TicketTaxable int64 `json:"ticket_taxable_paise"` // ticket value excluding GST
	TicketGST     int64 `json:"ticket_gst_paise"`
	Fee           int64 `json:"fee_paise"`     // convenience fee before GST
	FeeGST        int64 `json:"fee_gst_paise"` // GST on the fee
	Total         int64 `json:"total_paise"`   // what the customer pays
}

// QuoteBooking prices a set of movie seats. GST is split per seat (each
// seat's rate depends on its own price, see TicketGSTBps) and then summed.
func QuoteBooking(seatPrices []int64, feePerTicketPaise int64) Quote {
	lines := make([]Line, len(seatPrices))
	for i, p := range seatPrices {
		lines[i] = Line{Price: p, GSTBps: TicketGSTBps(p)}
	}
	return QuoteLines(lines, feePerTicketPaise)
}

// Line is one ticket: its GST-inclusive price and the GST rate inside it.
// Event ticket types carry an admin-managed rate (gst_rates); movie seats
// use TicketGSTBps.
type Line struct {
	Price  int64
	GSTBps int
}

// Split returns the line's value before GST and its GST.
func (l Line) Split() (taxable, gst int64) { return SplitInclusive(l.Price, l.GSTBps) }

// QuoteLines prices a set of tickets, each with its own GST rate. GST is
// split per ticket (rounded half-up) and then summed. The convenience fee is
// per ticket, before GST; GST on the fee is added on top.
func QuoteLines(lines []Line, feePerTicketPaise int64) Quote {
	q := Quote{Seats: len(lines)}
	for _, l := range lines {
		t, g := l.Split()
		q.TicketAmount += l.Price
		q.TicketTaxable += t
		q.TicketGST += g
	}
	q.Fee = feePerTicketPaise * int64(len(lines))
	q.FeeGST = PctOf(q.Fee, FeeGSTBps)
	q.Total = q.TicketAmount + q.Fee + q.FeeGST
	return q
}

// TDSBase selects what the 194-O TDS is computed on (config TDS_BASE).
type TDSBase string

const (
	TDSBaseExclGST TDSBase = "excl_gst" // ticket value excluding GST (default)
	TDSBaseInclGST TDSBase = "incl_gst" // ticket value including GST
)

// Valid reports whether b is a known base.
func (b TDSBase) Valid() bool { return b == TDSBaseExclGST || b == TDSBaseInclGST }

// PartnerTerms are the per-partner rates stored on the partners row, plus
// the platform-wide TDS base.
type PartnerTerms struct {
	CommissionBps int
	TCSBps        int     // GST TCS under section 52 (default 0.5%)
	TDSBps        int     // income-tax TDS under section 194-O (default 0.1%)
	TDSBase       TDSBase // empty = TDSBaseExclGST
}

// PartnerLines is what the partner is owed for one booking (or a sum of them).
type PartnerLines struct {
	Gross         int64 `json:"gross_paise"`          // ticket value credited to the partner, GST-inclusive
	Taxable       int64 `json:"taxable_value_paise"`  // ticket value excluding GST
	Commission    int64 `json:"commission_paise"`     // on the taxable value
	CommissionGST int64 `json:"commission_gst_paise"` // 18% of the commission
	TCS           int64 `json:"tcs_paise"`            // TCSBps of the taxable value (GST excluded)
	TDS           int64 `json:"tds_paise"`            // TDSBps of the TDS base (see TDSBase)
	Net           int64 `json:"net_paise"`            // Gross − Commission − CommissionGST − TCS − TDS
}

// Settle computes the partner's lines for a ticket value.
//
//   - TCS is always charged on the partner's taxable ticket value, excluding GST.
//   - TDS is charged on the ticket value excluding GST (TDS_BASE=excl_gst,
//     default) or including GST (TDS_BASE=incl_gst).
//   - The convenience fee is the platform's own revenue and is never part of
//     either base.
func Settle(ticketGross, ticketTaxable int64, t PartnerTerms) PartnerLines {
	l := PartnerLines{Gross: ticketGross, Taxable: ticketTaxable}
	l.Commission = PctOf(ticketTaxable, t.CommissionBps)
	l.CommissionGST = PctOf(l.Commission, CommissionGSTBps)
	l.TCS = PctOf(ticketTaxable, t.TCSBps)
	tdsBase := ticketTaxable
	if t.TDSBase == TDSBaseInclGST {
		tdsBase = ticketGross
	}
	l.TDS = PctOf(tdsBase, t.TDSBps)
	l.Net = max(0, l.Gross-l.Commission-l.CommissionGST-l.TCS-l.TDS)
	return l
}

// Add sums two sets of lines (used to total a show's bookings).
func (l PartnerLines) Add(o PartnerLines) PartnerLines {
	return PartnerLines{
		Gross: l.Gross + o.Gross, Taxable: l.Taxable + o.Taxable,
		Commission: l.Commission + o.Commission, CommissionGST: l.CommissionGST + o.CommissionGST,
		TCS: l.TCS + o.TCS, TDS: l.TDS + o.TDS, Net: l.Net + o.Net,
	}
}
