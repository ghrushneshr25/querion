package db

import (
	"context"
	"errors"
	"testing"

	apperrors "github.com/ghrushneshr25/querion/internal/common/errors"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsConnectionError(t *testing.T) {
	if !IsConnectionError(&pgconn.PgError{Code: "08006", Message: "connection failure"}) {
		t.Fatal("SQLSTATE class 08 should be a connection error")
	}
	if IsConnectionError(&pgconn.PgError{Code: "42601", Message: "syntax error"}) {
		t.Fatal("SQL syntax errors are not connection errors")
	}
	if IsConnectionError(context.DeadlineExceeded) || IsConnectionError(context.Canceled) {
		t.Fatal("context cancellation is not a connection error")
	}
	if !IsConnectionError(errors.New("dial tcp 127.0.0.1:15432: connect: connection refused")) {
		t.Fatal("dial/refused error should be a connection error")
	}
	if !IsConnectionError(apperrors.New(apperrors.KindDatabase, "p", "unexpected EOF")) {
		t.Fatal("wrapped EOF message should be a connection error")
	}
	if IsConnectionError(errors.New("syntax error at or near FROM")) {
		t.Fatal("plain SQL error should not be treated as a connection error")
	}
}
