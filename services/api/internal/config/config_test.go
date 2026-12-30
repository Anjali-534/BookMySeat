package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func key32(b byte) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(b), 32)))
}

// base is a valid config with no dev fallbacks at all.
func base() Config {
	return Config{
		AppEnv: "test", DatabaseURL: "postgres://u:p@db.internal:5432/app", JWTSecret: strings.Repeat("j", 40),
		OTPPepper: strings.Repeat("p", 20), PaymentProvider: "razorpay",
		SMSProvider: "msg91", MSG91AuthKey: "auth", MSG91SenderID: "BKSEAT", MSG91OTPTemplateID: "otp-tpl",
		EmailProvider: "resend", ResendAPIKey: "re_test", EmailFrom: "BookMySeat <tickets@example.com>",
		RazorpayKeyID: "rzp_test_abc", RazorpayKeySecret: "s", RazorpayWebhookSecret: "w",
		TDSBase: "excl_gst", QRSigningKey: key32('q'), KYCEncKey: key32('k'), TravelPIIKey: key32('t'), PushProvider: "log",
		HoldTTL: 600e9, MaxSeatsPerBooking: 10, SSEMaxPerIP: 6, OTPMaxAttempts: 5,
		BusProvider: "mock", FeatureBus: "false", FlightProvider: "mock", FeatureFlights: "false", BusGSTRateBps: 500, WalletMinBalancePaise: 500000,
	}
}

func TestDevFallbacksOnlyOnLocalMachine(t *testing.T) {
	fallbacks := map[string]func(*Config){
		"fake payments":   func(c *Config) { c.PaymentProvider = "fake" },
		"derived QR key":  func(c *Config) { c.QRSigningKey = "" },
		"derived KYC key": func(c *Config) { c.KYCEncKey = "" },
		"webhook sim":     func(c *Config) { c.AppEnv = "dev"; c.DevWebhookSim = true },
		"fault injection": func(c *Config) { c.AppEnv = "dev"; c.DevFaultInjection = true },
		// Phase 3.0: the dev loggers and the derived travel key are fallbacks too.
		"sms dev logger":       func(c *Config) { c.SMSProvider = "log" },
		"email dev logger":     func(c *Config) { c.EmailProvider = "log" },
		"derived travel key":   func(c *Config) { c.TravelPIIKey = "" },
		"mock bus supplier":    func(c *Config) { c.FeatureBus = "true"; c.BusProvider = "mock" },
		"mock flight supplier": func(c *Config) { c.FeatureFlights = "true" },
	}
	places := []struct {
		name    string
		set     func(*Config)
		allowed bool
	}{
		{"localhost", func(c *Config) { c.DatabaseURL = "postgres://u:p@localhost:5434/app" }, true},
		{"127.0.0.1", func(c *Config) { c.DatabaseURL = "postgres://u:p@127.0.0.1:5434/app" }, true},
		{"::1", func(c *Config) { c.DatabaseURL = "postgres://u:p@[::1]:5434/app" }, true},
		{"keyword DSN localhost", func(c *Config) { c.DatabaseURL = "host=localhost port=5434 user=u dbname=app" }, true},
		{"remote host", func(c *Config) { c.DatabaseURL = "postgres://u:p@db.internal:5432/app" }, false},
		{"local + remote fallback", func(c *Config) { c.DatabaseURL = "postgres://u:p@localhost:5434,db.example.com:5432/app" }, false},
		{"railway env", func(c *Config) {
			c.DatabaseURL = "postgres://u:p@localhost:5434/app"
			c.RailwayEnvironment = "production"
		}, false},
		{"railway project", func(c *Config) {
			c.DatabaseURL = "postgres://u:p@127.0.0.1:5434/app"
			c.RailwayProjectID = "abc"
		}, false},
	}
	for fname, enable := range fallbacks {
		for _, p := range places {
			t.Run(fname+"/"+p.name, func(t *testing.T) {
				c := base()
				enable(&c)
				p.set(&c)
				err := c.validate()
				if p.allowed && err != nil {
					t.Fatalf("expected allowed, got %v", err)
				}
				if !p.allowed && (err == nil || !strings.Contains(err.Error(), "only allowed on a local machine")) {
					t.Fatalf("expected refusal, got %v", err)
				}
			})
		}
	}
	// No fallbacks: a remote DB and Railway are fine.
	c := base()
	c.RailwayEnvironment = "production"
	if err := c.validate(); err != nil {
		t.Fatalf("no fallbacks should be allowed anywhere: %v", err)
	}
}

