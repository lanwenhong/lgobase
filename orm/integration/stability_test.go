package integration_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// TestConnectionStability checks that ordinary ORM rows, canceled queries and
// repeated short operations return connections to database/sql's pool. It is
// intentionally bounded so the same test can run in CI and against a local
// database without becoming a long-running soak test.
func TestConnectionStability(t *testing.T) {
	targets := []struct {
		name    string
		env     string
		driver  string
		dialect orm.Dialect
		sleep   string
		ddl     string
	}{
		{name: "mysql", env: "ORM_MYSQL_DSN", driver: "mysql", dialect: mysql.Dialect{}, sleep: "SELECT SLEEP(?)", ddl: "CREATE TEMPORARY TABLE orm_stability_probe (id INTEGER PRIMARY KEY)"},
		{name: "postgres", env: "ORM_POSTGRES_DSN", driver: "postgres", dialect: postgres.Dialect{}, sleep: "SELECT pg_sleep($1)", ddl: "CREATE TEMP TABLE orm_stability_probe (id INTEGER PRIMARY KEY)"},
		{name: "mariadb", env: "ORM_MARIADB_DSN", driver: "mysql", dialect: mariadb.Dialect{}, sleep: "SELECT SLEEP(?)", ddl: "CREATE TEMPORARY TABLE orm_stability_probe (id INTEGER PRIMARY KEY)"},
	}
	for _, target := range targets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(target.env))
			if dsn == "" {
				t.Skipf("set %s to include this target", target.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:       target.driver,
				DSN:          dsn,
				Dialect:      target.dialect,
				MaxOpenConns: 2,
				MaxIdleConns: 2,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, target.ddl); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_stability_probe (id) VALUES (1)"); err != nil {
				t.Fatal(err)
			}

			q := db.NewQuery().Table("orm_stability_probe").SelectExpr(orm.Val(1))
			for i := 0; i < 100; i++ {
				rows, err := db.QueryContext(ctx, q)
				if err != nil {
					t.Fatalf("iteration %d: %v", i, err)
				}
				if !rows.Next() {
					rows.Close()
					t.Fatalf("iteration %d returned no row: %v", i, rows.Err())
				}
				if err := rows.Close(); err != nil {
					t.Fatalf("iteration %d close: %v", i, err)
				}
			}
			if inUse := sqlDB.Stats().InUse; inUse != 0 {
				t.Fatalf("connections still in use after rows close: %d", inUse)
			}

			cancelCtx, cancelQuery := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancelQuery()
			if _, err := sqlDB.QueryContext(cancelCtx, target.sleep, 2); err != nil &&
				!errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !orm.IsExecutionCanceled(err) {
				t.Fatalf("canceled query returned unexpected error: %v", err)
			}
			waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
			defer waitCancel()
			for sqlDB.Stats().InUse != 0 {
				select {
				case <-waitCtx.Done():
					t.Fatalf("connection remained in use after cancellation: %+v", sqlDB.Stats())
				case <-time.After(10 * time.Millisecond):
				}
			}
		})
	}
}
