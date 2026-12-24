package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func FuzzWriteBindings(f *testing.F) {
	for _, s := range []string{"", "plain", "中文\x00", "'; -- /* ? $1 */", "\"`\\\n"} {
		f.Add(s, "key:"+s)
	}
	f.Fuzz(func(t *testing.T, value, key string) {
		for _, tc := range []struct {
			d                   orm.Dialect
			insert, update, del string
		}{
			{mysql.Dialect{},
				"INSERT INTO `items` (`id`, `note`) VALUES (?, ?), (?, ?)",
				"UPDATE `items` SET `note` = ?, `score` = ? WHERE (`id` = ? AND `note` = ?)",
				"DELETE FROM `items` WHERE (`id` = ? AND `note` = ?)"},
			{postgres.Dialect{},
				`INSERT INTO "items" ("id", "note") VALUES ($1, $2), ($3, $4)`,
				`UPDATE "items" SET "note" = $1, "score" = $2 WHERE ("id" = $3 AND "note" = $4)`,
				`DELETE FROM "items" WHERE ("id" = $1 AND "note" = $2)`},
		} {
			q := orm.New(tc.d).Table("items")
			sql, args, err := q.BuildInsert(map[string]any{"note": value, "id": 1}, map[string]any{"id": 2, "note": key})
			assertBuild(t, sql, args, err, tc.insert, []any{1, value, 2, key})
			target := q.Where(orm.Eq("id", 2), orm.Eq("note", key))
			sql, args, err = target.BuildUpdate(map[string]any{"score": nil, "note": value})
			assertBuild(t, sql, args, err, tc.update, []any{value, nil, 2, key})
			sql, args, err = target.BuildDelete()
			assertBuild(t, sql, args, err, tc.del, []any{2, key})
		}
	})
}

func assertWriteRejected(t *testing.T, q *orm.Query, want error) {
	t.Helper()
	sql, args, err := q.BuildUpdate(map[string]any{"note": "new"})
	assertNoSQL(t, sql, args, err, want)
	sql, args, err = q.BuildDelete()
	assertNoSQL(t, sql, args, err, want)
}

func TestWriteScope(t *testing.T) {
	for _, tc := range []struct {
		d           orm.Dialect
		update, del string
	}{
		{mysql.Dialect{}, "UPDATE `items` SET `note` = ?", "DELETE FROM `items`"},
		{postgres.Dialect{}, `UPDATE "items" SET "note" = $1`, `DELETE FROM "items"`},
	} {
		t.Run(tc.d.Name(), func(t *testing.T) {
			base := orm.New(tc.d).Table("items")
			row := map[string]any{"note": "new"}
			empty := orm.In("id", []int{})
			tuple := orm.Tuple("id", "note").In(nil)
			for _, target := range []struct {
				q     *orm.Query
				where string
			}{
				{base.Where(empty), " WHERE 1 = 0"},
				{base.Where(tuple), " WHERE 1 = 0"},
				{base.Where(orm.Or(empty, tuple)), " WHERE (1 = 0 OR 1 = 0)"},
				{base.AllowGlobalWrite(), ""},
			} {
				sql, args, err := target.q.BuildUpdate(row)
				assertBuild(t, sql, args, err, tc.update+target.where, []any{"new"})
				sql, args, err = target.q.BuildDelete()
				assertBuild(t, sql, args, err, tc.del+target.where, nil)
			}
			assertWriteRejected(t, base, orm.ErrMissingWhere)
			for _, cond := range []orm.Condition{
				orm.Condition{}, orm.NotIn("id", nil), orm.Not(empty), orm.Not(orm.Or(empty, tuple)),
				orm.Not(orm.Eq("id", 1), empty), orm.Or(orm.Eq("id", 1), orm.And()),
			} {
				assertWriteRejected(t, base.Where(cond), orm.ErrInvalidCondition)
				assertWriteRejected(t, base.AllowGlobalWrite().Where(cond), orm.ErrInvalidCondition)
			}
			target := base.Where(orm.Eq("id", 1))
			assertWriteRejected(t, target.Where(orm.Eq("id;--", 2)), orm.ErrInvalidIdentifier)
			assertWriteRejected(t, target.Where(orm.In("id", []any{2, orm.Col("id")})), orm.ErrInvalidValues)
			for _, name := range []string{"note;--", "items.note", "note/*x*/", "note\x00", "note = ?", "\"note\"", "*"} {
				bad := map[string]any{name: "x"}
				sql, args, err := base.BuildInsert(bad)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
				sql, args, err = target.BuildUpdate(bad)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
			}
			for _, v := range []any{orm.Col("id"), orm.Eq("id", 1), base, orm.Case(), orm.Tuple("id", "note")} {
				bad := map[string]any{"note": v}
				sql, args, err := base.BuildInsert(row, bad)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
				sql, args, err = target.BuildUpdate(bad)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			}
		})
	}
}

// Even when IN is reduced to a constant false predicate, its left side
// must not hide an invalid nested query, including under OR on a write.
func TestEmptyInChecksOperand(t *testing.T) {
	for _, tc := range []struct{ d, other orm.Dialect }{{mysql.Dialect{}, postgres.Dialect{}}, {postgres.Dialect{}, mysql.Dialect{}}} {
		t.Run(tc.d.Name(), func(t *testing.T) {
			b := orm.New(tc.d)
			target := b.Table("items")
			sub := orm.New(tc.other).Table("orders").Select("uid")
			q := target.Where(orm.Or(orm.Eq("id", 1), orm.Scalar(sub).In(nil)))
			sql, args, err := q.BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrInvalidDialect)
			assertWriteRejected(t, q, orm.ErrInvalidDialect)
			bad := b.Table("orders").Select("uid").Where(orm.In("id", []any{1, orm.Col("id")}))
			assertWriteRejected(t, target.Where(orm.Scalar(bad).In(nil)), orm.ErrInvalidValues)
			valid := target.Where(orm.Val("discard").In(nil), orm.Eq("id", 7))
			want := "SELECT * FROM `items` WHERE (1 = 0 AND `id` = ?)"
			if tc.d.Name() == "postgres" {
				want = `SELECT * FROM "items" WHERE (1 = 0 AND "id" = $1)`
			}
			assertSQL(t, valid, want, []any{7})
		})
	}
}

func TestWriteColumnCase(t *testing.T) {
	row := map[string]any{"note": "lower", "NOTE": "upper"}
	my := orm.New(mysql.Dialect{}).Table("items")
	sql, args, err := my.BuildInsert(row)
	assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
	sql, args, err = my.Where(orm.Eq("id", 1)).BuildUpdate(row)
	assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
	pg := orm.New(postgres.Dialect{}).Table("items")
	sql, args, err = pg.BuildInsert(row)
	assertBuild(t, sql, args, err, `INSERT INTO "items" ("NOTE", "note") VALUES ($1, $2)`, []any{"upper", "lower"})
	sql, args, err = pg.Where(orm.Eq("id", 1)).BuildUpdate(row)
	assertBuild(t, sql, args, err, `UPDATE "items" SET "NOTE" = $1, "note" = $2 WHERE "id" = $3`, []any{"upper", "lower", 1})
}