func TestKYCKeyRules(t *testing.T) {
	c := base()
	c.AppEnv = "prod"
	c.RazorpayKeyID = "rzp_live_abc"
	if err := c.validate(); err != nil {
		t.Fatalf("valid prod config refused: %v", err)
	}
	c.KYCEncKey = ""
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "KYC_ENC_KEY is required") {
		t.Fatalf("prod without KYC_ENC_KEY: %v", err)
	}
	c.KYCEncKey = base64.StdEncoding.EncodeToString([]byte("short"))
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "exactly 32 bytes") {
		t.Fatalf("short KYC key: %v", err)
	}
	c = base()
	if string(c.KYCKey()) != strings.Repeat("k", 32) {
		t.Fatal("KYCKey should decode KYC_ENC_KEY")
	}
	c.KYCEncKey = ""
	if len(c.KYCKey()) != 32 {
		t.Fatal("derived dev key must be 32 bytes")
	}
}

// Phase 3.0: the dev loggers are refused outside dev/test even on a local
// machine (and off a local machine even in dev/test: see the fallback table).
func TestDevLoggersOnlyInDevOrTest(t *testing.T) {
	for _, env := range []string{"staging", "prod"} {
		for name, set := range map[string]func(*Config){
			"sms":   func(c *Config) { c.SMSProvider = "log" },
			"email": func(c *Config) { c.EmailProvider = "log" },
		} {
			t.Run(env+"/"+name, func(t *testing.T) {
				c := base()
				c.AppEnv = env
				c.DatabaseURL = "postgres://u:p@localhost:5434/app"
				if env == "prod" {
					c.RazorpayKeyID = "rzp_live_abc"
				}
				set(&c)
				err := c.validate()
				if err == nil || !strings.Contains(err.Error(), "(dev logger) is only allowed in dev/test") {
					t.Fatalf("expected refusal, got %v", err)
				}
			})
		}
	}
	for _, env := range []string{"dev", "test"} {
		c := base()
		c.AppEnv = env
		c.DatabaseURL = "postgres://u:p@localhost:5434/app"
		c.SMSProvider, c.EmailProvider = "log", "log"
		if err := c.validate(); err != nil {
			t.Fatalf("%s + local + dev loggers should be fine: %v", env, err)
		}
	}
}

// The fault-injection switch is refused outside dev even on a local machine
// (and off a local machine even in dev: see the fallback table).
func TestFaultInjectionOnlyInDev(t *testing.T) {
	for _, env := range []string{"dev", "test", "staging", "prod"} {
		c := base()
		c.AppEnv, c.DevFaultInjection = env, true
		c.DatabaseURL = "postgres://u:p@localhost:5434/app"
		if env == "prod" {
			c.RazorpayKeyID = "rzp_live_abc"
		}
		err := c.validate()
		if env == "dev" && err != nil {
			t.Fatalf("dev on a local machine should be fine: %v", err)
		}
		if env != "dev" && (err == nil || !strings.Contains(err.Error(), "DEV_FAULT_INJECTION may only be enabled when APP_ENV=dev")) {
			t.Fatalf("%s: expected refusal, got %v", env, err)
		}
	}
}

