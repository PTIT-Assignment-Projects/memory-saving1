package gateway

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"kyuc/internal/gateway/db"
	"kyuc/internal/platform/auth"
	"kyuc/internal/platform/db"
	"kyuc/internal/platform/ids"
)

var (
	ErrInvalidCredentials = errors.New("gateway: invalid credentials")
	ErrInvalidSession     = errors.New("gateway: invalid session")
	ErrInvalidEmail       = errors.New("gateway: invalid email")
)

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

type SessionUser struct {
	SessionID   string
	UserID      string
	Email       string
	DisplayName string
	ExpiresAt   time.Time
}

type Store struct {
	pool   *pgxpool.Pool
	q      *gatewaydb.Queries
	health *db.Health
	log    *slog.Logger
}

func NewStore(pool *pgxpool.Pool, health *db.Health, log *slog.Logger) *Store {
	return &Store{pool: pool, q: gatewaydb.New(pool), health: health, log: log}
}

func (s *Store) Observe(err error) {
	if s.health != nil {
		s.health.Observe(err)
	}
}

// UpsertUser tạo người dùng mới hoặc đặt lại mật khẩu nếu email đã tồn tại (tiện cho createuser).
func (s *Store) UpsertUser(ctx context.Context, email, displayName, password string) (gatewaydb.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 || !emailRe.MatchString(email) {
		return gatewaydb.User{}, ErrInvalidEmail
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		if i := strings.Index(email, "@"); i > 0 {
			displayName = email[:i]
		}
	}
	displayName = truncate(displayName, 120)
	hash, err := auth.HashPassword(password)
	if err != nil {
		return gatewaydb.User{}, err
	}
	existing, err := s.q.GetUserByEmail(ctx, email)
	switch {
	case err == nil:
		if err := s.q.UpdateUserPassword(ctx, gatewaydb.UpdateUserPasswordParams{ID: existing.ID, PasswordHash: hash}); err != nil {
			return gatewaydb.User{}, err
		}
		return s.q.GetUserByID(ctx, existing.ID)
	case errors.Is(err, pgx.ErrNoRows):
		return s.q.CreateUser(ctx, gatewaydb.CreateUserParams{
			ID: ids.New("usr"), Email: email, PasswordHash: hash, DisplayName: displayName,
		})
	default:
		return gatewaydb.User{}, err
	}
}

func (s *Store) Authenticate(ctx context.Context, email, password string) (gatewaydb.User, error) {
	u, err := s.q.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if errors.Is(err, pgx.ErrNoRows) {
		return gatewaydb.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return gatewaydb.User{}, err
	}
	ok, err := auth.VerifyPassword(u.PasswordHash, password)
	if err != nil || !ok {
		return gatewaydb.User{}, ErrInvalidCredentials
	}
	return u, nil
}

func (s *Store) CreateSession(ctx context.Context, userID, tokenHash string, expiresAt time.Time, userAgent string) error {
	return s.q.CreateSession(ctx, gatewaydb.CreateSessionParams{
		ID:        tokenHash,
		UserID:    userID,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
		UserAgent: truncate(userAgent, 255),
	})
}

func (s *Store) SessionUser(ctx context.Context, tokenHash string) (SessionUser, error) {
	row, err := s.q.GetSessionUser(ctx, tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionUser{}, ErrInvalidSession
	}
	if err != nil {
		return SessionUser{}, err
	}
	if row.RevokedAt.Valid || !row.ExpiresAt.Valid || time.Now().After(row.ExpiresAt.Time) {
		return SessionUser{}, ErrInvalidSession
	}
	return SessionUser{
		SessionID: row.SessionID, UserID: row.UserID, Email: row.Email, DisplayName: row.DisplayName, ExpiresAt: row.ExpiresAt.Time,
	}, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash string) error {
	return s.q.RevokeSession(ctx, tokenHash)
}

func (s *Store) CleanupSessions(ctx context.Context) error {
	return s.q.DeleteExpiredSessions(ctx)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
