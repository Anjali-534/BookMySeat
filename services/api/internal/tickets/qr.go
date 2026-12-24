// Package tickets signs and verifies seat ticket QR tokens.
//
// One QR per seat. A token is base64url (no padding) of 85 bytes:
//
//	[0]      version (Version, currently 1)
//	[1:17]   ticket id (booking_items.id), raw UUID bytes
//	[17:21]  expiry, unix seconds, big-endian uint32
//	[21:85]  Ed25519 signature over bytes [0:21]
//
// That is 114 characters, about a third of the old JSON token, so the QR is
// much less dense. Everything else (booking, show, venue, partner, date) is
// looked up on the server after the signature checks out, so a forged or
// edited QR never reaches the database.
//
// Tokens are deterministic (Ed25519 is), so they're computed on the fly for
// confirmed bookings instead of being stored. Revocation is the seat's ticket
// status: a void or used ticket fails at the atomic UPDATE.
package tickets

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Version is the token format byte. Bump it (and keep verifying the old one
// for as long as old tokens can still be scanned) to change the format.
const Version byte = 1

const (
	payloadLen = 1 + 16 + 4
	tokenLen   = payloadLen + ed25519.SignatureSize // 85 bytes
)

// EncodedLen is the length of a token string.
var EncodedLen = b64.EncodedLen(tokenLen) // 114

type Claims struct {
	TicketID uuid.UUID
	Expires  time.Time // second precision
}

type Signer struct {
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

// NewSigner builds a signer from a 32-byte Ed25519 seed.
func NewSigner(seed []byte) (*Signer, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("tickets: seed must be 32 bytes")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	return &Signer{priv: priv, pub: priv.Public().(ed25519.PublicKey)}, nil
}

var b64 = base64.RawURLEncoding

// Sign returns the token for one seat ticket. Expiry is clamped to what a
// uint32 of unix seconds can hold (year 2106).
func (s *Signer) Sign(ticketID uuid.UUID, expires time.Time) string {
	buf := make([]byte, payloadLen, tokenLen)
	buf[0] = Version
	copy(buf[1:17], ticketID[:])
	exp := max(min(expires.Unix(), int64(^uint32(0))), 0)
	binary.BigEndian.PutUint32(buf[17:21], uint32(exp))
	buf = append(buf, ed25519.Sign(s.priv, buf)...)
	return b64.EncodeToString(buf)
}

var ErrInvalid = errors.New("invalid ticket QR")

// Verify checks the format, version and signature and returns the claims.
// It does not check expiry: the gate looks the ticket up first so it can say
// why a ticket is refused (e.g. wrong show date), then calls Expired.
func (s *Signer) Verify(token string) (Claims, error) {
	token = strings.TrimSpace(token)
	if len(token) != EncodedLen {
		return Claims{}, ErrInvalid
	}
	raw, err := b64.DecodeString(token)
	if err != nil || len(raw) != tokenLen || raw[0] != Version {
		return Claims{}, ErrInvalid
	}
	if !ed25519.Verify(s.pub, raw[:payloadLen], raw[payloadLen:]) {
		return Claims{}, ErrInvalid
	}
	id, err := uuid.FromBytes(raw[1:17])
	if err != nil || id == uuid.Nil {
		return Claims{}, ErrInvalid
	}
	return Claims{TicketID: id, Expires: time.Unix(int64(binary.BigEndian.Uint32(raw[17:21])), 0)}, nil
}

// Expired reports whether the token's expiry has passed.
func (c Claims) Expired(now time.Time) bool { return !now.Before(c.Expires) }

// LooksLikeToken tells a scanned QR apart from a typed booking code (booking
// codes are a short prefix + 8 characters). Old or foreign QR payloads that
// are long also count as tokens, so they fail verification as "invalid"
// instead of being looked up as a code.
func LooksLikeToken(s string) bool { return len(strings.TrimSpace(s)) >= 40 }

// ExpiryFor is when a seat's QR stops working: 6 hours after the show ends.
func ExpiryFor(showEndsAt time.Time) time.Time { return showEndsAt.Add(6 * time.Hour) }
