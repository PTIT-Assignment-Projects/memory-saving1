package gateway

import (
	"context"
	"log/slog"

	"kyuc/internal/platform/config"
	"kyuc/internal/platform/db"
)

// CreateUser tạo người dùng hoặc đặt lại mật khẩu (dùng cho subcommand createuser).
// Chỉ cần KYUC_GATEWAY_DATABASE_URL, không cần token nội bộ hay credential storage.
func CreateUser(ctx context.Context, email, displayName, password string) (string, error) {
	r := &config.Reader{}
	dsn := r.Required("KYUC_GATEWAY_DATABASE_URL")
	maxConns := r.Int("KYUC_DB_MAX_CONNS", 5)
	if err := r.Err(); err != nil {
		return "", err
	}
	pool, err := db.Open(ctx, dsn, "gateway", maxConns)
	if err != nil {
		return "", err
	}
	defer pool.Close()
	store := NewStore(pool, nil, slog.Default())
	u, err := store.UpsertUser(ctx, email, displayName, password)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}
