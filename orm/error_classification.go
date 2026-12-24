package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"reflect"
	"strings"
)

// ExecutionErrorKind identifies database execution failures that callers may
// handle explicitly. The ORM never retries a statement automatically because
// a replay could duplicate a non-idempotent write.
type ExecutionErrorKind uint8

const (
	ExecutionErrorUnknown ExecutionErrorKind = iota
	ExecutionErrorCanceled
	ExecutionErrorDeadlineExceeded
	ExecutionErrorDeadlock
	ExecutionErrorLockTimeout
	ExecutionErrorSerializationFailure
)

func (k ExecutionErrorKind) String() string {
	switch k {
	case ExecutionErrorCanceled:
		return "canceled"
	case ExecutionErrorDeadlineExceeded:
		return "deadline_exceeded"
	case ExecutionErrorDeadlock:
		return "deadlock"
	case ExecutionErrorLockTimeout:
		return "lock_timeout"
	case ExecutionErrorSerializationFailure:
		return "serialization_failure"
	default:
		return "unknown"
	}
}

// ClassifyError maps context cancellation and known MySQL/PostgreSQL driver
// errors to a stable category while preserving the original error for errors.Is
// and errors.As checks. Unknown driver errors are returned as Unknown.
func ClassifyError(err error) ExecutionErrorKind {
	if err == nil {
		return ExecutionErrorUnknown
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ExecutionErrorDeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return ExecutionErrorCanceled
	}
	if number, ok := mysqlErrorNumber(err); ok {
		switch number {
		case 1213:
			return ExecutionErrorDeadlock
		case 1205:
			return ExecutionErrorLockTimeout
		case 1317:
			return ExecutionErrorCanceled
		}
	}
	if state, ok := postgresSQLState(err); ok {
		switch state {
		case "40P01":
			return ExecutionErrorDeadlock
		case "55P03":
			return ExecutionErrorLockTimeout
		case "40001":
			return ExecutionErrorSerializationFailure
		case "57014":
			return ExecutionErrorCanceled
		}
	}
	return ExecutionErrorUnknown
}

type mysqlNumberError interface{ MySQLNumber() uint16 }
type sqlStateError interface{ SQLState() string }

func mysqlErrorNumber(err error) (uint16, bool) {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if carrier, ok := current.(mysqlNumberError); ok {
			return carrier.MySQLNumber(), true
		}
		typ := reflect.TypeOf(current)
		value := reflect.ValueOf(current)
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
			if value.IsNil() {
				continue
			}
			value = value.Elem()
		}
		if strings.Contains(typ.PkgPath(), "go-sql-driver/mysql") && typ.Name() == "MySQLError" {
			field := value.FieldByName("Number")
			if field.IsValid() && field.CanUint() {
				return uint16(field.Uint()), true
			}
		}
	}
	return 0, false
}

func postgresSQLState(err error) (string, bool) {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if carrier, ok := current.(sqlStateError); ok {
			return carrier.SQLState(), true
		}
		typ := reflect.TypeOf(current)
		value := reflect.ValueOf(current)
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
			if value.IsNil() {
				continue
			}
			value = value.Elem()
		}
		if strings.Contains(typ.PkgPath(), "lib/pq") && typ.Name() == "Error" {
			field := value.FieldByName("Code")
			if field.IsValid() && field.Kind() == reflect.String {
				return field.String(), true
			}
		}
	}
	return "", false
}

// IsDeadlock reports whether err is a recognized deadlock failure.
func IsDeadlock(err error) bool { return ClassifyError(err) == ExecutionErrorDeadlock }

// IsLockTimeout reports whether err is a recognized lock wait timeout.
func IsLockTimeout(err error) bool { return ClassifyError(err) == ExecutionErrorLockTimeout }

// IsExecutionCanceled reports cancellation or deadline expiration from an
// execution context.
func IsExecutionCanceled(err error) bool {
	kind := ClassifyError(err)
	return kind == ExecutionErrorCanceled || kind == ExecutionErrorDeadlineExceeded
}

// isReplicaConnectivityError reports failures that indicate a read replica
// connection or server became unavailable. SQL syntax, constraint, lock and
// application errors deliberately return false so a bad query cannot eject a
// healthy replica. Caller cancellation also never changes replica health.
func isReplicaConnectivityError(ctx context.Context, err error) bool {
	if err == nil || (ctx != nil && ctx.Err() != nil) || IsExecutionCanceled(err) {
		return false
	}
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) || errors.Is(err, io.EOF) {
		return true
	}
	var networkError net.Error
	if errors.As(err, &networkError) {
		return true
	}
	if number, ok := mysqlErrorNumber(err); ok {
		switch number {
		case 1053, 2002, 2003, 2006, 2013, 2055:
			return true
		}
	}
	if state, ok := postgresSQLState(err); ok && strings.HasPrefix(state, "08") {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"connection refused",
		"connection reset by peer",
		"broken pipe",
		"server closed the connection unexpectedly",
		"connection timed out",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
