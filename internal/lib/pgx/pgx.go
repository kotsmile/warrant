// Package ops provides infrastructure for the application.
package pgx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/jmoiron/sqlx"
)

type TxFactory struct {
	db *sqlx.DB
}

func NewTxFactory(db *sqlx.DB) *TxFactory {
	return &TxFactory{
		db: db,
	}
}

// beginTxAttempts bounds BEGIN retries after the managed-PG pooler drops
// every pooled connection at once: each failed attempt discards one stale
// connection, so a couple of retries reach a fresh one. BEGIN is
// side-effect-free, which makes retrying safe.
const beginTxAttempts = 3

func (f *TxFactory) WithTx(ctx context.Context, execFn func(tx *sqlx.Tx) error) error {
	tx, err := f.beginTx(ctx)
	if err != nil {
		return err
	}

	if err := execFn(tx); err != nil {
		// database/sql auto-rolls back when ctx is cancelled, so Rollback
		// returning ErrTxDone is expected; never let a rollback failure
		// mask the execFn error.
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			return errors.Join(err, fmt.Errorf("failed to rollback tx: %w", rollbackErr))
		}
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit tx: %w", err)
	}

	return nil
}

func (f *TxFactory) beginTx(ctx context.Context) (*sqlx.Tx, error) {
	var err error
	for attempt := 1; attempt <= beginTxAttempts; attempt++ {
		var tx *sqlx.Tx
		tx, err = f.db.BeginTxx(ctx, nil)
		if err == nil {
			return tx, nil
		}
		if ctx.Err() != nil || !isTransientConnErr(err) {
			break
		}
	}
	return nil, fmt.Errorf("failed to begin tx: %w", err)
}

func isTransientConnErr(err error) bool {
	if errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr)
}

// EscapeLike escapes SQL LIKE/ILIKE wildcard characters (%, _).
func EscapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}

type PostgresConfig struct {
	Addr     string `yaml:"addr" validate:"required"`
	Name     string `yaml:"name" validate:"required"`
	User     string `yaml:"user" validate:"required"`
	Password string `yaml:"password" validate:"required"`
	MaxConns int    `yaml:"max_conn" validate:"required"`
	SSLMode  string `yaml:"sslmode" validate:"oneof=disable require verify-ca verify-full"`
}

func (p *PostgresConfig) Default() {
	if p.SSLMode == "" {
		p.SSLMode = "disable"
	}
}

func NewDB(cfg PostgresConfig) (*sqlx.DB, error) {
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("invalid postgres addr %q: %w", cfg.Addr, err)
	}

	db, err := sqlx.Open("postgres", fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		host,
		port,
		cfg.User,
		cfg.Password,
		cfg.Name,
		cfg.SSLMode,
	))
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}
	db.SetMaxOpenConns(cfg.MaxConns)
	db.SetMaxIdleConns(cfg.MaxConns / 2)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)

	return db, nil
}
