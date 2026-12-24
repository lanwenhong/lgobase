package integration_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

const routingTable = "orm_b13_routing"

func TestDualDatabaseReadWriteRouting(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, primary *orm.DB, tc integrationDatabase) {
		primarySQL, err := primary.DB()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = primarySQL.ExecContext(ctx, "DROP TABLE IF EXISTS "+routingTable)
		ddl := "CREATE TABLE " + routingTable + " (id BIGINT PRIMARY KEY, marker VARCHAR(256) NOT NULL)"
		if _, err := primarySQL.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = primarySQL.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+routingTable) })

		replica, err := orm.Open(ctx, orm.Config{
			Driver:  tc.driver,
			DSN:     mustIntegrationDSN(t, tc.env),
			Dialect: tc.d,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = replica.Close() })

		router, err := orm.NewRouterWithConfig(orm.RoutingConfig{
			Primary:        primary,
			Replicas:       []*orm.DB{replica},
			ReadAfterWrite: time.Minute,
		})
		if err != nil {
			t.Fatal(err)
		}
		q := primary.NewQuery().Table(routingTable)
		special := "router 'value'; -- ? $1"
		if _, err := router.ExecInsertContext(ctx, q, map[string]any{"id": int64(1), "marker": special}); err != nil {
			t.Fatal(err)
		}
		row, err := router.QueryRowContext(ctx, q.Select("id", "marker").Where(orm.Eq("id", int64(1))))
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		var marker string
		if err := row.Scan(&id, &marker); err != nil {
			t.Fatal(err)
		}
		if id != 1 || marker != special {
			t.Fatalf("sticky routed row = %d, %q", id, marker)
		}

		noSticky, err := orm.NewRouterWithConfig(orm.RoutingConfig{
			Primary:  primary,
			Replicas: []*orm.DB{replica},
		})
		if err != nil {
			t.Fatal(err)
		}
		row, err = noSticky.QueryRowContext(ctx, q.Select("marker").Where(orm.Eq("id", int64(1))))
		if err != nil {
			t.Fatal(err)
		}
		marker = ""
		if err := row.Scan(&marker); err != nil {
			t.Fatal(err)
		}
		if marker != special {
			t.Fatalf("replica routed marker = %q", marker)
		}

		if err := router.TransactionContext(ctx, func(tx *orm.Tx) error {
			if _, err := tx.ExecUpdateContext(ctx, q.Where(orm.Eq("id", int64(1))), map[string]any{"marker": "tx"}); err != nil {
				return err
			}
			row, err := tx.QueryRowContext(ctx, q.Select("marker").Where(orm.Eq("id", int64(1))))
			if err != nil {
				return err
			}
			var got string
			if err := row.Scan(&got); err != nil {
				return err
			}
			if got != "tx" {
				return fmt.Errorf("transaction read = %q", got)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func mustIntegrationDSN(t *testing.T, env string) string {
	t.Helper()
	// The fixture has already checked this variable, and keeping the lookup in
	// the integration module avoids copying credentials into the repository.
	value := os.Getenv(env)
	if value == "" {
		t.Fatalf("set %s to an isolated test database", env)
	}
	return value
}
