package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

type preparedVersionTarget struct {
	name   string
	env    string
	driver string
	d      orm.Dialect
}

func preparedVersionTargets() []preparedVersionTarget {
	return []preparedVersionTarget{
		{name: "mysql-8.0", env: "ORM_MYSQL_DSN_80", driver: "mysql", d: mysql.Dialect{}},
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", d: mysql.Dialect{}},
		{name: "postgres-14", env: "ORM_POSTGRES_DSN_14", driver: "pgx", d: postgres.Dialect{}},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", d: postgres.Dialect{}},
		{name: "mariadb-10.6", env: "ORM_MARIADB_DSN_106", driver: "mysql", d: mariadb.Dialect{}},
		{name: "mariadb-11.4", env: "ORM_MARIADB_DSN_114", driver: "mysql", d: mariadb.Dialect{}},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", d: mariadb.Dialect{}},
	}
}

// TestPreparedVersionMatrix verifies the prepared execution contract against
// every supported Docker version. It intentionally exercises both automatic
// cache reuse and the explicit DB/Tx APIs. Missing optional DSNs are skipped,
// matching TestDatabaseVersionMatrix.
func TestPreparedVersionMatrix(t *testing.T) {
	run := 0
	for _, target := range preparedVersionTargets() {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(target.env))
			if dsn == "" {
				t.Skipf("set %s to run prepared version matrix", target.env)
			}
			run++
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:           target.driver,
				DSN:              dsn,
				Dialect:          target.d,
				PrepareStmt:      true,
				PrepareCacheSize: 2,
				MaxOpenConns:     2,
				MaxIdleConns:     2,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			var version string
			if err := sqlDB.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
				t.Fatal(err)
			}
			t.Logf("target=%s driver=%s server=%s", target.name, target.driver, version)

			tableSuffix := strings.NewReplacer(".", "_", "-", "_").Replace(target.name)
			table := "orm_prepared_matrix_" + tableSuffix
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(256))"); err != nil {
				t.Fatal(err)
			}
			base := db.NewQuery().Table(table)
			if _, err := db.ExecInsertContext(ctx, base,
				map[string]any{"id": 1, "note": "safe"},
				map[string]any{"id": 2, "note": "other"},
			); err != nil {
				t.Fatal(err)
			}

			read := func(note string, want int) {
				t.Helper()
				query := base.Select("id", "note").Where(orm.Eq("note", note))
				rows, err := db.QueryContext(ctx, query)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for rows.Next() {
					var id int
					var gotNote string
					if err := rows.Scan(&id, &gotNote); err != nil {
						rows.Close()
						t.Fatal(err)
					}
					count++
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					t.Fatal(err)
				}
				if err := rows.Close(); err != nil {
					t.Fatal(err)
				}
				if count != want {
					t.Fatalf("rows = %d, want %d", count, want)
				}
			}

			read("safe", 1)
			read("safe' OR 1=1 --", 0)
			read("safe", 1)
			stats := db.PreparedCacheStats()
			if stats.Hits == 0 || stats.Misses == 0 || stats.Size == 0 || stats.Size > stats.Capacity {
				t.Fatalf("automatic prepared stats = %+v", stats)
			}
			if stats.Capacity != 2 {
				t.Fatalf("automatic prepared capacity = %d, want 2", stats.Capacity)
			}

			query := base.Select("id", "note").Where(orm.Eq("note", "safe"))
			prepared, err := db.PrepareContext(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			if prepared.SQL() == "" || !strings.Contains(prepared.SQL(), "?") && !strings.Contains(prepared.SQL(), "$1") {
				prepared.Close()
				t.Fatalf("prepared SQL is not parameterized: %q", prepared.SQL())
			}
			row, err := prepared.QueryRowContext(ctx)
			if err != nil {
				prepared.Close()
				t.Fatal(err)
			}
			var id int
			var note string
			if err := row.Scan(&id, &note); err != nil || id != 1 || note != "safe" {
				prepared.Close()
				t.Fatalf("explicit prepared result id=%d note=%q err=%v", id, note, err)
			}
			row, err = prepared.QueryRowContext(ctx, "safe' OR 1=1 /*")
			if err != nil {
				prepared.Close()
				t.Fatal(err)
			}
			if err := row.Scan(&id, &note); !errors.Is(err, sql.ErrNoRows) {
				prepared.Close()
				t.Fatalf("malicious bound value result = %v", err)
			}
			if err := prepared.Close(); err != nil {
				t.Fatal(err)
			}

			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			txPrepared, err := tx.PrepareContext(ctx, query)
			if err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			row, err = txPrepared.QueryRowContext(ctx)
			if err != nil {
				txPrepared.Close()
				tx.Rollback()
				t.Fatal(err)
			}
			if err := row.Scan(&id, &note); err != nil || id != 1 {
				txPrepared.Close()
				tx.Rollback()
				t.Fatalf("transaction prepared result id=%d err=%v", id, err)
			}
			if err := txPrepared.Close(); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}

			if err := db.ResetPreparedCache(); err != nil {
				t.Fatal(err)
			}
			if got := db.PreparedCacheSize(); got != 0 {
				t.Fatalf("cache size after reset = %d, want 0", got)
			}
			read("safe", 1)
			t.Logf("prepared cache stats=%+v", db.PreparedCacheStats())
		})
	}
	if run == 0 {
		t.Skip("no prepared version-matrix DSNs configured")
	}
}
