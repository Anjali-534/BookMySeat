package tickets

import (
	"bytes"
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"
)

func signer(t *testing.T, b byte) *Signer {
	s, err := NewSigner(bytes.Repeat([]byte{b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignVerifyRoundTrip(t *testing.T) {
	s := signer(t, 1)
	id := uuid.New()
	exp := time.Unix(1798000000, 0)
	tok := s.Sign(id, exp)
	if len(tok) != 114 || EncodedLen != 114 {
		t.Fatalf("token length %d (EncodedLen %d), want 114", len(tok), EncodedLen)
	}
	if !LooksLikeToken(tok) || LooksLikeToken("BKSABCD2345") {
		t.Fatal("LooksLikeToken")
	}
	if s.Sign(id, exp) != tok {
		t.Fatal("tokens must be deterministic")
	}
	got, err := s.Verify(tok)
	if err != nil || got.TicketID != id || !got.Expires.Equal(exp) {
		t.Fatalf("verify: %+v %v", got, err)
	}
	if got.Expired(exp.Add(-time.Second)) || !got.Expired(exp) {
		t.Fatal("Expired")
	}
}

func TestVerifyRejectsTamperingAndOtherKeys(t *testing.T) {
	s := signer(t, 1)
	tok := s.Sign(uuid.New(), time.Unix(1798000000, 0))
	raw, _ := base64.RawURLEncoding.DecodeString(tok)
	edit := func(f func(b []byte)) string {
		b := bytes.Clone(raw)
		f(b)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	cases := map[string]string{
		"ticket id changed":  edit(func(b []byte) { b[5] ^= 1 }),
		"expiry extended":    edit(func(b []byte) { b[17]++ }),
		"signature flipped":  edit(func(b []byte) { b[40] ^= 1 }),
		"unknown version":    edit(func(b []byte) { b[0] = 2 }),
		"truncated":          tok[:len(tok)-2],
		"padded":             tok + "==",
		"not base64url":      tok[:len(tok)-1] + "+",
		"garbage":            "hello",
		"booking code":       "BKSABCD2345",
		"other key":          signer(t, 2).Sign(uuid.New(), time.Unix(1798000000, 0)),
		"old T1 JSON format": "T1.eyJiIjoiMDAwMDAwMDAtMDAwMC0wMDAwLTAwMDAtMDAwMDAwMDAwMDAwIn0.AAAA",
	}
	for name, bad := range cases {
		if _, err := s.Verify(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestExpiryClamp(t *testing.T) {
	s := signer(t, 1)
	c, err := s.Verify(s.Sign(uuid.New(), time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)))
	if err != nil || c.Expires.Unix() != int64(^uint32(0)) {
		t.Fatalf("far-future expiry: %v %v", c.Expires, err)
	}
}

func TestNewSignerSeedLength(t *testing.T) {
	if _, err := NewSigner(make([]byte, 31)); err == nil {
		t.Fatal("31-byte seed accepted")
	}
}
