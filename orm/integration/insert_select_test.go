package integration_test

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkInsertSelect(t *testing.T, d orm.Dialect, b, users, orders *orm.Query) {
	if _, err := f.tx.ExecContext(f.ctx, "CREATE TEMPORARY TABLE orm_archive (archive_id INTEGER, memo VARCHAR(128), units INTEGER, origin VARCHAR(128))"); err != nil {
		t.Fatal(err)
	}
	archive := b.Table("orm_archive")
	insert := func(t *testing.T, n int64, columns []string, src *orm.Query) {
		t.Helper()
		f.affected(t, n, func() (string, []any, error) { return archive.BuildInsertSelect(columns, src) })
	}
	t.Run("positional_columns", func(t *testing.T) {
		src := users.As("u").SelectExpr(orm.Val("copy"), orm.Col("u.note"), orm.Col("u.id"), orm.Col("u.score")).
			Where(orm.Eq("u.note", special)).OrderBy("u.id", orm.Asc).Limit(1)
		columns := []string{"origin", "memo", "archive_id", "units"}
		insert(t, 1, columns, src)
		insert(t, 0, columns, src.Where(orm.In("u.id", nil)))
		copied := archive.Where(orm.Eq("origin", "copy"))
		f.count(t, copied, 1)
		f.count(t, copied.Where(orm.Eq("memo", special), orm.Eq("archive_id", 1), orm.IsNull("units")), 1)
	})
	t.Run("grouped_join", func(t *testing.T) {
		total := orm.Sum("o.amount")
		src := users.As("u").Join(orders.As("src").Select("src.uid", "src.amount").Where(orm.Eq("src.state", special)), "o").
			On(orm.Eq("u.id", orm.Col("o.uid"))).
			SelectExpr(orm.Val("summary"), total, orm.Col("u.id")).
			GroupBy("u.id").Having(total.Gte(10))
		insert(t, 1, []string{"origin", "units", "archive_id"}, src)
		f.count(t, archive.Where(orm.Eq("origin", "summary"), orm.Eq("archive_id", 1), orm.Eq("units", 12)), 1)
	})
	t.Run("set_results", func(t *testing.T) {
		// MySQL temporary tables can be referenced only once per statement.
		// The two sources project IDs [1,1,1,2] and [1,1,3].
		rank := orm.Case().When(orm.Lt("id", 3)).Then(1).Else(orm.Col("id")).End()
		for _, tc := range []struct {
			op      string
			combine func(*orm.Query, *orm.Query) *orm.Query
			counts  [3]int
		}{
			{"union", (*orm.Query).Union, [3]int{1, 1, 1}},
			{"union_all", (*orm.Query).UnionAll, [3]int{5, 1, 1}},
			{"intersect", (*orm.Query).Intersect, [3]int{1, 0, 0}},
			{"intersect_all", (*orm.Query).IntersectAll, [3]int{2, 0, 0}},
			{"except", (*orm.Query).Except, [3]int{0, 1, 0}},
			{"except_all", (*orm.Query).ExceptAll, [3]int{1, 1, 0}},
		} {
			t.Run(tc.op, func(t *testing.T) {
				left := orders.SelectExpr(orm.Col("uid"), orm.Val(tc.op))
				right := users.SelectExpr(rank, orm.Val(tc.op))
				src := tc.combine(left, right)
				insert(t, int64(tc.counts[0]+tc.counts[1]+tc.counts[2]), []string{"archive_id", "origin"}, src)
				for i, n := range tc.counts {
					f.count(t, archive.Where(orm.Eq("origin", tc.op), orm.Eq("archive_id", i+1)), n)
				}
			})
		}
	})
	t.Run("paginated_union", func(t *testing.T) {
		left := users.SelectExpr(orm.Col("id"), orm.Val("page")).OrderBy("id", orm.Desc).Limit(2)
		right := orders.SelectExpr(orm.Col("uid"), orm.Val("page")).Where(orm.Eq("state", special))
		src := left.UnionAll(right).OrderBy("id", orm.Asc).Limit(2).Offset(1)
		insert(t, 2, []string{"archive_id", "origin"}, src)
		page := archive.Where(orm.Eq("origin", "page"))
		f.count(t, page.Where(orm.Eq("archive_id", 1)), 1)
		f.count(t, page.Where(orm.Eq("archive_id", 2)), 1)
	})
	t.Run("wildcard", func(t *testing.T) {
		src := users.As("u").Select("u.*").Where(orm.Eq("u.id", 2))
		insert(t, 1, []string{"archive_id", "memo", "units"}, src)
		f.count(t, archive.Where(orm.Eq("archive_id", 2), orm.Eq("memo", "other"), orm.Eq("units", 0), orm.IsNull("origin")), 1)
		// Unknown width: the server rejects a mismatch without writing a row.
		query, args, err := archive.BuildInsertSelect([]string{"archive_id", "memo"}, src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.tx.ExecContext(f.ctx, "SAVEPOINT wildcard_start"); err != nil {
			t.Fatal(err)
		}
		_, err = f.tx.ExecContext(f.ctx, query, args...)
		if _, rollbackErr := f.tx.ExecContext(f.ctx, "ROLLBACK TO SAVEPOINT wildcard_start"); rollbackErr != nil {
			t.Fatal(rollbackErr)
		}
		if d.Name() == "mysql" {
			var my *mysql.MySQLError
			if !errors.As(err, &my) || my.Number != 1136 {
				t.Fatalf("expected MySQL 1136, got %v", err)
			}
		} else {
			var pg interface{ SQLState() string }
			if !errors.As(err, &pg) || pg.SQLState() != "42601" {
				t.Fatalf("expected PostgreSQL 42601, got %v", err)
			}
		}
	})
	f.count(t, users, 3)
	f.count(t, orders, 4)
}
