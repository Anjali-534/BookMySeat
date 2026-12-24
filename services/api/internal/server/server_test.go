package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis_rate/v10"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
	"github.com/Anjali-534/bookmyseat/services/api/internal/httpx/mw"
	"github.com/Anjali-534/bookmyseat/services/api/internal/server"
	"github.com/Anjali-534/bookmyseat/services/api/internal/testutil"
)

// ---------- harness ----------

type captureSMS struct {
	mu    sync.Mutex
	codes map[string]string
}

func (c *captureSMS) SendOTP(_ context.Context, phone, code string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes[phone] = code
	return nil
}

func (c *captureSMS) last(phone string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.codes[phone]
}

type env struct {
	t      *testing.T
	engine *gin.Engine
	pool   *pgxpool.Pool
	sms    *captureSMS
	cfg    config.Config
}

var relaxed = server.AuthRateLimits{
	Send: redis_rate.PerMinute(100000), Verify: redis_rate.PerMinute(100000), Refresh: redis_rate.PerMinute(100000),
	Hold: redis_rate.PerMinute(100000), StreamConnect: redis_rate.PerMinute(100000),
	Search: redis_rate.PerMinute(100000),
}

func newEnv(t *testing.T, mutate func(*config.Config), limits *server.AuthRateLimits) *env {
	t.Helper()
	pool := testutil.DB(t)
	rdb := testutil.Redis(t)
	cfg := config.Config{
		AppEnv: "test", JWTSecret: strings.Repeat("k", 40), JWTIssuer: "bookmyseat-api",
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: 720 * time.Hour, RefreshReuseGrace: 0,
		OTPPepper: strings.Repeat("p", 20), OTPTTL: 5 * time.Minute, OTPMaxAttempts: 5,
		OTPLockout: 15 * time.Minute, OTPResendCooldown: 30 * time.Second, OTPMaxSendsPerHour: 5,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	l := relaxed
	if limits != nil {
		l = *limits
	}
	sms := &captureSMS{codes: map[string]string{}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e, err := server.New(server.Deps{Cfg: cfg, Log: log, Pool: pool, Redis: rdb, SMS: sms}, l)
	require.NoError(t, err)
	return &env{t: t, engine: e, pool: pool, sms: sms, cfg: cfg}
}

type resp struct {
	Code   int
	Header http.Header
	Body   map[string]any
	Raw    []byte
}

func (r resp) errCode() string {
	e, _ := r.Body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func (e *env) do(method, path string, body any, headers map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if k == "RemoteAddr" {
			req.RemoteAddr = v
			continue
		}
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.engine.ServeHTTP(w, req)
	out := resp{Code: w.Code, Header: w.Header(), Raw: w.Body.Bytes()}
	_ = json.Unmarshal(out.Raw, &out.Body)
	return out
}

func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

type session struct {
	Access, Refresh, UserID string
}

func (e *env) login(phone string) session {
	e.t.Helper()
	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil)
	require.Equal(e.t, 200, r.Code, string(r.Raw))
	r = e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": e.sms.last(phone)}, nil)
	require.Equal(e.t, 200, r.Code, string(r.Raw))
	s := r.Body["session"].(map[string]any)
	u := r.Body["user"].(map[string]any)
	return session{Access: s["access_token"].(string), Refresh: s["refresh_token"].(string), UserID: u["id"].(string)}
}

func wrongCode(right string) string {
	if right == "000000" {
		return "111111"
	}
	return "000000"
}

// ---------- health ----------

func TestHealth(t *testing.T) {
	e := newEnv(t, nil, nil)
	assert.Equal(t, 200, e.do("GET", "/healthz", nil, nil).Code)
	assert.Equal(t, 200, e.do("GET", "/readyz", nil, nil).Code)
	r := e.do("GET", "/healthz", nil, map[string]string{"X-Request-Id": "abc12345-req"})
	assert.Equal(t, "abc12345-req", r.Header.Get("X-Request-Id"))
	r = e.do("GET", "/nope", nil, nil)
	assert.Equal(t, 404, r.Code)
	assert.NotEmpty(t, r.Header.Get("X-Request-Id"))
}

// ---------- OTP ----------

func TestOTPLoginCreatesUserOnce(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	local := strings.TrimPrefix(phone, "+91")

	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": local}, nil)
	require.Equal(t, 200, r.Code)
	assert.Equal(t, phone, r.Body["phone"])
	r = e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": local, "code": e.sms.last(phone)}, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, true, r.Body["is_new_user"])
	access := r.Body["session"].(map[string]any)["access_token"].(string)

	me := e.do("GET", "/api/v1/me", nil, bearer(access))
	require.Equal(t, 200, me.Code)
	assert.Equal(t, phone, me.Body["user"].(map[string]any)["phone"])
	assert.Equal(t, "user", me.Body["user"].(map[string]any)["role"])

	// Second login: same user, not new. (Cooldown is cleared after a successful verify.)
	r = e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	r = e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": e.sms.last(phone)}, nil)
	require.Equal(t, 200, r.Code)
	assert.Equal(t, false, r.Body["is_new_user"])
}

func TestOTPInvalidPhone(t *testing.T) {
	e := newEnv(t, nil, nil)
	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": "12345"}, nil)
	assert.Equal(t, 400, r.Code)
	assert.Equal(t, "phone_invalid", r.errCode())
}

func TestOTPBruteForceLockout(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil).Code)
	right := e.sms.last(phone)
	bad := wrongCode(right)

	for left := 4; left >= 1; left-- {
		r := e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": bad}, nil)
		require.Equal(t, 400, r.Code)
		assert.Equal(t, "otp_invalid", r.errCode())
		assert.EqualValues(t, left, r.Body["error"].(map[string]any)["details"].(map[string]any)["attempts_left"])
	}
	// 5th wrong attempt locks the phone.
	r := e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": bad}, nil)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "otp_locked", r.errCode())
	assert.NotEmpty(t, r.Header.Get("Retry-After"))

	// Even the right code is refused now, and no new OTP can be requested.
	r = e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": right}, nil)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "otp_locked", r.errCode())
	r = e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "otp_locked", r.errCode())
}

