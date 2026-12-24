package integration_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/lanwenhong/lgobase/dbenc"
	"github.com/lanwenhong/lgobase/dbpool"
	"github.com/lanwenhong/lgobase/orm"
)

const dbpoolRoutingTable = "orm_b13_dbpool_routing"

func TestDualDatabaseDbpoolRouterINI(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, primary *orm.DB, tc integrationDatabase) {
		dsn := mustIntegrationDSN(t, tc.env)
		ini := integrationRouterINI(t, tc, dsn)
		path := filepath.Join(t.TempDir(), "routing.ini")
		if err := os.WriteFile(path, []byte(ini), 0o600); err != nil {
			t.Fatal(err)
		}
		conf := dbenc.DbConfNew(ctx, path)
		if conf == nil {
			t.Fatal("failed to load temporary routing INI")
		}
		pool := dbpool.DbpoolNew(conf)
		if err := pool.AddRouter(ctx, "orders", "orders_router"); err != nil {
			t.Fatal(err)
		}
		router := pool.LgoRouters["orders"]
		if router == nil || router.Primary() == nil || len(router.Replicas()) != 1 {
			t.Fatalf("loaded router = %#v", router)
		}
		sqlDB, err := router.DB()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+dbpoolRoutingTable)
		ddl := "CREATE TABLE " + dbpoolRoutingTable + " (id BIGINT PRIMARY KEY, marker VARCHAR(128) NOT NULL)"
		if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+dbpoolRoutingTable) })

		query := router.NewQuery().Table(dbpoolRoutingTable)
		if _, err := router.ExecInsertContext(ctx, query, map[string]any{"id": int64(1), "marker": "ini-route"}); err != nil {
			t.Fatal(err)
		}
		row, err := router.QueryRowContext(ctx, query.Select("marker").Where(orm.Eq("id", int64(1))))
		if err != nil {
			t.Fatal(err)
		}
		var marker string
		if err := row.Scan(&marker); err != nil {
			t.Fatal(err)
		}
		if marker != "ini-route" {
			t.Fatalf("INI routed marker = %q", marker)
		}
	})
}

func integrationRouterINI(t *testing.T, tc integrationDatabase, dsn string) string {
	t.Helper()
	var driver, host, port, user, password, database, extra string
	if tc.name == "mysql" {
		config, err := mysqlDriver.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		host, port, err = net.SplitHostPort(config.Addr)
		if err != nil {
			t.Fatal(err)
		}
		driver, user, password, database = "mysql", config.User, config.Passwd, config.DBName
		extra = "charset = utf8mb4\n"
	} else {
		values := parseKeyValueDSN(dsn)
		driver, host, port = "postgres", values["host"], values["port"]
		user, password, database = values["user"], values["password"], values["dbname"]
		extra = "sslmode = " + firstOr(values["sslmode"], "disable") + "\n"
	}
	if host == "" || port == "" || database == "" {
		t.Fatalf("cannot derive endpoint from %s DSN", tc.name)
	}
	physical := func(name string) string {
		return fmt.Sprintf("[%s]\ndriver = %s\nhost = %s\nport = %s\nuser = %s\npswd = %s\ndtbs = %s\n%s\n", name, driver, host, port, user, password, database, extra)
	}
	return physical("orders_primary") + physical("orders_replica_01") +
		"[orders_router]\nkind = readwrite\nprimary = orders_primary\nreplicas = orders_replica_01\nread_after_write = 1s\nmaxopen = 4\nmaxidle = 2\n"
}

func parseKeyValueDSN(dsn string) map[string]string {
	values := make(map[string]string)
	for _, token := range strings.Fields(dsn) {
		parts := strings.SplitN(token, "=", 2)
		if len(parts) != 2 {
			continue
		}
		values[parts[0]] = strings.Trim(parts[1], "'\"")
	}
	return values
}

func firstOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
