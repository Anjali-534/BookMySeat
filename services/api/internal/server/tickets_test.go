package server_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
	"github.com/Anjali-534/bookmyseat/services/api/internal/server"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
	"github.com/Anjali-534/bookmyseat/services/api/internal/tickets"
)

func (b *bookingEnv) checkin(s session, partnerID string, body map[string]any) map[string]any {
	b.t.Helper()
	r := b.do("POST", "/api/v1/partner/"+partnerID+"/checkin", body, bearer(s.Access))
	require.Equal(b.t, 200, r.Code, string(r.Raw))
	return r.Body
}

func ticketsOf(t *testing.T, bk map[string]any) []map[string]any {
	t.Helper()
	raw := bk["tickets"].([]any)
	out := make([]map[string]any, len(raw))
	for i, r := range raw {
		out[i] = r.(map[string]any)
	}
	return out
}

func TestQRCheckin(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	signer := server.QRSigner(b.cfg)
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"], f.seats["A2"])
	b.pay(u, h)

	// One compact QR per seat: 114 base64url characters, about a third of the old token.
	tks := ticketsOf(t, b.booking(u, h.bookingID))
	require.Len(t, tks, 2)
	tokA1, _ := tks[0]["qr_token"].(string)
	tokA2, _ := tks[1]["qr_token"].(string)
	assert.Equal(t, "A1", tks[0]["seat_label"])
	assert.Len(t, tokA1, 114)
	assert.NotEqual(t, tokA1, tokA2)

	// Show is 3 hours out; if that's tomorrow in IST the gate says so.
	if time.Now().Add(3*time.Hour).In(time.FixedZone("IST", 19800)).Day() != time.Now().In(time.FixedZone("IST", 19800)).Day() {
		assert.Equal(t, "wrong_show_date", b.checkin(f.owner, f.partnerID, map[string]any{"code": tokA1})["result"])
	}
	b.exec("UPDATE shows SET starts_at = now() + interval '2 days', ends_at = now() + interval '2 days 3 hours' WHERE id = $1", f.showID)
	r := b.checkin(f.owner, f.partnerID, map[string]any{"code": tokA1})
	assert.Equal(t, "wrong_show_date", r["result"])
	b.showToday(f.showID)

	// Tampered, foreign or old-format QRs fail the signature check before any lookup.
	flip := []byte(tokA1)
	if flip[60] != 'A' { // char 60 is inside the signature (bytes 21-84)
		flip[60] = 'A'
	} else {
		flip[60] = 'B'
	}
	for name, bad := range map[string]string{
		"tampered":      string(flip),
		"old T1 format": "T1.eyJiIjoiMDAwMDAwMDAtMDAwMC0wMDAwLTAwMDAtMDAwMDAwMDAwMDAwIn0.AAAA",
		"other key":     mustSigner(t, 9).Sign(uuid.MustParse(tks[0]["ticket_id"].(string)), time.Now().Add(time.Hour)),
	} {
		assert.Equal(t, "invalid", b.checkin(f.owner, f.partnerID, map[string]any{"code": bad})["result"], name)
	}
	// Correctly signed, but no such ticket / expired.
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": signer.Sign(uuid.New(), time.Now().Add(time.Hour))})
	assert.Equal(t, "invalid", r["result"])
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": signer.Sign(uuid.MustParse(tks[0]["ticket_id"].(string)), time.Now().Add(-time.Minute))})
	assert.Equal(t, "invalid", r["result"])
	assert.Contains(t, r["message"], "expired")

	// Another partner's gate: wrong venue, and nothing about the ticket is revealed.
	stranger := b.login(testutil.RandomPhone())
	pr := b.do("POST", "/api/v1/partners", partnerBody("Rival Screens"), b.idem(stranger))
	other := pr.Body["partner"].(map[string]any)["id"].(string)
	r = b.checkin(stranger, other, map[string]any{"code": tokA1})
	assert.Equal(t, "wrong_venue", r["result"])
	assert.Nil(t, r["booking"])

	// Gate set to a different venue of the same partner.
	vr := b.do("POST", "/api/v1/partner/"+f.partnerID+"/venues", map[string]any{"city_id": f.cityID, "name": "Testplex Annexe"}, bearer(f.owner.Access))
	require.Equal(t, 201, vr.Code, string(vr.Raw))
	annexe := vr.Body["venue"].(map[string]any)["id"].(string)
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": tokA1, "venue_id": annexe})
	assert.Equal(t, "wrong_venue", r["result"])
	assert.Contains(t, r["message"], "Testplex Mall")

	// Eight gates scan seat A1's QR at once: exactly one admits.
	staff := make([]session, 8)
	for i := range staff {
		staff[i] = b.login(testutil.RandomPhone())
		b.exec("INSERT INTO partner_users (partner_id, user_id, role) VALUES ($1, $2, 'gate_staff')", f.partnerID, staff[i].UserID)
	}
	results := make([]string, len(staff))
	var wg sync.WaitGroup
	for i := range staff {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			resp := b.do("POST", "/api/v1/partner/"+f.partnerID+"/checkin", map[string]any{"code": tokA1}, bearer(staff[i].Access))
			results[i], _ = resp.Body["result"].(string)
		}(i)
	}
	wg.Wait()
	valid := 0
	for _, res := range results {
		if res == "valid" {
			valid++
		} else {
			assert.Equal(t, "already_used", res)
		}
	}
	assert.Equal(t, 1, valid, "results: %v", results)
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": tokA1})
	assert.Equal(t, "already_used", r["result"])
	assert.Regexp(t, `^Seat A1 already used at \d{1,2}:\d{2} [AP]M$`, r["message"])

	// Seat A2 is still valid: only A1 was admitted.
	got := b.booking(u, h.bookingID)
	assert.Equal(t, "valid", got["ticket_status"])
	tks = ticketsOf(t, got)
	assert.Equal(t, "used", tks[0]["status"])
	assert.NotNil(t, tks[0]["checked_in_at"])
	assert.Equal(t, "valid", tks[1]["status"])
	assert.NotNil(t, got["checked_in_at"], "first scan is recorded on the booking (blocks cancellation)")

	// Typed booking code (manual fallback): first the seats still valid (A2), then Confirm.
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code})
	assert.Equal(t, "confirm", r["result"])
	assert.Equal(t, "Admit 1 · A2", r["message"])
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code, "ticket_ids": ticketIDs(r)})
	assert.Equal(t, "valid", r["result"])
	assert.Equal(t, "Admit 1 · A2", r["message"])
	assert.Equal(t, "already_used", b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code})["result"])
	assert.Equal(t, "already_used", b.checkin(f.owner, f.partnerID, map[string]any{"code": tokA2})["result"])
	assert.Equal(t, "used", b.booking(u, h.bookingID)["ticket_status"], "every seat scanned")

	// A cancelled booking's QRs are void: no tokens served, and old copies are refused.
	_, h2 := b.hold(u, f.showID, f.seats["B1"], f.seats["B2"])
	b.pay(u, h2)
	tokB1 := ticketsOf(t, b.booking(u, h2.bookingID))[0]["qr_token"].(string)
	b.exec("UPDATE shows SET starts_at = now() + interval '1 day', ends_at = now() + interval '1 day 3 hours' WHERE id = $1", f.showID)
	require.Equal(t, 200, b.do("POST", "/api/v1/bookings/"+h2.bookingID+"/cancel", nil, b.idem(u)).Code)
	for _, tk := range ticketsOf(t, b.booking(u, h2.bookingID)) {
		assert.Equal(t, "void", tk["status"])
		assert.Nil(t, tk["qr_token"])
	}
	b.showToday(f.showID)
	for _, code := range []string{tokB1, h2.code} {
		r = b.checkin(f.owner, f.partnerID, map[string]any{"code": code})
		assert.Equal(t, "invalid", r["result"])
		assert.Contains(t, r["message"], "cancelled")
	}
}

