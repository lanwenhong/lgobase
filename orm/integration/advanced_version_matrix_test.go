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

type advancedVersionTarget struct {
	name    string
	env     string
	driver  string
	dialect orm.Dialect
	kind    string
}

type advancedEventResult struct {
	Category string `lorm:"column:category"`
	Seq      int    `lorm:"column:seq"`
}

func advancedVersionTargets() []advancedVersionTarget {
	return []advancedVersionTarget{
		{name: "mysql-8.0", env: "ORM_MYSQL_DSN_80", driver: "mysql", dialect: mysql.Dialect{ServerVersion: "8.0.46"}, kind: "mysql"},
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", dialect: mysql.Dialect{ServerVersion: "8.4.13"}, kind: "mysql"},
		{name: "postgres-14", env: "ORM_POSTGRES_DSN_14", driver: "pgx", dialect: postgres.Dialect{ServerVersion: "PostgreSQL 14.25"}, kind: "postgres"},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", dialect: postgres.Dialect{ServerVersion: "PostgreSQL 16.16"}, kind: "postgres"},
		{name: "mariadb-10.6", env: "ORM_MARIADB_DSN_106", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "10.6.28-MariaDB"}, kind: "mariadb"},
		{name: "mariadb-11.4", env: "ORM_MARIADB_DSN_114", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "11.4.14-MariaDB"}, kind: "mariadb"},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", dialect: mariadb.Dialect{ServerVersion: "11.8.10-MariaDB"}, kind: "mariadb"},
	}
}

