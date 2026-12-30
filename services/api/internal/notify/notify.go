// Package notify sends customer notifications from the outbox table.
//
// Writers insert rows with Enqueue inside the same transaction as the event
// (booking confirmed, cancelled, refund processed, a reminder 2 hours before
// the show), so a message is never lost or duplicated (dedupe_key is unique).
// The worker's Dispatcher claims due rows and sends them:
//   - push → Expo Push API (https://exp.host/--/api/v2/push/send) to every
//     device the user registered via POST /me/devices
//   - sms  → MSG91 (SMS_PROVIDER=msg91: one DLT-registered template per
//     message kind, see internal/messaging) or the dev logger (dev/test only)
//   - email → Resend (EMAIL_PROVIDER=resend) or the dev logger (dev/test only)
//
// Partner-side messages (bank details changed) have no booking. Restaurant
// alerts (new / cancelled / refunded reservation) go to the partner's owners
// and managers and carry the booking id.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
)

const (
	KindConfirmed   = "booking_confirmed"
	KindCancelled   = "booking_cancelled"
	KindRefunded    = "refund_processed"
	KindReminder    = "show_reminder"
	KindBankChanged = "bank_details_changed"
	// Restaurant alerts to the partner's owners and managers.
	KindPartnerReservationNew       = "partner_reservation_new"
	KindPartnerReservationCancelled = "partner_reservation_cancelled"
	KindPartnerReservationRefunded  = "partner_reservation_refunded"

	// Flights: the fare rose after payment; the airline moved the flight.
	KindFlightFareChanged     = "flight_fare_changed"
	KindFlightScheduleChanged = "flight_schedule_changed"

	// Ops alerts to every admin.
	KindOpsAlert = "ops_alert"

	ChannelPush  = "push"
	ChannelSMS   = "sms"
	ChannelEmail = "email"
)

// SMSKinds are the kinds sent by SMS: each needs a DLT template on MSG91
// (MSG91_SMS_TEMPLATES); the worker warns at start about missing ones.
var SMSKinds = []string{KindConfirmed, KindCancelled, KindRefunded, KindReminder, KindBankChanged,
	KindPartnerReservationNew, KindPartnerReservationCancelled, KindPartnerReservationRefunded, KindOpsAlert,
	KindFlightFareChanged, KindFlightScheduleChanged}

// Message is one notification to enqueue.
type Message struct {
	UserID    uuid.UUID
	BookingID uuid.UUID // uuid.Nil for messages that aren't about a booking
	Kind      string
	Title     string
	Body      string
	Data      map[string]string
	Key       string    // unique per logical message, e.g. "confirmed:<booking>"
	SendAfter time.Time // zero = now
}

