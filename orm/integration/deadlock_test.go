package integration_test

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

const deadlockTable = "orm_b12_deadlock_users"
const lockTimeoutTable = "orm_b12_lock_timeout_users"

func TestDualDatabaseDeadlockClassification(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+deadlockTable); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+deadlockTable+" (id BIGINT PRIMARY KEY, value INTEGER NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+deadlockTable+" (id, value) VALUES (1, 10), (2, 20)"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+deadlockTable)
		})

		tx1, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx1.Rollback()
		tx2, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx2.Rollback()
		if _, err := tx1.ExecUpdateContext(ctx, db.NewQuery().Table(deadlockTable).Where(orm.Eq("id", 1)), map[string]any{"value": 11}); err != nil {
			t.Fatal(err)
		}
		if _, err := tx2.ExecUpdateContext(ctx, db.NewQuery().Table(deadlockTable).Where(orm.Eq("id", 2)), map[string]any{"value": 21}); err != nil {
			t.Fatal(err)
		}

		start := make(chan struct{})
		results := make(chan error, 2)
		var group sync.WaitGroup
		group.Add(2)
		go func() {
			defer group.Done()
			<-start
			_, err := tx1.ExecUpdateContext(ctx, db.NewQuery().Table(deadlockTable).Where(orm.Eq("id", 2)), map[string]any{"value": 12})
			results <- err
		}()
		go func() {
			defer group.Done()
			<-start
			_, err := tx2.ExecUpdateContext(ctx, db.NewQuery().Table(deadlockTable).Where(orm.Eq("id", 1)), map[string]any{"value": 22})
			results <- err
		}()
		close(start)
		group.Wait()
		close(results)

		deadlocks, otherErrors := 0, 0
		for err := range results {
			if orm.IsDeadlock(err) {
				deadlocks++
				continue
			}
			if err != nil {
				otherErrors++
				t.Logf("%s non-deadlock result: %v (%s)", tc.name, err, orm.ClassifyError(err))
			}
		}
		if deadlocks != 1 || otherErrors != 0 {
			t.Fatalf("deadlocks=%d otherErrors=%d", deadlocks, otherErrors)
		}

		// A deadlock victim must be rolled back explicitly. No retry is hidden in
		// the ORM, so the caller decides whether a safe operation can be retried.
		_ = tx1.Rollback()
		_ = tx2.Rollback()
		checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var count int
		if err := sqlDB.QueryRowContext(checkCtx, "SELECT COUNT(*) FROM "+deadlockTable).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 2 {
			t.Fatalf("rows after deadlock = %d", count)
		}
	})
}

func TestDualDatabaseLockWaitTimeoutClassification(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+lockTimeoutTable); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+lockTimeoutTable+" (id BIGINT PRIMARY KEY, value INTEGER NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+lockTimeoutTable+" (id, value) VALUES (1, 10)"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+lockTimeoutTable)
		})

		holderPool, err := sql.Open(tc.driver, os.Getenv(tc.env))
		if err != nil {
			t.Fatal(err)
		}
		waiterPool, err := sql.Open(tc.driver, os.Getenv(tc.env))
		if err != nil {
			holderPool.Close()
			t.Fatal(err)
		}
		holderPool.SetMaxOpenConns(1)
		holderPool.SetMaxIdleConns(1)
		waiterPool.SetMaxOpenConns(1)
		waiterPool.SetMaxIdleConns(1)
		defer holderPool.Close()
		defer waiterPool.Close()
		holder, err := orm.WrapSQLDB(holderPool, tc.d)
		if err != nil {
			t.Fatal(err)
		}
		waiter, err := orm.WrapSQLDB(waiterPool, tc.d)
		if err != nil {
			t.Fatal(err)
		}
		lockSetting := "SET SESSION innodb_lock_wait_timeout = 1"
		if tc.name == "postgres" {
			lockSetting = "SET lock_timeout = '100ms'"
		}
		if _, err := holderPool.ExecContext(ctx, lockSetting); err != nil {
			t.Fatal(err)
		}
		if _, err := waiterPool.ExecContext(ctx, lockSetting); err != nil {
			t.Fatal(err)
		}

		holderTx, err := holder.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer holderTx.Rollback()
		if _, err := holderTx.ExecUpdateContext(ctx, holder.NewQuery().Table(lockTimeoutTable).Where(orm.Eq("id", 1)), map[string]any{"value": 11}); err != nil {
			t.Fatal(err)
		}
		waiterTx, err := waiter.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer waiterTx.Rollback()
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := waiterTx.ExecUpdateContext(waitCtx, waiter.NewQuery().Table(lockTimeoutTable).Where(orm.Eq("id", 1)), map[string]any{"value": 12}); !orm.IsLockTimeout(err) {
			t.Fatalf("lock wait error = %v, classified as %s", err, orm.ClassifyError(err))
		}
	})
}