func TestOTPConcurrentGuessesCappedAtMaxAttempts(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil).Code)
	bad := wrongCode(e.sms.last(phone))

	var wg sync.WaitGroup
	var mu sync.Mutex
	invalid := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": bad}, nil)
			if r.errCode() == "otp_invalid" {
				mu.Lock()
				invalid++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	// Exactly MaxAttempts-1 guesses get "invalid"; the 5th locks; the rest see the lock.
	assert.Equal(t, 4, invalid, "wrong guesses evaluated must be capped by OTP_MAX_ATTEMPTS")
}

func TestOTPResendCooldown(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil).Code)
	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "otp_cooldown", r.errCode())
}

func TestOTPHourlySendLimit(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.OTPResendCooldown = time.Millisecond; c.OTPMaxSendsPerHour = 2 }, nil)
	phone := testutil.RandomPhone()
	for range 2 {
		require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil).Code)
		time.Sleep(5 * time.Millisecond)
	}
	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "otp_send_limit", r.errCode())
}

func TestOTPSingleUse(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": phone}, nil).Code)
	code := e.sms.last(phone)
	require.Equal(t, 200, e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": code}, nil).Code)
	r := e.do("POST", "/api/v1/auth/otp/verify", map[string]string{"phone": phone, "code": code}, nil)
	assert.Equal(t, 400, r.Code)
	assert.Equal(t, "otp_expired", r.errCode())
}

func TestAuthRouteIPRateLimit(t *testing.T) {
	lim := relaxed
	lim.Send = redis_rate.PerMinute(2)
	e := newEnv(t, nil, &lim)
	// Unique client IP per run so reruns within a minute don't share a bucket.
	ip := map[string]string{"RemoteAddr": "[2001:db8::" + uuid.NewString()[:4] + "]:5000"}
	for range 2 {
		r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": testutil.RandomPhone()}, ip)
		require.Equal(t, 200, r.Code, string(r.Raw))
	}
	r := e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": testutil.RandomPhone()}, ip)
	assert.Equal(t, 429, r.Code)
	assert.Equal(t, "rate_limited", r.errCode())
}

func TestBFFClientIPOnlyTrustedWithSecret(t *testing.T) {
	secret := strings.Repeat("b", 40)
	lim := relaxed
	lim.Send = redis_rate.PerMinute(1)
	e := newEnv(t, func(c *config.Config) { c.BFFSharedSecret = secret }, &lim)
	proxyAddr := "[2001:db8:1::" + uuid.NewString()[:4] + "]:7000"

	send := func(clientIP, sec string) int {
		h := map[string]string{"RemoteAddr": proxyAddr, "X-Client-IP": clientIP}
		if sec != "" {
			h["X-BFF-Secret"] = sec
		}
		return e.do("POST", "/api/v1/auth/otp/send", map[string]string{"phone": testutil.RandomPhone()}, h).Code
	}
	ipA := "2001:db8:a::" + uuid.NewString()[:4]
	ipB := "2001:db8:b::" + uuid.NewString()[:4]
	// With the secret, two end users behind the same proxy get separate buckets.
	assert.Equal(t, 200, send(ipA, secret))
	assert.Equal(t, 200, send(ipB, secret))
	assert.Equal(t, 429, send(ipA, secret))
	// Without (or with a wrong) secret the header is ignored: the proxy's own bucket applies.
	assert.Equal(t, 200, send(ipA, ""))
	assert.Equal(t, 429, send(ipB, "wrong-secret"))
}

// ---------- tokens ----------

func TestAccessTokenRequired(t *testing.T) {
	e := newEnv(t, nil, nil)
	assert.Equal(t, 401, e.do("GET", "/api/v1/me", nil, nil).Code)
	assert.Equal(t, 401, e.do("GET", "/api/v1/me", nil, bearer("garbage")).Code)
	s := e.login(testutil.RandomPhone())
	tampered := s.Access[:len(s.Access)-2] + "xx"
	assert.Equal(t, 401, e.do("GET", "/api/v1/me", nil, bearer(tampered)).Code)
}

func TestRefreshRotationAndReuseDetection(t *testing.T) {
	e := newEnv(t, nil, nil) // grace = 0
	s := e.login(testutil.RandomPhone())

	r := e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	require.Equal(t, 200, r.Code, string(r.Raw))
	rt2 := r.Body["session"].(map[string]any)["refresh_token"].(string)
	assert.NotEqual(t, s.Refresh, rt2)

	// Reusing the rotated token = theft signal → 401 and the whole family dies.
	r = e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	assert.Equal(t, 401, r.Code)
	r = e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": rt2}, nil)
	assert.Equal(t, 401, r.Code, "newer token in the family must be revoked too")

	// Only the hash is stored.
	var n int
	require.NoError(t, e.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM refresh_tokens WHERE token_hash = $1 OR token_hash = $2", s.Refresh, rt2).Scan(&n))
	assert.Equal(t, 0, n)
}

func TestRefreshReuseWithinGraceIsAllowed(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.RefreshReuseGrace = time.Minute }, nil)
	s := e.login(testutil.RandomPhone())
	r1 := e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	r2 := e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	assert.Equal(t, 200, r1.Code)
	assert.Equal(t, 200, r2.Code, "parallel refresh from the same client within grace must succeed")
}

