package auth

import (
	"context"
	"log/slog"
)

// SmsSender delivers OTP codes. Production will use an MSG91 implementation
// (DLT-registered template); dev and tests use LogSender.
type SmsSender interface {
	SendOTP(ctx context.Context, phoneE164, code string) error
}

// LogSender prints the OTP to the API console. config.Load refuses
// SMS_PROVIDER=log outside dev/test, so this can't leak codes in production.
type LogSender struct{ Log *slog.Logger }

func (s LogSender) SendOTP(_ context.Context, phone, code string) error {
	s.Log.Warn("DEV OTP (not sent via SMS)", "phone", phone, "otp", code)
	return nil
}
