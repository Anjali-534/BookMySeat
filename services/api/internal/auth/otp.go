package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/redis/go-redis/v9"
)

// OTP state lives in Redis (short-lived, shared across instances):
//
//	otp:code:{phone}  hash {h: hmac(code), a: attempts}   TTL = OTP_TTL
//	otp:cd:{phone}    resend cooldown marker               TTL = OTP_RESEND_COOLDOWN
//	otp:sends:{phone} sends in the current hour            TTL = 1h
//	otp:lock:{phone}  lockout after too many bad codes     TTL = OTP_LOCKOUT
type OTPConfig struct {
	Pepper          string
	TTL             time.Duration
	MaxAttempts     int
	Lockout         time.Duration
	ResendCooldown  time.Duration
	MaxSendsPerHour int
}

type OTP struct {
	rdb  *redis.Client
	cfg  OTPConfig
	sms  SmsSender
	code func() (string, error) // overridable in tests
}

func NewOTP(rdb *redis.Client, cfg OTPConfig, sms SmsSender) *OTP {
	return &OTP{rdb: rdb, cfg: cfg, sms: sms, code: randomCode}
}

// Errors returned to the handler; each maps to a distinct API error code.
type RetryError struct {
	Kind       string // otp_cooldown | otp_send_limit | otp_locked
	RetryAfter time.Duration
}

func (e *RetryError) Error() string { return fmt.Sprintf("%s (retry after %s)", e.Kind, e.RetryAfter) }

type InvalidCodeError struct{ AttemptsLeft int }

func (e *InvalidCodeError) Error() string { return "otp_invalid" }

var ErrOTPExpired = errors.New("otp_expired")

type SendResult struct {
	ExpiresIn   time.Duration
	ResendAfter time.Duration
}

func (o *OTP) Send(ctx context.Context, phone string) (SendResult, error) {
	if ttl, err := o.rdb.TTL(ctx, "otp:lock:"+phone).Result(); err != nil {
		return SendResult{}, err
	} else if ttl > 0 {
		return SendResult{}, &RetryError{Kind: "otp_locked", RetryAfter: ttl}
	}
	ok, err := o.rdb.SetNX(ctx, "otp:cd:"+phone, 1, o.cfg.ResendCooldown).Result()
	if err != nil {
		return SendResult{}, err
	}
	if !ok {
		ttl, _ := o.rdb.TTL(ctx, "otp:cd:"+phone).Result()
		return SendResult{}, &RetryError{Kind: "otp_cooldown", RetryAfter: max(ttl, time.Second)}
	}
	sendsKey := "otp:sends:" + phone
	n, err := o.rdb.Incr(ctx, sendsKey).Result()
	if err != nil {
		return SendResult{}, err
	}
	if n == 1 {
		o.rdb.Expire(ctx, sendsKey, time.Hour)
	}
	if int(n) > o.cfg.MaxSendsPerHour {
		ttl, _ := o.rdb.TTL(ctx, sendsKey).Result()
		return SendResult{}, &RetryError{Kind: "otp_send_limit", RetryAfter: max(ttl, time.Second)}
	}

	code, err := o.code()
	if err != nil {
		return SendResult{}, err
	}
	key := "otp:code:" + phone
	pipe := o.rdb.TxPipeline()
	pipe.Del(ctx, key)
	pipe.HSet(ctx, key, "h", o.mac(phone, code), "a", 0)
	pipe.Expire(ctx, key, o.cfg.TTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return SendResult{}, err
	}
	if err := o.sms.SendOTP(ctx, phone, code); err != nil {
		o.rdb.Del(ctx, key, "otp:cd:"+phone) // let the user retry immediately
		return SendResult{}, fmt.Errorf("sms send: %w", err)
	}
	return SendResult{ExpiresIn: o.cfg.TTL, ResendAfter: o.cfg.ResendCooldown}, nil
}

// verifyScript runs check-lock → count attempt → compare → consume/lock as one
// atomic Redis operation. Doing these as separate commands lets concurrent
// guesses slip past the limit (a lock deletes the hash, then a racing HINCRBY
// recreates it with a fresh counter).
//
// KEYS[1] code hash, KEYS[2] lock key; ARGV[1] submitted mac, ARGV[2] max attempts, ARGV[3] lockout ms.
// Returns {status, n}: 1 ok · 0 wrong (n = attempts left) · -1 expired · -2 locked (n = ms left).
var verifyScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 then
  return {-2, redis.call('PTTL', KEYS[2])}
end
local h = redis.call('HGET', KEYS[1], 'h')
if not h then return {-1, 0} end
local a = redis.call('HINCRBY', KEYS[1], 'a', 1)
if h == ARGV[1] then
  redis.call('DEL', KEYS[1])
  return {1, 0}
end
local max = tonumber(ARGV[2])
if a >= max then
  redis.call('DEL', KEYS[1])
  redis.call('SET', KEYS[2], 1, 'PX', ARGV[3])
  return {-2, tonumber(ARGV[3])}
end
return {0, max - a}
`)

// Verify checks a code. Each wrong attempt counts; the MaxAttempts-th wrong
// attempt destroys the code and locks the phone for OTP_LOCKOUT. A successful
// verify deletes the code, so it can't be replayed. Only HMACs (keyed with
// OTP_PEPPER) are stored or compared, never the code itself.
func (o *OTP) Verify(ctx context.Context, phone, code string) error {
	res, err := verifyScript.Run(ctx, o.rdb,
		[]string{"otp:code:" + phone, "otp:lock:" + phone},
		o.mac(phone, code), o.cfg.MaxAttempts, o.cfg.Lockout.Milliseconds(),
	).Int64Slice()
	if err != nil {
		return err
	}
	switch res[0] {
	case 1:
		o.rdb.Del(ctx, "otp:sends:"+phone, "otp:cd:"+phone)
		return nil
	case 0:
		return &InvalidCodeError{AttemptsLeft: int(res[1])}
	case -1:
		return ErrOTPExpired
	default:
		return &RetryError{Kind: "otp_locked", RetryAfter: time.Duration(res[1]) * time.Millisecond}
	}
}

func (o *OTP) mac(phone, code string) string {
	m := hmac.New(sha256.New, []byte(o.cfg.Pepper))
	m.Write([]byte(phone + ":" + code))
	return hex.EncodeToString(m.Sum(nil))
}

func randomCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
