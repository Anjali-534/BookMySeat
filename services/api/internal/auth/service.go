package auth

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Anjali-534/bookmyseat/services/api/internal/db"
)

var (
	ErrRefreshInvalid = errors.New("refresh_invalid")
	ErrUserBlocked    = errors.New("user_blocked")
)

type Session struct {
	AccessToken      string    `json:"access_token"`
	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	TokenType        string    `json:"token_type"`
}

type ClientInfo struct {
	UserAgent string
	IP        string
}

type Service struct {
	pool       *pgxpool.Pool
	q          *db.Queries
	tokens     *Tokens
	otp        *OTP
	refreshTTL time.Duration
	reuseGrace time.Duration
}

func NewService(pool *pgxpool.Pool, tokens *Tokens, otp *OTP, refreshTTL, reuseGrace time.Duration) *Service {
	return &Service{pool: pool, q: db.New(pool), tokens: tokens, otp: otp, refreshTTL: refreshTTL, reuseGrace: reuseGrace}
}

func (s *Service) SendOTP(ctx context.Context, phone string) (SendResult, error) {
	return s.otp.Send(ctx, phone)
}

// Login verifies the OTP, creates the user on first login and starts a new
// refresh-token family.
func (s *Service) Login(ctx context.Context, phone, code string, ci ClientInfo) (Session, db.UpsertUserOnLoginRow, error) {
	if err := s.otp.Verify(ctx, phone, code); err != nil {
		return Session{}, db.UpsertUserOnLoginRow{}, err
	}
	u, err := s.q.UpsertUserOnLogin(ctx, phone)
	if err != nil {
		return Session{}, u, err
	}
	if u.IsBlocked {
		return Session{}, u, ErrUserBlocked
	}
	sess, err := s.issue(ctx, s.q, u.ID, u.Role, uuid.New(), ci)
	return sess, u, err
}

// Refresh rotates a refresh token.
//
//   - valid token → revoked as "rotated", a new token in the same family is issued
//   - a token rotated less than REFRESH_REUSE_GRACE ago → allowed again
//     (parallel requests from one client), new token issued
//   - any other revoked token → reuse detected: the whole family is revoked
func (s *Service) Refresh(ctx context.Context, raw string, ci ClientInfo) (Session, error) {
	if raw == "" {
		return Session{}, ErrRefreshInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := s.q.WithTx(tx)

	row, err := q.GetRefreshTokenForUpdate(ctx, HashRefreshToken(raw))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrRefreshInvalid
	}
	if err != nil {
		return Session{}, err
	}
	now := time.Now()
	if row.RevokedAt != nil {
		inGrace := row.RevokeReason != nil && *row.RevokeReason == "rotated" && now.Sub(*row.RevokedAt) <= s.reuseGrace
		if !inGrace {
			if _, err := q.RevokeRefreshFamily(ctx, db.RevokeRefreshFamilyParams{
				FamilyID: row.FamilyID, Reason: strPtr("reuse_detected"),
			}); err != nil {
				return Session{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return Session{}, err
			}
			return Session{}, ErrRefreshInvalid
		}
	}
	if now.After(row.ExpiresAt) {
		return Session{}, ErrRefreshInvalid
	}
	u, err := q.GetUser(ctx, row.UserID)
	if err != nil {
		return Session{}, err
	}
	if u.IsBlocked {
		_, _ = q.RevokeRefreshFamily(ctx, db.RevokeRefreshFamilyParams{FamilyID: row.FamilyID, Reason: strPtr("admin")})
		_ = tx.Commit(ctx)
		return Session{}, ErrUserBlocked
	}
	sess, newID, err := s.issueWithID(ctx, q, u.ID, u.Role, row.FamilyID, ci)
	if err != nil {
		return Session{}, err
	}
	if row.RevokedAt == nil {
		if err := q.RevokeRefreshToken(ctx, db.RevokeRefreshTokenParams{
			ID: row.ID, Reason: strPtr("rotated"), ReplacedBy: &newID,
		}); err != nil {
			return Session{}, err
		}
	}
	return sess, tx.Commit(ctx)
}

// Logout revokes the token's whole family (this device's session).
// Unknown tokens are ignored so logout is always safe to call.
func (s *Service) Logout(ctx context.Context, raw string) error {
	if raw == "" {
		return nil
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		row, err := q.GetRefreshTokenForUpdate(ctx, HashRefreshToken(raw))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = q.RevokeRefreshFamily(ctx, db.RevokeRefreshFamilyParams{FamilyID: row.FamilyID, Reason: strPtr("logout")})
		return err
	})
}

func (s *Service) issue(ctx context.Context, q *db.Queries, uid uuid.UUID, role string, family uuid.UUID, ci ClientInfo) (Session, error) {
	sess, _, err := s.issueWithID(ctx, q, uid, role, family, ci)
	return sess, err
}

func (s *Service) issueWithID(ctx context.Context, q *db.Queries, uid uuid.UUID, role string, family uuid.UUID, ci ClientInfo) (Session, uuid.UUID, error) {
	access, aexp, err := s.tokens.IssueAccess(uid, role)
	if err != nil {
		return Session{}, uuid.Nil, err
	}
	raw, hash, err := NewRefreshToken()
	if err != nil {
		return Session{}, uuid.Nil, err
	}
	rexp := time.Now().Add(s.refreshTTL)
	id, err := q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
		UserID: uid, FamilyID: family, TokenHash: hash, ExpiresAt: rexp,
		UserAgent: truncPtr(ci.UserAgent, 255), Ip: truncPtr(ci.IP, 64),
	})
	if err != nil {
		return Session{}, uuid.Nil, err
	}
	return Session{
		AccessToken: access, AccessExpiresAt: aexp,
		RefreshToken: raw, RefreshExpiresAt: rexp, TokenType: "Bearer",
	}, id, nil
}

func strPtr(s string) *string { return &s }

func truncPtr(s string, n int) *string {
	if s == "" {
		return nil
	}
	if len(s) > n {
		s = s[:n]
	}
	return &s
}
