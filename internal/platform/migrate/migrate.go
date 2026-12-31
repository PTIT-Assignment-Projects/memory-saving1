// Package migrate chạy migration goose nhúng trong binary, đồng thời lưu checksum
// vào bảng schema_migrations để phát hiện migration đã áp dụng bị sửa.
package migrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

var (
	fileRe   = regexp.MustCompile(`^(\d{5})_([a-z0-9_]+)\.sql$`)
	schemaRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
)

type Migration struct {
	Version  int64
	Filename string
	Checksum string
}

type nopLogger struct{}

func (nopLogger) Fatal(...any)          {}
func (nopLogger) Fatalf(string, ...any) {}
func (nopLogger) Print(...any)          {}
func (nopLogger) Printf(string, ...any) {}
func (nopLogger) Println(...any)        {}

// Load đọc toàn bộ migration nhúng, kiểm tra đánh số liên tục từ 1 và marker goose.
func Load(fsys fs.FS) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations dir: %w", err)
	}
	var migs []Migration
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration %q: filename must match NNNNN_name.sql", e.Name())
		}
		ver, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || ver < 1 {
			return nil, fmt.Errorf("migration %q: invalid version", e.Name())
		}
		raw, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", e.Name(), err)
		}
		text := string(raw)
		if !strings.Contains(text, "-- +goose Up") || !strings.Contains(text, "-- +goose Down") {
			return nil, fmt.Errorf("migration %q: must contain both -- +goose Up and -- +goose Down", e.Name())
		}
		sum := sha256.Sum256(raw)
		migs = append(migs, Migration{Version: ver, Filename: e.Name(), Checksum: hex.EncodeToString(sum[:])})
	}
	if len(migs) == 0 {
		return nil, errors.New("no migration files found")
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].Version < migs[j].Version })
	for i, m := range migs {
		if m.Version != int64(i+1) {
			return nil, fmt.Errorf("migration versions must be contiguous from 1: got %d at position %d (%s)", m.Version, i+1, m.Filename)
		}
	}
	return migs, nil
}

// Up áp dụng toàn bộ migration còn thiếu. Trả về version hiện tại sau khi chạy.
func Up(ctx context.Context, dsn, schema, service string, fsys fs.FS, log *slog.Logger) (int64, error) {
	migs, err := Load(fsys)
	if err != nil {
		return 0, err
	}
	sqlDB, err := openDB(ctx, dsn, schema)
	if err != nil {
		return 0, err
	}
	defer sqlDB.Close()

	if err := ensureChecksumTable(ctx, sqlDB); err != nil {
		return 0, err
	}
	applied, err := loadApplied(ctx, sqlDB)
	if err != nil {
		return 0, err
	}
	if err := verifyApplied(migs, applied); err != nil {
		return 0, err
	}

	goose.SetLogger(nopLogger{})
	goose.SetBaseFS(fsys)
	if err := goose.SetDialect("postgres"); err != nil {
		return 0, fmt.Errorf("goose dialect: %w", err)
	}
	goose.SetTableName("goose_db_version")

	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return 0, fmt.Errorf("goose up (%s): %w", service, err)
	}
	current, err := goose.GetDBVersionContext(ctx, sqlDB)
	if err != nil {
		return 0, fmt.Errorf("goose current version (%s): %w", service, err)
	}
	maxEmbedded := migs[len(migs)-1].Version
	if current > maxEmbedded {
		return 0, fmt.Errorf("database version %d is newer than newest embedded migration %d for %s", current, maxEmbedded, service)
	}
	for _, m := range migs {
		if m.Version > current {
			continue
		}
		if _, ok := applied[m.Version]; ok {
			continue
		}
		if _, err := sqlDB.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, filename, checksum) VALUES ($1, $2, $3)
			 ON CONFLICT (version) DO NOTHING`, m.Version, m.Filename, m.Checksum); err != nil {
			return 0, fmt.Errorf("record migration %d: %w", m.Version, err)
		}
	}
	if log != nil {
		log.InfoContext(ctx, "migrations applied", "migration_service", service, "version", current, "embedded", len(migs))
	}
	return current, nil
}

// DownTo rollback về target version (0 = xoá sạch bảng do migration tạo).
func DownTo(ctx context.Context, dsn, schema, service string, fsys fs.FS, target int64, log *slog.Logger) error {
	if target < 0 {
		return errors.New("target version must be >= 0")
	}
	migs, err := Load(fsys)
	if err != nil {
		return err
	}
	sqlDB, err := openDB(ctx, dsn, schema)
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	if err := ensureChecksumTable(ctx, sqlDB); err != nil {
		return err
	}
	applied, err := loadApplied(ctx, sqlDB)
	if err != nil {
		return err
	}
	if err := verifyApplied(migs, applied); err != nil {
		return err
	}

	goose.SetLogger(nopLogger{})
	goose.SetBaseFS(fsys)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("goose dialect: %w", err)
	}
	goose.SetTableName("goose_db_version")

	if err := goose.DownToContext(ctx, sqlDB, ".", target); err != nil {
		return fmt.Errorf("goose down (%s) to %d: %w", service, target, err)
	}
	if _, err := sqlDB.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version > $1`, target); err != nil {
		return fmt.Errorf("prune schema_migrations: %w", err)
	}
	if log != nil {
		log.InfoContext(ctx, "migrations rolled back", "migration_service", service, "target", target)
	}
	return nil
}

