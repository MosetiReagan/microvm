package database

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var migrationFS embed.FS

type DB struct{ Pool *pgxpool.Pool }

func Open(ctx context.Context, url string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	cfg.MaxConns = 16
	cfg.MinConns = 1
	cfg.MaxConnLifetime = 30 * time.Minute
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := p.Ping(ctx); err != nil {
		p.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	db := &DB{Pool: p}
	if err := db.Migrate(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() { db.Pool.Close() }

func (db *DB) Migrate(ctx context.Context) error {
	files, err := migrationFS.ReadDir(".")
	if err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(file.Name(), "_", 2)
		if len(parts) != 2 {
			return fmt.Errorf("invalid migration filename %q", file.Name())
		}
		version, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return fmt.Errorf("invalid migration filename %q", file.Name())
		}
		data, err := migrationFS.ReadFile(file.Name())
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(734508120)`); err == nil {
			_, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version bigint PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`)
		}
		var existing string
		if err == nil {
			err = tx.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version=$1`, version).Scan(&existing)
		}
		if err == nil {
			if existing != hex.EncodeToString(sum[:]) {
				err = fmt.Errorf("migration %d checksum changed", version)
			} else {
				err = tx.Commit(ctx)
			}
		} else if err == pgx.ErrNoRows {
			if _, err = tx.Exec(ctx, string(data)); err == nil {
				_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version,checksum) VALUES($1,$2)`, version, hex.EncodeToString(sum[:]))
			}
			if err == nil {
				err = tx.Commit(ctx)
			}
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %d: %w", version, err)
		}
	}
	return nil
}

func TokenHash(token string) []byte { sum := sha256.Sum256([]byte(token)); return sum[:] }

func (db *DB) EnsureBootstrapToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	if len(token) < 32 {
		return fmt.Errorf("bootstrap token must contain at least 32 characters")
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO api_tokens(token_hash,subject,namespace,role) VALUES($1,'bootstrap','local','owner') ON CONFLICT(token_hash) DO NOTHING`, TokenHash(token))
	return err
}
