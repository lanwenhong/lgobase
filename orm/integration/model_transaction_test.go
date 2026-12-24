package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

const modelTransactionTable = "orm_b10_b11_models"

type modelTransactionUser struct {
	ID    int64  `lorm:"column:id;primaryKey;autoIncrement"`
	Name  string `lorm:"column:name"`
	Value int    `lorm:"column:value"`
}

func (modelTransactionUser) TableName() string { return modelTransactionTable }

type integrationDatabase struct {
	name   string
	driver string
	env    string
	d      orm.Dialect
}

func forEachIntegrationDatabase(t *testing.T, fn func(context.Context, *orm.DB, integrationDatabase)) {
	t.Helper()
	for _, tc := range []integrationDatabase{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Fatalf("set %s to an isolated test database", tc.env)
			}
			ctx := context.Background()
			db, err := orm.Open(ctx, orm.Config{
				Driver:       tc.driver,
				DSN:          dsn,
				Dialect:      tc.d,
				MaxOpenConns: 4,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			fn(ctx, db, tc)
		})
	}
}

func prepareModelTransactionTable(t *testing.T, ctx context.Context, db *orm.DB, tc integrationDatabase) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+modelTransactionTable); err != nil {
		t.Fatal(err)
	}
	ddl := "CREATE TABLE " + modelTransactionTable + " (id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(128) NOT NULL, value INTEGER NOT NULL DEFAULT 0)"
	if tc.name == "postgres" {
		ddl = "CREATE TABLE " + modelTransactionTable + " (id BIGSERIAL PRIMARY KEY, name VARCHAR(128) NOT NULL, value INTEGER NOT NULL DEFAULT 0)"
	}
	if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+modelTransactionTable)
	})
}

