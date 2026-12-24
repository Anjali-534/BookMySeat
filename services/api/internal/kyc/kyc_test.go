package kyc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func box(t *testing.T, b byte) *Box {
	t.Helper()
	bx, err := NewBox(bytes.Repeat([]byte{b}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return bx
}

func TestSealOpenRoundTrip(t *testing.T) {
	bx := box(t, 7)
	pid := uuid.New()
	for _, v := range []string{"ABCDE1234F", "123456789012345678", ""} {
		sealed, err := bx.Seal(pid, FieldPAN, v)
		if err != nil {
			t.Fatal(err)
		}
		if v != "" && bytes.Contains(sealed, []byte(v)) {
			t.Fatal("ciphertext contains the plaintext")
		}
		got, err := bx.Open(pid, FieldPAN, sealed)
		if err != nil || got != v {
			t.Fatalf("round trip %q: got %q, %v", v, got, err)
		}
	}
	a, _ := bx.Seal(pid, FieldPAN, "ABCDE1234F")
	b, _ := bx.Seal(pid, FieldPAN, "ABCDE1234F")
	if bytes.Equal(a, b) {
		t.Fatal("two seals of the same value must differ (random nonce)")
	}
}

func TestOpenRefusesTamperingAndMovedValues(t *testing.T) {
	bx := box(t, 7)
	pid := uuid.New()
	sealed, _ := bx.Seal(pid, FieldAccount, "123456789012")

	flip := bytes.Clone(sealed)
	flip[len(flip)-1] ^= 1
	cases := map[string]func() (string, error){
		"tampered":        func() (string, error) { return bx.Open(pid, FieldAccount, flip) },
		"other partner":   func() (string, error) { return bx.Open(uuid.New(), FieldAccount, sealed) },
		"other field":     func() (string, error) { return bx.Open(pid, FieldPAN, sealed) },
		"other key":       func() (string, error) { return box(t, 8).Open(pid, FieldAccount, sealed) },
		"truncated":       func() (string, error) { return bx.Open(pid, FieldAccount, sealed[:10]) },
		"unknown version": func() (string, error) { v := bytes.Clone(sealed); v[0] = 9; return bx.Open(pid, FieldAccount, v) },
		"empty":           func() (string, error) { return bx.Open(pid, FieldAccount, nil) },
	}
	for name, open := range cases {
		if _, err := open(); err != ErrOpen {
			t.Errorf("%s: expected ErrOpen, got %v", name, err)
		}
	}
	if _, err := NewBox(make([]byte, 16)); err == nil {
		t.Fatal("16-byte key must be refused (AES-256 only)")
	}
}

func TestValidators(t *testing.T) {
	if !ValidPAN("AAPFU0939F") || ValidPAN("AAPFU0939") || ValidPAN("aapfu0939f") || ValidPAN("1APFU0939F") {
		t.Fatal("PAN rules")
	}
	if Normalise(" aapfu 0939 f ") != "AAPFU0939F" {
		t.Fatal("Normalise")
	}
	if !ValidIFSC("HDFC0001234") || ValidIFSC("HDFC1001234") || ValidIFSC("HDF0001234") {
		t.Fatal("IFSC rules")
	}
	if !ValidAccountNumber("123456789") || !ValidAccountNumber(strings.Repeat("9", 18)) ||
		ValidAccountNumber("12345678") || ValidAccountNumber(strings.Repeat("9", 19)) || ValidAccountNumber("12345678A") {
		t.Fatal("account number rules")
	}

	// A well-formed GSTIN with a correct check character.
	good := "27AAPFU0939F1ZV"
	if e := GSTINError(good, "AAPFU0939F"); e != "" {
		t.Fatalf("valid GSTIN refused: %s", e)
	}
	if e := GSTINError(good, ""); e != "" {
		t.Fatalf("valid GSTIN refused without PAN: %s", e)
	}
	bad := map[string]string{
		"27AAPFU0939F1ZW": "check character", // last char changed
		"40AAPFU0939F1ZV": "state code",
		"00AAPFU0939F1ZV": "state code",
		"27AAPFU0939F1XV": "15 characters", // 14th must be Z
		"27AAPFU0939":     "15 characters",
	}
	for g, want := range bad {
		if e := GSTINError(g, ""); !strings.Contains(e, want) {
			t.Errorf("%s: want %q, got %q", g, want, e)
		}
	}
	if e := GSTINError(good, "ABCDE1234F"); !strings.Contains(e, "same PAN") {
		t.Fatalf("PAN mismatch: %q", e)
	}
	// 97 and 99 are valid special codes (check character recomputed).
	for _, sc := range []string{"97", "99", "01", "38"} {
		g := sc + "AAPFU0939F1Z"
		g += string(gstinCheckChar(g))
		if e := GSTINError(g, ""); e != "" {
			t.Errorf("state %s: %s", sc, e)
		}
	}
	if Last4("ABCDE1234F") != "234F" || Last4("12") != "12" {
		t.Fatal("Last4")
	}
}
