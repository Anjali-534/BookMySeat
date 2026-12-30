package server_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/travel/bus"
)

func (b *bookingEnv) count(sql string, args ...any) int {
	b.t.Helper()
	var n int
	require.NoError(b.t, b.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// opsNotes counts ops alert messages of one kind of issue, per channel.
func (b *bookingEnv) opsNotes(kind, channel string) int {
	b.t.Helper()
	return b.count("SELECT count(*) FROM notifications WHERE kind = 'ops_alert' AND data->>'alert_kind' = $1 AND channel = $2", kind, channel)
}

func (b *bookingEnv) openAlerts(kind string) int {
	b.t.Helper()
	return b.count("SELECT count(*) FROM ops_alerts WHERE kind = $1 AND resolved_at IS NULL", kind)
}

// twoAdmins: one with an email and a phone app, one with only a phone number.
func (b *bookingEnv) twoAdmins() session {
	b.t.Helper()
	first := b.busAdmin()
	b.exec("UPDATE users SET email = 'ops@example.com' WHERE role = 'admin'")
	b.exec(`INSERT INTO user_devices (user_id, expo_push_token, platform)
		SELECT id, 'ExponentPushToken[ops]', 'android' FROM users WHERE role = 'admin'`)
	b.busAdmin()
	return first
}

// stuckOrder pays for a bus ticket whose outcome stays unknown.
func (b *bookingEnv) stuckOrder(u session) (held, busOrder) {
	b.t.Helper()
	r, h := b.busHold(u, b.pickBus(1).body())
	require.Equal(b.t, 201, r.Code, string(r.Raw))
	b.busMock.SetFaults(bus.Faults{Confirm: "unknown_before", StatusError: true})
	b.pay(u, h)
	b.drainJobs()
	b.busMock.SetFaults(bus.Faults{})
	o := b.busOrderOf(h.bookingID)
	require.Equal(b.t, "needs_attention", o.Status)
	return h, o
}

func TestAlertNeedsAttention(t *testing.T) {
	b := newBookingEnv(t, nil)
	adm := b.twoAdmins()
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	h, o := b.stuckOrder(u)

	// Every admin, on the channels they have.
	assert.Equal(t, 2, b.opsNotes("needs_attention", "sms"))
	assert.Equal(t, 1, b.opsNotes("needs_attention", "email"))
	assert.Equal(t, 1, b.opsNotes("needs_attention", "push"))
	// The DLT template variables: short enough to be delivered (30 characters each).
	assert.Equal(t, 2, b.count(`SELECT count(*) FROM notifications WHERE kind = 'ops_alert' AND channel = 'sms'
		AND data->>'alert_state' = 'new' AND data->>'alert_issue' = 'booking needs attention' AND data->>'alert_ref' = $1`, h.code))
	assert.Zero(t, b.count(`SELECT count(*) FROM notifications n, jsonb_each_text(n.data) v
		WHERE n.kind = 'ops_alert' AND v.key IN ('alert_state', 'alert_issue', 'alert_ref') AND length(v.value) NOT BETWEEN 1 AND 30`))
	r := b.do("GET", "/api/v1/admin/alerts/count", nil, bearer(adm.Access))
	assert.EqualValues(t, 1, r.Body["open"])
	r = b.do("GET", "/api/v1/admin/alerts", nil, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	a := r.Body["alerts"].([]any)[0].(map[string]any)
	assert.Contains(t, a["title"], h.code)
	assert.Equal(t, h.code, a["booking_code"])
	assert.Equal(t, 403, b.do("GET", "/api/v1/admin/alerts", nil, bearer(u.Access)).Code, "admins only")

	// It closes itself: no manual close.
	r = b.do("POST", "/api/v1/admin/alerts/"+a["id"].(string)+"/resolve", map[string]any{"note": "seen it"}, bearer(adm.Access))
	assert.Equal(t, 409, r.Code)

	// Not reminded before 30 minutes; once after; never twice.
	require.NoError(t, b.svc.RemindOpenAlerts(ctx))
	assert.Equal(t, 2, b.opsNotes("needs_attention", "sms"))
	b.exec("UPDATE ops_alerts SET opened_at = now() - interval '31 minutes'")
	require.NoError(t, b.svc.RemindOpenAlerts(ctx))
	require.NoError(t, b.svc.RemindOpenAlerts(ctx))
	assert.Equal(t, 4, b.opsNotes("needs_attention", "sms"), "one reminder each")
	assert.Equal(t, 2, b.count("SELECT count(*) FROM notifications WHERE kind = 'ops_alert' AND channel = 'sms' AND title LIKE 'Still open: %'"))

	// Settling the order closes the alert.
	r = b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "refund", "note": "no ticket at supplier"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Zero(t, b.openAlerts("needs_attention"))
	assert.EqualValues(t, 0, b.do("GET", "/api/v1/admin/alerts/count", nil, bearer(adm.Access)).Body["open"])

	// A resolved alert is never reminded; another booking gets its own alert.
	_, _ = b.stuckOrder(u)
	assert.Equal(t, 6, b.opsNotes("needs_attention", "sms"))
	b.exec("UPDATE ops_alerts SET resolved_at = now(), opened_at = now() - interval '31 minutes' WHERE resolved_at IS NULL")
	require.NoError(t, b.svc.RemindOpenAlerts(ctx))
	assert.Equal(t, 6, b.opsNotes("needs_attention", "sms"))
}

func TestAlertWalletLow(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.WalletMinBalancePaise = 500000 })
	adm := b.twoAdmins()
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()

	require.NoError(t, b.svc.CheckWallet(ctx))
	assert.Zero(t, b.openAlerts("wallet_low"), "healthy")

	// Above the minimum, but this ticket would take it below: refused and alerted.
	require.NoError(t, b.busMock.SetBalance(ctx, 500100))
	p := b.pickBus(1)
	r, _ := b.busHold(u, p.body())
	require.Equal(t, 503, r.Code, string(r.Raw))
	assert.Equal(t, 1, b.openAlerts("wallet_low"))
	assert.Equal(t, 2, b.opsNotes("wallet_low", "sms"))

	// The periodic check neither closes it (the ticket still wouldn't fit)
	// nor alerts again; nor does the balance dropping further.
	require.NoError(t, b.svc.CheckWallet(ctx))
	require.NoError(t, b.busMock.SetBalance(ctx, 1000))
	require.NoError(t, b.svc.CheckWallet(ctx))
	require.NoError(t, b.svc.CheckWallet(ctx))
	assert.Equal(t, 1, b.openAlerts("wallet_low"))
	assert.Equal(t, 2, b.opsNotes("wallet_low", "sms"), "told once")

	// A top-up closes it; the next drop is a new issue.
	r = b.do("POST", "/api/v1/admin/travel/wallet/topups", map[string]any{"amount_paise": 50_000_00, "note": "NEFT 123"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Zero(t, b.openAlerts("wallet_low"))
	require.NoError(t, b.busMock.SetBalance(ctx, 1000))
	require.NoError(t, b.svc.CheckWallet(ctx))
	assert.Equal(t, 1, b.openAlerts("wallet_low"))
	assert.Equal(t, 4, b.opsNotes("wallet_low", "sms"))
}

func TestAlertReconciliationMismatch(t *testing.T) {
	b := newBookingEnv(t, nil)
	adm := b.twoAdmins()
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()

	// Settled by reconciliation itself: admins are told, nothing stays open.
	h, _ := b.busBook(u, 1)
	require.NoError(t, b.busMock.OperatorCancel(ctx, b.busOrderOf(h.bookingID).BlockKey))
	_, err := b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	_, err = b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, b.opsNotes("recon_mismatch", "sms"))
	assert.Zero(t, b.openAlerts("recon_mismatch"))

	// We refunded, but the supplier has a live ticket: only a person can fix it.
	h2, o2 := b.stuckOrder(u)
	r := b.do("POST", "/api/v1/admin/travel/orders/"+o2.ID+"/resolve", map[string]any{"action": "refund", "note": "looked unticketed"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	_, err = b.busMock.Confirm(ctx, o2.BlockKey)
	require.NoError(t, err)
	for range 3 {
		_, err = b.svc.ReconcileTravel(ctx)
		require.NoError(t, err)
	}
	assert.Equal(t, 1, b.openAlerts("recon_mismatch"))
	assert.Equal(t, 4, b.opsNotes("recon_mismatch", "sms"), "told once however often it runs")

	var id string
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT id::text FROM ops_alerts WHERE kind = 'recon_mismatch' AND resolved_at IS NULL").Scan(&id))
	assert.Equal(t, 400, b.do("POST", "/api/v1/admin/alerts/"+id+"/resolve", map[string]any{}, bearer(adm.Access)).Code, "a note is required")
	r = b.do("POST", "/api/v1/admin/alerts/"+id+"/resolve", map[string]any{"note": "cancelled at the supplier"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Contains(t, b.dbText("audit_log"), "ops_alert.resolve")
	assert.Equal(t, 409, b.do("POST", "/api/v1/admin/alerts/"+id+"/resolve", map[string]any{"note": "again"}, bearer(adm.Access)).Code)
	_, err = b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Zero(t, b.openAlerts("recon_mismatch"), "closed by an admin: not raised again for the same order")
	assert.Equal(t, "cancelled", b.booking(u, h2.bookingID)["status"])
}

// A ticket we show as confirmed that the supplier doesn't have: an admin
// decides, and a refund really refunds the customer.
func TestConfirmedTicketLostAtSupplier(t *testing.T) {
	b := newBookingEnv(t, nil)
	adm := b.twoAdmins()
	u := b.login(testutil.RandomPhone())
	ctx := context.Background()
	h, _ := b.busBook(u, 1)
	o := b.busOrderOf(h.bookingID)
	b.exec("UPDATE travel_orders SET block_key = 'lost-' || block_key WHERE id = $1", o.ID)
	_, err := b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Equal(t, "needs_attention", b.busOrderOf(h.bookingID).Status)
	assert.Equal(t, 1, b.openAlerts("needs_attention"))
	assert.Zero(t, b.opsNotes("recon_mismatch", "sms"), "one alert for one issue")

	// The next run doesn't refund behind the admin's back.
	b.exec("UPDATE travel_orders SET updated_at = now() - interval '11 minutes' WHERE id = $1", o.ID)
	_, err = b.svc.ReconcileTravel(ctx)
	require.NoError(t, err)
	assert.Equal(t, "confirmed", b.booking(u, h.bookingID)["status"])
	assert.Empty(t, b.refunds(h.bookingID))

	r := b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "refund", "note": "operator has no such ticket"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	b.drainJobs()
	assert.Equal(t, "cancelled", b.booking(u, h.bookingID)["status"])
	assert.Len(t, b.refunds(h.bookingID), 1, "refunded in full")
	assert.Zero(t, b.openAlerts("needs_attention"))
}

// An admin confirming a ticket that was already shown as confirmed, and a
// late ticket on a cancelled booking (used to wait on its own row lock).
func TestLateSupplierAnswers(t *testing.T) {
	b := newBookingEnv(t, nil)
	adm := b.twoAdmins()
	u := b.login(testutil.RandomPhone())
	h, _ := b.busBook(u, 1)
	o := b.busOrderOf(h.bookingID)
	b.exec("UPDATE travel_orders SET status = 'needs_attention' WHERE id = $1", o.ID)
	r := b.do("POST", "/api/v1/admin/travel/orders/"+o.ID+"/resolve", map[string]any{"action": "confirm", "ticket_ref": "MKT1", "note": "ticket is fine"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "confirmed", b.busOrderOf(h.bookingID).Status)
	assert.Equal(t, 1, b.count("SELECT count(*) FROM wallet_ledger WHERE order_id = $1", o.ID))

	h2, o2 := b.stuckOrder(u)
	b.exec("UPDATE bookings SET status = 'cancelled', cancel_reason = 'admin' WHERE id = $1", h2.bookingID)
	r = b.do("POST", "/api/v1/admin/travel/orders/"+o2.ID+"/resolve", map[string]any{"action": "confirm", "ticket_ref": "MKT2", "note": "late answer"}, bearer(adm.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "needs_attention", b.busOrderOf(h2.bookingID).Status)
	a, err := db.New(b.pool).GetTravelOrder(context.Background(), uuid.MustParse(o2.ID))
	require.NoError(t, err)
	assert.Contains(t, *a.AttentionReason, "cancel the ticket at the supplier")
}

// The fault switch is a route of its own, off unless DEV_FAULT_INJECTION is on.
func TestDevFaultSwitch(t *testing.T) {
	off := newBookingEnv(t, nil)
	u := off.login(testutil.RandomPhone())
	body := map[string]any{"confirm": "reject", "balance_paise": 1234}
	assert.Equal(t, 404, off.do("POST", "/api/v1/dev/bus/faults", body, bearer(u.Access)).Code)

	on := newBookingEnv(t, func(c *config.Config) { c.DevFaultInjection = true })
	on.busMock.Shared = true
	u = on.login(testutil.RandomPhone())
	assert.Equal(t, 401, on.do("POST", "/api/v1/dev/bus/faults", body, nil).Code)
	r := on.do("POST", "/api/v1/dev/bus/faults", body, bearer(u.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	bal, err := on.busMock.Balance(context.Background())
	require.NoError(t, err)
	assert.EqualValues(t, 1234, bal)
	r = on.do("POST", "/api/v1/dev/bus/faults", map[string]any{"balance_paise": 200_000_00}, bearer(u.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
}
