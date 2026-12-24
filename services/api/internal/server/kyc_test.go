package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
)

// dbText dumps every column of the given tables as text, to search for
// values that must never be stored in the clear.
func (b *bookingEnv) dbText(tables ...string) string {
	b.t.Helper()
	var sb strings.Builder
	for _, tbl := range tables {
		var s *string
		require.NoError(b.t, b.pool.QueryRow(context.Background(), "SELECT string_agg(t::text, E'\\n') FROM "+tbl+" t").Scan(&s))
		if s != nil {
			sb.WriteString(*s)
		}
	}
	return sb.String()
}

func TestKYCOwnerOnlyAndNoFullValuesAnywhere(t *testing.T) {
	b := newBookingEnv(t, nil)
	f := b.newPartner("Vault Events")
	base := "/api/v1/partner/" + f.partnerID
	manager, gate := b.login(testutil.RandomPhone()), b.login(testutil.RandomPhone())
	b.exec("INSERT INTO partner_users (partner_id, user_id, role) VALUES ($1, $2, 'partner_manager'), ($1, $3, 'gate_staff')", f.partnerID, manager.UserID, gate.UserID)

	kycBody := map[string]any{"legal_name": "Vault Events LLP", "pan": testPAN, "legal_address": "Unit 4, Sector 2, Test City"}
	bankBody := map[string]any{"holder_name": "Vault Events LLP", "account_number": testAccount, "ifsc": "TEST0001234"}
	for _, s := range []session{manager, gate} {
		assert.Equal(t, 403, b.do("GET", base+"/kyc", nil, bearer(s.Access)).Code)
		assert.Equal(t, 403, b.do("PUT", base+"/kyc", kycBody, bearer(s.Access)).Code)
		assert.Equal(t, 403, b.do("POST", base+"/bank-accounts", bankBody, bearer(s.Access)).Code)
	}

	var seen strings.Builder
	keep := func(r resp) resp { seen.Write(r.Raw); return r }

	r := keep(b.do("GET", base+"/kyc", nil, bearer(f.owner.Access)))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Nil(t, r.Body["kyc"])

	// Validation.
	bad := map[string]any{"legal_name": "Vault Events LLP", "pan": "ABCDE12345", "legal_address": "Unit 4, Sector 2, Test City"}
	assert.Equal(t, 400, b.do("PUT", base+"/kyc", bad, bearer(f.owner.Access)).Code)
	bad = map[string]any{"legal_name": "Vault Events LLP", "pan": testPAN, "gstin": "00AAACT1234K1Z5", "legal_address": "Unit 4, Sector 2, Test City"}
	assert.Equal(t, "gstin_invalid", b.do("PUT", base+"/kyc", bad, bearer(f.owner.Access)).errCode(), "state code 00")
	bad["gstin"] = "07ZZZZZ9999Z1Z5"
	assert.Equal(t, "gstin_invalid", b.do("PUT", base+"/kyc", bad, bearer(f.owner.Access)).errCode(), "PAN mismatch")

	// Lower case with spaces is normalised.
	kycBody["pan"] = strings.ToLower(testPAN[:5]) + " " + testPAN[5:]
	r = keep(b.do("PUT", base+"/kyc", kycBody, bearer(f.owner.Access)))
	require.Equal(t, 200, r.Code, string(r.Raw))
	k := r.Body["kyc"].(map[string]any)
	assert.Equal(t, testPAN[6:], k["pan_last4"])
	assert.Equal(t, "submitted", k["status"])

	// Empty PAN on a later edit keeps the one on file.
	r = keep(b.do("PUT", base+"/kyc", map[string]any{"legal_name": "Vault Events LLP", "legal_address": "Unit 5, Sector 2, Test City"}, bearer(f.owner.Access)))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, testPAN[6:], r.Body["kyc"].(map[string]any)["pan_last4"])

	assert.Equal(t, "ifsc_invalid", b.do("POST", base+"/bank-accounts", map[string]any{"holder_name": "Vault", "account_number": testAccount, "ifsc": "BAD"}, bearer(f.owner.Access)).errCode())
	r = keep(b.do("POST", base+"/bank-accounts", bankBody, bearer(f.owner.Access)))
	require.Equal(t, 201, r.Code, string(r.Raw))
	accts := r.Body["bank_accounts"].([]any)
	require.Len(t, accts, 1)
	acct := accts[0].(map[string]any)
	assert.Equal(t, testAccount[len(testAccount)-4:], acct["account_last4"])
	assert.Equal(t, true, acct["is_primary"])

	// Admin review.
	adm := bearer(f.admin.Access)
	r = keep(b.do("GET", "/api/v1/admin/partners/"+f.partnerID+"/kyc", nil, adm))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "reason_required", b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/kyc", map[string]any{"action": "reject"}, adm).errCode())
	r = keep(b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/kyc", map[string]any{"action": "reject", "reason": "PAN card image unreadable"}, adm))
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = keep(b.do("GET", base+"/kyc", nil, bearer(f.owner.Access)))
	k = r.Body["kyc"].(map[string]any)
	assert.Equal(t, "rejected", k["status"])
	assert.Equal(t, "PAN card image unreadable", k["reject_reason"])
	r = keep(b.do("PUT", base+"/kyc", kycBody, bearer(f.owner.Access)))
	assert.Equal(t, "submitted", r.Body["kyc"].(map[string]any)["status"])
	r = keep(b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/kyc", map[string]any{"action": "approve"}, adm))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "verified", r.Body["kyc"].(map[string]any)["status"])
	keep(b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/bank/verify", nil, adm))

	// Crawl the other partner/admin views too.
	for _, p := range []string{base, "/api/v1/partner/memberships"} {
		keep(b.do("GET", p, nil, bearer(f.owner.Access)))
	}
	keep(b.do("GET", "/api/v1/admin/partners", nil, adm))

	all := seen.String()
	require.NotEmpty(t, all)
	assert.Contains(t, all, testPAN[6:], "last 4 is shown")
	for _, full := range []string{testPAN, testAccount} {
		assert.NotContains(t, all, full, "an API response carried a full value")
		assert.NotContains(t, b.dbText("audit_log", "notifications", "jobs"), full, "full value in audit/notify/jobs")
	}
	// The encrypted columns don't hold the plaintext.
	assert.NotContains(t, b.dbText("partner_kyc", "partner_bank_accounts"), testPAN)
	assert.NotContains(t, b.dbText("partner_kyc", "partner_bank_accounts"), testAccount)
}

func TestBankChangeHoldsPayoutsUntilReverified(t *testing.T) {
	b := newBookingEnv(t, func(c *config.Config) { c.RazorpayRouteEnabled = true })
	f := b.setupShow()
	base := "/api/v1/partner/" + f.partnerID
	adm := bearer(f.admin.Access)
	r := b.do("PUT", "/api/v1/admin/partners/"+f.partnerID+"/payout", map[string]any{"razorpay_account_id": "acc_TestLinked0001"}, adm)
	require.Equal(t, 204, r.Code, string(r.Raw))
	payout := func() string {
		r := b.do("GET", base+"/kyc", nil, bearer(f.owner.Access))
		require.Equal(t, 200, r.Code, string(r.Raw))
		return r.Body["payout"].(map[string]any)["status"].(string)
	}
	notes := func() map[string]int {
		rows, err := b.pool.Query(context.Background(), "SELECT channel, count(*) FROM notifications WHERE kind = 'bank_details_changed' AND user_id = $1 GROUP BY channel", f.owner.UserID)
		require.NoError(t, err)
		defer rows.Close()
		out := map[string]int{}
		for rows.Next() {
			var ch string
			var n int
			require.NoError(t, rows.Scan(&ch, &n))
			out[ch] = n
		}
		return out
	}
	assert.Equal(t, "active", payout())

	// A customer buys a ticket (transfer created, on hold as usual).
	u := b.login(testutil.RandomPhone())
	_, h := b.hold(u, f.showID, f.seats["A1"])
	b.pay(u, h)
	b.drainJobs()

	// The owner adds a bank account: payouts go on hold, the owner is told.
	r = b.do("POST", base+"/bank-accounts", map[string]any{"holder_name": "Testplex Entertainment", "account_number": testAccount, "ifsc": "TEST0001234"}, bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	acctID := r.Body["bank_accounts"].([]any)[0].(map[string]any)["id"].(string)
	assert.Equal(t, "on_hold", payout())
	assert.Equal(t, map[string]int{"sms": 1, "email": 1}, notes())
	var auditData string
	require.NoError(t, b.pool.QueryRow(context.Background(),
		"SELECT data::text FROM audit_log WHERE entity_id = $1 AND action LIKE 'bank%' ORDER BY id DESC LIMIT 1", f.partnerID).Scan(&auditData))
	assert.Contains(t, auditData, testAccount[len(testAccount)-4:])
	assert.NotContains(t, auditData, testAccount)

	// The show ends: the settlement run skips this partner.
	b.exec("UPDATE shows SET starts_at = now() - interval '3 hours', ends_at = now() - interval '30 minutes' WHERE id = $1", f.showID)
	require.NoError(t, b.svc.CompleteShows(context.Background()))
	b.drainJobs()
	var settlements int
	require.NoError(t, b.pool.QueryRow(context.Background(), "SELECT count(*) FROM settlements WHERE partner_id = $1", f.partnerID).Scan(&settlements))
	assert.Equal(t, 0, settlements, "no settlement while payouts are on hold")
	_, _, released, _ := b.fake.Snapshot()
	assert.Empty(t, released, "no Route release while on hold")
	r = b.do("GET", "/api/v1/admin/partners", nil, adm)
	assert.Contains(t, string(r.Raw), "on_hold")

	// Admin re-verifies: the next run pays.
	r = b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/bank/verify", nil, adm)
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "active", payout())
	b.drainJobs()
	r = b.do("GET", base+"/settlements", nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	sts := r.Body["settlements"].([]any)
	require.Len(t, sts, 1)
	assert.Equal(t, "released", sts[0].(map[string]any)["status"])
	_, _, released, _ = b.fake.Snapshot()
	assert.Len(t, released, 1)

	// Every kind of change holds payouts again: edit, a second account, a primary switch.
	r = b.do("PUT", base+"/bank-accounts/"+acctID, map[string]any{"holder_name": "Testplex Entertainment Pvt Ltd", "ifsc": "TEST0005678"}, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "on_hold", payout())
	require.Equal(t, 200, b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/bank/verify", nil, adm).Code)

	r = b.do("POST", base+"/bank-accounts", map[string]any{"holder_name": "Testplex Second", "account_number": "999888777666", "ifsc": "TEST0009999", "make_primary": false}, bearer(f.owner.Access))
	require.Equal(t, 201, r.Code, string(r.Raw))
	assert.Equal(t, "on_hold", payout())
	var second string
	for _, a := range r.Body["bank_accounts"].([]any) {
		m := a.(map[string]any)
		if m["id"] != acctID {
			second = m["id"].(string)
			assert.Equal(t, false, m["is_primary"])
		}
	}
	require.Equal(t, 200, b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/bank/verify", nil, adm).Code)
	r = b.do("POST", base+"/bank-accounts/"+second+"/primary", nil, bearer(f.owner.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, "on_hold", payout())
	assert.Equal(t, map[string]int{"sms": 4, "email": 4}, notes())

	// Re-verifying with nothing pending is harmless.
	require.Equal(t, 200, b.do("POST", "/api/v1/admin/partners/"+f.partnerID+"/bank/verify", nil, adm).Code)
	b.drainJobs()
	_, _, released, _ = b.fake.Snapshot()
	assert.Len(t, released, 1, "nothing is paid twice")
}
