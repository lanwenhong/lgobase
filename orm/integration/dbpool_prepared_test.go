package integration_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	mysqlDriver "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/dbenc"
	"github.com/lanwenhong/lgobase/dbpool"
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestDbpoolPreparedConfigDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    string
		driver string
		d      orm.Dialect
	}{
		{name: "mysql", env: "ORM_MYSQL_DSN", driver: "mysql", d: mysql.Dialect{}},
		{name: "postgres", env: "ORM_POSTGRES_DSN", driver: "postgres", d: postgres.Dialect{}},
		{name: "mariadb", env: "ORM_MARIADB_DSN", driver: "mariadb", d: mariadb.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run dbpool prepared integration", tc.env)
			}
			ini, err := dbpoolPreparedINI(tc.name, tc.driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "db.ini")
			if err := os.WriteFile(path, []byte(ini), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			conf := dbenc.DbConfNew(ctx, path)
			if conf == nil {
				t.Fatal("dbpool config did not load")
			}
			pool := dbpool.DbpoolNew(conf)
			if err := pool.Add(ctx, tc.name, "qfconf://"+tc.name+"?maxopen=2&maxidle=2", dbpool.USE_LGOORM); err != nil {
				t.Fatal(err)
			}
			db := pool.LgoPools[tc.name]
			if db == nil {
				t.Fatal("LGO ORM pool was not registered")
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			table := "orm_dbpool_prepared_" + tc.name
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(128))"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(table), map[string]any{"id": 1, "note": "safe"}); err != nil {
				t.Fatal(err)
			}
			query := db.NewQuery().Table(table).Select("id", "note").Where(orm.Eq("id", 1))
			for i := 0; i < 2; i++ {
				rows, queryErr := db.QueryContext(ctx, query)
				if queryErr != nil {
					t.Fatal(queryErr)
				}
				if !rows.Next() {
					rows.Close()
					t.Fatal("prepared dbpool query returned no row")
				}
				var id int
				var note string
				if err := rows.Scan(&id, &note); err != nil {
					rows.Close()
					t.Fatal(err)
				}
				if err := rows.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := db.ResetPreparedCache(); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				rows, queryErr := db.QueryContext(ctx, query)
				if queryErr != nil {
					t.Fatal(queryErr)
				}
				if !rows.Next() {
					rows.Close()
					t.Fatal("prepared dbpool query returned no row after reset")
				}
				if err := rows.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if got := db.PreparedCacheSize(); got != 1 {
				t.Fatalf("dbpool prepared cache size = %d, want 1", got)
			}
			const workers = 8
			const iterations = 200
			errCh := make(chan error, workers)
			var wg sync.WaitGroup
			wg.Add(workers)
			for worker := 0; worker < workers; worker++ {
				go func() {
					defer wg.Done()
					for i := 0; i < iterations; i++ {
						rows, queryErr := db.QueryContext(ctx, query)
						if queryErr != nil {
							errCh <- queryErr
							return
						}
						if !rows.Next() {
							_ = rows.Close()
							errCh <- fmt.Errorf("concurrent prepared query returned no row")
							return
						}
						if closeErr := rows.Close(); closeErr != nil {
							errCh <- closeErr
							return
						}
					}
				}()
			}
			wg.Wait()
			close(errCh)
			for queryErr := range errCh {
				t.Fatal(queryErr)
			}
			stats := db.PreparedCacheStats()
			if stats.Hits < workers*iterations || stats.Size > stats.Capacity || stats.Capacity != 2 {
				t.Fatalf("dbpool concurrent prepared stats = %+v", stats)
			}
		})
	}
}

func dbpoolPreparedINI(name, driver, dsn string) (string, error) {
	var host, port, user, password, database, sslMode string
	if driver == "postgres" {
		parsed, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		host, port, database = parsed.Hostname(), parsed.Port(), strings.TrimPrefix(parsed.Path, "/")
		if parsed.User != nil {
			user = parsed.User.Username()
			password, _ = parsed.User.Password()
		}
		sslMode = parsed.Query().Get("sslmode")
		if host == "" || port == "" || database == "" {
			fields := make(map[string]string)
			for _, field := range strings.Fields(dsn) {
				key, value, ok := strings.Cut(field, "=")
				if ok {
					fields[key] = strings.Trim(value, "'\"")
				}
			}
			if fields["host"] != "" {
				host = fields["host"]
			}
			if fields["port"] != "" {
				port = fields["port"]
			}
			if fields["dbname"] != "" {
				database = fields["dbname"]
			}
			if user == "" {
				user = fields["user"]
			}
			if password == "" {
				password = fields["password"]
			}
			if sslMode == "" {
				sslMode = fields["sslmode"]
			}
		}
	} else {
		parsed, err := mysqlDriver.ParseDSN(dsn)
		if err != nil {
			return "", err
		}
		user, password, database = parsed.User, parsed.Passwd, parsed.DBName
		host, port, err = netHostPort(parsed.Addr)
		if err != nil {
			return "", err
		}
	}
	if host == "" || port == "" || database == "" {
		return "", fmt.Errorf("cannot derive database endpoint from DSN")
	}
	return fmt.Sprintf("[%s]\ndriver = %s\nhost = %s\nport = %s\nuser = %s\npassword = %s\ndatabase = %s\nsslmode = %s\nprepare_stmt = true\nprepare_cache_size = 2\n", name, driver, host, port, user, password, database, sslMode), nil
}

func netHostPort(address string) (string, string, error) {
	if host, port, ok := strings.Cut(address, ":"); ok {
		return host, port, nil
	}
	return "", "", fmt.Errorf("invalid database address %q", address)
}
