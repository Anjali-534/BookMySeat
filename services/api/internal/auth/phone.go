package auth

import (
	"errors"
	"strings"
)

var ErrInvalidPhone = errors.New("invalid phone number")

// NormalizeIndianPhone accepts common Indian mobile formats and returns E.164
// (+91XXXXXXXXXX). Accepted: "9876543210", "09876543210", "919876543210",
// "+91 98765-43210". Mobile numbers must start with 6-9.
func NormalizeIndianPhone(in string) (string, error) {
	var b strings.Builder
	for i, r := range strings.TrimSpace(in) {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && i == 0:
		case r == ' ' || r == '-' || r == '(' || r == ')':
		default:
			return "", ErrInvalidPhone
		}
	}
	d := b.String()
	switch {
	case len(d) == 12 && strings.HasPrefix(d, "91"):
		d = d[2:]
	case len(d) == 11 && strings.HasPrefix(d, "0"):
		d = d[1:]
	}
	if len(d) != 10 || d[0] < '6' {
		return "", ErrInvalidPhone
	}
	return "+91" + d, nil
}

// MaskPhone renders +91XXXXXX3210 for logs.
func MaskPhone(p string) string {
	if len(p) < 4 {
		return "****"
	}
	return p[:3] + strings.Repeat("X", len(p)-7) + p[len(p)-4:]
}
