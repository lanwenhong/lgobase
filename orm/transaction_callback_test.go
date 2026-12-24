package orm

import (
	"context"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

var errTransactionCallback = errors.New("transaction callback error")
var errTransactionPanic = errors.New("transaction callback panic")

func openTransactionCallbackDB(t *testing.T, mode string) *DB {
	t.Helper()
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: mode, Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestTransactionContextCommitsSuccessfulCallback(t *testing.T) {
	db := openTransactionCallbackDB(t, "tx-success")
	called := false
	if err := db.TransactionContext(context.Background(), func(tx *Tx) error {
		called = true
		if tx.Dialect().Name() != "mysql" {
			t.Fatalf("callback dialect = %s", tx.Dialect().Name())
		}
		_, err := tx.ExecUpdateContext(context.Background(), tx.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "done"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("transaction callback was not called")
	}
}

func TestTransactionContextRollsBackCallbackError(t *testing.T) {
	db := openTransactionCallbackDB(t, "tx-success")
	err := db.TransactionContext(context.Background(), func(*Tx) error { return errTransactionCallback })
	if !errors.Is(err, errTransactionCallback) {
		t.Fatalf("callback error = %v", err)
	}
}

func TestTransactionContextRepanicsAfterRollback(t *testing.T) {
	db := openTransactionCallbackDB(t, "tx-success")
	defer func() {
		recovered := recover()
		if recovered != errTransactionPanic {
			t.Fatalf("panic = %#v, want original panic", recovered)
		}
	}()
	_ = db.TransactionContext(context.Background(), func(*Tx) error { panic(errTransactionPanic) })
}

func TestTransactionContextPreservesCommitAndRollbackErrors(t *testing.T) {
	commitDB := openTransactionCallbackDB(t, "tx-commit-error")
	if err := commitDB.TransactionContext(context.Background(), func(*Tx) error { return nil }); !errors.Is(err, executionTestCommitErr) {
		t.Fatalf("commit error = %v", err)
	}

	rollbackDB := openTransactionCallbackDB(t, "tx-rollback-error")
	if err := rollbackDB.TransactionContext(context.Background(), func(*Tx) error { return errTransactionCallback }); !errors.Is(err, errTransactionCallback) || !errors.Is(err, executionTestRollbackErr) {
		t.Fatalf("rollback errors = %v", err)
	}

}

func TestTransactionContextPanicPreservesRollbackError(t *testing.T) {
	db := openTransactionCallbackDB(t, "tx-rollback-error")
	defer func() {
		recovered := recover()
		if !errors.Is(recovered.(error), errTransactionPanic) || !errors.Is(recovered.(error), executionTestRollbackErr) {
			t.Fatalf("panic and rollback errors = %v", recovered)
		}
	}()
	_ = db.TransactionContext(context.Background(), func(*Tx) error { panic(errTransactionPanic) })
}

func TestTransactionContextRejectsNilCallback(t *testing.T) {
	db := openTransactionCallbackDB(t, "tx-success")
	if err := db.TransactionContext(context.Background(), nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil callback error = %v", err)
	}
}