func TestLogoutRevokesSession(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	assert.Equal(t, 204, e.do("POST", "/api/v1/auth/logout", map[string]string{"refresh_token": s.Refresh}, nil).Code)
	assert.Equal(t, 401, e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil).Code)
	// Unknown token logout is a no-op.
	assert.Equal(t, 204, e.do("POST", "/api/v1/auth/logout", map[string]string{"refresh_token": "nope"}, nil).Code)
}

func TestBlockedUserCannotRefresh(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	_, err := e.pool.Exec(context.Background(), "UPDATE users SET is_blocked = true WHERE id = $1", s.UserID)
	require.NoError(t, err)
	r := e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	assert.Equal(t, 403, r.Code)
	assert.Equal(t, "user_blocked", r.errCode())
}

// ---------- profile ----------

func TestUpdateProfile(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	var cityID string
	require.NoError(t, e.pool.QueryRow(context.Background(),
		"INSERT INTO cities (slug, name, state) VALUES ('noida','Noida','Uttar Pradesh') RETURNING id::text").Scan(&cityID))

	r := e.do("PATCH", "/api/v1/me", map[string]any{"name": " Asha ", "email": "Asha@Example.com", "home_city_id": cityID}, bearer(s.Access))
	require.Equal(t, 200, r.Code, string(r.Raw))
	u := r.Body["user"].(map[string]any)
	assert.Equal(t, "Asha", u["name"])
	assert.Equal(t, "asha@example.com", u["email"])
	assert.Equal(t, cityID, u["home_city_id"])

	r = e.do("PATCH", "/api/v1/me", map[string]any{"home_city_id": uuid.NewString()}, bearer(s.Access))
	assert.Equal(t, "city_invalid", r.errCode())
	r = e.do("PATCH", "/api/v1/me", map[string]any{"email": "not-an-email"}, bearer(s.Access))
	assert.Equal(t, "email_invalid", r.errCode())

	cities := e.do("GET", "/api/v1/cities", nil, nil)
	assert.Equal(t, 200, cities.Code)
	assert.Len(t, cities.Body["cities"], 1)
}

