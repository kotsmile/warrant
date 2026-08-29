package pgx

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestIsTransientConnErr(t *testing.T) {
	// Arrange
	resetErr := &net.OpError{
		Op:  "read",
		Net: "tcp",
		Err: os.NewSyscallError("read", syscall.ECONNRESET),
	}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"conn reset wrapped like lib/pq returns it", fmt.Errorf("failed to begin tx: %w", resetErr), true},
		{"bare net.OpError", resetErr, true},
		{"driver.ErrBadConn", driver.ErrBadConn, true},
		{"io.EOF", io.EOF, true},
		{"io.ErrUnexpectedEOF", io.ErrUnexpectedEOF, true},
		{"broken pipe", os.NewSyscallError("write", syscall.EPIPE), true},
		{"plain error", errors.New("syntax error"), false},
		{"nil-wrapped business error", fmt.Errorf("constraint violation: %w", errors.New("duplicate key")), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got := isTransientConnErr(tt.err)

			// Assert
			if got != tt.want {
				t.Errorf("isTransientConnErr(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func newMockFactory(t *testing.T) (*TxFactory, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return NewTxFactory(sqlx.NewDb(db, "sqlmock")), mock
}

func TestWithTxPreservesExecErrorWhenTxAlreadyDone(t *testing.T) {
	// Arrange: commit/rollback both fail with ErrTxDone, mimicking the
	// driver-side rollback that database/sql performs on ctx cancellation.
	factory, mock := newMockFactory(t)
	mock.ExpectBegin()
	mock.ExpectRollback().WillReturnError(sql.ErrTxDone)
	execErr := errors.New("find daily scores: context canceled")

	// Act
	err := factory.WithTx(context.Background(), func(_ *sqlx.Tx) error {
		return execErr
	})

	// Assert: the exec error must surface untouched, not the rollback noise.
	if !errors.Is(err, execErr) {
		t.Fatalf("got %v, want original exec error", err)
	}
}

func TestWithTxKeepsBothErrorsOnRealRollbackFailure(t *testing.T) {
	// Arrange
	factory, mock := newMockFactory(t)
	mock.ExpectBegin()
	rollbackErr := errors.New("connection reset")
	mock.ExpectRollback().WillReturnError(rollbackErr)
	execErr := errors.New("insert failed")

	// Act
	err := factory.WithTx(context.Background(), func(_ *sqlx.Tx) error {
		return execErr
	})

	// Assert: a genuine rollback failure keeps both errors in the chain.
	if !errors.Is(err, execErr) || !errors.Is(err, rollbackErr) {
		t.Fatalf("got %v, want chain with exec and rollback errors", err)
	}
}