// ticketIDs returns the ticket ids listed in a "confirm" response.
func ticketIDs(r map[string]any) []string {
	var ids []string
	for _, tk := range r["tickets"].([]any) {
		ids = append(ids, tk.(map[string]any)["ticket_id"].(string))
	}
	return ids
}

// Typed booking code: the first call only lists the seats; Confirm admits
// exactly those, and a seat scanned by QR in between is not admitted twice.
func TestTypedCodeConfirmAdmitsListedSeatsOnly(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	b.showToday(f.showID)
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"], f.seats["A2"], f.seats["A3"])
	b.pay(u, h)
	_, other := b.hold(u, f.showID, f.seats["B1"])
	b.pay(u, other)
	seatState := func(bookingID string) map[string]string {
		out := map[string]string{}
		for _, tk := range ticketsOf(t, b.booking(u, bookingID)) {
			out[tk["seat_label"].(string)] = tk["status"].(string)
		}
		return out
	}

	// Step 1 lists the seats and admits nothing (not even when asked twice).
	r := b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code})
	assert.Equal(t, "confirm", r["result"])
	assert.Equal(t, "Admit 3 · A1, A2, A3", r["message"])
	listed := ticketIDs(r)
	require.Len(t, listed, 3)
	assert.Equal(t, "confirm", b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code})["result"])
	assert.Equal(t, map[string]string{"A1": "valid", "A2": "valid", "A3": "valid"}, seatState(h.bookingID))

	// Meanwhile another gate scans A2's QR.
	tks := ticketsOf(t, b.booking(u, h.bookingID))
	require.Equal(t, "A2", tks[1]["seat_label"])
	require.Equal(t, "valid", b.checkin(f.owner, f.partnerID, map[string]any{"code": tks[1]["qr_token"]})["result"])
	var a2At time.Time
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT checked_in_at FROM booking_items WHERE id = $1", tks[1]["ticket_id"]).Scan(&a2At))

	// Confirm with the listed seats (plus a seat of another booking, which must
	// be ignored): only A1 and A3 are admitted; A2 keeps its first scan.
	otherSeat := ticketsOf(t, b.booking(u, other.bookingID))[0]["ticket_id"].(string)
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code, "ticket_ids": append(listed, otherSeat)})
	assert.Equal(t, "valid", r["result"])
	assert.Equal(t, "Admit 2 · A1, A3 (A2 already scanned)", r["message"])
	assert.EqualValues(t, 2, r["booking"].(map[string]any)["seat_count"])
	assert.Equal(t, map[string]string{"A1": "used", "A2": "used", "A3": "used"}, seatState(h.bookingID))
	assert.Equal(t, map[string]string{"B1": "valid"}, seatState(other.bookingID), "another booking's seat is never admitted")
	var a2Again time.Time
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT checked_in_at FROM booking_items WHERE id = $1", tks[1]["ticket_id"]).Scan(&a2Again))
	assert.True(t, a2At.Equal(a2Again), "A2 was not admitted a second time")

	// Confirming again admits nothing.
	r = b.checkin(f.owner, f.partnerID, map[string]any{"code": h.code, "ticket_ids": listed})
	assert.Equal(t, "already_used", r["result"])
}

