package razorpay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
)

// Fake is an in-memory Gateway for dev (PAYMENT_PROVIDER=fake) and tests.
// It never moves money. Payments only exist after SimulatePayment, which the
// dev webhook simulator and tests call.
type Fake struct {
	keySecret string

	mu        sync.Mutex
	orders    map[string]Order
	payments  map[string]Payment
	Refunds   []Refund   // exported for test assertions
	Transfers []Transfer // created transfers
	Released  []string   // released transfer ids
	Reversed  []string   // reversed transfer ids
	// RefundStatus is what Refund returns; default "processed". Tests set
	// "pending" to exercise the refund.processed webhook path.
	RefundStatus string
	FailRefunds  bool
}

func NewFake(keySecret string) *Fake {
	return &Fake{keySecret: keySecret, orders: map[string]Order{}, payments: map[string]Payment{}}
}

func fakeID(prefix string) string {
	b := make([]byte, 7)
	_, _ = rand.Read(b)
	return prefix + "_Fake" + hex.EncodeToString(b)
}

func (f *Fake) Name() string  { return "fake" }
func (f *Fake) KeyID() string { return "rzp_test_fake" }

func (f *Fake) CreateOrder(_ context.Context, amount int64, receipt string, _ map[string]string) (Order, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o := Order{ID: fakeID("order"), Amount: amount, Currency: "INR", Receipt: receipt, Status: "created"}
	f.orders[o.ID] = o
	return o, nil
}

// SimulatePayment records a captured payment for an order and returns it with
// the Checkout signature a real success handler would receive. amount < 0
// uses the order amount.
func (f *Fake) SimulatePayment(orderID string, amount int64) (Payment, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.orders[orderID]
	if !ok {
		// Orders created by an earlier API process: accept, the caller passes the amount.
		if amount < 0 {
			return Payment{}, "", errors.New("fake: unknown order")
		}
		o = Order{ID: orderID, Amount: amount}
	}
	if amount < 0 {
		amount = o.Amount
	}
	p := Payment{ID: fakeID("pay"), OrderID: orderID, Amount: amount, Status: "captured", Method: "upi"}
	f.payments[p.ID] = p
	return p, Sign(f.keySecret, []byte(orderID+"|"+p.ID)), nil
}

func (f *Fake) FetchPayment(_ context.Context, id string) (Payment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p, ok := f.payments[id]
	if !ok {
		return Payment{}, &APIError{Status: 400, Code: "BAD_REQUEST_ERROR", Description: "The id provided does not exist"}
	}
	return p, nil
}

func (f *Fake) Refund(_ context.Context, paymentID string, amount int64, receipt string, _ map[string]string) (Refund, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.FailRefunds {
		return Refund{}, &APIError{Status: 400, Code: "BAD_REQUEST_ERROR", Description: "fake refund failure"}
	}
	for _, r := range f.Refunds { // receipt is the idempotency key, like Razorpay
		if r.ID == "rfnd_"+receipt {
			return r, nil
		}
	}
	status := f.RefundStatus
	if status == "" {
		status = "processed"
	}
	r := Refund{ID: "rfnd_" + receipt, PaymentID: paymentID, Amount: amount, Status: status}
	f.Refunds = append(f.Refunds, r)
	return r, nil
}

func (f *Fake) TransferOnHold(_ context.Context, _, _ string, amount int64, _ map[string]string) (Transfer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := Transfer{ID: fakeID("trf"), Amount: amount, OnHold: true}
	f.Transfers = append(f.Transfers, t)
	return t, nil
}

func (f *Fake) ReleaseTransfer(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Released = append(f.Released, id)
	return nil
}

func (f *Fake) ReverseTransfer(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Reversed = append(f.Reversed, id)
	return nil
}

// Snapshot returns copies of the recorded calls (safe for tests).
func (f *Fake) Snapshot() (refunds []Refund, transfers []Transfer, released, reversed []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Refund(nil), f.Refunds...), append([]Transfer(nil), f.Transfers...),
		append([]string(nil), f.Released...), append([]string(nil), f.Reversed...)
}
