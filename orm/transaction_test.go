package orm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func TestTransactionLifecycleCommitAndRollback(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "transaction", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Dialect().Name() != db.Dialect().Name() {
		t.Fatalf("transaction dialect = %s, db dialect = %s", tx.Dialect().Name(), db.Dialect().Name())
	}
	if _, err := tx.ExecUpdateContext(context.Background(), tx.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "committed"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.QueryContext(context.Background(), tx.NewQuery().Table("items")); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("query after commit = %v, want sql.ErrTxDone", err)
	}
	if err := tx.Rollback(); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("rollback after commit = %v, want sql.ErrTxDone", err)
	}

	tx, err = db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecDeleteContext(context.Background(), tx.NewQuery().Table("items").Where(Eq("id", 1))); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("write after rollback = %v, want sql.ErrTxDone", err)
	}
	if err := tx.Commit(); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("commit after rollback = %v, want sql.ErrTxDone", err)
	}
}

func TestBeginTxRejectsNilContextBeforeOpeningTransaction(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "transaction", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if tx, err := db.BeginTx(nil, nil); tx != nil || !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil context BeginTx = %#v, %v", tx, err)
	}
}

func TestNilTransactionLifecycleReturnsConfigurationError(t *testing.T) {
	var tx *Tx
	if err := tx.Commit(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil commit = %v", err)
	}
	if err := tx.Rollback(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil rollback = %v", err)
	}
}
