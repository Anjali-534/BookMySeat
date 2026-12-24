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
		OTPPepper: strings.Repeat("p", 20), SMSProvider: "log", PaymentProvider: "razorpay",
		RazorpayKeyID: "rzp_test_abc", RazorpayKeySecret: "s", RazorpayWebhookSecret: "w",
		TDSBase: "excl_gst", QRSigningKey: key32('q'), KYCEncKey: key32('k'), PushProvider: "log",
		HoldTTL: 600e9, MaxSeatsPerBooking: 10, SSEMaxPerIP: 6, OTPMaxAttempts: 5,
	}
}

func TestDevFallbacksOnlyOnLocalMachine(t *testing.T) {
	fallbacks := map[string]func(*Config){
		"fake payments":   func(c *Config) { c.PaymentProvider = "fake" },
		"derived QR key":  func(c *Config) { c.QRSigningKey = "" },
		"derived KYC key": func(c *Config) { c.KYCEncKey = "" },
		"webhook sim":     func(c *Config) { c.AppEnv = "dev"; c.DevWebhookSim = true },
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
	c.SMSProvider = "msg91"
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
