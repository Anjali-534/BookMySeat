// Package kyc encrypts and validates partner KYC and bank details.
//
// PAN and bank account numbers are sealed with AES-256-GCM (KYC_ENC_KEY)
// before they reach the database. A sealed value is
//
//	version (1 byte) | nonce (12 bytes) | ciphertext + GCM tag
//
// and the partner id and field name are bound in as additional data, so a
// ciphertext copied onto another partner, or from the PAN column into the
// account column, fails to open. Only the last 4 characters are stored in
// clear; no API returns the full values.
package kyc

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

const version byte = 1

// Fields bound into the additional data.
const (
	FieldPAN     = "pan"
	FieldAccount = "bank_account"
)

var ErrOpen = errors.New("kyc: value can't be decrypted")

type Box struct{ aead cipher.AEAD }

func NewBox(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("kyc: key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func aad(partnerID uuid.UUID, field string) []byte {
	return []byte("bookmyseat-kyc:v1:" + partnerID.String() + ":" + field)
}

// Seal encrypts plaintext for one partner's field.
func (b *Box) Seal(partnerID uuid.UUID, field, plaintext string) ([]byte, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte{version}, nonce...)
	return b.aead.Seal(out, nonce, []byte(plaintext), aad(partnerID, field)), nil
}

// Open decrypts a value sealed for this partner and field.
func (b *Box) Open(partnerID uuid.UUID, field string, sealed []byte) (string, error) {
	ns := b.aead.NonceSize()
	if len(sealed) < 1+ns+b.aead.Overhead() || sealed[0] != version {
		return "", ErrOpen
	}
	pt, err := b.aead.Open(nil, sealed[1:1+ns], sealed[1+ns:], aad(partnerID, field))
	if err != nil {
		return "", ErrOpen
	}
	return string(pt), nil
}

// Last4 returns the last 4 characters (the only part ever shown).
func Last4(s string) string {
	if len(s) <= 4 {
		return s
	}
	return s[len(s)-4:]
}

// ---------- validation ----------

var (
	panRe     = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
	gstinRe   = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
	ifscRe    = regexp.MustCompile(`^[A-Z]{4}0[A-Z0-9]{6}$`)
	accountRe = regexp.MustCompile(`^[0-9]{9,18}$`)
)

// Normalise uppercases and removes spaces (people paste "abcde 1234 f").
func Normalise(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), ""))
}

func ValidPAN(pan string) bool { return panRe.MatchString(pan) }

func ValidIFSC(ifsc string) bool { return ifscRe.MatchString(ifsc) }

func ValidAccountNumber(acct string) bool { return accountRe.MatchString(acct) }

// GST state codes (first two digits of a GSTIN): 01-38 are states and union
// territories, 97 is "other territory", 99 is "centre jurisdiction".
func validStateCode(code string) bool {
	if code == "97" || code == "99" {
		return true
	}
	n := int(code[0]-'0')*10 + int(code[1]-'0')
	return n >= 1 && n <= 38
}

const gstChars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// gstinCheckChar computes the 15th character of a GSTIN from the first 14
// (the published mod-36 scheme: alternate weights 1 and 2, digit-sum in base 36).
func gstinCheckChar(first14 string) byte {
	sum := 0
	for i := 0; i < 14; i++ {
		v := strings.IndexByte(gstChars, first14[i])
		p := v * (1 + i%2)
		sum += p/36 + p%36
	}
	return gstChars[(36-sum%36)%36]
}

// GSTINError explains why a GSTIN is invalid, or returns "" when it's valid.
// pan, when not empty, must match characters 3-12 of the GSTIN.
func GSTINError(gstin, pan string) string {
	switch {
	case !gstinRe.MatchString(gstin):
		return "GSTIN must be 15 characters: state code, PAN, entity number, Z, check character"
	case !validStateCode(gstin[:2]):
		return "GSTIN starts with an unknown state code " + gstin[:2]
	case gstinCheckChar(gstin[:14]) != gstin[14]:
		return "GSTIN check character doesn't match (typo?)"
	case pan != "" && gstin[2:12] != pan:
		return "GSTIN must contain the same PAN"
	}
	return ""
}