func mustSigner(t *testing.T, b byte) *tickets.Signer {
	t.Helper()
	s, err := tickets.NewSigner(bytes.Repeat([]byte{b}, 32))
	require.NoError(t, err)
	return s
}

func TestNotificationsOutbox(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	u := b.login(testutil.RandomPhone())
	const good, dead = "ExponentPushToken[good-device-0001]", "ExponentPushToken[dead-device-0002]"
	for _, tok := range []string{good, dead} {
		r := b.do("POST", "/api/v1/me/devices", map[string]any{"platform": "android", "expo_push_token": tok}, bearer(u.Access))
		require.Equal(t, 200, r.Code, string(r.Raw))
	}
	fake := &notify.Fake{Unregistered: map[string]bool{dead: true}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := notify.NewDispatcher(b.pool, fake, notify.LogSMS{Log: log}, notify.LogEmail{Log: log}, log)
	d.StillRelevant = b.svc.ReminderStillRelevant
	ctx := context.Background()

	_, h := b.hold(u, f.showID, f.seats["A3"])
	b.pay(u, h)
	require.NoError(t, d.Run(ctx))

	kindsOf := func(bookingID string) map[string]string {
		rows, err := b.pool.Query(ctx, "SELECT kind || '/' || channel, status FROM notifications WHERE booking_id = $1", bookingID)
		require.NoError(t, err)
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, s string
			require.NoError(t, rows.Scan(&k, &s))
			out[k] = s
		}
		return out
	}
	kinds := func() map[string]string { return kindsOf(h.bookingID) }
	k := kinds()
	assert.Equal(t, "sent", k["booking_confirmed/push"])
	assert.Equal(t, "sent", k["booking_confirmed/sms"])
	assert.Equal(t, "pending", k["show_reminder/push"], "reminder waits until 2h before the show")
	require.Len(t, fake.Sent, 1, "only the registered device gets it")
	assert.Equal(t, good, fake.Sent[0].To)
	assert.Contains(t, fake.Sent[0].Title, "Booking confirmed")
	assert.Equal(t, h.bookingID, fake.Sent[0].Data["booking_id"])
	_, hasPhone := fake.Sent[0].Data["phone"]
	assert.False(t, hasPhone, "phone number never goes into a push payload")
	var devices int
	require.NoError(t, b.pool.QueryRow(ctx, "SELECT count(*) FROM user_devices WHERE user_id = $1", u.UserID).Scan(&devices))
	assert.Equal(t, 1, devices, "DeviceNotRegistered token was removed")

	// Reminder fires once due.
	b.exec("UPDATE notifications SET send_after = now() - interval '1 second' WHERE booking_id = $1 AND kind = 'show_reminder'", h.bookingID)
	require.NoError(t, d.Run(ctx))
	assert.Equal(t, "sent", kinds()["show_reminder/push"])
	assert.Contains(t, fake.Sent[len(fake.Sent)-1].Title, "starts in 2 hours")

	// Cancel → cancelled push, then refund processed push (worker).
	_, h2 := b.hold(u, f.showID, f.seats["A4"])
	b.pay(u, h2)
	require.Equal(t, 200, b.do("POST", "/api/v1/bookings/"+h2.bookingID+"/cancel", nil, b.idem(u)).Code)
	b.drainJobs()
	require.NoError(t, d.Run(ctx))
	got := kindsOf(h2.bookingID)
	assert.Equal(t, "skipped", got["show_reminder/push"], "reminder for a cancelled booking never goes out")
	assert.Equal(t, "sent", got["booking_cancelled/push"])
	assert.Equal(t, "sent", got["refund_processed/push"])
	assert.Equal(t, "sent", got["refund_processed/sms"])

	// Running again sends nothing twice.
	n := len(fake.Sent)
	require.NoError(t, d.Run(ctx))
	assert.Len(t, fake.Sent, n)

	// Logout path: unregister stops pushes.
	r := b.do("DELETE", "/api/v1/me/devices", map[string]any{"expo_push_token": good}, bearer(u.Access))
	assert.Equal(t, 204, r.Code)
}

