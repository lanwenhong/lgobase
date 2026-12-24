package integration_test

import (
	"context"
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

type syntheticVersionTarget struct {
	name    string
	env     string
	driver  string
	dialect orm.Dialect
}

func syntheticVersionTargets() []syntheticVersionTarget {
	return []syntheticVersionTarget{
		{name: "mysql-8.0", env: "ORM_MYSQL_DSN_80", driver: "mysql", dialect: mysql.Dialect{}},
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", dialect: mysql.Dialect{}},
		{name: "postgres-14", env: "ORM_POSTGRES_DSN_14", driver: "pgx", dialect: postgres.Dialect{}},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", dialect: postgres.Dialect{}},
		{name: "mariadb-10.6", env: "ORM_MARIADB_DSN_106", driver: "mysql", dialect: mariadb.Dialect{}},
		{name: "mariadb-11.4", env: "ORM_MARIADB_DSN_114", driver: "mysql", dialect: mariadb.Dialect{}},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", dialect: mariadb.Dialect{}},
	}
}

type syntheticUser struct {
	ID   int64  `lorm:"column:id"`
	Name string `lorm:"column:name"`
}

type syntheticOrder struct {
	ID     int64  `lorm:"column:id"`
	UserID int64  `lorm:"column:user_id"`
	Amount int64  `lorm:"column:amount"`
	State  string `lorm:"column:state"`
}

// TestSyntheticFeatureVersionMatrix runs the common production-shaped ORM
// scenarios against every supported database version using generated data.
// It deliberately avoids production data and keeps each target isolated in
// its own pair of tables.
func TestSyntheticFeatureVersionMatrix(t *testing.T) {
	for _, target := range syntheticVersionTargets() {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(target.env))
			if dsn == "" {
				t.Skipf("set %s to run synthetic version matrix", target.env)
			}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		db, err := orm.Open(ctx, orm.Config{
			Driver:       target.driver,
			DSN:          dsn,
			Dialect:      target.dialect,
			MaxOpenConns: 4,
			MaxIdleConns: 4,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		suffix := strings.NewReplacer(".", "_", "-", "_").Replace(target.name)
		usersTable := "orm_synthetic_users_" + suffix
		ordersTable := "orm_synthetic_orders_" + suffix
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{ordersTable, usersTable} {
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
		}
		createUsers := "CREATE TABLE " + usersTable + " (id BIGINT PRIMARY KEY, name VARCHAR(128) NOT NULL)"
		createOrders := "CREATE TABLE " + ordersTable + " (id BIGINT PRIMARY KEY, user_id BIGINT NOT NULL, amount INTEGER NOT NULL, state VARCHAR(32) NOT NULL)"
		if _, err := sqlDB.ExecContext(ctx, createUsers); err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(ctx, createOrders); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+ordersTable)
			_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+usersTable)
		})

		users := db.NewQuery().Table(usersTable)
		orders := db.NewQuery().Table(ordersTable)
		if _, err := db.ExecInsertContext(ctx, users,
			map[string]any{"id": 1, "name": "alice"},
			map[string]any{"id": 2, "name": "bob"},
			map[string]any{"id": 3, "name": "café-用户"},
		); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, orders,
			map[string]any{"id": 11, "user_id": 1, "amount": 10, "state": "paid"},
			map[string]any{"id": 12, "user_id": 1, "amount": 20, "state": "paid"},
			map[string]any{"id": 13, "user_id": 1, "amount": 7, "state": "failed"},
			map[string]any{"id": 14, "user_id": 2, "amount": 99, "state": "failed"},
		); err != nil {
			t.Fatal(err)
		}

		var loaded []syntheticUser
		if err := db.FindContext(ctx, users.Select("id", "name").OrderBy("id", orm.Asc), &loaded); err != nil {
			t.Fatal(err)
		}
		if len(loaded) != 3 || loaded[0].Name != "alice" || loaded[2].Name != "café-用户" {
			t.Fatalf("structure mapping = %#v", loaded)
		}

		joined := users.As("u").Join(orders.As("o"), "o").On(orm.Eq("u.id", orm.Col("o.user_id")))
		var userID, total int64
		rows, err := db.QueryContext(ctx, joined.SelectExpr(orm.Col("u.id"), orm.Sum("o.amount")).Where(orm.Eq("o.state", "paid")).GroupBy("u.id").OrderBy("u.id", orm.Asc))
		if err != nil {
			t.Fatal(err)
		}
		if !rows.Next() || rows.Scan(&userID, &total) != nil || userID != 1 || total != 30 {
			rows.Close()
			t.Fatalf("join aggregate = user=%d total=%d err=%v", userID, total, rows.Err())
		}
		if rows.Next() || rows.Err() != nil {
			rows.Close()
			t.Fatalf("join aggregate returned unexpected rows: %v", rows.Err())
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}

		paidOrders := orders.Where(orm.Eq("user_id", orm.Col("u.id")), orm.Eq("state", "paid"))
		matched, err := db.CountContext(ctx, users.As("u").Where(orm.Exists(paidOrders)))
		if err != nil {
			t.Fatal(err)
		}
		var matchedIDs []int64
		if err := db.PluckContext(ctx, users.As("u").Where(orm.Exists(paidOrders)).OrderBy("id", orm.Asc), "id", &matchedIDs); err != nil {
			t.Fatal(err)
		}
		if matched != 1 || len(matchedIDs) != 1 || matchedIDs[0] != 1 {
			t.Fatalf("exists count = %d", matched)
		}

		injected, err := db.CountContext(ctx, users.Where(orm.Eq("name", "alice' OR 1=1 --")))
		if err != nil {
			t.Fatalf("injection query = %v", err)
		}
		if injected != 0 {
			t.Fatalf("injection value matched %d rows", injected)
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecUpdateContext(ctx, users.Where(orm.Eq("id", 1)), map[string]any{"name": "alice-updated"}); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		var name string
		row, err := db.QueryRowContext(ctx, users.Select("name").Where(orm.Eq("id", 1)))
		if err != nil {
			t.Fatal(err)
		}
		if err := row.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if name != "alice" {
			t.Fatalf("rollback name = %q", name)
		}
		t.Logf("target=%s synthetic rows users=%d orders=%d aggregate=%d", target.name, len(loaded), 4, total)
	})
	}
}
