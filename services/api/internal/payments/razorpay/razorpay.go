// Package razorpay talks to Razorpay (orders, payments, refunds, Route
// transfers) and verifies its signatures.
//
// Two implementations of Gateway:
//   - Client: the real REST API (https://api.razorpay.com/v1, Basic auth).
//     Works with test-mode keys (rzp_test_...) and live keys alike.
//   - Fake:   in-memory, for dev without keys and for automated tests.
//     Refused outside dev/test by config validation.
package razorpay

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Order struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Receipt  string `json:"receipt"`
	Status   string `json:"status"`
}

type Payment struct {
	ID      string `json:"id"`
	OrderID string `json:"order_id"`
	Amount  int64  `json:"amount"`
	Status  string `json:"status"` // created | authorized | captured | refunded | failed
	Method  string `json:"method"`
}

type Refund struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Amount    int64  `json:"amount"`
	Status    string `json:"status"` // pending | processed | failed
}

type Transfer struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount"`
	OnHold bool   `json:"on_hold"`
}

// Gateway is everything the booking flow needs from the payment provider.
type Gateway interface {
	// Name is "razorpay" for the real API, "fake" for the in-memory one.
	Name() string
	KeyID() string
	CreateOrder(ctx context.Context, amountPaise int64, receipt string, notes map[string]string) (Order, error)
	FetchPayment(ctx context.Context, paymentID string) (Payment, error)
	// Refund: POST /v1/payments/{id}/refund. receipt is unique per refund and
	// acts as Razorpay's idempotency key, so a retried job can't refund twice.
	Refund(ctx context.Context, paymentID string, amountPaise int64, receipt string, notes map[string]string) (Refund, error)

	// Route (only called when RAZORPAY_ROUTE_ENABLED=true):
	// POST /v1/payments/{id}/transfers with on_hold=true (no on_hold_until, so
	// the hold lasts until we release it).
	TransferOnHold(ctx context.Context, paymentID, linkedAccount string, amountPaise int64, notes map[string]string) (Transfer, error)
	// PATCH /v1/transfers/{id} {"on_hold": false}: releases the held transfer
	// to the partner after the show (delayed payout).
	ReleaseTransfer(ctx context.Context, transferID string) error
	// POST /v1/transfers/{id}/reversals: pulls a full transfer back from the
	// linked account before the customer is refunded.
	ReverseTransfer(ctx context.Context, transferID string) error
}

// ---------- signatures ----------

// Sign returns hex(HMAC-SHA256(secret, msg)).
func Sign(secret string, msg []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(msg)
	return hex.EncodeToString(m.Sum(nil))
}

func equalHex(a, b string) bool { return hmac.Equal([]byte(a), []byte(strings.ToLower(b))) }

// VerifyPaymentSignature checks the Checkout success handler's signature:
// HMAC-SHA256(key_secret, order_id + "|" + payment_id). orderID must be the
// order id from OUR database, never the one the client sent.
func VerifyPaymentSignature(keySecret, orderID, paymentID, signature string) bool {
	if keySecret == "" || orderID == "" || paymentID == "" || signature == "" {
		return false
	}
	return equalHex(Sign(keySecret, []byte(orderID+"|"+paymentID)), signature)
}

// VerifyWebhookSignature checks X-Razorpay-Signature: HMAC-SHA256 of the raw
// request body with the webhook secret.
func VerifyWebhookSignature(webhookSecret string, body []byte, signature string) bool {
	if webhookSecret == "" || signature == "" {
		return false
	}
	return equalHex(Sign(webhookSecret, body), signature)
}

// ---------- real client ----------

type Client struct {
	keyID, keySecret string
	base             string
	http             *http.Client
}

func NewClient(keyID, keySecret string) *Client {
	return &Client{keyID: keyID, keySecret: keySecret, base: "https://api.razorpay.com/v1", http: &http.Client{Timeout: 20 * time.Second}}
}

// APIError is a non-2xx response from Razorpay.
type APIError struct {
	Status      int
	Code        string `json:"code"`
	Description string `json:"description"`
}

func (e *APIError) Error() string {
	return fmt.Sprintf("razorpay %d %s: %s", e.Status, e.Code, e.Description)
}

// Retryable reports whether retrying the same call later might succeed.
func Retryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests
	}
	return true // network errors, timeouts
}

func (c *Client) Name() string  { return "razorpay" }
func (c *Client) KeyID() string { return c.keyID }

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.keyID, c.keySecret)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		var env struct {
			Error APIError `json:"error"`
		}
		_ = json.Unmarshal(raw, &env)
		env.Error.Status = res.StatusCode
		return &env.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) CreateOrder(ctx context.Context, amount int64, receipt string, notes map[string]string) (Order, error) {
	var o Order
	err := c.do(ctx, http.MethodPost, "/orders", map[string]any{
		"amount": amount, "currency": "INR", "receipt": receipt, "notes": notes,
	}, &o)
	return o, err
}

func (c *Client) FetchPayment(ctx context.Context, id string) (Payment, error) {
	var p Payment
	err := c.do(ctx, http.MethodGet, "/payments/"+pathID(id), nil, &p)
	return p, err
}

func (c *Client) Refund(ctx context.Context, paymentID string, amount int64, receipt string, notes map[string]string) (Refund, error) {
	var r Refund
	err := c.do(ctx, http.MethodPost, "/payments/"+pathID(paymentID)+"/refund", map[string]any{
		"amount": amount, "speed": "normal", "receipt": receipt, "notes": notes,
	}, &r)
	return r, err
}

func (c *Client) TransferOnHold(ctx context.Context, paymentID, account string, amount int64, notes map[string]string) (Transfer, error) {
	var out struct {
		Items []Transfer `json:"items"`
	}
	err := c.do(ctx, http.MethodPost, "/payments/"+pathID(paymentID)+"/transfers", map[string]any{
		"transfers": []map[string]any{{
			"account": account, "amount": amount, "currency": "INR", "notes": notes, "on_hold": true,
		}},
	}, &out)
	if err != nil {
		return Transfer{}, err
	}
	if len(out.Items) != 1 {
		return Transfer{}, fmt.Errorf("razorpay: expected 1 transfer, got %d", len(out.Items))
	}
	return out.Items[0], nil
}

func (c *Client) ReleaseTransfer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPatch, "/transfers/"+pathID(id), map[string]any{"on_hold": false}, nil)
}

func (c *Client) ReverseTransfer(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/transfers/"+pathID(id)+"/reversals", map[string]any{}, nil)
}

// pathID guards against path injection: Razorpay ids are [A-Za-z0-9_].
func pathID(id string) string {
	for _, r := range id {
		if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return "invalid"
		}
	}
	return id
}

// FromConfig returns the real client for provider "razorpay", otherwise a
// Fake signing with fakeKeySecret (config validation keeps fake out of
// staging/prod).
func FromConfig(provider, keyID, keySecret, fakeKeySecret string) Gateway {
	if provider == "razorpay" {
		return NewClient(keyID, keySecret)
	}
	return NewFake(fakeKeySecret)
}
