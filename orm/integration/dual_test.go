package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// These checks deliberately use the public builder and database/sql only.
// Both DSNs are mandatory so a missing backend cannot produce a passing run.
func TestDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		d   orm.Dialect
		env string
	}{
		{mysql.Dialect{}, "ORM_MYSQL_DSN"}, {postgres.Dialect{}, "ORM_POSTGRES_DSN"},
	} {
		t.Run(tc.d.Name(), func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Fatalf("set %s to an isolated test database", tc.env)
			}
			db, err := sql.Open(tc.d.Name(), dsn)
			if err != nil {
				t.Fatalf("cannot open %s", tc.env)
			}
			defer db.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
					t.Error(err)
				}
			}()
			var version string
			if err := tx.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
				t.Fatal(err)
			}
			t.Logf("server %s", version)
			// Use a single connection and temporary tables. MySQL removes them on close.
			for _, ddl := range []string{
				"CREATE TEMPORARY TABLE orm_p0_users (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)",
				"CREATE TEMPORARY TABLE orm_p0_orders (id INTEGER PRIMARY KEY, uid INTEGER, amount INTEGER, state VARCHAR(128))",
			} {
				if _, err := tx.ExecContext(ctx, ddl); err != nil {
					t.Fatal(err)
				}
			}
			b := orm.New(tc.d)
			users := b.Table("orm_p0_users")
			orders := b.Table("orm_p0_orders")
			f := fixture{ctx, tx}
			f.affected(t, 3, func() (string, []any, error) {
				return users.BuildInsert(
					map[string]any{"id": 1, "note": special, "score": nil},
					map[string]any{"id": 2, "note": "other", "score": 0},
					map[string]any{"id": 3, "note": "", "score": 9})
			})
			f.affected(t, 4, func() (string, []any, error) {
				return orders.BuildInsert(
					map[string]any{"id": 10, "uid": 1, "amount": 5, "state": special},
					map[string]any{"id": 11, "uid": 1, "amount": 7, "state": special},
					map[string]any{"id": 12, "uid": 1, "amount": 99, "state": "other"},
					map[string]any{"id": 13, "uid": 2, "amount": 8, "state": "other"})
			})
			t.Run("query", func(t *testing.T) { f.checkQuery(t, tc.d, users) })
			t.Run("join_and_subqueries", func(t *testing.T) { f.checkJoins(t, b, users, orders) })
			t.Run("column_case", func(t *testing.T) {
				row := map[string]any{"note": "lower", "NOTE": "upper"}
				if tc.d.Name() == "mysql" {
					// The two spellings refer to one column on MySQL.
					f.count(t, users.Where(orm.Eq("NOTE", special)), 1)
					query, args, err := users.Where(orm.Eq("id", 1)).BuildUpdate(row)
					if !errors.Is(err, orm.ErrInvalidValues) || query != "" || args != nil {
						t.Fatal("expected conflicting columns to be rejected")
					}
					return
				}
				if _, err := tx.ExecContext(ctx, `CREATE TEMPORARY TABLE orm_p0_case ("note" TEXT, "NOTE" TEXT)`); err != nil {
					t.Fatal(err)
				}
				q := b.Table("orm_p0_case")
				f.affected(t, 1, func() (string, []any, error) { return q.BuildInsert(row) })
				f.count(t, q.Where(orm.Eq("note", "lower"), orm.Eq("NOTE", "upper")), 1)
			})
			t.Run("functions", func(t *testing.T) { f.checkFunctions(t, tc.d, b, users) })
			t.Run("aggregates", func(t *testing.T) { f.checkAggregates(t, b) })
			t.Run("update_expr", func(t *testing.T) { f.checkUpdateExpr(t, tc.d, b) })
			t.Run("insert_select", func(t *testing.T) { f.checkInsertSelect(t, tc.d, b, users, orders) })
			t.Run("upsert", func(t *testing.T) { f.checkUpsert(t, tc.d, b, users, orders) })
			t.Run("default", func(t *testing.T) { f.checkDefault(t, tc.d, b) })
			t.Run("returning", func(t *testing.T) { f.checkReturning(t, tc.d, b) })
			t.Run("locking", func(t *testing.T) { f.checkLocking(t, orders) })
			t.Run("cte", func(t *testing.T) { f.checkCTE(t, b, orders) })
			t.Run("window", func(t *testing.T) { f.checkWindow(t, b, orders) })
			t.Run("advanced_joins", func(t *testing.T) { f.checkAdvancedJoins(t, tc.d, users, orders) })
			t.Run("string_agg_rollup", func(t *testing.T) { f.checkStringAggRollup(t, orders) })
			t.Run("association_writes", func(t *testing.T) { f.checkAssociationWrites(t, tc.d, b) })
			t.Run("writes", func(t *testing.T) { f.checkWrites(t, users, orders) })

		})
	}
}

const special = "中文'\"; -- /* ? $1 */ \\"

type fixture struct {
	ctx context.Context
	tx  *sql.Tx
}

