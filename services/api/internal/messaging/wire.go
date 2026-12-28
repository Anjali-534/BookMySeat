package messaging

import (
	"fmt"
	"log/slog"
	"sort"

	"github.com/Anjali-534/bookmyseat/services/api/internal/auth"
	"github.com/Anjali-534/bookmyseat/services/api/internal/config"
	"github.com/Anjali-534/bookmyseat/services/api/internal/notify"
)

// Senders are the configured providers, shared by the API (OTP) and the
// worker (notifications).
type Senders struct {
	OTP   auth.SmsSender
	SMS   notify.SMSSender
	Email notify.EmailSender
}

// FromConfig builds the senders. config.Load has already refused the dev
// loggers outside dev/test and off a local machine, and checked the MSG91 /
// Resend settings.
func FromConfig(cfg config.Config, log *slog.Logger) (Senders, error) {
	var s Senders
	switch cfg.SMSProvider {
	case "log":
		s.OTP = auth.LogSender{Log: log}
		s.SMS = notify.LogSMS{Log: log}
	case "msg91":
		tpl, err := config.ParseSMSTemplates(cfg.MSG91SMSTemplates)
		if err != nil {
			return s, err
		}
		m := &MSG91{AuthKey: cfg.MSG91AuthKey, SenderID: cfg.MSG91SenderID, OTPTemplateID: cfg.MSG91OTPTemplateID,
			Templates: tpl, OTPExpiry: cfg.OTPTTL}
		s.OTP, s.SMS = m, m
		if missing := MissingTemplates(tpl); len(missing) > 0 {
			log.Warn("MSG91: no SMS template for these notification kinds; they will be marked failed", "kinds", missing)
		}
	default:
		return s, fmt.Errorf("SMS_PROVIDER %q is not supported (log | msg91)", cfg.SMSProvider)
	}
	switch cfg.EmailProvider {
	case "log":
		s.Email = notify.LogEmail{Log: log}
	case "resend":
		s.Email = &Resend{APIKey: cfg.ResendAPIKey, From: cfg.EmailFrom}
	default:
		return s, fmt.Errorf("EMAIL_PROVIDER %q is not supported (log | resend)", cfg.EmailProvider)
	}
	return s, nil
}

// MissingTemplates lists the notification kinds sent by SMS that have no
// MSG91 template.
func MissingTemplates(tpl map[string]string) []string {
	var out []string
	for _, k := range notify.SMSKinds {
		if tpl[k] == "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
