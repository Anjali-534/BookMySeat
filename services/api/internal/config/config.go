// Package config loads all runtime configuration from environment variables.
// In dev a local .env file is read first (never committed). Nothing here has a
// production default for secrets or connection strings: missing values fail
// fast at boot.
package config

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/joho/godotenv"

	"github.com/Anjali-534/bookmyseat/services/api/internal/pricing"
)

type Config struct {
	AppEnv   string `env:"APP_ENV" envDefault:"dev"` // dev | staging | prod
	Port     int    `env:"PORT" envDefault:"8080"`
	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`

	DatabaseURL string `env:"DATABASE_URL,required"`
	RedisURL    string `env:"REDIS_URL,required"`

	// Comma-separated list of exact origins allowed by CORS.
	CORSAllowedOrigins []string `env:"CORS_ALLOWED_ORIGINS" envSeparator:","`
	// Comma-separated proxy CIDRs/IPs whose X-Forwarded-For is trusted. Empty = trust none.
	TrustedProxies []string `env:"TRUSTED_PROXIES" envSeparator:","`
	// Shared with the Next.js apps so they can forward the end user's IP
	// (X-Client-IP) for rate limiting. Empty disables the feature.
	BFFSharedSecret string `env:"BFF_SHARED_SECRET"`

	JWTSecret         string        `env:"JWT_SECRET,required"`
	JWTIssuer         string        `env:"JWT_ISSUER" envDefault:"bookmyseat-api"`
	AccessTokenTTL    time.Duration `env:"ACCESS_TOKEN_TTL" envDefault:"15m"`
	RefreshTokenTTL   time.Duration `env:"REFRESH_TOKEN_TTL" envDefault:"720h"`
	RefreshReuseGrace time.Duration `env:"REFRESH_REUSE_GRACE" envDefault:"20s"`

	OTPPepper          string        `env:"OTP_PEPPER,required"`
	OTPTTL             time.Duration `env:"OTP_TTL" envDefault:"5m"`
	OTPMaxAttempts     int           `env:"OTP_MAX_ATTEMPTS" envDefault:"5"`
	OTPLockout         time.Duration `env:"OTP_LOCKOUT" envDefault:"15m"`
	OTPResendCooldown  time.Duration `env:"OTP_RESEND_COOLDOWN" envDefault:"30s"`
	OTPMaxSendsPerHour int           `env:"OTP_MAX_SENDS_PER_HOUR" envDefault:"5"`

	// SMS (OTP codes and notifications): log (dev/test on a local machine
	// only: prints instead of sending) | msg91.
	SMSProvider        string `env:"SMS_PROVIDER" envDefault:"log"`
	MSG91AuthKey       string `env:"MSG91_AUTH_KEY"`
	MSG91SenderID      string `env:"MSG91_SENDER_ID"`       // DLT header, 6 letters
	MSG91OTPTemplateID string `env:"MSG91_OTP_TEMPLATE_ID"` // MSG91 OTP template (contains ##OTP##)
	// "kind=templateId,..." one MSG91 template (linked to its DLT template)
	// per notification kind, e.g. booking_confirmed=6650...,refund_processed=...
	MSG91SMSTemplates string `env:"MSG91_SMS_TEMPLATES"`

	// Email: log (dev/test on a local machine only) | resend.
	EmailProvider string `env:"EMAIL_PROVIDER" envDefault:"log"`
	ResendAPIKey  string `env:"RESEND_API_KEY"`
	EmailFrom     string `env:"EMAIL_FROM"` // "BookMySeat <tickets@yourdomain>" (domain verified in Resend)

	// Dev-only: enables POST /api/v1/dev/razorpay/simulate, which builds a
	// Razorpay webhook, signs it with the webhook secret and feeds it to the
	// real webhook handler. Refused outside dev.
	DevWebhookSim bool `env:"DEV_WEBHOOK_SIM" envDefault:"false"`

	// Dev-only: enables POST /api/v1/dev/bus/faults and /dev/flights/faults,
	// which make the mock suppliers misbehave (lost replies, refusals, low wallet). Refused outside
	// dev and off a local machine.
	DevFaultInjection bool `env:"DEV_FAULT_INJECTION" envDefault:"false"`

	// Payments. PAYMENT_PROVIDER=fake (dev/test only) needs no keys and never
	// moves money; razorpay uses the real API with test or live keys.
	PaymentProvider       string `env:"PAYMENT_PROVIDER" envDefault:"fake"` // fake | razorpay
	RazorpayKeyID         string `env:"RAZORPAY_KEY_ID"`
	RazorpayKeySecret     string `env:"RAZORPAY_KEY_SECRET"`
	RazorpayWebhookSecret string `env:"RAZORPAY_WEBHOOK_SECRET"`
	// Route delayed payouts (transfer on hold at payment, release after the
	// show). Needs Route enabled on the Razorpay account and a linked account
	// (acc_...) on the partner. Off = payouts are recorded for manual transfer.
	RazorpayRouteEnabled bool `env:"RAZORPAY_ROUTE_ENABLED" envDefault:"false"`

	// TDS (s.194-O) base: excl_gst (ticket value excluding GST, default) or
	// incl_gst. TCS is always on the value excluding GST.
	TDSBase string `env:"TDS_BASE" envDefault:"excl_gst"`

	// Ed25519 seed (32 bytes, base64) that signs ticket QR codes. Required
	// outside dev/test; in dev it's derived from JWT_SECRET when empty.
	QRSigningKey string `env:"QR_SIGNING_KEY"`

	// AES-256-GCM key (32 bytes, base64) for partner PAN and bank account
	// numbers. Required outside dev/test; in dev it's derived from JWT_SECRET
	// when empty. Changing it makes stored KYC values unreadable.
	KYCEncKey string `env:"KYC_ENC_KEY"`

	// AES-256-GCM key (32 bytes, base64) for travellers' ID numbers (bus/
	// flight passengers). Same rules as KYC_ENC_KEY.
	TravelPIIKey string `env:"TRAVEL_PII_KEY"`

	// Travel (Phase 3). FEATURE_BUS / FEATURE_FLIGHTS: "" = on in dev/test,
	// off elsewhere; "true"/"false" to force. The tabs show "Coming soon" when off.
	FeatureBus     string `env:"FEATURE_BUS"`
	FeatureFlights string `env:"FEATURE_FLIGHTS"`
	// Bus inventory supplier: mock (dev/test on a local machine only) |
	// seatseller | tbo (Phase 3A.2, not built yet).
	BusProvider string `env:"BUS_PROVIDER" envDefault:"mock"`
	// Flight inventory supplier: mock is the only one built (dev/test on a
	// local machine only).
	FlightProvider string `env:"FLIGHT_PROVIDER" envDefault:"mock"`
	// Don't take a payment unless the supplier wallet keeps at least this much
	// after the ticket (paise). Below it, admin gets a low-balance alert.
	WalletMinBalancePaise int64 `env:"WALLET_MIN_BALANCE_PAISE" envDefault:"500000"`
	// Bus fare GST. TODO(CA): rate and who pays it depend on the operator's
	// legal entity (company / non-company) and the e-commerce operator rules.
	// BUS_GST_LIABILITY maps entity type → liable party, e.g.
	// "company=operator,non_company=platform,unknown=platform". Empty = not
	// decided: the GST component is still computed and stored, liability is
	// "undetermined" and nothing is shown on the ticket.
	BusGSTRateBps   int    `env:"BUS_GST_RATE_BPS" envDefault:"500"`
	BusGSTLiability string `env:"BUS_GST_LIABILITY"`

	// Set by Railway on every deployment. Their presence means "not a local
	// machine", so the dev/test fallbacks refuse to run.
	RailwayEnvironment string `env:"RAILWAY_ENVIRONMENT"`
	RailwayProjectID   string `env:"RAILWAY_PROJECT_ID"`

	// Push notifications: expo (Expo Push API) or log (print only).
	PushProvider    string `env:"PUSH_PROVIDER" envDefault:"expo"`
	ExpoAccessToken string `env:"EXPO_ACCESS_TOKEN"` // optional; required if "enhanced push security" is on in Expo

	// Booking rules.
	HoldTTL            time.Duration `env:"HOLD_TTL" envDefault:"10m"`     // seat hold while paying
	CancelCutoff       time.Duration `env:"CANCEL_CUTOFF" envDefault:"2h"` // customer can cancel until this long before the show
	MaxSeatsPerBooking int           `env:"MAX_SEATS_PER_BOOKING" envDefault:"10"`
	ShowCleanupGap     time.Duration `env:"SHOW_CLEANUP_GAP" envDefault:"15m"` // minimum gap between shows on a screen
	SSEMaxPerIP        int           `env:"SSE_MAX_PER_IP" envDefault:"6"`     // concurrent seat streams per client IP
	SSEMaxDuration     time.Duration `env:"SSE_MAX_DURATION" envDefault:"30m"` // stream closes after this; clients reconnect
}

// QRSeed returns the 32-byte Ed25519 seed for ticket QR codes. In dev/test
// without QR_SIGNING_KEY it's derived from JWT_SECRET so tokens survive restarts.
func (c Config) QRSeed() []byte {
	if b, err := base64.StdEncoding.DecodeString(c.QRSigningKey); err == nil && len(b) == 32 {
		return b
	}
	sum := sha256.Sum256([]byte("qr-dev-seed:" + c.JWTSecret))
	return sum[:]
}

// KYCKey returns the 32-byte AES-256 key for KYC fields. In dev/test without
// KYC_ENC_KEY it's derived from JWT_SECRET (a dev fallback, see devFallbacks).
func (c Config) KYCKey() []byte {
	if b, err := base64.StdEncoding.DecodeString(c.KYCEncKey); err == nil && len(b) == 32 {
		return b
	}
	sum := sha256.Sum256([]byte("kyc-dev-key:" + c.JWTSecret))
	return sum[:]
}

// TravelKey returns the 32-byte AES-256 key for traveller ID numbers. In
// dev/test without TRAVEL_PII_KEY it's derived from JWT_SECRET (a dev
// fallback, see devFallbacks).
func (c Config) TravelKey() []byte {
	if b, err := base64.StdEncoding.DecodeString(c.TravelPIIKey); err == nil && len(b) == 32 {
		return b
	}
	sum := sha256.Sum256([]byte("travel-pii-dev-key:" + c.JWTSecret))
	return sum[:]
}

// BusEnabled / FlightsEnabled: the travel feature flags.
func (c Config) BusEnabled() bool     { return c.flag(c.FeatureBus) }
func (c Config) FlightsEnabled() bool { return c.flag(c.FeatureFlights) }

func (c Config) flag(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "on":
		return true
	case "false", "0", "off":
		return false
	}
	return c.IsDev() || c.AppEnv == "test"
}

// devFallbacks lists the dev/test conveniences this config turns on. Each is
// only allowed on a local machine: see localOnly.
func (c Config) devFallbacks() []string {
	var f []string
	if c.SMSProvider == "log" {
		f = append(f, "SMS_PROVIDER=log")
	}
	if c.EmailProvider == "log" {
		f = append(f, "EMAIL_PROVIDER=log")
	}
	if c.TravelPIIKey == "" {
		f = append(f, "travel PII key derived from JWT_SECRET (TRAVEL_PII_KEY unset)")
	}
	if c.BusProvider == "mock" && c.BusEnabled() {
		f = append(f, "BUS_PROVIDER=mock")
	}
	if c.FlightProvider == "mock" && c.FlightsEnabled() {
		f = append(f, "FLIGHT_PROVIDER=mock")
	}
	if c.PaymentProvider == "fake" {
		f = append(f, "PAYMENT_PROVIDER=fake")
	}
	if c.QRSigningKey == "" {
		f = append(f, "QR signing key derived from JWT_SECRET (QR_SIGNING_KEY unset)")
	}
	if c.KYCEncKey == "" {
		f = append(f, "KYC key derived from JWT_SECRET (KYC_ENC_KEY unset)")
	}
	if c.DevWebhookSim {
		f = append(f, "DEV_WEBHOOK_SIM=true")
	}
	if c.DevFaultInjection {
		f = append(f, "DEV_FAULT_INJECTION=true")
	}
	return f
}

// localOnly explains why this process is not on a local machine, or returns
// "" when it is: every DATABASE_URL host is localhost/127.0.0.1/::1 and no
// Railway variables are set.
func (c Config) localOnly() string {
	if c.RailwayEnvironment != "" || c.RailwayProjectID != "" {
		return "RAILWAY_ENVIRONMENT/RAILWAY_PROJECT_ID is set"
	}
	pc, err := pgconn.ParseConfig(c.DatabaseURL)
	if err != nil {
		return "DATABASE_URL can't be parsed"
	}
	hosts := []string{pc.Host}
	for _, fb := range pc.Fallbacks {
		hosts = append(hosts, fb.Host)
	}
	for _, h := range hosts {
		switch strings.Trim(strings.ToLower(h), "[]") {
		case "localhost", "127.0.0.1", "::1":
		default:
			return fmt.Sprintf("DATABASE_URL host %q is not localhost/127.0.0.1/::1", h)
		}
	}
	return ""
}

var senderIDRe = regexp.MustCompile(`^[A-Z]{6}$`)

// ParseSMSTemplates parses MSG91_SMS_TEMPLATES ("kind=templateId,kind=templateId").
func ParseSMSTemplates(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("MSG91_SMS_TEMPLATES: %q is not kind=templateId", part)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("MSG91_SMS_TEMPLATES: %q appears twice", k)
		}
		out[k] = v
	}
	return out, nil
}

// GST liability for bus fares (BUS_GST_LIABILITY).
const (
	LiableOperator     = "operator"
	LiablePlatform     = "platform"
	LiableUndetermined = "undetermined"
)

// ParseGSTLiability parses "company=operator,non_company=platform,unknown=platform".
// Empty = not decided (nil map). When set, all three entity types must be
// mapped, so no case falls back to an assumption.
func ParseGSTLiability(s string) (map[string]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || (k != "company" && k != "non_company" && k != "unknown") || (v != LiableOperator && v != LiablePlatform) {
			return nil, fmt.Errorf("BUS_GST_LIABILITY: %q must be company|non_company|unknown = operator|platform", part)
		}
		out[k] = v
	}
	if len(out) != 3 {
		return nil, errors.New("BUS_GST_LIABILITY must map all of company, non_company and unknown")
	}
	return out, nil
}

// SeedAllowed is the guard for cmd/seed: demo data (a demo admin, a demo
// partner with invented pre-approved KYC) may only go into a dev database on
// this machine: APP_ENV set to exactly dev (unset is refused) and the
// same local-host check as the dev fallbacks.
func SeedAllowed(appEnv, databaseURL, railwayEnv, railwayProject string) error {
	if appEnv != "dev" {
		return fmt.Errorf("refusing to seed demo data: APP_ENV=%q (only dev)", appEnv)
	}
	c := Config{DatabaseURL: databaseURL, RailwayEnvironment: railwayEnv, RailwayProjectID: railwayProject}
	if why := c.localOnly(); why != "" {
		return fmt.Errorf("refusing to seed demo data: %s", why)
	}
	return nil
}

// FakeKeySecret signs fake Checkout responses in dev/test.
const FakeKeySecret = "fake_key_secret_dev_only"

// FakeWebhookSecret is used with the fake provider when no webhook secret is set.
const FakeWebhookSecret = "fake_webhook_secret_dev_only"

// KeySecret is the secret that Checkout signatures are verified with.
func (c Config) KeySecret() string {
	if c.PaymentProvider != "razorpay" {
		return FakeKeySecret
	}
	return c.RazorpayKeySecret
}

// WebhookSecret verifies (and, in the dev simulator, signs) webhooks.
func (c Config) WebhookSecret() string {
	if c.RazorpayWebhookSecret == "" && c.PaymentProvider != "razorpay" {
		return FakeWebhookSecret
	}
	return c.RazorpayWebhookSecret
}

func (c Config) IsDev() bool  { return c.AppEnv == "dev" }
func (c Config) IsProd() bool { return c.AppEnv == "prod" }

// Load reads .env (if present, dev convenience) then the process environment.
func Load() (Config, error) {
	_ = godotenv.Load() // ignore "file not found"; real env always wins
	var c Config
	if err := env.Parse(&c); err != nil {
		return c, fmt.Errorf("config: %w", err)
	}
	return c, c.validate()
}

func (c Config) validate() error {
	var errs []error
	switch c.AppEnv {
	case "dev", "staging", "prod", "test":
	default:
		errs = append(errs, fmt.Errorf("APP_ENV must be dev|staging|prod|test, got %q", c.AppEnv))
	}
	if len(c.JWTSecret) < 32 {
		errs = append(errs, errors.New("JWT_SECRET must be at least 32 characters"))
	}
	if len(c.OTPPepper) < 16 {
		errs = append(errs, errors.New("OTP_PEPPER must be at least 16 characters"))
	}
	if strings.Contains(c.JWTSecret, "change-me") && !c.IsDev() && c.AppEnv != "test" {
		errs = append(errs, errors.New("JWT_SECRET still has the placeholder value"))
	}
	devOrTest := c.IsDev() || c.AppEnv == "test"
	switch c.SMSProvider {
	case "log":
		if !devOrTest {
			errs = append(errs, errors.New("SMS_PROVIDER=log (dev logger) is only allowed in dev/test"))
		}
	case "msg91":
		if c.MSG91AuthKey == "" || c.MSG91OTPTemplateID == "" {
			errs = append(errs, errors.New("SMS_PROVIDER=msg91 needs MSG91_AUTH_KEY and MSG91_OTP_TEMPLATE_ID"))
		}
		if !senderIDRe.MatchString(c.MSG91SenderID) {
			errs = append(errs, errors.New("MSG91_SENDER_ID must be the 6-letter DLT header (A-Z)"))
		}
		if _, err := ParseSMSTemplates(c.MSG91SMSTemplates); err != nil {
			errs = append(errs, err)
		}
	default:
		errs = append(errs, fmt.Errorf("SMS_PROVIDER must be log|msg91, got %q", c.SMSProvider))
	}
	switch c.EmailProvider {
	case "log":
		if !devOrTest {
			errs = append(errs, errors.New("EMAIL_PROVIDER=log (dev logger) is only allowed in dev/test"))
		}
	case "resend":
		if c.ResendAPIKey == "" {
			errs = append(errs, errors.New("EMAIL_PROVIDER=resend needs RESEND_API_KEY"))
		}
		if _, err := mail.ParseAddress(c.EmailFrom); err != nil {
			errs = append(errs, errors.New("EMAIL_FROM must be an address like \"BookMySeat <tickets@yourdomain>\""))
		}
	default:
		errs = append(errs, fmt.Errorf("EMAIL_PROVIDER must be log|resend, got %q", c.EmailProvider))
	}
	if c.TravelPIIKey == "" && !devOrTest {
		errs = append(errs, errors.New("TRAVEL_PII_KEY is required outside dev (32 random bytes, base64)"))
	}
	if c.TravelPIIKey != "" {
		if b, err := base64.StdEncoding.DecodeString(c.TravelPIIKey); err != nil || len(b) != 32 {
			errs = append(errs, errors.New("TRAVEL_PII_KEY must be exactly 32 bytes, base64-encoded"))
		}
	}
	switch c.BusProvider {
	case "mock":
		if c.BusEnabled() && !devOrTest {
			errs = append(errs, errors.New("BUS_PROVIDER=mock is only allowed in dev/test"))
		}
	case "seatseller", "tbo":
		if c.BusEnabled() {
			errs = append(errs, fmt.Errorf("BUS_PROVIDER=%s is not built yet (Phase 3A.2)", c.BusProvider))
		}
	default:
		errs = append(errs, fmt.Errorf("BUS_PROVIDER must be mock|seatseller|tbo, got %q", c.BusProvider))
	}
	if c.FlightProvider != "mock" {
		errs = append(errs, fmt.Errorf("FLIGHT_PROVIDER must be mock (no real flight supplier is built yet), got %q", c.FlightProvider))
	} else if c.FlightsEnabled() && !devOrTest {
		errs = append(errs, errors.New("FLIGHT_PROVIDER=mock is only allowed in dev/test"))
	}
	if c.BusGSTRateBps < 0 || c.BusGSTRateBps > 4000 {
		errs = append(errs, errors.New("BUS_GST_RATE_BPS must be 0-4000"))
	}
	if _, err := ParseGSTLiability(c.BusGSTLiability); err != nil {
		errs = append(errs, err)
	}
	if c.WalletMinBalancePaise < 0 {
		errs = append(errs, errors.New("WALLET_MIN_BALANCE_PAISE must be >= 0"))
	}
	if c.DevWebhookSim && !c.IsDev() {
		errs = append(errs, errors.New("DEV_WEBHOOK_SIM may only be enabled when APP_ENV=dev"))
	}
	if c.DevFaultInjection && !c.IsDev() {
		errs = append(errs, errors.New("DEV_FAULT_INJECTION may only be enabled when APP_ENV=dev"))
	}
	if c.BFFSharedSecret != "" && len(c.BFFSharedSecret) < 32 {
		errs = append(errs, errors.New("BFF_SHARED_SECRET must be at least 32 characters when set"))
	}
	switch c.PaymentProvider {
	case "fake":
		if !c.IsDev() && c.AppEnv != "test" {
			errs = append(errs, errors.New("PAYMENT_PROVIDER=fake is only allowed in dev/test"))
		}
	case "razorpay":
		if c.RazorpayKeyID == "" || c.RazorpayKeySecret == "" || c.RazorpayWebhookSecret == "" {
			errs = append(errs, errors.New("PAYMENT_PROVIDER=razorpay needs RAZORPAY_KEY_ID, RAZORPAY_KEY_SECRET and RAZORPAY_WEBHOOK_SECRET"))
		}
		if c.IsProd() && strings.HasPrefix(c.RazorpayKeyID, "rzp_test_") {
			errs = append(errs, errors.New("APP_ENV=prod with a Razorpay test key"))
		}
		if !c.IsProd() && strings.HasPrefix(c.RazorpayKeyID, "rzp_live_") {
			errs = append(errs, errors.New("live Razorpay keys are only allowed when APP_ENV=prod"))
		}
	default:
		errs = append(errs, fmt.Errorf("PAYMENT_PROVIDER must be fake|razorpay, got %q", c.PaymentProvider))
	}
	if !pricing.TDSBase(c.TDSBase).Valid() {
		errs = append(errs, fmt.Errorf("TDS_BASE must be excl_gst|incl_gst, got %q", c.TDSBase))
	}
	if c.KYCEncKey == "" && !c.IsDev() && c.AppEnv != "test" {
		errs = append(errs, errors.New("KYC_ENC_KEY is required outside dev (32 random bytes, base64)"))
	}
	if c.KYCEncKey != "" {
		if b, err := base64.StdEncoding.DecodeString(c.KYCEncKey); err != nil || len(b) != 32 {
			errs = append(errs, errors.New("KYC_ENC_KEY must be exactly 32 bytes, base64-encoded"))
		}
	}
	// Dev/test fallbacks run only on a local machine, whatever APP_ENV says.
	if fb := c.devFallbacks(); len(fb) > 0 {
		if why := c.localOnly(); why != "" {
			errs = append(errs, fmt.Errorf("dev/test fallbacks (%s) are only allowed on a local machine, but %s", strings.Join(fb, "; "), why))
		}
	}
	if c.QRSigningKey == "" && !c.IsDev() && c.AppEnv != "test" {
		errs = append(errs, errors.New("QR_SIGNING_KEY is required outside dev (32 random bytes, base64)"))
	}
	if c.QRSigningKey != "" {
		if b, err := base64.StdEncoding.DecodeString(c.QRSigningKey); err != nil || len(b) != 32 {
			errs = append(errs, errors.New("QR_SIGNING_KEY must be exactly 32 bytes, base64-encoded"))
		}
	}
	if c.PushProvider != "expo" && c.PushProvider != "log" {
		errs = append(errs, fmt.Errorf("PUSH_PROVIDER must be expo|log, got %q", c.PushProvider))
	}
	if c.HoldTTL < time.Minute || c.HoldTTL > 30*time.Minute {
		errs = append(errs, errors.New("HOLD_TTL must be between 1m and 30m"))
	}
	if c.MaxSeatsPerBooking < 1 || c.MaxSeatsPerBooking > 10 {
		errs = append(errs, errors.New("MAX_SEATS_PER_BOOKING must be 1-10"))
	}
	if c.SSEMaxPerIP < 1 {
		errs = append(errs, errors.New("SSE_MAX_PER_IP must be >= 1"))
	}
	if c.OTPMaxAttempts < 1 {
		errs = append(errs, errors.New("OTP_MAX_ATTEMPTS must be >= 1"))
	}
	return errors.Join(errs...)
}