func TestMessagingProviderSettings(t *testing.T) {
	cases := []struct {
		name string
		set  func(*Config)
		want string
	}{
		{"msg91 without auth key", func(c *Config) { c.MSG91AuthKey = "" }, "needs MSG91_AUTH_KEY"},
		{"msg91 without OTP template", func(c *Config) { c.MSG91OTPTemplateID = "" }, "MSG91_OTP_TEMPLATE_ID"},
		{"bad sender id", func(c *Config) { c.MSG91SenderID = "BK1" }, "6-letter DLT header"},
		{"bad template list", func(c *Config) { c.MSG91SMSTemplates = "booking_confirmed" }, "not kind=templateId"},
		{"duplicate template", func(c *Config) { c.MSG91SMSTemplates = "a=1,a=2" }, "appears twice"},
		{"resend without key", func(c *Config) { c.ResendAPIKey = "" }, "needs RESEND_API_KEY"},
		{"bad from address", func(c *Config) { c.EmailFrom = "not an address" }, "EMAIL_FROM"},
		{"unknown sms provider", func(c *Config) { c.SMSProvider = "twilio" }, "SMS_PROVIDER must be"},
		{"unknown email provider", func(c *Config) { c.EmailProvider = "smtp" }, "EMAIL_PROVIDER must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base()
			tc.set(&c)
			if err := c.validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
	c := base()
	c.MSG91SMSTemplates = "booking_confirmed=111, refund_processed=222"
	if err := c.validate(); err != nil {
		t.Fatalf("valid template list refused: %v", err)
	}
	m, _ := ParseSMSTemplates(c.MSG91SMSTemplates)
	if m["refund_processed"] != "222" || len(m) != 2 {
		t.Fatalf("parsed %v", m)
	}
}

func TestTravelPIIKeyRules(t *testing.T) {
	c := base()
	c.AppEnv = "prod"
	c.RazorpayKeyID = "rzp_live_abc"
	c.TravelPIIKey = ""
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "TRAVEL_PII_KEY is required") {
		t.Fatalf("prod without TRAVEL_PII_KEY: %v", err)
	}
	c.TravelPIIKey = base64.StdEncoding.EncodeToString([]byte("short"))
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "TRAVEL_PII_KEY must be exactly 32 bytes") {
		t.Fatalf("short travel key: %v", err)
	}
	c = base()
	if string(c.TravelKey()) != strings.Repeat("t", 32) {
		t.Fatal("TravelKey should decode TRAVEL_PII_KEY")
	}
	c.TravelPIIKey = ""
	if k := c.TravelKey(); len(k) != 32 || string(k) == string(c.KYCKey()) {
		t.Fatal("derived dev travel key must be 32 bytes and differ from the KYC key")
	}
}

func TestSeedAllowed(t *testing.T) {
	local, remote := "postgres://u:p@localhost:5434/app", "postgres://u:p@db.example.com:5432/app"
	cases := []struct {
		env, url, railway string
		ok                bool
	}{
		{"dev", local, "", true},
		{"", local, "", false}, // must be set explicitly
		{"dev", "postgres://u:p@127.0.0.1:5434/app", "", true},
		{"test", local, "", false},
		{"staging", local, "", false},
		{"prod", local, "", false},
		{"dev", remote, "", false},
		{"dev", "postgres://u:p@localhost:5434,db.example.com:5432/app", "", false},
		{"dev", local, "production", false},
		{"dev", "::not a url", "", false},
	}
	for _, tc := range cases {
		err := SeedAllowed(tc.env, tc.url, tc.railway, "")
		if tc.ok != (err == nil) {
			t.Errorf("SeedAllowed(%q, %q, railway=%q) = %v, want ok=%v", tc.env, tc.url, tc.railway, err, tc.ok)
		}
		if err != nil && !strings.Contains(err.Error(), "refusing to seed demo data") {
			t.Errorf("unclear message: %v", err)
		}
	}
}

func TestBusSettings(t *testing.T) {
	if m, err := ParseGSTLiability(""); err != nil || m != nil {
		t.Fatalf("empty liability = undecided: %v %v", m, err)
	}
	m, err := ParseGSTLiability("company=operator, non_company=platform, unknown=platform")
	if err != nil || m["company"] != LiableOperator || m["unknown"] != LiablePlatform {
		t.Fatalf("parse: %v %v", m, err)
	}
	for _, bad := range []string{"company=operator", "company=us,non_company=platform,unknown=platform", "firm=operator,non_company=platform,unknown=platform"} {
		if _, err := ParseGSTLiability(bad); err == nil {
			t.Errorf("%q should be refused (all three entity types, operator|platform)", bad)
		}
	}
	c := base()
	c.AppEnv = "prod"
	c.RazorpayKeyID = "rzp_live_abc"
	if c.BusEnabled() {
		t.Fatal("FEATURE_BUS=false must win")
	}
	c.FeatureBus, c.FeatureFlights = "", ""
	if c.BusEnabled() || c.FlightsEnabled() {
		t.Fatal("travel flags default off in prod")
	}
	c.FeatureBus = "true"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "BUS_PROVIDER=mock is only allowed in dev/test") {
		t.Fatalf("mock supplier in prod: %v", err)
	}
	c.FeatureFlights = "true"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "FLIGHT_PROVIDER=mock is only allowed in dev/test") {
		t.Fatalf("mock airline in prod: %v", err)
	}
	c.BusProvider = "seatseller"
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "not built yet") {
		t.Fatalf("unbuilt supplier: %v", err)
	}
	c = base()
	c.AppEnv, c.FeatureBus, c.FeatureFlights = "dev", "", ""
	if !c.BusEnabled() || !c.FlightsEnabled() {
		t.Fatal("travel flags default on in dev")
	}
}