func (f fixture) affected(t *testing.T, want int64, build func() (string, []any, error)) {
	t.Helper()
	query, args, err := build()
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.tx.ExecContext(f.ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	n, err := result.RowsAffected()
	if err != nil || n != want {
		t.Fatalf("%s: affected %d, want %d, err %v", query, n, want, err)
	}
}

func (f fixture) one(t *testing.T, q *orm.Query, dest ...any) {
	t.Helper()
	query, args, err := q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.tx.QueryContext(f.ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("%s: expected one row, err %v", query, rows.Err())
	}
	if err := rows.Scan(dest...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("%s: unexpected extra row or error %v", query, rows.Err())
	}
}

func (f fixture) count(t *testing.T, q *orm.Query, want int) {
	t.Helper()
	var n int
	f.one(t, q.SelectExpr(orm.Count("*")), &n)
	if n != want {
		t.Fatalf("count %d, want %d", n, want)
	}
}

func (f fixture) checkQuery(t *testing.T, d orm.Dialect, users *orm.Query) {
	var id int
	var note string
	var score sql.NullInt64
	f.one(t, users.As("u").Select("u.id", "u.note", "u.score").Where(orm.Eq("u.note", special)).
		OrderBy("u.id", orm.Asc).Limit(1).Offset(0), &id, &note, &score)
	if id != 1 || note != special || score.Valid {
		t.Fatalf("round trip: %d %q %+v", id, note, score)
	}
	f.count(t, users.Where(orm.Eq("note", special)), 1)
	f.count(t, users.Where(orm.Or(orm.Eq("note", ""), orm.Eq("score", nil))), 2)
	f.one(t, users.Select("id").OrderBy("id", orm.Asc).Offset(2), &id)
	if id != 3 {
		t.Fatalf("offset: got %d", id)
	}
	// Standard PostgreSQL truncates an overlong output name. MySQL retains it.
	const alias = "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijkl"
	rows, err := f.tx.QueryContext(f.ctx, "SELECT 1 AS "+alias)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	want := alias
	if d.Name() == "postgres" {
		want = alias[:63]
	}
	if len(names) != 1 || names[0] != want {
		t.Fatalf("server identifier limit: %v", names)
	}
}

func (f fixture) checkJoins(t *testing.T, b, users, orders *orm.Query) {
	u := users.As("u")
	match := orm.Eq("o.uid", orm.Col("u.id"))
	paid := orders.Select("uid", "amount", "state").Where(orm.Gt("amount", 0))
	state := orm.Eq("o.state", special)
	for _, joined := range []*orm.Query{u.LeftJoin(paid, "o", match, state), u.LeftJoin(paid, "o").On(match).On(state)} {
		q := joined.SelectExpr(orm.Col("u.id"), orm.Count("o.uid"), orm.CountDistinct("o.uid"),
			orm.Sum("o.amount"), orm.Min("o.amount"), orm.Max("o.amount"), orm.Avg("o.amount")).
			Where(orm.Eq("u.note", special)).GroupBy("u.id").Having(orm.Sum("o.amount").Gte(12)).
			OrderByExpr(orm.Sum("o.amount"), orm.Desc)
		var id, n, distinct, sum, minVal, maxVal int
		var avg float64
		f.one(t, q, &id, &n, &distinct, &sum, &minVal, &maxVal, &avg)
		if id != 1 || n != 2 || distinct != 1 || sum != 12 || minVal != 5 || maxVal != 7 || avg != 6 {
			t.Fatalf("aggregate: %d %d %d %d %d %d %g", id, n, distinct, sum, minVal, maxVal, avg)
		}
	}
	correlated := orders.Where(orm.Eq("uid", orm.Col("u.id")), orm.Eq("state", special))
	f.count(t, u.Where(orm.Exists(correlated)), 1)
	f.count(t, u.Where(orm.NotExists(correlated)), 2)
	var total sql.NullInt64
	scalar := orm.Scalar(correlated.SelectExpr(orm.Sum("amount")))
	f.one(t, u.SelectExpr(scalar).Where(orm.Eq("u.id", 3)), &total)
	if total.Valid {
		t.Fatalf("expected NULL, got %v", total)
	}
	f.one(t, u.SelectExpr(scalar).Where(orm.Eq("u.id", 1)), &total)
	if !total.Valid || total.Int64 != 12 {
		t.Fatalf("scalar sum: %v", total)
	}
	derived := b.FromSub(orders.Select("uid").Where(orm.Eq("state", special)), "p")
	f.count(t, users.Where(orm.In("id", derived.Select("p.uid"))), 1)
}

func (f fixture) checkWrites(t *testing.T, users, orders *orm.Query) {
	empty := users.Where(orm.In("id", []int{}))
	f.affected(t, 0, empty.BuildDelete)
	f.affected(t, 0, func() (string, []any, error) { return empty.BuildUpdate(map[string]any{"note": "changed"}) })
	f.count(t, users, 3)
	ids := orders.Select("uid").Where(orm.Eq("state", special))
	target := users.Where(orm.In("id", ids), orm.Eq("note", special))
	f.affected(t, 1, func() (string, []any, error) {
		return target.BuildUpdate(map[string]any{"note": special + "!", "score": 0})
	})
	f.count(t, users.Where(orm.Eq("id", 1), orm.Eq("score", 0), orm.Eq("note", special+"!")), 1)
	f.affected(t, 0, target.BuildDelete)
	f.affected(t, 1, users.Where(orm.Eq("note", special+"!")).BuildDelete)
	f.count(t, users, 2)
	f.count(t, users.Where(orm.Eq("id", 2), orm.Eq("note", "other"), orm.Eq("score", 0)), 1)
	f.count(t, users.Where(orm.Eq("id", 3), orm.Eq("note", ""), orm.Eq("score", 9)), 1)
}
