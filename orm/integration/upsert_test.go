package integration_test

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkUpsert(t *testing.T, d orm.Dialect, b, users, orders *orm.Query) {
	my := d.Name() == "mysql"
	for _, ddl := range []string{
		"CREATE TEMPORARY TABLE orm_contact (id INTEGER PRIMARY KEY, email VARCHAR(128) NOT NULL UNIQUE, note VARCHAR(128), score INTEGER)",
		"CREATE TEMPORARY TABLE orm_daily (uid INTEGER, day_id INTEGER, total INTEGER, note VARCHAR(128), PRIMARY KEY(uid, day_id))",
	} {
		if _, err := f.tx.ExecContext(f.ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	contact := b.Table("orm_contact")
	target := func(q *orm.Query, keys ...string) orm.ConflictTarget {
		if my {
			return q.OnAnyConflict()
		}
		return q.OnConflict(keys...)
	}
	row := func(id int, email string, note any, score int) map[string]any {
		return map[string]any{"id": id, "email": email, "note": note, "score": score}
	}
	up := target(contact, "id").DoUpdate(map[string]any{"note": orm.Incoming("note"), "score": orm.Incoming("score")})
	skip := contact.OnAnyConflict().DoNothing()
	if my {
		skip = contact.OnAnyConflict().KeepExisting("id")
	}

	// Preserve a stable baseline and recover after a PostgreSQL statement error.
	run := func(name string, fn func(*testing.T)) {
		t.Run(name, func(t *testing.T) {
			if _, err := f.tx.ExecContext(f.ctx, "SAVEPOINT upsert_start"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				for _, stmt := range []string{"ROLLBACK TO SAVEPOINT upsert_start", "RELEASE SAVEPOINT upsert_start"} {
					if _, err := f.tx.ExecContext(f.ctx, stmt); err != nil {
						t.Error(err)
					}
				}
			})
			fn(t)
		})
	}
	expectError := func(t *testing.T, code uint16, state string, build func() (string, []any, error)) {
		t.Helper()
		query, args, err := build()
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.tx.ExecContext(f.ctx, query, args...)
		if my {
			var e *mysql.MySQLError
			if !errors.As(err, &e) || e.Number != code {
				t.Fatalf("want MySQL %d, got %v", code, err)
			}
		} else {
			var e interface{ SQLState() string }
			if !errors.As(err, &e) || e.SQLState() != state {
				t.Fatalf("want PG %s, got %v", state, err)
			}
		}
	}
	// MySQL's default driver settings count 2 for a changed update,
	// 0 for an unchanged one. PostgreSQL counts each updated row once.
	affected := func(mysql, postgres int64) int64 {
		if my {
			return mysql
		}
		return postgres
	}
	f.affected(t, 2, func() (string, []any, error) {
		return up.BuildInsert(row(1, "a", "initial", 9), row(2, "b", "old", 5))
	})
	run("batch", func(t *testing.T) {
		build := func() (string, []any, error) {
			return up.BuildInsert(row(1, "a", special, 0), row(2, "b", nil, 7), row(3, "c", "", 1))
		}
		f.affected(t, affected(5, 3), build)
		f.affected(t, affected(0, 3), build)
		f.count(t, contact, 3)
		f.count(t, contact.Where(orm.Eq("id", 1), orm.Eq("note", special), orm.Eq("score", 0)), 1)
		f.count(t, contact.Where(orm.Eq("id", 2), orm.IsNull("note"), orm.Eq("score", 7)), 1)
		f.count(t, contact.Where(orm.Eq("id", 3), orm.Eq("note", "")), 1)
	})
	run("secondary_unique_key", func(t *testing.T) {
		build := func() (string, []any, error) { return up.BuildInsert(row(3, "a", "other", 11)) }
		if !my {
			expectError(t, 0, "23505", build)
			return
		}
		f.affected(t, 2, build)
		f.count(t, contact.Where(orm.Eq("id", 1), orm.Eq("note", "other"), orm.Eq("score", 11)), 1)
		f.count(t, contact.Where(orm.Eq("id", 3)), 0)
	})
	run("update_violates_unique_key", func(t *testing.T) {
		change := target(contact, "id").DoUpdate(map[string]any{"email": "b"})
		expectError(t, 1062, "23505", func() (string, []any, error) { return change.BuildInsert(row(1, "a", nil, 0)) })
	})
	run("same_row_twice", func(t *testing.T) {
		build := func() (string, []any, error) { return up.BuildInsert(row(1, "a", "first", 1), row(1, "a", "last", 2)) }
		if !my {
			expectError(t, 0, "21000", build)
			return
		}
		f.affected(t, 4, build)
		f.count(t, contact.Where(orm.Eq("id", 1), orm.Eq("note", "last"), orm.Eq("score", 2)), 1)
	})
	run("keep_existing", func(t *testing.T) {
		f.affected(t, 1, func() (string, []any, error) {
			return skip.BuildInsert(row(1, "a", "changed", 3), row(3, "b", nil, 0), row(4, "d", special, 0))
		})
		f.count(t, contact.Where(orm.Eq("id", 1), orm.Eq("note", "initial")), 1)
		f.count(t, contact.Where(orm.Eq("id", 2), orm.Eq("note", "old")), 1)
		f.count(t, contact.Where(orm.Eq("id", 4), orm.Eq("note", special)), 1)
		invalid := row(5, "", nil, 1)
		invalid["email"] = nil
		expectError(t, 1048, "23502", func() (string, []any, error) { return skip.BuildInsert(invalid) })
	})
	run("skip_select", func(t *testing.T) {
		src := users.SelectExpr(orm.Col("id"), orm.Val("a"), orm.Col("note")).Where(orm.Eq("id", 1))
		build := func(q *orm.Query) func() (string, []any, error) {
			return func() (string, []any, error) { return skip.BuildInsertSelect([]string{"id", "email", "note"}, q) }
		}
		f.affected(t, 0, build(src))
		f.affected(t, 0, build(src.Where(orm.In("id", nil))))
		f.count(t, contact.Where(orm.Eq("id", 1), orm.Eq("note", "initial")), 1)
	})
	run("daily_report", func(t *testing.T) {
		daily := b.Table("orm_daily")
		cols := []string{"day_id", "total", "uid"}
		// PostgreSQL infers text for a UNION column made entirely of untyped binds.
		day := orm.Cast(14, orm.CastInt64)
		summary := orders.SelectExpr(day, orm.Sum("amount"), orm.Col("uid")).
			Where(orm.Eq("state", special)).GroupBy("uid")
		report := target(daily, "uid", "day_id").DoUpdate(map[string]any{"total": orm.Incoming("total"), "note": special})
		f.affected(t, 1, func() (string, []any, error) { return report.BuildInsertSelect(cols, summary.Where(orm.Eq("id", 10))) })
		f.count(t, daily.Where(orm.Eq("uid", 1), orm.Eq("day_id", 14), orm.Eq("total", 5), orm.IsNull("note")), 1)
		// A revised result and a new merchant arrive in the same statement.
		extra := users.SelectExpr(day, orm.Col("score"), orm.Col("id"), orm.Val(special)).Where(orm.Eq("id", 3))
		revised := summary.SelectExpr(day, orm.Sum("amount"), orm.Col("uid"), orm.Val(special)).UnionAll(extra)
		build := func() (string, []any, error) {
			return report.BuildInsertSelect([]string{"day_id", "total", "uid", "note"}, revised)
		}
		f.affected(t, affected(3, 2), build)
		f.affected(t, affected(0, 2), build)
		f.count(t, daily, 2)
		f.count(t, daily.Where(orm.Eq("uid", 1), orm.Eq("total", 12), orm.Eq("note", special)), 1)
		f.count(t, daily.Where(orm.Eq("uid", 3), orm.Eq("total", 9), orm.Eq("note", special)), 1)
	})
}
