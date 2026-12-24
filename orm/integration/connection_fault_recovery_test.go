package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// TestConnectionFaultRecovery terminates one live backend connection through
// an independent administrative connection and verifies that the ORM pool
// discards it and establishes a replacement connection.
//
// The test uses server-side termination instead of restarting a database
// service, so it is safe to run against an isolated test database and does not
// require Docker or SSH access from the test process.
func TestConnectionFaultRecovery(t *testing.T) {
	targets := []struct {
		name       string
		env        string
		driver     string
		dialect    orm.Dialect
		backendSQL string
		killSQL    string
	}{
		{name: "mysql-8.0", env: "ORM_MYSQL_DSN_80", driver: "mysql", dialect: mysql.Dialect{ServerVersion: "8.0.46"}, backendSQL: "SELECT CONNECTION_ID()", killSQL: "KILL CONNECTION ?"},
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", dialect: mysql.Dialect{ServerVersion: "8.4.13"}, backendSQL: "SELECT CONNECTION_ID()", killSQL: "KILL CONNECTION ?"},
		{name: "postgres-14", env: "ORM_POSTGRES_DSN_14", driver: "pgx", dialect: postgres.Dialect{ServerVersion: "PostgreSQL 14.25"}, backendSQL: "SELECT pg_backend_pid()", killSQL: "SELECT pg_terminate_backend($1)"},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", dialect: postgres.Dialect{ServerVersion: "PostgreSQL 16.16"}, backendSQL: "SELECT pg_backend_pid()", killSQL: "SELECT pg_terminate_backend($1)"},
		{name: "mariadb-10.6", env: "ORM_MARIADB_DSN_106", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "10.6.28-MariaDB"}, backendSQL: "SELECT CONNECTION_ID()", killSQL: "KILL CONNECTION ?"},
		{name: "mariadb-11.4", env: "ORM_MARIADB_DSN_114", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "11.4.14-MariaDB"}, backendSQL: "SELECT CONNECTION_ID()", killSQL: "KILL CONNECTION ?"},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "11.8.10-MariaDB"}, backendSQL: "SELECT CONNECTION_ID()", killSQL: "KILL CONNECTION ?"},
	}

	for _, target := range targets {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := os.Getenv(target.env)
			if dsn == "" {
				t.Skipf("set %s to run connection fault recovery", target.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()

			app, err := orm.Open(ctx, orm.Config{
				Driver:       target.driver,
				DSN:          dsn,
				Dialect:      target.dialect,
				MaxOpenConns: 2,
				MaxIdleConns: 2,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			pool, err := app.DB()
			if err != nil {
				t.Fatal(err)
			}

			admin, err := sql.Open(target.driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer admin.Close()
			admin.SetMaxOpenConns(1)
			admin.SetMaxIdleConns(1)

			victim, err := pool.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var backendID int64
			if err := victim.QueryRowContext(ctx, target.backendSQL).Scan(&backendID); err != nil {
				victim.Close()
				t.Fatal(err)
			}
			if backendID <= 0 {
				victim.Close()
				t.Fatalf("invalid backend id %d", backendID)
			}

			var terminated bool
			if target.driver == "mysql" {
				if _, err := admin.ExecContext(ctx, target.killSQL, backendID); err != nil {
					victim.Close()
					t.Fatal(err)
				}
				terminated = true
			} else if err := admin.QueryRowContext(ctx, target.killSQL, backendID).Scan(&terminated); err != nil {
				victim.Close()
				t.Fatal(err)
			}
			if target.driver == "pgx" && !terminated {
				victim.Close()
				t.Fatalf("server did not terminate backend %d", backendID)
			}

			// The victim connection should report a broken connection after the
			// server-side termination. Some drivers surface this from Close instead,
			// so retain the error only for diagnostics and test pool recovery below.
			_, victimErr := victim.ExecContext(ctx, "SELECT 1")
			if closeErr := victim.Close(); closeErr != nil {
				victimErr = errors.Join(victimErr, closeErr)
			}
			t.Logf("terminated backend=%d victim_error=%v", backendID, victimErr)

			var recovered int
			var lastErr error
			for attempt := 0; attempt < 20; attempt++ {
				lastErr = pool.QueryRowContext(ctx, "SELECT 1").Scan(&recovered)
				if lastErr == nil && recovered == 1 {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if lastErr != nil || recovered != 1 {
				t.Fatalf("pool did not recover after terminating backend %d: value=%d err=%v", backendID, recovered, lastErr)
			}
			stats := pool.Stats()
			if stats.InUse != 0 {
				t.Fatalf("connection remained in use after recovery: %+v", stats)
			}
			t.Logf("recovered backend=%d stats=%s", backendID, formatDBStats(stats))
		})
	}
}

func formatDBStats(stats sql.DBStats) string {
	return fmt.Sprintf("open=%d in_use=%d idle=%d wait_count=%d", stats.OpenConnections, stats.InUse, stats.Idle, stats.WaitCount)
}