// TestAdvancedSQLVersionMatrix executes supported advanced SQL against every
// matrix version. Unsupported capabilities are asserted at build time so a
// dialect never silently emits SQL the server cannot execute.
func TestAdvancedSQLVersionMatrix(t *testing.T) {
	for _, target := range advancedVersionTargets() {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := strings.TrimSpace(os.Getenv(target.env))
			if dsn == "" {
				t.Skipf("set %s to run advanced SQL version matrix", target.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: target.driver, DSN: dsn, Dialect: target.dialect, MaxOpenConns: 4, MaxIdleConns: 4})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			suffix := strings.NewReplacer(".", "_", "-", "_").Replace(target.name)
			ordersTable := "orm_advanced_orders_" + suffix
			eventsTable := "orm_advanced_events_" + suffix
			seedTable := "orm_advanced_seed_" + suffix
			mergeTable := "orm_advanced_merge_" + suffix
			for _, table := range []string{mergeTable, seedTable, eventsTable, ordersTable} {
				if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
					t.Fatal(err)
				}
			}
			jsonType := "JSON"
			if target.kind == "postgres" {
				jsonType = "JSONB"
			}
			for _, ddl := range []string{
				"CREATE TABLE " + ordersTable + " (id BIGINT PRIMARY KEY, category VARCHAR(32) NOT NULL, state VARCHAR(32) NOT NULL, amount INTEGER NOT NULL, payload " + jsonType + " NOT NULL)",
				"CREATE TABLE " + eventsTable + " (id BIGINT PRIMARY KEY, category VARCHAR(32) NOT NULL, seq INTEGER NOT NULL, payload " + jsonType + " NOT NULL)",
				"CREATE TABLE " + seedTable + " (id INTEGER PRIMARY KEY)",
			} {
				if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() {
				for _, table := range []string{mergeTable, seedTable, eventsTable, ordersTable} {
					_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
				}
			})

			orders := db.NewQuery().Table(ordersTable)
			events := db.NewQuery().Table(eventsTable)
			if _, err := db.ExecInsertContext(ctx, orders,
				map[string]any{"id": 1, "category": "A", "state": "paid", "amount": 10, "payload": `{"customer":{"name":"alice"},"active":true}`},
				map[string]any{"id": 2, "category": "A", "state": "failed", "amount": 5, "payload": `{"customer":{"name":"bob"},"active":false}`},
				map[string]any{"id": 3, "category": "B", "state": "paid", "amount": 7, "payload": `{"customer":{"name":"carol"},"active":true}`},
			); err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecInsertContext(ctx, events,
				map[string]any{"id": 1, "category": "A", "seq": 1, "payload": `{"v":1}`},
				map[string]any{"id": 2, "category": "A", "seq": 2, "payload": `{"v":2}`},
				map[string]any{"id": 3, "category": "B", "seq": 1, "payload": `{"v":3}`},
			); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+seedTable+" (id) VALUES (1)"); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "CREATE INDEX idx_advanced_orders_state_"+suffix+" ON "+ordersTable+" (state)"); err != nil {
				t.Fatal(err)
			}

			t.Run("json", func(t *testing.T) { testAdvancedJSON(t, ctx, db, orders) })
			t.Run("recursive_cte", func(t *testing.T) { testAdvancedRecursiveCTE(t, ctx, db, seedTable) })
			t.Run("explain", func(t *testing.T) { testAdvancedExplain(t, ctx, sqlDB, orders) })
		t.Run("window_and_string_aggregate", func(t *testing.T) { testAdvancedWindowAndStringAgg(t, ctx, db, orders) })
		t.Run("rollup", func(t *testing.T) { testAdvancedRollup(t, ctx, db, orders) })
		t.Run("lateral", func(t *testing.T) { testAdvancedLateral(t, ctx, db, orders, target.kind) })

			if target.kind == "postgres" {
				t.Run("postgres_grouping", func(t *testing.T) { testAdvancedPostgresGrouping(t, ctx, db, orders) })
				t.Run("postgres_distinct_on", func(t *testing.T) { testAdvancedDistinctOn(t, ctx, db, events) })
				t.Run("postgres_merge", func(t *testing.T) { testAdvancedPostgresMerge(t, ctx, sqlDB, target, mergeTable) })
			} else {
				t.Run("postgres_only_rejected", func(t *testing.T) { testAdvancedPostgresOnlyRejected(t, db, orders) })
			}
			indexName := "idx_advanced_orders_state_" + suffix
			if target.kind == "mysql" {
				t.Run("mysql_hints", func(t *testing.T) { testAdvancedMySQLHints(t, ctx, sqlDB, orders, indexName) })
			} else if target.kind == "mariadb" {
				t.Run("mariadb_hints", func(t *testing.T) { testAdvancedMariaDBHints(t, ctx, sqlDB, orders, indexName) })
			}
		})
	}
}

func testAdvancedJSON(t *testing.T, ctx context.Context, db *orm.DB, orders *orm.Query) {
	row, err := db.QueryRowContext(ctx, orders.SelectExpr(orm.JSONExtractText(orm.Col("payload"), "$.customer.name")).Where(orm.Eq("id", 1)))
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := row.Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "alice" {
		t.Fatalf("JSONExtractText = %q", name)
	}
	count, err := db.CountContext(ctx, orders.Where(orm.JSONExists(orm.Col("payload"), "$.active").Eq(true)))
	if err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("JSONExists count = %d", count)
	}
}

func testAdvancedRecursiveCTE(t *testing.T, ctx context.Context, db *orm.DB, seedTable string) {
	d := db.NewQuery()
	anchor := d.Table(seedTable).Select("id")
	step := d.Table("tree").SelectExpr(orm.Col("id").Add(1).As("id")).Where(orm.Lt("id", 3))
	query := d.WithRecursive("tree", anchor.UnionAll(step), "id").Table("tree").Select("id").OrderBy("id", orm.Asc)
	var values []int
	if err := db.PluckContext(ctx, query, "id", &values); err != nil {
		t.Fatal(err)
	}
	if len(values) != 3 || values[0] != 1 || values[1] != 2 || values[2] != 3 {
		t.Fatalf("recursive CTE values = %#v", values)
	}
}

