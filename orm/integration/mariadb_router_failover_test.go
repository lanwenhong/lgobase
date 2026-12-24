package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
)

const mariadbRouterFailoverTable = "orm_mariadb_router_failover"

// TestMariaDBRouterReplicaEjectionAndFallback uses a real MariaDB connection
// for the primary and healthy replica, plus an intentionally unreachable
// replica endpoint. It verifies driver-level connection rejection causes
// ejection, a healthy replica takes over, and a failed lazy probe does not
// reintroduce the endpoint prematurely.
func TestMariaDBRouterReplicaEjectionAndFallback(t *testing.T) {
	dsn := os.Getenv("ORM_MARIADB_DSN")
	if dsn == "" {
		t.Skip("set ORM_MARIADB_DSN to an isolated MariaDB test database")
	}
	badDSN := unreachableMariaDBDSN(t, dsn)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	primary, err := orm.Open(ctx, orm.Config{
		Driver:       "mysql",
		DSN:          dsn,
		Dialect:      mariadb.Dialect{},
		MaxOpenConns: 2,
		MaxIdleConns: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer primary.Close()

	healthyReplica, err := orm.Open(ctx, orm.Config{
		Driver:       "mysql",
		DSN:          dsn,
		Dialect:      mariadb.Dialect{},
		MaxOpenConns: 2,
		MaxIdleConns: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer healthyReplica.Close()

	sqlDB, err := primary.DB()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+mariadbRouterFailoverTable)
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+mariadbRouterFailoverTable+" (id BIGINT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+mariadbRouterFailoverTable)
	})
	if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+mariadbRouterFailoverTable+" (id) VALUES (1)"); err != nil {
		t.Fatal(err)
	}

	badSQL, err := sql.Open("mysql", badDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer badSQL.Close()
	badReplica, err := orm.WrapSQLDB(badSQL, mariadb.Dialect{})
	if err != nil {
		t.Fatal(err)
	}

	router, err := orm.NewRouterWithConfig(orm.RoutingConfig{
		Primary:                 primary,
		Replicas:                []*orm.DB{badReplica, healthyReplica},
		ReadAfterWrite:          0,
		ReplicaRecoveryInterval: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer router.Close()

	query := primary.NewQuery().Table(mariadbRouterFailoverTable).Select("id")
	if _, err := router.QueryContext(ctx, query); err == nil {
		t.Fatal("unreachable replica query unexpectedly succeeded")
	} else if !errors.Is(err, context.DeadlineExceeded) && !isConnectionRefusedError(err) {
		t.Fatalf("unreachable replica error = %v", err)
	}
	health := router.ReplicaHealth()
	if len(health) != 2 || health[0].Healthy {
		t.Fatalf("unreachable MariaDB replica was not ejected: %#v", health)
	}

	row, err := router.QueryRowContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := row.Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Fatalf("healthy replica returned id %d", id)
	}

	time.Sleep(120 * time.Millisecond)
	row, err = router.QueryRowContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	if err := row.Scan(&id); err != nil {
		t.Fatal(err)
	}
	health = router.ReplicaHealth()
	if len(health) != 2 || health[0].Healthy {
		t.Fatalf("failed MariaDB replica was reintroduced after failed probe: %#v", health)
	}
}

func unreachableMariaDBDSN(t *testing.T, dsn string) string {
	t.Helper()
	config, err := mysqlDriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.Net = "tcp"
	config.Addr = "127.0.0.1:1"
	config.Timeout = 100 * time.Millisecond
	config.ReadTimeout = 100 * time.Millisecond
	config.WriteTimeout = 100 * time.Millisecond
	return config.FormatDSN()
}

func isConnectionRefusedError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) ||
		containsAny(err.Error(), "connection refused", "connect: cannot assign requested address", "i/o timeout")
}

func containsAny(value string, markers ...string) bool {
	for _, marker := range markers {
		if strings.Contains(strings.ToLower(value), strings.ToLower(marker)) {
			return true
		}
	}
	return false
}
