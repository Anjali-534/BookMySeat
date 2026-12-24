package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func TestNormalizeIndianPhone(t *testing.T) {
	ok := map[string]string{
		"9876543210":       "+919876543210",
		"09876543210":      "+919876543210",
		"919876543210":     "+919876543210",
		"+91 98765-43210":  "+919876543210",
		" +91(98765)43210": "+919876543210",
		"6000000000":       "+916000000000",
	}
	for in, want := range ok {
		got, err := NormalizeIndianPhone(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "12345", "5876543210", "98765432101", "+1 9876543210", "98765a3210", "9876+543210"} {
		if _, err := NormalizeIndianPhone(in); err == nil {
			t.Errorf("%q: expected error", in)
		}
	}
}

func TestMaskPhone(t *testing.T) {
	if got := MaskPhone("+919876543210"); got != "+91XXXXXX3210" {
		t.Fatalf("got %q", got)
	}
}

func TestAccessTokenRoundTrip(t *testing.T) {
	tk := NewTokens(strings.Repeat("s", 32), "iss", 15*time.Minute)
	uid := uuid.New()
	raw, exp, err := tk.IssueAccess(uid, RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Until(exp); d < 14*time.Minute || d > 15*time.Minute {
		t.Fatalf("unexpected ttl %s", d)
	}
	c, err := tk.ParseAccess(raw)
	if err != nil || c.UserID != uid || c.Role != RoleAdmin {
		t.Fatalf("got %+v %v", c, err)
	}
}

func TestAccessTokenRejections(t *testing.T) {
	secret := strings.Repeat("s", 32)
	tk := NewTokens(secret, "iss", 15*time.Minute)
	uid := uuid.New()

	// expired
	past := NewTokens(secret, "iss", 15*time.Minute)
	past.now = func() time.Time { return time.Now().Add(-time.Hour) }
	expired, _, _ := past.IssueAccess(uid, RoleUser)
	if _, err := tk.ParseAccess(expired); err == nil {
		t.Error("expired token accepted")
	}
	// wrong secret
	other, _, _ := NewTokens(strings.Repeat("x", 32), "iss", time.Minute).IssueAccess(uid, RoleUser)
	if _, err := tk.ParseAccess(other); err == nil {
		t.Error("token with wrong secret accepted")
	}
	// wrong issuer
	wrongIss, _, _ := NewTokens(secret, "other", time.Minute).IssueAccess(uid, RoleUser)
	if _, err := tk.ParseAccess(wrongIss); err == nil {
		t.Error("token with wrong issuer accepted")
	}
	// alg=none
	none := jwt.NewWithClaims(jwt.SigningMethodNone, jwtClaims{Role: RoleAdmin, RegisteredClaims: jwt.RegisteredClaims{
		Subject: uid.String(), Issuer: "iss", Audience: jwt.ClaimStrings{"bookmyseat"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}})
	noneRaw, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := tk.ParseAccess(noneRaw); err == nil {
		t.Error("alg=none token accepted")
	}
	// forged role
	forged := jwt.NewWithClaims(jwt.SigningMethodHS256, jwtClaims{Role: "partner_owner", RegisteredClaims: jwt.RegisteredClaims{
		Subject: uid.String(), Issuer: "iss", Audience: jwt.ClaimStrings{"bookmyseat"},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}})
	forgedRaw, _ := forged.SignedString([]byte(secret))
	if _, err := tk.ParseAccess(forgedRaw); err == nil {
		t.Error("token with non-platform role accepted")
	}
}

func TestRefreshTokenHashing(t *testing.T) {
	raw, hash, err := NewRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 40 || HashRefreshToken(raw) != hash || strings.Contains(hash, raw) {
		t.Fatal("bad refresh token generation")
	}
	raw2, _, _ := NewRefreshToken()
	if raw == raw2 {
		t.Fatal("refresh tokens not random")
	}
}
