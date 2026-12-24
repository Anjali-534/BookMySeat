package razorpay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPaymentSignature(t *testing.T) {
	sig := Sign("secret", []byte("order_1|pay_1"))
	if !VerifyPaymentSignature("secret", "order_1", "pay_1", sig) {
		t.Fatal("valid signature rejected")
	}
	if VerifyPaymentSignature("secret", "order_2", "pay_1", sig) {
		t.Fatal("signature for another order accepted")
	}
	if VerifyPaymentSignature("other", "order_1", "pay_1", sig) {
		t.Fatal("wrong secret accepted")
	}
	if VerifyPaymentSignature("", "order_1", "pay_1", Sign("", []byte("order_1|pay_1"))) {
		t.Fatal("empty secret accepted")
	}
}

func TestWebhookSignature(t *testing.T) {
	body := []byte(`{"event":"payment.captured"}`)
	sig := Sign("whsec", body)
	if !VerifyWebhookSignature("whsec", body, sig) {
		t.Fatal("valid webhook rejected")
	}
	if VerifyWebhookSignature("whsec", append(body, ' '), sig) {
		t.Fatal("tampered body accepted")
	}
}

func TestPathIDRejectsTraversal(t *testing.T) {
	if pathID("pay_ABC123") != "pay_ABC123" || pathID("../orders") != "invalid" {
		t.Fatal("pathID")
	}
}

// The Route calls hit exactly the documented endpoints and bodies.
func TestRouteEndpoints(t *testing.T) {
	type call struct {
		Method, Path string
		Body         map[string]any
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		calls = append(calls, call{r.Method, r.URL.Path, b})
		if u, p, ok := r.BasicAuth(); !ok || u != "rzp_test_x" || p != "sec" {
			t.Errorf("basic auth missing")
		}
		if r.URL.Path == "/v1/payments/pay_1/transfers" {
			_, _ = w.Write([]byte(`{"entity":"collection","count":1,"items":[{"id":"trf_1","amount":900,"on_hold":true}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := NewClient("rzp_test_x", "sec")
	c.base = srv.URL + "/v1"
	ctx := context.Background()

	tr, err := c.TransferOnHold(ctx, "pay_1", "acc_1", 900, nil)
	if err != nil || tr.ID != "trf_1" || !tr.OnHold {
		t.Fatalf("transfer: %+v %v", tr, err)
	}
	if err := c.ReleaseTransfer(ctx, "trf_1"); err != nil {
		t.Fatal(err)
	}
	if err := c.ReverseTransfer(ctx, "trf_1"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 {
		t.Fatalf("calls = %d", len(calls))
	}
	if calls[0].Method != "POST" || calls[0].Path != "/v1/payments/pay_1/transfers" {
		t.Fatalf("transfer call = %+v", calls[0])
	}
	item := calls[0].Body["transfers"].([]any)[0].(map[string]any)
	if item["on_hold"] != true || item["account"] != "acc_1" || item["currency"] != "INR" {
		t.Fatalf("transfer body = %+v", item)
	}
	if calls[1].Method != "PATCH" || calls[1].Path != "/v1/transfers/trf_1" || calls[1].Body["on_hold"] != false {
		t.Fatalf("release call = %+v", calls[1])
	}
	if calls[2].Method != "POST" || calls[2].Path != "/v1/transfers/trf_1/reversals" {
		t.Fatalf("reversal call = %+v", calls[2])
	}
}
