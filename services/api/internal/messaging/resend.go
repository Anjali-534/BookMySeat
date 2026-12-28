package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
)

const resendBaseURL = "https://api.resend.com"

// Resend sends transactional email (POST /emails). The from-address's domain
// must be verified in Resend (SPF/DKIM records) before it can send.
type Resend struct {
	APIKey  string
	From    string // "BookMySeat <tickets@example.com>"
	BaseURL string // tests only; "" = https://api.resend.com
	HTTP    *http.Client
}

// SendEmail implements notify.EmailSender. The notification's idempotency
// key is passed as Resend's Idempotency-Key header (kept 24 h by Resend), so
// a retry after a timeout never sends the email twice.
func (r *Resend) SendEmail(ctx context.Context, m notify.Email) error {
	raw, err := json.Marshal(map[string]any{
		"from":    r.From,
		"to":      []string{m.To},
		"subject": m.Subject,
		"text":    m.Body,
	})
	if err != nil {
		return err
	}
	base := resendBaseURL
	if r.BaseURL != "" {
		base = strings.TrimRight(r.BaseURL, "/")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/emails", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.APIKey)
	req.Header.Set("Content-Type", "application/json")
	if m.IdempotencyKey != "" {
		req.Header.Set("Idempotency-Key", truncate(m.IdempotencyKey, 256))
	}
	client := r.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("resend: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusConflict || res.StatusCode >= 500:
		// 409: the same idempotency key is still being processed: retry.
		return fmt.Errorf("resend: HTTP %d: %s", res.StatusCode, truncate(string(data), 200))
	default:
		return notify.ErrPermanent{Reason: fmt.Sprintf("resend: HTTP %d: %s", res.StatusCode, truncate(string(data), 200))}
	}
}
