package integration_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

const optimisticLockTable = "orm_b12_optimistic_users"

type optimisticLockUser struct {
	ID      int64  `lorm:"column:id;primaryKey"`
	Name    string `lorm:"column:name"`
	Balance int    `lorm:"column:balance"`
	Version int64  `lorm:"column:version;version"`
}

func (optimisticLockUser) TableName() string { return optimisticLockTable }

func TestDualDatabaseOptimisticLockAllowsOneStaleUpdate(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareOptimisticLockTable(t, ctx, db, tc)
		seed := &optimisticLockUser{ID: 1, Name: "initial", Balance: 100, Version: 1}
		if _, err := db.CreateContext(ctx, seed); err != nil {
			t.Fatal(err)
		}

		var first, second optimisticLockUser
		if err := db.FirstContext(ctx, db.Model(&first).Where(orm.Eq("id", 1)), &first); err != nil {
			t.Fatal(err)
		}
		if err := db.FirstContext(ctx, db.Model(&second).Where(orm.Eq("id", 1)), &second); err != nil {
			t.Fatal(err)
		}
		if first.Version != 1 || second.Version != 1 {
			t.Fatalf("stale versions = %d and %d", first.Version, second.Version)
		}
		first.Name, first.Balance = "worker-1", 90
		second.Name, second.Balance = "worker-2", 80

		start := make(chan struct{})
		results := make(chan error, 2)
		var group sync.WaitGroup
		group.Add(2)
		go func() {
			defer group.Done()
			<-start
			_, err := db.UpdateModelOptimisticContext(ctx, nil, &first)
			results <- err
		}()
		go func() {
			defer group.Done()
			<-start
			_, err := db.UpdateModelOptimisticContext(ctx, nil, &second)
			results <- err
		}()
		close(start)
		group.Wait()
		close(results)

		successes, conflicts := 0, 0
		for err := range results {
			switch {
			case err == nil:
				successes++
			case errors.Is(err, orm.ErrOptimisticConflict):
				conflicts++
			default:
				t.Fatalf("optimistic update error = %v", err)
			}
		}
		if successes != 1 || conflicts != 1 {
			t.Fatalf("successes=%d conflicts=%d", successes, conflicts)
		}

		var current optimisticLockUser
		if err := db.FirstContext(ctx, db.Model(&current).Where(orm.Eq("id", 1)), &current); err != nil {
			t.Fatal(err)
		}
		if current.Version != 2 || (current.Name != "worker-1" && current.Name != "worker-2") {
			t.Fatalf("current row = %+v", current)
		}
	})
}

func prepareOptimisticLockTable(t *testing.T, ctx context.Context, db *orm.DB, tc integrationDatabase) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+optimisticLockTable); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+optimisticLockTable+" (id BIGINT PRIMARY KEY, name VARCHAR(128) NOT NULL, balance INTEGER NOT NULL, version BIGINT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+optimisticLockTable)
	})
}