func TestAdminSetsPartnerTerms(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.setupShow()
	r := b.do("GET", "/api/v1/partner/"+f.partnerID, nil, bearer(f.owner.Access))
	assert.EqualValues(t, 500, r.Body["partner"].(map[string]any)["commission_bps"], "new partners default to 5%")

	r = b.do("PUT", "/api/v1/admin/partners/"+f.partnerID+"/terms", map[string]any{"commission_bps": 750}, bearer(f.owner.Access))
	assert.Equal(t, 403, r.Code, "partners can't set their own terms")
	r = b.do("PUT", "/api/v1/admin/partners/"+f.partnerID+"/terms", map[string]any{"commission_bps": 750}, bearer(f.admin.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = b.do("PUT", "/api/v1/admin/partners/"+f.partnerID+"/terms", map[string]any{"commission_bps": 5000}, bearer(f.admin.Access))
	assert.Equal(t, 400, r.Code, "commission is capped at 30%")

	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h)
	var commission int64
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT commission_paise FROM bookings WHERE id = $1", h.bookingID).Scan(&commission))
	assert.EqualValues(t, 1500, commission, "7.5% of taxable ₹200")

	// Show prices carry the GST split.
	r = b.do("GET", "/api/v1/shows/"+f.showID, nil, nil)
	p := r.Body["prices"].([]any)[0].(map[string]any)
	assert.EqualValues(t, 23600, p["price_paise"])
	assert.EqualValues(t, 20000, p["taxable_paise"])
	assert.EqualValues(t, 3600, p["gst_paise"])
	assert.EqualValues(t, 1800, p["gst_rate_bps"])
}

func TestTDSBaseInclGSTConfig(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.TDSBase = "incl_gst" })
	f := b.setupShow()
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h)
	var tds, tcs int64
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT tds_paise, tcs_paise FROM bookings WHERE id = $1", h.bookingID).Scan(&tds, &tcs))
	assert.EqualValues(t, 24, tds, "0.1% of ₹236 incl. GST")
	assert.EqualValues(t, 100, tcs, "TCS stays on the value excluding GST")
}
