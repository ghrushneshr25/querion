package db

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"
)

// IsConnectionError reports whether err indicates that the database transport
// or server connection was lost (as opposed to a SQL or validation error).
func IsConnectionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.HasPrefix(pgErr.Code, "08")
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	for _, target := range []error{io.EOF, io.ErrUnexpectedEOF, syscall.ECONNRESET, syscall.ECONNREFUSED, syscall.EPIPE} {
		if errors.Is(err, target) {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"dial tcp",
		"connection refused",
		"connection reset",
		"connection reset by peer",
		"broken pipe",
		"unexpected eof",
		"conn closed",
		"connection closed",
		"server closed the connection",
		"failed to connect",
		"no such host",
		"i/o timeout",
		"network is unreachable",
		"connection timed out",
		"connection timeout expired",
		"database system is shutting down",
		"terminating connection",
		"closed pool",
		"pool is closed",
		"sqlstate 08",
		"sqlstate 57p0",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}
