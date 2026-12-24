package pricing

import "testing"

var defaultTerms = PartnerTerms{CommissionBps: 1000, TCSBps: 50, TDSBps: 10}

func TestPctOfRoundsHalfUp(t *testing.T) {
	cases := []struct {
		amount int64
		bps    int
		want   int64
	}{
		{100000, 50, 500}, // 0.5% of ₹1000 = ₹5
		{12345, 50, 62},   // 61.725 → 62
		{12345, 10, 12},   // 12.345 → 12
		{100, 50, 1},      // 0.5 → 1 (half-up)
		{99, 50, 0},       // 0.495 → 0
		{0, 50, 0},
		{-5, 50, 0},
	}
	for _, c := range cases {
		if got := PctOf(c.amount, c.bps); got != c.want {
			t.Errorf("PctOf(%d, %d) = %d, want %d", c.amount, c.bps, got, c.want)
		}
	}
}

// TCS is 0.5% of the partner's taxable ticket value, i.e. EXCLUDING GST.
func TestTCSIsOnTaxableValueExcludingGST(t *testing.T) {
	// One ₹1,180 ticket at 18% GST: taxable ₹1,000, GST ₹180.
	gross := int64(118000)
	taxable, gst := SplitInclusive(gross, TicketGSTHighBps)
	if taxable != 100000 || gst != 18000 {
		t.Fatalf("split = %d/%d, want 100000/18000", taxable, gst)
	}
	l := Settle(gross, taxable, defaultTerms)
	if l.TCS != 500 { // 0.5% × ₹1,000, not 0.5% × ₹1,180 (= 590)
		t.Fatalf("TCS = %d paise, want 500 (0.5%% of taxable ₹1,000)", l.TCS)
	}
}

func TestTCSCases(t *testing.T) {
	cases := []struct {
		name           string
		gross, taxable int64
		want           int64
	}{
		{"₹200 ticket at 18%", 20000, 16949, 85}, // 84.745 → 85
		{"₹100 ticket at 5%", 10000, 9524, 48},   // 47.62 → 48
		{"4 × ₹250 seats", 100000, 84746, 424},   // 423.73 → 424
		{"zero", 0, 0, 0},
	}
	for _, c := range cases {
		if got := Settle(c.gross, c.taxable, defaultTerms).TCS; got != c.want {
			t.Errorf("%s: TCS = %d, want %d", c.name, got, c.want)
		}
	}
}

// TDS_BASE=excl_gst (default): 0.1% of the ticket value EXCLUDING GST.
func TestTDSExclGSTIsDefault(t *testing.T) {
	gross := int64(118000)
	taxable, _ := SplitInclusive(gross, TicketGSTHighBps)
	for _, terms := range []PartnerTerms{defaultTerms, withBase(TDSBaseExclGST)} {
		if l := Settle(gross, taxable, terms); l.TDS != 100 { // 0.1% × ₹1,000
			t.Fatalf("base %q: TDS = %d paise, want 100 (0.1%% of taxable ₹1,000)", terms.TDSBase, l.TDS)
		}
	}
}

// TDS_BASE=incl_gst: 0.1% of the ticket value INCLUDING GST.
func TestTDSInclGST(t *testing.T) {
	gross := int64(118000)
	taxable, _ := SplitInclusive(gross, TicketGSTHighBps)
	if l := Settle(gross, taxable, withBase(TDSBaseInclGST)); l.TDS != 118 { // 0.1% × ₹1,180
		t.Fatalf("TDS = %d paise, want 118 (0.1%% of gross ₹1,180)", l.TDS)
	}
}

func TestTDSCasesBothBases(t *testing.T) {
	cases := []struct {
		name           string
		gross, taxable int64
		excl, incl     int64
	}{
		{"₹200 ticket", 20000, 16949, 17, 20},   // 16.949 → 17 | 20
		{"₹105 ticket", 10500, 10000, 10, 11},   // 10 | 10.5 → 11
		{"₹1,234.56", 123456, 104624, 105, 123}, // 104.624 → 105 | 123.456 → 123
		{"zero", 0, 0, 0, 0},
	}
	for _, c := range cases {
		if got := Settle(c.gross, c.taxable, withBase(TDSBaseExclGST)).TDS; got != c.excl {
			t.Errorf("%s excl_gst: TDS = %d, want %d", c.name, got, c.excl)
		}
		if got := Settle(c.gross, c.taxable, withBase(TDSBaseInclGST)).TDS; got != c.incl {
			t.Errorf("%s incl_gst: TDS = %d, want %d", c.name, got, c.incl)
		}
	}
}