func testAdvancedExplain(t *testing.T, ctx context.Context, sqlDB *sql.DB, orders *orm.Query) {
	query, args, err := orders.Select("id").Where(orm.Eq("state", "paid")).Limit(1).BuildExplain()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN %s: %v", query, err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("EXPLAIN returned no plan: %v", rows.Err())
	}
}

func testAdvancedWindowAndStringAgg(t *testing.T, ctx context.Context, db *orm.DB, orders *orm.Query) {
	window := orders.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("category").OrderBy("amount", orm.Desc)).As("rn"), orm.Col("id")).Where(orm.Eq("category", "A")).OrderBy("amount", orm.Desc)
	var mapped []advancedWindowResult
	if err := db.FindContext(ctx, window, &mapped); err != nil {
		t.Fatal(err)
	}
	if len(mapped) != 2 || mapped[0].RN != 1 || mapped[0].ID != 1 {
		t.Fatalf("window rows = %#v", mapped)
	}
	query := orders.SelectExpr(orm.Col("category"), orm.StringAgg(orm.Col("state"), ",").OrderBy("state", orm.Asc).As("states")).GroupBy("category").OrderBy("category", orm.Asc)
	row, err := db.QueryRowContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	var category, states string
	if err := row.Scan(&category, &states); err != nil {
		t.Fatal(err)
	}
	if category != "A" || states != "failed,paid" {
		t.Fatalf("string aggregate = %q %q", category, states)
	}
}

type advancedWindowResult struct {
	RN int `lorm:"column:rn"`
	ID int `lorm:"column:id"`
}

