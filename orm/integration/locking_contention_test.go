package integration_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestDualDatabaseLockContention(t *testing.T) {
	for _, tc := range []struct {
		name    string
		driver  string
		dsnEnv  string
		dialect orm.Dialect
	}{
		{name: "mysql", driver: "mysql", dsnEnv: "ORM_MYSQL_DSN", dialect: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", dsnEnv: "ORM_POSTGRES_DSN", dialect: postgres.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.dsnEnv)
			if dsn == "" {
				t.Skipf("set %s to run lock contention integration", tc.dsnEnv)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: tc.driver, DSN: dsn, Dialect: tc.dialect, MaxOpenConns: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			table := fmt.Sprintf("orm_b12_lock_%d", time.Now().UnixNano())
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, value INTEGER)"); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE "+table)
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+table+" (id, value) VALUES (1, 10)"); err != nil {
				t.Fatal(err)
			}
			q := db.NewQuery().Table(table).Select("id").Where(orm.Eq("id", 1))

			tx1, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			lockRows, err := tx1.QueryContext(ctx, q.ForUpdate())
			if err != nil {
				tx1.Rollback()
				t.Fatal(err)
			}
			if !lockRows.Next() {
				lockRows.Close()
				tx1.Rollback()
				t.Fatal("FOR UPDATE did not return the locked row")
			}
			var id int
			if err := lockRows.Scan(&id); err != nil || id != 1 {
				lockRows.Close()
				tx1.Rollback()
				t.Fatalf("locked row = %d, err %v", id, err)
			}
			lockRows.Close()

			txNowait, err := db.BeginTx(ctx, nil)
			if err != nil {
				tx1.Rollback()
				t.Fatal(err)
			}
			if err := expectLockConflict(ctx, txNowait, q.ForUpdate().NoWait()); err == nil {
				txNowait.Rollback()
				tx1.Rollback()
				t.Fatal("NOWAIT unexpectedly acquired the locked row")
			}
			txNowait.Rollback()

			txSkip, err := db.BeginTx(ctx, nil)
			if err != nil {
				tx1.Rollback()
				t.Fatal(err)
			}
			skipRows, err := txSkip.QueryContext(ctx, q.ForUpdate().SkipLocked())
			if err != nil {
				txSkip.Rollback()
				tx1.Rollback()
				t.Fatal(err)
			}
			if skipRows.Next() {
				skipRows.Close()
				txSkip.Rollback()
				tx1.Rollback()
				t.Fatal("SKIP LOCKED returned a locked row")
			}
			if err := skipRows.Err(); err != nil {
				skipRows.Close()
				txSkip.Rollback()
				tx1.Rollback()
				t.Fatal(err)
			}
			skipRows.Close()
			txSkip.Rollback()

			if err := tx1.Commit(); err != nil {
				t.Fatal(err)
			}
			txAfterCommit, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := txAfterCommit.QueryContext(ctx, q.ForUpdate().NoWait())
			if err != nil {
				txAfterCommit.Rollback()
				t.Fatal(err)
			}
			if !rows.Next() {
				rows.Close()
				txAfterCommit.Rollback()
				t.Fatal("row lock was not released after commit")
			}
			rows.Close()
			txAfterCommit.Rollback()

			txRollback, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			rows, err = txRollback.QueryContext(ctx, q.ForUpdate())
			if err != nil {
				txRollback.Rollback()
				t.Fatal(err)
			}
			rows.Close()
			if err := txRollback.Rollback(); err != nil {
				t.Fatal(err)
			}
			txAfterRollback, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			rows, err = txAfterRollback.QueryContext(ctx, q.ForUpdate().NoWait())
			if err != nil {
				txAfterRollback.Rollback()
				t.Fatal(err)
			}
			rows.Close()
			txAfterRollback.Rollback()
		})
	}
}

func expectLockConflict(ctx context.Context, tx *orm.Tx, query *orm.Query) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("lock unexpectedly acquired")
	}
	return rows.Err()
}
