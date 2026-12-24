package integration_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestAutomaticPreparedCacheDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
		{name: "mariadb", driver: "mysql", env: "ORM_MARIADB_DSN", d: mariadb.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run prepared cache integration", tc.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:           tc.driver,
				DSN:              dsn,
				Dialect:          tc.d,
				PrepareStmt:      true,
				PrepareCacheSize: 1,
				MaxOpenConns:     2,
				MaxIdleConns:     2,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			table := fmt.Sprintf("orm_auto_prepared_cache_%s", tc.name)
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(256))"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(table),
				map[string]any{"id": 1, "note": "safe"},
				map[string]any{"id": 2, "note": "other"}); err != nil {
				t.Fatal(err)
			}

			query := func(note any) *orm.Query {
				return db.NewQuery().Table(table).Select("id", "note").Where(orm.Eq("note", note))
			}
			read := func(q *orm.Query, want int) {
				t.Helper()
				rows, queryErr := db.QueryContext(ctx, q)
				if queryErr != nil {
					t.Fatal(queryErr)
				}
				defer rows.Close()
				count := 0
				for rows.Next() {
					var id int
					var note string
					if err := rows.Scan(&id, &note); err != nil {
						t.Fatal(err)
					}
					count++
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				if count != want {
					t.Fatalf("rows = %d, want %d", count, want)
				}
			}

			read(query("safe"), 1)
			read(query("safe' OR 1=1 --"), 0)
			if got := db.PreparedCacheSize(); got != 1 {
				t.Fatalf("cache size after same SQL shape = %d, want 1", got)
			}
			read(query("other"), 1)
			if got := db.PreparedCacheSize(); got != 1 {
				t.Fatalf("bounded cache size = %d, want 1", got)
			}
			if err := db.ResetPreparedCache(); err != nil {
				t.Fatal(err)
			}
			if got := db.PreparedCacheSize(); got != 0 {
				t.Fatalf("cache size after reset = %d, want 0", got)
			}
			read(query("safe"), 1)
		})
	}
}