func verifyApplied(migs []Migration, applied map[int64]string) error {
	byVersion := make(map[int64]Migration, len(migs))
	for _, m := range migs {
		byVersion[m.Version] = m
	}
	for ver, checksum := range applied {
		m, ok := byVersion[ver]
		if !ok {
			return fmt.Errorf("migration %d was applied to the database but is missing from this binary", ver)
		}
		if m.Checksum != checksum {
			return fmt.Errorf("migration %s was modified after being applied (checksum mismatch: db=%s binary=%s); add a new migration instead", m.Filename, checksum, m.Checksum)
		}
	}
	return nil
}

func ensureChecksumTable(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version bigint PRIMARY KEY,
		filename text NOT NULL,
		checksum text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`)
	if err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	return nil
}

func loadApplied(ctx context.Context, db *sql.DB) (map[int64]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT version, checksum FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var v int64
		var c string
		if err := rows.Scan(&v, &c); err != nil {
			return nil, fmt.Errorf("scan schema_migrations: %w", err)
		}
		out[v] = c
	}
	return out, rows.Err()
}

// openDB đảm bảo schema tồn tại (tạo nếu có quyền, bỏ qua nếu đã tồn tại) rồi mở
// *sql.DB với search_path trỏ vào schema đó.
func openDB(ctx context.Context, dsn, schema string) (*sql.DB, error) {
	if schema != "" && !schemaRe.MatchString(schema) {
		return nil, fmt.Errorf("invalid schema name %q", schema)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.ConnectTimeout = 5 * time.Second

	if schema != "" {
		adminCfg := cfg.Copy()
		conn, err := connectWithRetry(ctx, adminCfg)
		if err != nil {
			return nil, fmt.Errorf("connect database: %w", err)
		}
		var exists bool
		err = conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, schema).Scan(&exists)
		if err != nil {
			_ = conn.Close(ctx)
			return nil, fmt.Errorf("check schema %q: %w", schema, err)
		}
		if !exists {
			quoted := pgx.Identifier{schema}.Sanitize()
			if _, err := conn.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
				_ = conn.Close(ctx)
				return nil, fmt.Errorf("create schema %q: %w", schema, err)
			}
		}
		_ = conn.Close(ctx)
		if cfg.RuntimeParams == nil {
			cfg.RuntimeParams = map[string]string{}
		}
		cfg.RuntimeParams["search_path"] = schema
	}

	sqlDB := stdlib.OpenDB(*cfg)
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return sqlDB, nil
}

func connectWithRetry(ctx context.Context, cfg *pgx.ConnConfig) (*pgx.Conn, error) {
	delay := 300 * time.Millisecond
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		conn, err := pgx.ConnectConfig(attemptCtx, cfg)
		cancel()
		if err == nil {
			return conn, nil
		}
		lastErr = err
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		if delay < 3*time.Second {
			delay *= 2
		}
	}
	return nil, lastErr
}
