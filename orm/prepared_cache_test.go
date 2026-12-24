package orm

import (
	"context"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func TestAutomaticPreparedCacheReusesAndEvictsStatements(t *testing.T) {
	executionTestPreparedCachePrepareCalls.Store(0)
	db, err := Open(context.Background(), Config{
		Driver:           "mysql",
		DSN:              "prepared-cache",
		Dialect:          mysql.Dialect{},
		PrepareStmt:      true,
		PrepareCacheSize: 2,
		MaxOpenConns:     1,
		MaxIdleConns:     1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	query := func(table string, id any) *Query {
		return db.NewQuery().Table(table).Where(Eq("id", id))
	}
	run := func(q *Query) {
		t.Helper()
		rows, err := db.QueryContext(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}

	run(query("items", 1))
	run(query("items", 99))
	run(query("items", "safe' OR 1=1 --"))
	if got := executionTestPreparedCachePrepareCalls.Load(); got != 1 {
		t.Fatalf("same SQL prepared %d times, want 1", got)
	}
	stats := db.PreparedCacheStats()
	if stats.Hits != 2 || stats.Misses != 1 || stats.Size != 1 || stats.Capacity != 2 {
		t.Fatalf("initial prepared cache stats = %+v", stats)
	}
	if got := db.PreparedCacheSize(); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}

	run(query("accounts", 1))
	run(query("events", 1))
	if got := executionTestPreparedCachePrepareCalls.Load(); got != 3 {
		t.Fatalf("distinct SQL prepared %d times, want 3", got)
	}
	if got := db.PreparedCacheSize(); got != 2 {
		t.Fatalf("bounded cache size = %d, want 2", got)
	}
	run(query("items", 1))
	if got := executionTestPreparedCachePrepareCalls.Load(); got != 4 {
		t.Fatalf("evicted SQL prepared %d times, want 4", got)
	}

	if err := db.ResetPreparedCache(); err != nil {
		t.Fatal(err)
	}
	if got := db.PreparedCacheSize(); got != 0 {
		t.Fatalf("reset cache size = %d, want 0", got)
	}
	run(query("items", 1))
	if got := executionTestPreparedCachePrepareCalls.Load(); got != 5 {
		t.Fatalf("SQL after reset prepared %d times, want 5", got)
	}
	stats = db.PreparedCacheStats()
	if stats.Hits != 2 || stats.Misses != 5 || stats.Evictions != 2 || stats.Size != 1 {
		t.Fatalf("final prepared cache stats = %+v", stats)
	}
}

func TestAutomaticPreparedCacheIsDisabledByDefault(t *testing.T) {
	executionTestPreparedCachePrepareCalls.Store(0)
	db, err := Open(context.Background(), Config{
		Driver:       "mysql",
		DSN:          "prepared-cache",
		Dialect:      mysql.Dialect{},
		MaxOpenConns: 1,
		MaxIdleConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	query := db.NewQuery().Table("items")
	for i := 0; i < 2; i++ {
		rows, err := db.QueryContext(context.Background(), query)
		if err != nil {
			t.Fatal(err)
		}
		_ = rows.Close()
	}
	if got := db.PreparedCacheSize(); got != 0 {
		t.Fatalf("default cache size = %d, want 0", got)
	}
	if stats := db.PreparedCacheStats(); stats != (PreparedCacheStats{}) {
		t.Fatalf("default cache stats = %+v, want zero", stats)
	}
}

func TestAutomaticPreparedCacheUsesDefaultCapacity(t *testing.T) {
	db, err := Open(context.Background(), Config{
		Driver:      "mysql",
		DSN:         "prepared-cache",
		Dialect:     mysql.Dialect{},
		PrepareStmt: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := db.prepareCache.MaxSize(); got != DefaultPrepareCacheSize {
		t.Fatalf("default prepared cache capacity = %d, want %d", got, DefaultPrepareCacheSize)
	}
}

func TestAutomaticPreparedCacheUsesSeparateTransactionCache(t *testing.T) {
	executionTestPreparedCachePrepareCalls.Store(0)
	db, err := Open(context.Background(), Config{
		Driver:       "mysql",
		DSN:          "prepared-cache",
		Dialect:      mysql.Dialect{},
		PrepareStmt:  true,
		MaxOpenConns: 1,
		MaxIdleConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	query := db.NewQuery().Table("items")
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		rows, queryErr := tx.QueryContext(context.Background(), query)
		if queryErr != nil {
			t.Fatal(queryErr)
		}
		_ = rows.Close()
	}
	if got := executionTestPreparedCachePrepareCalls.Load(); got != 1 {
		t.Fatalf("transaction SQL prepared %d times, want 1", got)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.QueryContext(context.Background(), query); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("query after rollback error = %v, want transaction error", err)
	}
}