func testAdvancedRollup(t *testing.T, ctx context.Context, db *orm.DB, orders *orm.Query) {
	query := orders.SelectExpr(orm.Col("category"), orm.Sum("amount")).GroupByRollup("category")
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for rows.Next() {
		var category sql.NullString
		var total int64
		if err := rows.Scan(&category, &total); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if count != 3 {
		t.Fatalf("ROLLUP rows = %d", count)
	}
}

func testAdvancedLateral(t *testing.T, ctx context.Context, db *orm.DB, orders *orm.Query, kind string) {
	outer := orders.As("o")
	sub := orders.Select("category", "amount").Where(orm.Eq("category", orm.Col("o.category"))).OrderBy("amount", orm.Desc).Limit(1)
	query := outer.LeftJoinLateral(sub, "top").On(orm.Eq("top.category", orm.Col("o.category"))).SelectExpr(orm.Col("o.category"), orm.Col("top.amount")).Where(orm.Eq("o.id", 1))
	if kind == "mariadb" {
		if sqlText, args, err := query.BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
			t.Fatalf("MariaDB LATERAL result = %q %#v %v", sqlText, args, err)
		}
		return
	}
	row, err := db.QueryRowContext(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	var category string
	var amount int64
	if err := row.Scan(&category, &amount); err != nil {
		t.Fatal(err)
	}
	if category != "A" || amount != 10 {
		t.Fatalf("LATERAL result = %q %d", category, amount)
	}
}

func testAdvancedPostgresGrouping(t *testing.T, ctx context.Context, db *orm.DB, orders *orm.Query) {
	filtered := orders.SelectExpr(orm.Col("category"), orm.Sum("amount").Filter(orm.Eq("state", "paid")).As("paid_total")).GroupBy("category").OrderBy("category", orm.Asc)
	var category string
	var total int64
	row, err := db.QueryRowContext(ctx, filtered)
	if err != nil {
		t.Fatal(err)
	}
	if err := row.Scan(&category, &total); err != nil {
		t.Fatal(err)
	}
	if category != "A" || total != 10 {
		t.Fatalf("FILTER result = %q %d", category, total)
	}
	grouped := orders.SelectExpr(orm.Col("category"), orm.Col("state"), orm.Sum("amount")).GroupByGroupingSets([]string{"category", "state"}, []string{"category"}, []string{})
	rows, err := db.QueryContext(ctx, grouped)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for rows.Next() {
		var c, s sql.NullString
		var amount int64
		if err := rows.Scan(&c, &s, &amount); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if count != 6 {
		t.Fatalf("GROUPING SETS rows = %d", count)
	}
	cube := orders.SelectExpr(orm.Col("category"), orm.Col("state"), orm.Sum("amount")).GroupByCube("category", "state")
	rows, err = db.QueryContext(ctx, cube)
	if err != nil {
		t.Fatal(err)
	}
	rows.Close()
}

func testAdvancedDistinctOn(t *testing.T, ctx context.Context, db *orm.DB, events *orm.Query) {
	query := events.DistinctOn("category").Select("category", "seq").OrderBy("category", orm.Asc).OrderBy("seq", orm.Desc)
	var rows []advancedEventResult
	if err := db.FindContext(ctx, query, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Seq != 2 || rows[1].Seq != 1 {
		t.Fatalf("DISTINCT ON rows = %#v", rows)
	}
}

func testAdvancedPostgresMerge(t *testing.T, ctx context.Context, sqlDB *sql.DB, target advancedVersionTarget, table string) {
	if target.dialect.Name() != "postgres" {
		t.Fatal("merge test requires PostgreSQL")
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT PRIMARY KEY, name VARCHAR(64) NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TEMP TABLE orm_advanced_incoming (id BIGINT, name VARCHAR(64))"); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "INSERT INTO "+table+" (id, name) VALUES (1, 'old')"); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_advanced_incoming (id, name) VALUES (1, 'new'), (2, 'added')"); err != nil {
		t.Fatal(err)
	}
	d, ok := target.dialect.(postgres.Dialect)
	if !ok {
		t.Fatal("unexpected PostgreSQL dialect")
	}
	if !d.MergeSupported() {
		if _, _, err := orm.NewMerge(d).Into(table).Build(); !errors.Is(err, orm.ErrUnsupportedClause) {
			t.Fatalf("PostgreSQL %s MERGE error = %v", d.ServerVersion, err)
		}
		return
	}
	merge := orm.NewMerge(d).Into(table).UsingTable("orm_advanced_incoming", "s").On(orm.Eq(table+".id", orm.Col("s.id"))).
		WhenMatchedUpdate(map[string]any{"name": orm.Col("s.name")}).
		WhenNotMatchedInsert([]string{"id", "name"}, []any{orm.Col("s.id"), orm.Col("s.name")})
	query, args, err := merge.Build()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, query, args...); err != nil {
		t.Fatalf("MERGE %s: %v", query, err)
	}
	var count int
	if err := sqlDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE name IN ('new', 'added')").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("MERGE result count = %d", count)
	}
}

func testAdvancedPostgresOnlyRejected(t *testing.T, db *orm.DB, orders *orm.Query) {
	for name, query := range map[string]*orm.Query{
		"distinct on": orders.DistinctOn("category"),
		"filter":      orders.SelectExpr(orm.Sum("amount").Filter(orm.Eq("state", "paid"))),
		"grouping":    orders.GroupByGroupingSets([]string{"category"}),
	} {
		if _, _, err := query.BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) {
			t.Fatalf("%s on %s error = %v", name, db.Dialect().Name(), err)
		}
	}
}

func testAdvancedMySQLHints(t *testing.T, ctx context.Context, sqlDB *sql.DB, orders *orm.Query, indexName string) {
	query, args, err := orders.UseIndex(indexName).Where(orm.Eq("state", "paid")).MaxExecutionTime(100).BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		t.Fatal(err)
	}
	rows.Close()
}

func testAdvancedMariaDBHints(t *testing.T, ctx context.Context, sqlDB *sql.DB, orders *orm.Query, indexName string) {
	query, args, err := orders.UseIndex(indexName).Where(orm.Eq("state", "paid")).BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		t.Fatal(err)
	}
	rows.Close()
}