// Enqueue writes the message for each channel. Pass the transaction's Queries.
func Enqueue(ctx context.Context, q *db.Queries, m Message, channels ...string) error {
	data, _ := json.Marshal(m.Data)
	at := m.SendAfter
	if at.IsZero() {
		at = time.Now()
	}
	var bid *uuid.UUID
	if m.BookingID != uuid.Nil {
		b := m.BookingID
		bid = &b
	}
	for _, ch := range channels {
		if err := q.InsertNotification(ctx, db.InsertNotificationParams{
			UserID: m.UserID, BookingID: bid, Kind: m.Kind, Channel: ch, Title: m.Title, Body: m.Body,
			Data: data, DedupeKey: ch + ":" + m.Key, SendAfter: at,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ---------- push senders ----------

type PushMessage struct {
	To    string            `json:"to"`
	Title string            `json:"title"`
	Body  string            `json:"body"`
	Data  map[string]string `json:"data,omitempty"`
	Sound string            `json:"sound,omitempty"`
}

// PushTicket is Expo's per-message result.
type PushTicket struct {
	Status  string `json:"status"` // ok | error
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	Details struct {
		Error string `json:"error,omitempty"` // e.g. DeviceNotRegistered
	} `json:"details"`
}

type PushSender interface {
	Send(ctx context.Context, msgs []PushMessage) ([]PushTicket, error)
}

// Expo calls the Expo Push API. accessToken is optional.
type Expo struct {
	URL         string
	AccessToken string
	HTTP        *http.Client
}

func NewExpo(accessToken string) *Expo {
	return &Expo{URL: "https://exp.host/--/api/v2/push/send", AccessToken: accessToken, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func (e *Expo) Send(ctx context.Context, msgs []PushMessage) ([]PushTicket, error) {
	b, err := json.Marshal(msgs)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if e.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+e.AccessToken)
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("expo push: HTTP %d: %s", res.StatusCode, truncate(string(raw), 300))
	}
	var out struct {
		Data []PushTicket `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("expo push: %w", err)
	}
	if len(out.Data) != len(msgs) {
		return nil, fmt.Errorf("expo push: %d tickets for %d messages", len(out.Data), len(msgs))
	}
	return out.Data, nil
}

// LogPush prints instead of sending (PUSH_PROVIDER=log).
type LogPush struct{ Log *slog.Logger }

func (l LogPush) Send(_ context.Context, msgs []PushMessage) ([]PushTicket, error) {
	out := make([]PushTicket, len(msgs))
	for i, m := range msgs {
		l.Log.Info("DEV PUSH", "to", truncate(m.To, 28)+"…", "title", m.Title, "body", m.Body)
		out[i] = PushTicket{Status: "ok", ID: "dev"}
	}
	return out, nil
}

// SMS is one text message. Indian SMS must use a DLT-registered template,
// so providers pick the template by Kind and fill it from Vars; Body is the
// readable text (what the dev logger prints).
type SMS struct {
	Phone string // +91XXXXXXXXXX
	Kind  string // notification kind, e.g. booking_confirmed
	Body  string
	Vars  map[string]string // title, body and the notification's data fields
}

// SMSSender delivers text messages: messaging.MSG91 in staging/prod, LogSMS
// in dev/test (config refuses SMS_PROVIDER=log anywhere else).
type SMSSender interface {
	SendSMS(ctx context.Context, m SMS) error
}

// ErrPermanent marks a send error that retrying won't fix (e.g. no template
// configured for the kind, an invalid number): the row is marked failed.
type ErrPermanent struct{ Reason string }

func (e ErrPermanent) Error() string { return e.Reason }

type LogSMS struct{ Log *slog.Logger }

func (l LogSMS) SendSMS(_ context.Context, m SMS) error {
	l.Log.Info("DEV SMS/WhatsApp", "to", MaskPhone(m.Phone), "kind", m.Kind, "body", m.Body)
	return nil
}

// MaskPhone keeps the last 4 digits.
func MaskPhone(phone string) string {
	if len(phone) > 4 {
		return "XXXXXX" + phone[len(phone)-4:]
	}
	return phone
}

// MaskEmail keeps the first character and the domain.
func MaskEmail(to string) string {
	if at := strings.IndexByte(to, '@'); at > 1 {
		return to[:1] + strings.Repeat("*", at-1) + to[at:]
	}
	return to
}

// Email is one plain-text email. IdempotencyKey is stable across retries of
// the same notification, so a provider that supports it never sends twice.
type Email struct {
	To             string
	Subject        string
	Body           string
	IdempotencyKey string
}

// EmailSender delivers emails: messaging.Resend in staging/prod, LogEmail in
// dev/test (config refuses EMAIL_PROVIDER=log anywhere else).
type EmailSender interface {
	SendEmail(ctx context.Context, m Email) error
}

type LogEmail struct{ Log *slog.Logger }

// SendEmail logs the message with the address masked (first character and domain).
func (l LogEmail) SendEmail(_ context.Context, m Email) error {
	l.Log.Info("DEV email", "to", MaskEmail(m.To), "subject", m.Subject, "body", m.Body)
	return nil
}

// ---------- dispatcher ----------

type Dispatcher struct {
	q     *db.Queries
	push  PushSender
	sms   SMSSender
	email EmailSender
	log   *slog.Logger
	// StillRelevant can veto a message at send time (e.g. a reminder for a
	// booking cancelled since). nil = always send.
	StillRelevant func(ctx context.Context, n db.Notification) (bool, error)
}

func NewDispatcher(pool *pgxpool.Pool, push PushSender, sms SMSSender, email EmailSender, log *slog.Logger) *Dispatcher {
	return &Dispatcher{q: db.New(pool), push: push, sms: sms, email: email, log: log}
}

// fail records a send error: permanent ones end the row, others retry.
func (d *Dispatcher) fail(ctx context.Context, n db.Notification, err error) {
	var p ErrPermanent
	if errors.As(err, &p) {
		d.finish(ctx, n.ID, "failed", p.Reason)
		return
	}
	d.retry(ctx, n, err)
}

const maxAttempts = 6

// Run sends up to one batch of due notifications. Called every few seconds.
func (d *Dispatcher) Run(ctx context.Context) error {
	rows, err := d.q.ClaimDueNotifications(ctx, 100)
	if err != nil || len(rows) == 0 {
		return err
	}
	var pushRows []db.Notification
	for _, n := range rows {
		if d.StillRelevant != nil {
			ok, err := d.StillRelevant(ctx, n)
			if err != nil {
				d.retry(ctx, n, err)
				continue
			}
			if !ok {
				d.finish(ctx, n.ID, "skipped", "no longer relevant")
				continue
			}
		}
		switch n.Channel {
		case ChannelPush:
			pushRows = append(pushRows, n)
		case ChannelSMS:
			d.sendSMS(ctx, n)
		case ChannelEmail:
			d.sendEmail(ctx, n)
		default:
			d.finish(ctx, n.ID, "failed", "unknown channel "+n.Channel)
		}
	}
	d.sendPush(ctx, pushRows)
	return nil
}

func (d *Dispatcher) sendSMS(ctx context.Context, n db.Notification) {
	var data map[string]string
	_ = json.Unmarshal(n.Data, &data)
	if data["phone"] == "" {
		d.finish(ctx, n.ID, "skipped", "no phone")
		return
	}
	vars := map[string]string{}
	for k, v := range data {
		if k != "phone" && k != "email" {
			vars[k] = v
		}
	}
	vars["title"], vars["body"] = n.Title, n.Body
	if err := d.sms.SendSMS(ctx, SMS{Phone: data["phone"], Kind: n.Kind, Body: n.Title + ": " + n.Body, Vars: vars}); err != nil {
		d.fail(ctx, n, err)
		return
	}
	d.finish(ctx, n.ID, "sent", "")
}

func (d *Dispatcher) sendEmail(ctx context.Context, n db.Notification) {
	var data map[string]string
	_ = json.Unmarshal(n.Data, &data)
	if data["email"] == "" {
		d.finish(ctx, n.ID, "skipped", "no email address")
		return
	}
	if err := d.email.SendEmail(ctx, Email{To: data["email"], Subject: n.Title, Body: n.Body, IdempotencyKey: fmt.Sprintf("notification-%d", n.ID)}); err != nil {
		d.fail(ctx, n, err)
		return
	}
	d.finish(ctx, n.ID, "sent", "")
}

func (d *Dispatcher) sendPush(ctx context.Context, rows []db.Notification) {
	type target struct {
		row   int
		token string
	}
	var msgs []PushMessage
	var targets []target
	for i, n := range rows {
		tokens, err := d.q.ListUserPushTokens(ctx, n.UserID)
		if err != nil {
			d.retry(ctx, n, err)
			continue
		}
		if len(tokens) == 0 {
			d.finish(ctx, n.ID, "skipped", "no registered devices")
			continue
		}
		var data map[string]string
		_ = json.Unmarshal(n.Data, &data)
		delete(data, "phone") // never put the phone number in a push payload
		for _, tok := range tokens {
			msgs = append(msgs, PushMessage{To: tok, Title: n.Title, Body: n.Body, Data: data, Sound: "default"})
			targets = append(targets, target{i, tok})
		}
	}
	if len(msgs) == 0 {
		return
	}
	// Expo accepts up to 100 messages per request.
	tickets := make([]PushTicket, 0, len(msgs))
	var sendErr error
	for start := 0; start < len(msgs) && sendErr == nil; start += 100 {
		end := min(start+100, len(msgs))
		t, err := d.push.Send(ctx, msgs[start:end])
		if err != nil {
			sendErr = err
			break
		}
		tickets = append(tickets, t...)
	}
	delivered := map[int]bool{}
	ticketed := map[int]bool{}
	lastErr := map[int]string{}
	for i, t := range tickets {
		tg := targets[i]
		ticketed[tg.row] = true
		if t.Status == "ok" {
			delivered[tg.row] = true
			continue
		}
		lastErr[tg.row] = t.Message
		if t.Details.Error == "DeviceNotRegistered" {
			if err := d.q.DeleteDeviceByToken(ctx, tg.token); err != nil {
				d.log.Warn("delete unregistered device", "err", err)
			}
		}
	}
	seen := map[int]bool{}
	for _, tg := range targets {
		if seen[tg.row] {
			continue
		}
		seen[tg.row] = true
		n := rows[tg.row]
		switch {
		case delivered[tg.row]:
			d.finish(ctx, n.ID, "sent", "")
		case sendErr != nil && !ticketed[tg.row]:
			d.retry(ctx, n, sendErr) // never reached Expo
		default:
			d.finish(ctx, n.ID, "failed", cmpStr(lastErr[tg.row], "all devices rejected"))
		}
	}
}

func (d *Dispatcher) finish(ctx context.Context, id int64, status, msg string) {
	var e *string
	if msg != "" {
		e = &msg
	}
	if err := d.q.FinishNotification(ctx, db.FinishNotificationParams{ID: id, Status: status, LastError: e}); err != nil {
		d.log.Error("finish notification", "id", id, "err", err)
	}
}

func (d *Dispatcher) retry(ctx context.Context, n db.Notification, cause error) {
	msg := cause.Error()
	if n.Attempts >= maxAttempts {
		d.finish(ctx, n.ID, "failed", msg)
		return
	}
	backoff := time.Duration(1<<min(n.Attempts, 8)) * 5 * time.Second
	if err := d.q.RetryNotification(ctx, db.RetryNotificationParams{ID: n.ID, LastError: &msg, SendAfter: time.Now().Add(backoff)}); err != nil {
		d.log.Error("retry notification", "id", n.ID, "err", err)
	}
}

// ---------- fake (tests) ----------

// Fake records pushes. Tokens in Unregistered get DeviceNotRegistered.
type Fake struct {
	Sent         []PushMessage
	Unregistered map[string]bool
	Err          error
}

func (f *Fake) Send(_ context.Context, msgs []PushMessage) ([]PushTicket, error) {
	if f.Err != nil {
		return nil, f.Err
	}
	out := make([]PushTicket, len(msgs))
	for i, m := range msgs {
		if f.Unregistered[m.To] {
			out[i] = PushTicket{Status: "error", Message: "not registered"}
			out[i].Details.Error = "DeviceNotRegistered"
			continue
		}
		f.Sent = append(f.Sent, m)
		out[i] = PushTicket{Status: "ok", ID: fmt.Sprintf("tkt-%d", len(f.Sent))}
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func cmpStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
