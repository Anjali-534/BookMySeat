package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
)

type captured struct {
	method, path, query string
	header              http.Header
	body                map[string]any
}

// fake answers every request with status + body and records the last one.
func fake(t *testing.T, status int, body string) (*httptest.Server, *captured) {
	t.Helper()
	c := &captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.method, c.path, c.query, c.header = r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		c.body = map[string]any{}
		_ = json.Unmarshal(raw, &c.body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

func isPermanent(err error) bool {
	var p notify.ErrPermanent
	return errors.As(err, &p)
}

func TestMSG91SendOTP(t *testing.T) {
	srv, got := fake(t, 200, `{"type":"success","request_id":"abc"}`)
	m := &MSG91{AuthKey: "key-1", SenderID: "BKSEAT", OTPTemplateID: "otp-tpl", OTPExpiry: 5 * time.Minute, BaseURL: srv.URL}
	if err := m.SendOTP(context.Background(), "+919876543210", "482913"); err != nil {
		t.Fatal(err)
	}
	if got.method != "POST" || got.path != "/api/v5/otp" || got.header.Get("authkey") != "key-1" {
		t.Fatalf("request: %s %s authkey=%q", got.method, got.path, got.header.Get("authkey"))
	}
	for _, want := range []string{"template_id=otp-tpl", "mobile=919876543210", "otp=482913", "otp_length=6", "otp_expiry=5"} {
		if !strings.Contains(got.query, want) {
			t.Errorf("query %q lacks %q", got.query, want)
		}
	}
}

func TestMSG91SendSMSUsesTheKindsTemplate(t *testing.T) {
	srv, got := fake(t, 200, `{"type":"success","message":"5e1e93cad6fc054d8e759a5b"}`)
	m := &MSG91{AuthKey: "k", SenderID: "BKSEAT", BaseURL: srv.URL, Templates: map[string]string{notify.KindConfirmed: "tpl-confirmed"}}
	err := m.SendSMS(context.Background(), notify.SMS{Phone: "+919876543210", Kind: notify.KindConfirmed, Body: "x",
		Vars: map[string]string{"title": "Booking confirmed", "booking_code": "BKSABCD1234"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.path != "/api/v5/flow" || got.body["template_id"] != "tpl-confirmed" || got.body["sender"] != "BKSEAT" {
		t.Fatalf("flow request: %s %v", got.path, got.body)
	}
	rc := got.body["recipients"].([]any)[0].(map[string]any)
	if rc["mobiles"] != "919876543210" || rc["booking_code"] != "BKSABCD1234" || rc["title"] != "Booking confirmed" {
		t.Fatalf("recipient: %v", rc)
	}

	// A kind without a template fails permanently, without calling MSG91.
	got.path = ""
	err = m.SendSMS(context.Background(), notify.SMS{Phone: "+919876543210", Kind: notify.KindRefunded})
	if !isPermanent(err) || !strings.Contains(err.Error(), "no MSG91 template") || got.path != "" {
		t.Fatalf("missing template: %v (called %q)", err, got.path)
	}
}

func TestMSG91ErrorClassification(t *testing.T) {
	cases := []struct {
		status    int
		body      string
		permanent bool
	}{
		{200, `{"type":"error","message":"The provided flow ID or template ID is invalid."}`, true},
		{401, `{"type":"error","message":"Auth Key missing"}`, true},
		{429, `slow down`, false},
		{502, `bad gateway`, false},
	}
	for _, tc := range cases {
		srv, _ := fake(t, tc.status, tc.body)
		m := &MSG91{AuthKey: "k", OTPTemplateID: "t", BaseURL: srv.URL}
		err := m.SendOTP(context.Background(), "+919876543210", "123456")
		if err == nil || isPermanent(err) != tc.permanent {
			t.Errorf("HTTP %d %s: err=%v permanent=%v, want permanent=%v", tc.status, tc.body, err, isPermanent(err), tc.permanent)
		}
	}
}

func TestResendSendEmail(t *testing.T) {
	srv, got := fake(t, 200, `{"id":"49a3999c-0ce1-4ea6-ab68-afcd6dc2e794"}`)
	r := &Resend{APIKey: "re_123", From: "BookMySeat <tickets@example.com>", BaseURL: srv.URL}
	err := r.SendEmail(context.Background(), notify.Email{To: "a@example.com", Subject: "Hi", Body: "Text", IdempotencyKey: "notification-42"})
	if err != nil {
		t.Fatal(err)
	}
	if got.path != "/emails" || got.header.Get("Authorization") != "Bearer re_123" || got.header.Get("Idempotency-Key") != "notification-42" {
		t.Fatalf("request: %s auth=%q idem=%q", got.path, got.header.Get("Authorization"), got.header.Get("Idempotency-Key"))
	}
	if got.body["from"] != "BookMySeat <tickets@example.com>" || got.body["subject"] != "Hi" || got.body["text"] != "Text" ||
		got.body["to"].([]any)[0] != "a@example.com" {
		t.Fatalf("body: %v", got.body)
	}
	for status, permanent := range map[int]bool{422: true, 403: true, 429: false, 409: false, 500: false} {
		srv, _ := fake(t, status, `{"message":"x"}`)
		r := &Resend{APIKey: "k", From: "a@example.com", BaseURL: srv.URL}
		err := r.SendEmail(context.Background(), notify.Email{To: "b@example.com", Subject: "s"})
		if err == nil || isPermanent(err) != permanent {
			t.Errorf("HTTP %d: err=%v permanent=%v, want %v", status, err, isPermanent(err), permanent)
		}
	}
}

func TestFromConfig(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := FromConfig(config.Config{SMSProvider: "log", EmailProvider: "log"}, log)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SMS.(notify.LogSMS); !ok {
		t.Fatalf("log sms: %T", s.SMS)
	}
	s, err = FromConfig(config.Config{SMSProvider: "msg91", MSG91AuthKey: "k", MSG91SenderID: "BKSEAT", MSG91OTPTemplateID: "t",
		MSG91SMSTemplates: "booking_confirmed=1", EmailProvider: "resend", ResendAPIKey: "re", EmailFrom: "a@example.com"}, log)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := s.SMS.(*MSG91); !ok || m.Templates["booking_confirmed"] != "1" || s.OTP.(*MSG91) != m {
		t.Fatalf("msg91: %T", s.SMS)
	}
	if _, ok := s.Email.(*Resend); !ok {
		t.Fatalf("resend: %T", s.Email)
	}
	if miss := MissingTemplates(map[string]string{"booking_confirmed": "1"}); len(miss) != len(notify.SMSKinds)-1 {
		t.Fatalf("missing: %v", miss)
	}
}
