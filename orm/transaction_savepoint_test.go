package orm

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func openSavepointDB(t *testing.T, trace *executionTraceLogger) *DB {
	t.Helper()
	db, err := Open(context.Background(), Config{
		Driver:  "mysql",
		DSN:     "savepoint",
		Dialect: mysql.Dialect{},
		Logger:  trace,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSavePointContextBuildsValidatedSQL(t *testing.T) {
	trace := new(executionTraceLogger)
	db := openSavepointDB(t, trace)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.SavePointContext(context.Background(), "before_write"); err != nil {
		t.Fatal(err)
	}
	if err := tx.RollbackToContext(context.Background(), "before_write"); err != nil {
		t.Fatal(err)
	}
	if err := tx.ReleaseSavePointContext(context.Background(), "before_write"); err != nil {
		t.Fatal(err)
	}
	if len(trace.calls) != 3 || trace.calls[0].sql != "SAVEPOINT `before_write`" || trace.calls[1].sql != "ROLLBACK TO SAVEPOINT `before_write`" || trace.calls[2].sql != "RELEASE SAVEPOINT `before_write`" {
		t.Fatalf("savepoint trace = %#v", trace.calls)
	}
	trace.calls = nil
	if err := tx.SavePointContext(context.Background(), "sp; DROP TABLE users"); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("unsafe savepoint error = %v", err)
	}
	if len(trace.calls) != 0 {
		t.Fatalf("unsafe savepoint touched driver: %#v", trace.calls)
	}
}

func TestSavePointContextUsesPostgresIdentifierQuotes(t *testing.T) {
	sqlDB, err := sql.Open("mysql", "savepoint-postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	trace := new(executionTraceLogger)
	db, err := WrapSQLDB(sqlDB, postgres.Dialect{})
	if err != nil {
		t.Fatal(err)
	}
	db.logger = trace
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.SavePointContext(context.Background(), "before_write"); err != nil {
		t.Fatal(err)
	}
	if len(trace.calls) != 1 || trace.calls[0].sql != `SAVEPOINT "before_write"` {
		t.Fatalf("postgres savepoint trace = %#v", trace.calls)
	}
}

func TestNestedTransactionContextReleasesOrRollsBackSavepoint(t *testing.T) {
	trace := new(executionTraceLogger)
	db := openSavepointDB(t, trace)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := tx.TransactionContext(context.Background(), func(nested *Tx) error {
		_, err := nested.ExecUpdateContext(context.Background(), nested.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "nested"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(trace.calls) != 3 || trace.calls[0].sql[:len("SAVEPOINT ")] != "SAVEPOINT " || trace.calls[2].sql[:len("RELEASE SAVEPOINT ")] != "RELEASE SAVEPOINT " {
		t.Fatalf("nested success trace = %#v", trace.calls)
	}

	trace.calls = nil
	if err := tx.TransactionContext(context.Background(), func(*Tx) error { return errTransactionCallback }); !errors.Is(err, errTransactionCallback) {
		t.Fatalf("nested callback error = %v", err)
	}
	if len(trace.calls) != 3 || trace.calls[0].sql[:len("SAVEPOINT ")] != "SAVEPOINT " || trace.calls[1].sql[:len("ROLLBACK TO SAVEPOINT ")] != "ROLLBACK TO SAVEPOINT " || trace.calls[2].sql[:len("RELEASE SAVEPOINT ")] != "RELEASE SAVEPOINT " {
		t.Fatalf("nested rollback trace = %#v", trace.calls)
	}
}

func TestNestedTransactionContextRepanicsAfterSavepointRollback(t *testing.T) {
	trace := new(executionTraceLogger)
	db := openSavepointDB(t, trace)
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	defer func() {
		if recovered := recover(); recovered != errTransactionPanic {
			t.Fatalf("nested panic = %#v", recovered)
		}
	}()
	_ = tx.TransactionContext(context.Background(), func(*Tx) error { panic(errTransactionPanic) })
}