// Changing the TDS base must not move TCS: it stays on the value excluding GST.
func TestTCSUnaffectedByTDSBase(t *testing.T) {
	a := Settle(118000, 100000, withBase(TDSBaseExclGST))
	b := Settle(118000, 100000, withBase(TDSBaseInclGST))
	if a.TCS != 500 || b.TCS != 500 {
		t.Fatalf("TCS = %d / %d, want 500 for both", a.TCS, b.TCS)
	}
	if a.Net-b.Net != b.TDS-a.TDS {
		t.Fatal("net must differ only by the TDS difference")
	}
}

func TestTDSBaseValid(t *testing.T) {
	if !TDSBaseExclGST.Valid() || !TDSBaseInclGST.Valid() || TDSBase("gross").Valid() {
		t.Fatal("Valid")
	}
}

func TestSplitSeatPrice(t *testing.T) {
	cases := []struct {
		price int64
		want  PriceSplit
	}{
		{23600, PriceSplit{Price: 23600, Taxable: 20000, GST: 3600, GSTRateBps: 1800}}, // ₹236 = ₹200 + 18%
		{10500, PriceSplit{Price: 10500, Taxable: 10000, GST: 500, GSTRateBps: 500}},   // ₹105 = ₹100 + 5%
		{9900, PriceSplit{Price: 9900, Taxable: 9429, GST: 471, GSTRateBps: 500}},
	}
	for _, c := range cases {
		if got := SplitSeatPrice(c.price); got != c.want {
			t.Errorf("SplitSeatPrice(%d) = %+v, want %+v", c.price, got, c.want)
		}
		if got := SplitSeatPrice(c.price); got.Taxable+got.GST != got.Price {
			t.Errorf("split of %d doesn't add up", c.price)
		}
	}
}

func withBase(b TDSBase) PartnerTerms {
	t := defaultTerms
	t.TDSBase = b
	return t
}

func TestSettleNetAddsUp(t *testing.T) {
	q := QuoteBooking([]int64{25000, 25000, 40000}, 3000)
	l := Settle(q.TicketAmount, q.TicketTaxable, defaultTerms)
	if l.Gross-l.Commission-l.CommissionGST-l.TCS-l.TDS != l.Net {
		t.Fatalf("net doesn't add up: %+v", l)
	}
	// Fee never enters the partner's lines.
	if l.Gross != 90000 {
		t.Fatalf("gross = %d, want 90000 (tickets only)", l.Gross)
	}
}

func TestTicketGSTRate(t *testing.T) {
	cases := []struct {
		price int64
		want  int
	}{
		{10000, TicketGSTLowBps},  // ₹100
		{10500, TicketGSTLowBps},  // ₹105 → taxable ₹100 at 5%
		{10600, TicketGSTHighBps}, // ₹106
		{25000, TicketGSTHighBps},
	}
	for _, c := range cases {
		if got := TicketGSTBps(c.price); got != c.want {
			t.Errorf("TicketGSTBps(%d) = %d, want %d", c.price, got, c.want)
		}
	}
}

func TestQuoteBooking(t *testing.T) {
	// 2 × ₹236 seats (18%: taxable 200 each), ₹30 fee per ticket + 18% GST.
	q := QuoteBooking([]int64{23600, 23600}, 3000)
	want := Quote{Seats: 2, TicketAmount: 47200, TicketTaxable: 40000, TicketGST: 7200, Fee: 6000, FeeGST: 1080, Total: 54280}
	if q != want {
		t.Fatalf("quote = %+v\nwant   %+v", q, want)
	}
	if q.TicketTaxable+q.TicketGST != q.TicketAmount {
		t.Fatal("ticket split doesn't add up")
	}
}

func TestLinesAdd(t *testing.T) {
	a := Settle(23600, 20000, defaultTerms)
	b := Settle(10500, 10000, defaultTerms)
	s := a.Add(b)
	if s.TCS != a.TCS+b.TCS || s.TDS != a.TDS+b.TDS || s.Net != a.Net+b.Net {
		t.Fatalf("Add mismatch: %+v", s)
	}
}
