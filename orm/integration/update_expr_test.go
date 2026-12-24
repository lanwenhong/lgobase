package integration_test

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkUpdateExpr(t *testing.T, d orm.Dialect, b *orm.Query) {
	if _, err := f.tx.ExecContext(f.ctx, "CREATE TEMPORARY TABLE orm_account (user_id INTEGER PRIMARY KEY, balance INTEGER, previous INTEGER, revision INTEGER, active BOOLEAN, note VARCHAR(128))"); err != nil {
		t.Fatal(err)
	}
	account := b.Table("orm_account")
	row := func(id int) map[string]any {
		return map[string]any{"user_id": id, "balance": 100, "previous": 0, "revision": 1, "active": true, "note": "original"}
	}
	f.affected(t, 3, func() (string, []any, error) { return account.BuildInsert(row(1), row(2), row(3)) })
	target := func(id int) *orm.Query { return account.Where(orm.Eq("user_id", id)) }
	update := func(t *testing.T, q *orm.Query, values map[string]any, n int64) {
		t.Helper()
		f.affected(t, n, func() (string, []any, error) { return q.BuildUpdateExpr(values) })
		// Check the non-target row before rolling the savepoint back.
		f.count(t, target(2).Where(orm.Eq("balance", 100), orm.Eq("previous", 0), orm.Eq("revision", 1), orm.Eq("note", "original"), orm.Eq("active", true)), 1)
	}

	// Give each subtest the same starting row, and recover the transaction
	// after the expected PostgreSQL cardinality error.
	run := func(name string, test func(*testing.T)) {
		t.Run(name, func(t *testing.T) {
			if _, err := f.tx.ExecContext(f.ctx, "SAVEPOINT expr_start"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := f.tx.ExecContext(f.ctx, "ROLLBACK TO SAVEPOINT expr_start"); err != nil {
					t.Error(err)
				}
				if _, err := f.tx.ExecContext(f.ctx, "RELEASE SAVEPOINT expr_start"); err != nil {
					t.Error(err)
				}
			})
			test(t)
		})
	}
	run("guarded_debit", func(t *testing.T) {
		debit := func(amount int, n int64) {
			q := target(1).Where(orm.Gte("balance", amount))
			update(t, q, map[string]any{
				"balance":  orm.Col("balance").Sub(amount),
				"previous": orm.Col("balance"),
				"revision": orm.Col("revision").Add(1),
				"note":     special,
			}, n)
		}
		debit(30, 1)
		debit(80, 0)
		update(t, account.Where(orm.In("user_id", nil)), map[string]any{"balance": orm.Col("balance").Add(9)}, 0)
		var balance, previous, revision int
		var note string
		f.one(t, target(1).Select("balance", "previous", "revision", "note"), &balance, &previous, &revision, &note)
		if balance != 70 || previous != 100 || revision != 2 || note != special {
			t.Fatalf("unexpected debit: %d %d %d %q", balance, previous, revision, note)
		}
	})

	run("correlated_scalar", func(t *testing.T) {
		total := b.Table("orm_p0_orders").As("o").SelectExpr(orm.Sum("o.amount")).
			Where(orm.Eq("o.uid", orm.Col("orm_account.user_id")), orm.Eq("o.state", special))
		update(t, target(1).Where(orm.Eq("note", "original")), map[string]any{"previous": total}, 1)
		f.count(t, target(1).Where(orm.Eq("previous", 12), orm.Eq("balance", 100)), 1)
		missing := b.Table("orm_p0_orders").Select("amount").Where(orm.Eq("id", -1))
		update(t, target(3), map[string]any{"previous": orm.Scalar(missing), "active": false, "revision": 0, "note": ""}, 1)
		var n sql.NullInt64
		var active bool
		var revision int
		var note string
		f.one(t, target(3).Select("previous", "active", "revision", "note"), &n, &active, &revision, &note)
		if n.Valid || active || revision != 0 || note != "" {
			t.Fatalf("missing row/zero values: %v %v %d %q", n, active, revision, note)
		}
	})

	run("multirow_scalar", func(t *testing.T) {
		multi := b.Table("orm_p0_orders").Select("amount").Where(orm.Eq("uid", 1))
		query, args, err := target(1).BuildUpdateExpr(map[string]any{"previous": multi})
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.tx.ExecContext(f.ctx, query, args...)
		if d.Name() == "mysql" {
			var my *mysql.MySQLError
			if !errors.As(err, &my) || my.Number != 1242 {
				t.Fatalf("expected 1242, got %v", err)
			}
		} else {
			var pg interface{ SQLState() string }
			if !errors.As(err, &pg) || pg.SQLState() != "21000" {
				t.Fatalf("expected 21000, got %v", err)
			}
		}
	})
	run("dependent_case", func(t *testing.T) {
		// Resolve the predicate against the original row, before setting balance.
		update(t, target(1), map[string]any{
			"balance":  orm.Col("balance").Add(5).Mul(2),
			"note":     orm.Case().When(orm.Eq("balance", 100)).Then("before").Else("after").End(),
			"previous": nil,
		}, 1)
		f.count(t, target(1).Where(orm.Eq("balance", 210), orm.IsNull("previous"), orm.Eq("note", "before")), 1)
	})
	run("swap", func(t *testing.T) {
		swap := map[string]any{"balance": orm.Col("previous"), "previous": orm.Col("balance")}
		if d.Name() == "mysql" {
			query, args, err := target(3).BuildUpdateExpr(swap)
			if !errors.Is(err, orm.ErrUnsupportedClause) || query != "" || args != nil {
				t.Fatalf("unsafe swap: %q %v %v", query, args, err)
			}
			return
		}
		update(t, target(3), swap, 1)
		f.count(t, target(3).Where(orm.Eq("balance", 0), orm.Eq("previous", 100)), 1)
	})
}