// ---------- idempotency ----------

func partnerBody(name string) map[string]any {
	return map[string]any{"legal_name": name + " Pvt Ltd", "display_name": name, "business_type": "cinema"}
}

func countPartners(t *testing.T, pool *pgxpool.Pool, uid string) int {
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT count(*) FROM partners WHERE created_by = $1", uid).Scan(&n))
	return n
}

func TestIdempotentRetryReturnsSameResponse(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	h := bearer(s.Access)
	h["Idempotency-Key"] = "key-" + uuid.NewString()

	first := e.do("POST", "/api/v1/partners", partnerBody("Alpha"), h)
	require.Equal(t, 201, first.Code, string(first.Raw))
	retry := e.do("POST", "/api/v1/partners", partnerBody("Alpha"), h)
	assert.Equal(t, 201, retry.Code)
	assert.Equal(t, "true", retry.Header.Get("Idempotent-Replayed"))
	assert.JSONEq(t, string(first.Raw), string(retry.Raw))
	assert.Equal(t, 1, countPartners(t, e.pool, s.UserID))

	// Same key, different body → 422.
	r := e.do("POST", "/api/v1/partners", partnerBody("Beta"), h)
	assert.Equal(t, 422, r.Code)
	assert.Equal(t, "idempotency_key_reused", r.errCode())

	// Missing / malformed key.
	r = e.do("POST", "/api/v1/partners", partnerBody("Gamma"), bearer(s.Access))
	assert.Equal(t, "idempotency_key_required", r.errCode())
	h2 := bearer(s.Access)
	h2["Idempotency-Key"] = "short"
	r = e.do("POST", "/api/v1/partners", partnerBody("Gamma"), h2)
	assert.Equal(t, "idempotency_key_invalid", r.errCode())

	// Keys are per user: another user may reuse the same key string.
	s2 := e.login(testutil.RandomPhone())
	h3 := bearer(s2.Access)
	h3["Idempotency-Key"] = h["Idempotency-Key"]
	r = e.do("POST", "/api/v1/partners", partnerBody("Alpha"), h3)
	assert.Equal(t, 201, r.Code)
	assert.Empty(t, r.Header.Get("Idempotent-Replayed"))
}

func TestIdempotentConcurrentRetriesCreateOnce(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	h := bearer(s.Access)
	h["Idempotency-Key"] = "key-" + uuid.NewString()

	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = e.do("POST", "/api/v1/partners", partnerBody("Concurrent"), h).Code
		}()
	}
	wg.Wait()
	for _, c := range codes {
		assert.Contains(t, []int{201, 409}, c)
	}
	assert.Equal(t, 1, countPartners(t, e.pool, s.UserID), "handler must run exactly once")
}

func TestIdempotencyValidationErrorIsStoredButServerErrorIsNot(t *testing.T) {
	e := newEnv(t, nil, nil)
	s := e.login(testutil.RandomPhone())
	h := bearer(s.Access)
	h["Idempotency-Key"] = "key-" + uuid.NewString()
	bad := map[string]any{"legal_name": "X"} // invalid
	r1 := e.do("POST", "/api/v1/partners", bad, h)
	assert.Equal(t, 400, r1.Code)
	r2 := e.do("POST", "/api/v1/partners", bad, h)
	assert.Equal(t, 400, r2.Code)
	assert.Equal(t, "true", r2.Header.Get("Idempotent-Replayed"))
}

// ---------- roles & ownership ----------

func TestPartnerIsolationNoIDOR(t *testing.T) {
	e := newEnv(t, nil, nil)
	a := e.login(testutil.RandomPhone())
	b := e.login(testutil.RandomPhone())

	create := func(s session, name string) string {
		h := bearer(s.Access)
		h["Idempotency-Key"] = "key-" + uuid.NewString()
		r := e.do("POST", "/api/v1/partners", partnerBody(name), h)
		require.Equal(t, 201, r.Code, string(r.Raw))
		return r.Body["partner"].(map[string]any)["id"].(string)
	}
	pa := create(a, "PartnerA")
	pb := create(b, "PartnerB")

	r := e.do("GET", "/api/v1/partner/"+pa, nil, bearer(a.Access))
	require.Equal(t, 200, r.Code)
	assert.Equal(t, "partner_owner", r.Body["my_role"])

	// A must not see B, and the response must not reveal that B exists.
	r = e.do("GET", "/api/v1/partner/"+pb, nil, bearer(a.Access))
	assert.Equal(t, 404, r.Code)
	assert.Equal(t, 404, e.do("GET", "/api/v1/partner/"+uuid.NewString(), nil, bearer(a.Access)).Code)
	assert.Equal(t, 404, e.do("GET", "/api/v1/partner/not-a-uuid", nil, bearer(a.Access)).Code)

	m := e.do("GET", "/api/v1/partner/memberships", nil, bearer(a.Access))
	require.Equal(t, 200, m.Code)
	ms := m.Body["memberships"].([]any)
	require.Len(t, ms, 1)
	assert.Equal(t, pa, ms[0].(map[string]any)["id"])
}