func TestDualDatabaseModelReadWriteAndBatches(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareModelTransactionTable(t, ctx, db, tc)

		user := &modelTransactionUser{Name: "alice", Value: 10}
		result, err := db.CreateContext(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		if user.ID <= 0 {
			t.Fatalf("generated id = %d", user.ID)
		}
		if affected, err := result.RowsAffected(); err != nil || affected != 1 {
			t.Fatalf("create rows affected = %d, err %v", affected, err)
		}

		var loaded modelTransactionUser
		if err := db.FirstContext(ctx, db.Model(&loaded).Where(orm.Eq("id", user.ID)), &loaded); err != nil {
			t.Fatal(err)
		}
		if loaded.ID != user.ID || loaded.Name != "alice" || loaded.Value != 10 {
			t.Fatalf("loaded model = %+v", loaded)
		}

		user.Name = "updated"
		user.Value = 0
		if _, err := db.UpdateModelContext(ctx, nil, user); err != nil {
			t.Fatal(err)
		}
		if err := db.FirstContext(ctx, db.Model(&loaded).Where(orm.Eq("id", user.ID)), &loaded); err != nil {
			t.Fatal(err)
		}
		if loaded.Name != "updated" || loaded.Value != 0 {
			t.Fatalf("updated model = %+v", loaded)
		}

		var count int64
		if count, err = db.CountContext(ctx, db.NewQuery().Table(modelTransactionTable)); err != nil || count != 1 {
			t.Fatalf("count after update = %d, err %v", count, err)
		}
		var names []string
		if err := db.PluckContext(ctx, db.NewQuery().Table(modelTransactionTable).OrderBy("id", orm.Asc), "name", &names); err != nil {
			t.Fatal(err)
		}
		if len(names) != 1 || names[0] != "updated" {
			t.Fatalf("plucked names = %#v", names)
		}

		batch := []modelTransactionUser{{ID: 11, Name: "b1", Value: 1}, {ID: 12, Name: "b2", Value: 2}, {ID: 13, Name: "b3", Value: 3}}
		if affected, err := db.CreateInBatchesContext(ctx, &batch, 2); err != nil || affected != 3 {
			t.Fatalf("batch create affected = %d, err %v", affected, err)
		}
		var batches, rows int
		var got []int64
		query := db.NewQuery().Table(modelTransactionTable).Select("id", "name", "value").OrderBy("id", orm.Asc)
		var page []modelTransactionUser
		if err := db.FindInBatchesContext(ctx, query, &page, 2, func(batchNumber int, dest any) error {
			batches++
			models, ok := dest.(*[]modelTransactionUser)
			if !ok {
				return fmt.Errorf("unexpected batch destination %T", dest)
			}
			rows += len(*models)
			for _, model := range *models {
				got = append(got, model.ID)
			}
			if batchNumber != batches {
				return fmt.Errorf("batch number %d, want %d", batchNumber, batches)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if batches != 2 || rows != 4 || len(got) != 4 || got[0] != user.ID || got[3] != 13 {
			t.Fatalf("batches=%d rows=%d ids=%v", batches, rows, got)
		}

		if _, err := db.DeleteModelContext(ctx, nil, user); err != nil {
			t.Fatal(err)
		}
		if count, err := db.CountContext(ctx, db.NewQuery().Table(modelTransactionTable)); err != nil || count != 3 {
			t.Fatalf("count after delete = %d, err %v", count, err)
		}
	})
}

func TestDualDatabaseTransactionCallbacksAndCancellation(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareModelTransactionTable(t, ctx, db, tc)

		if err := db.TransactionContext(ctx, func(tx *orm.Tx) error {
			_, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 1, Name: "committed", Value: 1})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.TransactionContext(ctx, func(tx *orm.Tx) error {
			_, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 2, Name: "rolled-back", Value: 2})
			if err != nil {
				return err
			}
			return errors.New("callback failure")
		}); err == nil || err.Error() != "callback failure" {
			t.Fatalf("callback error = %v", err)
		}
		func() {
			defer func() {
				if recovered := recover(); recovered != "callback panic" {
					t.Fatalf("panic = %#v", recovered)
				}
			}()
			_ = db.TransactionContext(ctx, func(tx *orm.Tx) error {
				_, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 3, Name: "panic", Value: 3})
				if err != nil {
					return err
				}
				panic("callback panic")
			})
		}()

		count, err := db.CountContext(ctx, db.NewQuery().Table(modelTransactionTable))
		if err != nil || count != 1 {
			t.Fatalf("callback transaction count = %d, err %v", count, err)
		}

		readOnlyTx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := readOnlyTx.CountContext(ctx, db.NewQuery().Table(modelTransactionTable)); err != nil {
			readOnlyTx.Rollback()
			t.Fatal(err)
		}
		if err := readOnlyTx.Rollback(); err != nil {
			t.Fatal(err)
		}

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if tx, err := db.BeginTx(canceled, nil); tx != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled BeginTx = %#v, %v", tx, err)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.QueryContext(canceled, db.NewQuery().Table(modelTransactionTable)); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled query = %v", err)
		}
	})
}

func TestDualDatabaseSavepointsAndNestedTransactions(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareModelTransactionTable(t, ctx, db, tc)

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 1, Name: "before", Value: 1}); err != nil {
			t.Fatal(err)
		}
		if err := tx.SavePointContext(ctx, "after_first"); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 2, Name: "discarded", Value: 2}); err != nil {
			t.Fatal(err)
		}
		if err := tx.RollbackToContext(ctx, "after_first"); err != nil {
			t.Fatal(err)
		}
		if err := tx.ReleaseSavePointContext(ctx, "after_first"); err != nil {
			t.Fatal(err)
		}
		count, err := tx.CountContext(ctx, db.NewQuery().Table(modelTransactionTable))
		if err != nil || count != 1 {
			t.Fatalf("count after rollback to savepoint = %d, err %v", count, err)
		}

		nestedErr := errors.New("nested failure")
		if err := tx.TransactionContext(ctx, func(nested *orm.Tx) error {
			_, err := nested.CreateContext(ctx, &modelTransactionUser{ID: 3, Name: "nested", Value: 3})
			if err != nil {
				return err
			}
			return nestedErr
		}); !errors.Is(err, nestedErr) {
			t.Fatalf("nested error = %v", err)
		}
		if _, err := tx.CreateContext(ctx, &modelTransactionUser{ID: 4, Name: "after_nested", Value: 4}); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		count, err = db.CountContext(ctx, db.NewQuery().Table(modelTransactionTable))
		if err != nil || count != 2 {
			t.Fatalf("final savepoint count = %d, err %v", count, err)
		}
	})
}
