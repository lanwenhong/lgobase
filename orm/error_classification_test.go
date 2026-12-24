package orm

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

type classificationMySQLError struct{ number uint16 }

func (e *classificationMySQLError) Error() string       { return "mysql error" }
func (e *classificationMySQLError) MySQLNumber() uint16 { return e.number }

type classificationPostgresError struct{ state string }

func (e *classificationPostgresError) Error() string    { return "postgres error" }
func (e *classificationPostgresError) SQLState() string { return e.state }

func TestClassifyExecutionErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ExecutionErrorKind
	}{
		{name: "deadline", err: context.DeadlineExceeded, want: ExecutionErrorDeadlineExceeded},
		{name: "canceled", err: context.Canceled, want: ExecutionErrorCanceled},
		{name: "mysql deadlock", err: &classificationMySQLError{number: 1213}, want: ExecutionErrorDeadlock},
		{name: "mysql lock timeout", err: &classificationMySQLError{number: 1205}, want: ExecutionErrorLockTimeout},
		{name: "postgres deadlock", err: &classificationPostgresError{state: "40P01"}, want: ExecutionErrorDeadlock},
		{name: "postgres lock timeout", err: &classificationPostgresError{state: "55P03"}, want: ExecutionErrorLockTimeout},
		{name: "postgres serialization", err: &classificationPostgresError{state: "40001"}, want: ExecutionErrorSerializationFailure},
		{name: "wrapped", err: fmt.Errorf("write failed: %w", &classificationMySQLError{number: 1213}), want: ExecutionErrorDeadlock},
		{name: "unknown", err: errors.New("other"), want: ExecutionErrorUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyError(tc.err); got != tc.want {
				t.Fatalf("kind = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestExecutionErrorClassificationDoesNotEraseOriginalError(t *testing.T) {
	original := &classificationMySQLError{number: 1213}
	err := fmt.Errorf("transaction failed: %w", original)
	if !IsDeadlock(err) {
		t.Fatal("expected deadlock classification")
	}
	var got *classificationMySQLError
	if !errors.As(err, &got) || got != original {
		t.Fatalf("original error was not preserved: %v", err)
	}
	if IsLockTimeout(err) || IsExecutionCanceled(err) {
		t.Fatal("deadlock was misclassified")
	}
}

func TestReplicaConnectivityClassification(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "mysql server shutdown", err: &classificationMySQLError{number: 1053}, want: true},
		{name: "mysql server gone", err: &classificationMySQLError{number: 2006}, want: true},
		{name: "postgres connection exception", err: &classificationPostgresError{state: "08006"}, want: true},
		{name: "connection refused text", err: errors.New("dial tcp: connection refused"), want: true},
		{name: "syntax error", err: errors.New("syntax error near SELECT"), want: false},
		{name: "caller canceled", err: errors.New("connection refused"), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testContext := ctx
			if tc.name == "caller canceled" {
				var cancel context.CancelFunc
				testContext, cancel = context.WithCancel(ctx)
				cancel()
			}
			if got := isReplicaConnectivityError(testContext, tc.err); got != tc.want {
				t.Fatalf("connectivity classification = %v, want %v", got, tc.want)
			}
		})
	}
}
