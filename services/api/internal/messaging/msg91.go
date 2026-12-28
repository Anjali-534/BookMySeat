// Package messaging holds the real SMS and email providers:
//
//   - MSG91 (SMS_PROVIDER=msg91): OTP codes through the MSG91 OTP API, and
//     transactional SMS through the Flow API with one DLT-registered template
//     per notification kind.
//   - Resend (EMAIL_PROVIDER=resend): transactional email.
//
// Dev and tests use the loggers in internal/auth (OTP) and internal/notify
// (SMS, email); config refuses them outside dev/test and off a local machine.
package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
)

const msg91BaseURL = "https://control.msg91.com"

// MSG91 sends OTPs and template SMS. Every Indian commercial SMS must use a
// DLT-registered header (sender ID) and template; on MSG91 each template is
// added under SMS → Templates with its DLT template ID, and MSG91's own
// template ID is what the API takes.
type MSG91 struct {
	AuthKey       string
	SenderID      string            // DLT header, e.g. "BKSEAT"
	OTPTemplateID string            // MSG91 OTP template (must contain ##OTP##)
	Templates     map[string]string // notification kind → MSG91 template id
	OTPExpiry     time.Duration     // shown to MSG91 so its own resend/verify agree
	BaseURL       string            // tests only; "" = https://control.msg91.com
	HTTP          *http.Client
}

func (m *MSG91) base() string {
	if m.BaseURL != "" {
		return strings.TrimRight(m.BaseURL, "/")
	}
	return msg91BaseURL
}

func (m *MSG91) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// msisdn turns +91XXXXXXXXXX into 91XXXXXXXXXX (MSG91 wants the country
// code without "+").
func msisdn(phone string) string { return strings.TrimPrefix(phone, "+") }

// SendOTP sends our own code (we generate, hash and verify it; MSG91 only
// delivers) via POST /api/v5/otp. Implements auth.SmsSender.
func (m *MSG91) SendOTP(ctx context.Context, phone, code string) error {
	q := url.Values{}
	q.Set("template_id", m.OTPTemplateID)
	q.Set("mobile", msisdn(phone))
	q.Set("otp", code)
	q.Set("otp_length", strconv.Itoa(len(code)))
	if mins := int(m.OTPExpiry / time.Minute); mins >= 1 {
		q.Set("otp_expiry", strconv.Itoa(mins))
	}
	return m.post(ctx, "/api/v5/otp?"+q.Encode(), map[string]any{})
}

// SendSMS sends a notification through the Flow API with the template
// registered for its kind. The template's variables are filled from Vars by
// name (title, body, code, booking_code, ...). A kind with no template is a
// permanent failure, so the outbox row shows why instead of retrying.
// Implements notify.SMSSender.
func (m *MSG91) SendSMS(ctx context.Context, s notify.SMS) error {
	tid := m.Templates[s.Kind]
	if tid == "" {
		return notify.ErrPermanent{Reason: fmt.Sprintf("no MSG91 template configured for %q (MSG91_SMS_TEMPLATES)", s.Kind)}
	}
	rcpt := map[string]string{"mobiles": msisdn(s.Phone)}
	for k, v := range s.Vars {
		if k != "mobiles" {
			rcpt[k] = v
		}
	}
	body := map[string]any{
		"template_id": tid,
		"short_url":   "0",
		// The DLT header is attached to the template on MSG91; it is sent
		// here as well so a template without one still goes out under ours.
		"sender":     m.SenderID,
		"recipients": []map[string]string{rcpt},
	}
	return m.post(ctx, "/api/v5/flow", body)
}

type msg91Response struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (m *MSG91) post(ctx context.Context, path string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.base()+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("authkey", m.AuthKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := m.client().Do(req)
	if err != nil {
		return fmt.Errorf("msg91: %w", err) // network: retry
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var out msg91Response
	_ = json.Unmarshal(data, &out)
	switch {
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return fmt.Errorf("msg91: HTTP %d: %s", res.StatusCode, truncate(string(data), 200))
	case res.StatusCode >= 400:
		return notify.ErrPermanent{Reason: fmt.Sprintf("msg91: HTTP %d: %s", res.StatusCode, firstNonEmpty(out.Message, truncate(string(data), 200)))}
	case out.Type != "success":
		// MSG91 reports bad templates, numbers and auth as HTTP 200 + type=error.
		return notify.ErrPermanent{Reason: "msg91: " + firstNonEmpty(out.Message, truncate(string(data), 200))}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
