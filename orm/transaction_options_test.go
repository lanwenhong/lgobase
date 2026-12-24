package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func TestBeginTxPassesIsolationAndReadOnlyOptions(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "tx-options", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	opts := &sql.TxOptions{Isolation: sql.LevelSerializable, ReadOnly: true}
	tx, err := db.BeginTx(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	executionTestBeginState.Lock()
	got := executionTestBeginState.options
	calls := executionTestBeginState.calls
	executionTestBeginState.Unlock()
	if calls == 0 || got.Isolation != driverIsolationSerializable() || !got.ReadOnly {
		t.Fatalf("driver transaction options = %#v, calls = %d", got, calls)
	}
}

func driverIsolationSerializable() driver.IsolationLevel {
	return driver.IsolationLevel(sql.LevelSerializable)
}

func TestTransactionContextCancellationAndTimeout(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "tx-cancel", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if tx, err := db.BeginTx(canceled, nil); tx != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled BeginTx = %#v, %v", tx, err)
	}

	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	operationCtx, operationCancel := context.WithCancel(context.Background())
	operationCancel()
	if _, err := tx.ExecUpdateContext(operationCtx, tx.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "cancelled"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled transaction operation = %v", err)
	}

	blockingDB, err := Open(context.Background(), Config{Driver: "mysql", DSN: "tx-block", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer blockingDB.Close()
	blockingTx, err := blockingDB.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer blockingTx.Rollback()
	timeoutCtx, timeoutCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer timeoutCancel()
	if _, err := blockingTx.ExecUpdateContext(timeoutCtx, blockingTx.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "timeout"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed transaction operation = %v", err)
	}
}