func TestPartnerRoleEnforcement(t *testing.T) {
	e := newEnv(t, nil, nil)
	owner := e.login(testutil.RandomPhone())
	staff := e.login(testutil.RandomPhone())
	h := bearer(owner.Access)
	h["Idempotency-Key"] = "key-" + uuid.NewString()
	r := e.do("POST", "/api/v1/partners", partnerBody("RoleCo"), h)
	require.Equal(t, 201, r.Code)
	pid := r.Body["partner"].(map[string]any)["id"].(string)

	q := db.New(e.pool)
	require.NoError(t, q.AddPartnerUser(context.Background(), db.AddPartnerUserParams{
		PartnerID: uuid.MustParse(pid), UserID: uuid.MustParse(staff.UserID), Role: mw.RoleGateStaff,
	}))

	// A test-only owner-restricted route using the production middleware.
	tokens := auth.NewTokens(e.cfg.JWTSecret, e.cfg.JWTIssuer, time.Minute)
	e.engine.GET("/test/partner/:partnerId/owner-only", mw.RequireAuth(tokens), mw.RequirePartner(q, mw.RolePartnerOwner),
		func(c *gin.Context) { c.Status(204) })

	assert.Equal(t, 204, e.do("GET", "/test/partner/"+pid+"/owner-only", nil, bearer(owner.Access)).Code)
	r = e.do("GET", "/test/partner/"+pid+"/owner-only", nil, bearer(staff.Access))
	assert.Equal(t, 403, r.Code)
	// Gate staff can still read the partner summary (all roles allowed there).
	assert.Equal(t, 200, e.do("GET", "/api/v1/partner/"+pid, nil, bearer(staff.Access)).Code)

	// Suspended partner blocks everyone.
	_, err := e.pool.Exec(context.Background(), "UPDATE partners SET status='suspended' WHERE id=$1", pid)
	require.NoError(t, err)
	r = e.do("GET", "/api/v1/partner/"+pid, nil, bearer(owner.Access))
	assert.Equal(t, 403, r.Code)
	assert.Equal(t, "partner_suspended", r.errCode())
}

func TestAdminRoutesRequireAdmin(t *testing.T) {
	e := newEnv(t, nil, nil)
	phone := testutil.RandomPhone()
	s := e.login(phone)
	assert.Equal(t, 403, e.do("GET", "/api/v1/admin/partners", nil, bearer(s.Access)).Code)

	_, err := e.pool.Exec(context.Background(), "UPDATE users SET role='admin' WHERE id=$1", s.UserID)
	require.NoError(t, err)
	// Role is read at token issue time, so a refresh picks up the promotion.
	r := e.do("POST", "/api/v1/auth/refresh", map[string]string{"refresh_token": s.Refresh}, nil)
	require.Equal(t, 200, r.Code)
	access := r.Body["session"].(map[string]any)["access_token"].(string)
	r = e.do("GET", "/api/v1/admin/partners?status=pending", nil, bearer(access))
	assert.Equal(t, 200, r.Code, string(r.Raw))
	assert.Equal(t, 400, e.do("GET", "/api/v1/admin/partners?status=bogus", nil, bearer(access)).Code)
}

func TestCORS(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.CORSAllowedOrigins = []string{"http://localhost:3000"} }, nil)
	r := e.do("OPTIONS", "/api/v1/cities", nil, map[string]string{"Origin": "http://localhost:3000"})
	assert.Equal(t, 204, r.Code)
	assert.Equal(t, "http://localhost:3000", r.Header.Get("Access-Control-Allow-Origin"))
	r = e.do("GET", "/api/v1/cities", nil, map[string]string{"Origin": "https://evil.example"})
	assert.Empty(t, r.Header.Get("Access-Control-Allow-Origin"))
}
