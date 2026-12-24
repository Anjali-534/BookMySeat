package booking

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx"
	"github.com/Anjali-534/bookmyseat/services/api/internal/payments/razorpay"
)

const (
	HeaderSignature = "X-Razorpay-Signature"
	HeaderEventID   = "X-Razorpay-Event-Id"
	WebhookPath     = "/api/v1/webhooks/razorpay"
)

type webhookEnvelope struct {
	Event   string `json:"event"`
	Payload struct {
		Payment *struct {
			Entity razorpay.Payment `json:"entity"`
		} `json:"payment"`
		Refund *struct {
			Entity razorpay.Refund `json:"entity"`
		} `json:"refund"`
	} `json:"payload"`
}

type Webhook struct {
	svc    *Service
	secret string
	log    *slog.Logger
}

func NewWebhook(svc *Service, secret string, log *slog.Logger) *Webhook {
	return &Webhook{svc: svc, secret: secret, log: log}
}

// Handle serves POST /api/v1/webhooks/razorpay. The signature is checked on
// the raw body before anything is parsed. Events are deduplicated by
// X-Razorpay-Event-Id. A 5xx makes Razorpay retry.
func (w *Webhook) Handle(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		httpx.Fail(c, http.StatusBadRequest, "invalid_body", "Could not read body")
		return
	}
	if !razorpay.VerifyWebhookSignature(w.secret, body, c.GetHeader(HeaderSignature)) {
		w.log.Warn("razorpay webhook: bad signature", "ip", c.ClientIP())
		httpx.Fail(c, http.StatusBadRequest, "signature_invalid", "Invalid signature")
		return
	}
	var env webhookEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		httpx.Fail(c, http.StatusBadRequest, "invalid_body", "Invalid JSON")
		return
	}
	eventID := c.GetHeader(HeaderEventID)
	if eventID == "" {
		sum := sha256.Sum256(body)
		eventID = "sha256:" + hex.EncodeToString(sum[:])
	}
	ctx := c.Request.Context()
	q := w.svc.q
	n, err := q.InsertWebhookEvent(ctx, db.InsertWebhookEventParams{EventID: eventID, Event: env.Event, Payload: body})
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	if n == 0 {
		ev, err := q.GetWebhookEvent(ctx, eventID)
		if err == nil && ev.ProcessedAt != nil {
			c.JSON(http.StatusOK, gin.H{"status": "duplicate"})
			return
		}
	}
	if err := w.apply(c, env); err != nil {
		msg := err.Error()
		_ = q.MarkWebhookError(ctx, db.MarkWebhookErrorParams{EventID: eventID, LastError: &msg})
		httpx.Internal(c, err)
		return
	}
	if err := q.MarkWebhookProcessed(ctx, eventID); err != nil {
		httpx.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (w *Webhook) apply(c *gin.Context, env webhookEnvelope) error {
	ctx := c.Request.Context()
	var err error
	switch env.Event {
	case "payment.captured", "order.paid":
		if env.Payload.Payment == nil {
			return nil
		}
		p := env.Payload.Payment.Entity
		err = w.svc.ApplyCapturedPayment(ctx, p.OrderID, p.ID, p.Amount, p.Method)
	case "payment.failed":
		if env.Payload.Payment == nil {
			return nil
		}
		err = w.svc.ApplyFailedPayment(ctx, env.Payload.Payment.Entity.OrderID)
	case "refund.processed", "refund.failed":
		if env.Payload.Refund == nil {
			return nil
		}
		status := "processed"
		if env.Event == "refund.failed" {
			status = "failed"
		}
		err = w.svc.ApplyRefundStatus(ctx, env.Payload.Refund.Entity.ID, status)
	default:
		return nil // not subscribed / not needed
	}
	if errors.Is(err, ErrUnknownOrder) {
		w.log.Info("razorpay webhook for an order we don't know", "event", env.Event)
		return nil
	}
	return err
}

// ---------- dev simulator ----------

// Simulator (DEV_WEBHOOK_SIM=true, APP_ENV=dev, PAYMENT_PROVIDER=fake only)
// builds the webhook Razorpay would send, signs it with the webhook secret
// and runs it through the real HTTP stack, so signature checking, dedup and
// event handling are all exercised without Razorpay reaching localhost.
type Simulator struct {
	svc    *Service
	fake   *razorpay.Fake
	secret string
	// Engine is set after the router is built (the simulator posts to it).
	Engine http.Handler
}

func NewSimulator(svc *Service, fake *razorpay.Fake, secret string) *Simulator {
	return &Simulator{svc: svc, fake: fake, secret: secret}
}

type simReq struct {
	BookingID uuid.UUID `json:"booking_id" binding:"required"`
	Event     string    `json:"event" binding:"required,oneof=payment.captured payment.failed refund.processed refund.failed"`
}

// POST /api/v1/dev/razorpay/simulate
func (s *Simulator) Handle(c *gin.Context) {
	var req simReq
	if !httpx.BindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	uid := httpx.UserID(c)
	b, err := s.svc.q.GetBookingForUser(ctx, db.GetBookingForUserParams{ID: req.BookingID, UserID: uid})
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(c)
		return
	}
	if err != nil {
		httpx.Internal(c, err)
		return
	}
	pay, err := s.svc.q.GetLatestPaymentForBooking(ctx, b.ID)
	if err != nil {
		httpx.Fail(c, http.StatusConflict, "no_payment", "This booking has no payment order")
		return
	}

	var payload map[string]any
	out := gin.H{"event": req.Event}
	switch req.Event {
	case "payment.captured", "payment.failed":
		status := "captured"
		var p razorpay.Payment
		if req.Event == "payment.captured" {
			var sig string
			p, sig, err = s.fake.SimulatePayment(pay.ProviderOrderID, pay.AmountPaise)
			if err != nil {
				httpx.Internal(c, err)
				return
			}
			out["checkout"] = gin.H{"razorpay_payment_id": p.ID, "razorpay_order_id": pay.ProviderOrderID, "razorpay_signature": sig}
		} else {
			status = "failed"
			p = razorpay.Payment{ID: "pay_FakeFailed" + b.ID.String()[:8], OrderID: pay.ProviderOrderID, Amount: pay.AmountPaise, Method: "upi"}
		}
		payload = map[string]any{"payment": map[string]any{"entity": map[string]any{
			"id": p.ID, "entity": "payment", "amount": p.Amount, "currency": "INR", "status": status,
			"order_id": p.OrderID, "method": p.Method, "captured": status == "captured",
		}}}
	default:
		refunds, err := s.svc.q.ListRefundsForBookingWithProvider(ctx, b.ID)
		if err != nil || len(refunds) == 0 {
			httpx.Fail(c, http.StatusConflict, "no_refund", "This booking has no refund sent to Razorpay yet")
			return
		}
		r := refunds[len(refunds)-1]
		status := "processed"
		if req.Event == "refund.failed" {
			status = "failed"
		}
		payload = map[string]any{"refund": map[string]any{"entity": map[string]any{
			"id": *r.ProviderRefundID, "entity": "refund", "amount": r.AmountPaise, "currency": "INR",
			"payment_id": r.ProviderPaymentID, "status": status,
		}}}
	}

	body, _ := json.Marshal(map[string]any{
		"entity": "event", "account_id": "acc_FakeDev", "event": req.Event,
		"contains": keys(payload), "payload": payload, "created_at": time.Now().Unix(),
	})
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, WebhookPath, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set(HeaderSignature, razorpay.Sign(s.secret, body))
	r.Header.Set(HeaderEventID, fmt.Sprintf("evt_FakeDev%d", time.Now().UnixNano()))
	rec := httptest.NewRecorder()
	s.Engine.ServeHTTP(rec, r)
	out["webhook_status"] = rec.Code
	c.JSON(http.StatusOK, out)
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
