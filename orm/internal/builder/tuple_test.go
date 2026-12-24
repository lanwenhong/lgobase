package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestTupleMembership(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			cols := []string{"o.merchant_id", "o.order_id"}
			key := orm.Tuple(cols...)
			cols[1] = "changed"
			rows := [][]any{{"A", 1}, {"B", 2}}
			c := key.In(rows)
			rows[0][1] = 9
			rows[1] = nil
			q := orm.New(d).Table("orders").As("o").Where(orm.Eq("o.active", true), c,
				key.NotIn([1][2]any{{"C", nil}})).Limit(10)
			want := "SELECT * FROM `orders` AS `o` WHERE (`o`.`active` = ? AND (`o`.`merchant_id`, `o`.`order_id`) IN ((?, ?), (?, ?)) AND (`o`.`merchant_id`, `o`.`order_id`) NOT IN ((?, ?))) LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "orders" AS "o" WHERE ("o"."active" = $1 AND ("o"."merchant_id", "o"."order_id") IN (($2, $3), ($4, $5)) AND ("o"."merchant_id", "o"."order_id") NOT IN (($6, $7))) LIMIT $8`
			}
			args := []any{true, "A", 1, "B", 2, "C", nil, 10}
			assertSQL(t, q, want, args)
			assertSQL(t, q, want, args)
		})
	}
}

func TestTupleClausesAndWrites(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	key := orm.Tuple("a", "b")
	q := db.Table("t")
	for _, v := range []any{nil, [][]any{}, [][2]int(nil)} {
		assertSQL(t, q.Where(key.In(v)), `SELECT * FROM "t" WHERE 1 = 0`, nil)
		sql, args, err := q.Where(key.In(v)).BuildDelete()
		assertBuild(t, sql, args, err, `DELETE FROM "t" WHERE 1 = 0`, nil)
	}
	c := key.In([]any{[]int{1, 2}, [2]int{3, 4}})
	sql, args, err := q.Where(c).BuildUpdate(map[string]any{"paid": true})
	assertBuild(t, sql, args, err, `UPDATE "t" SET "paid" = $1 WHERE ("a", "b") IN (($2, $3), ($4, $5))`, []any{true, 1, 2, 3, 4})
	triple := orm.Tuple("u.a", "u.b", "u.c")
	assertSQL(t, q.Select("u.a", "u.b", "u.c").Join("users", "u").
		On(triple.In([][3]int{{1, 2, 3}})).GroupBy("u.a", "u.b", "u.c").
		Having(orm.Not(triple.In([][3]int{{4, 5, 6}}))),
		`SELECT "u"."a", "u"."b", "u"."c" FROM "t" INNER JOIN "users" AS "u" ON ("u"."a", "u"."b", "u"."c") IN (($1, $2, $3)) GROUP BY "u"."a", "u"."b", "u"."c" HAVING NOT (("u"."a", "u"."b", "u"."c") IN (($4, $5, $6)))`,
		[]any{1, 2, 3, 4, 5, 6})
}

func TestTupleSubquery(t *testing.T) {
	key := orm.Tuple("a", "b")
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			q := db.Table("t").Where(orm.Eq("active", 1))
			sub := db.Table("u").Select("x", "y").Where(orm.Eq("flag", 2))
			set := sub.UnionAll(sub.Where(orm.Eq("id", 3)))
			result := q.Where(key.In(set)).Limit(4)
			*set = *db.Table("changed")
			want := "SELECT * FROM `t` WHERE (`active` = ? AND (`a`, `b`) IN (SELECT `x`, `y` FROM `u` WHERE `flag` = ? UNION ALL SELECT `x`, `y` FROM `u` WHERE (`flag` = ? AND `id` = ?))) LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "t" WHERE ("active" = $1 AND ("a", "b") IN (SELECT "x", "y" FROM "u" WHERE "flag" = $2 UNION ALL SELECT "x", "y" FROM "u" WHERE ("flag" = $3 AND "id" = $4))) LIMIT $5`
				assertSQL(t, q.Where(key.NotIn(sub.Limit(1))), `SELECT * FROM "t" WHERE ("active" = $1 AND ("a", "b") NOT IN (SELECT "x", "y" FROM "u" WHERE "flag" = $2 LIMIT $3))`, []any{1, 2, 1})
			} else {
				for _, bad := range []*orm.Query{sub.Limit(1), sub.Offset(0).Union(sub), sub.Union(sub).Limit(2)} {
					for _, c := range []orm.Condition{key.In(bad), key.NotIn(bad)} {
						sql, args, err := q.Where(c).BuildSelect()
						assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
					}
				}
			}
			assertSQL(t, result, want, []any{1, 2, 2, 3, 4})
		})
	}
}

func TestTupleValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("orders")
			k := orm.Tuple("merchant_id", "order_id")
			for _, tc := range []struct {
				name string
				c    orm.Condition
				want error
			}{
				{"zero tuple", orm.ColumnTuple{}.In(nil), orm.ErrInvalidCondition},
				{"one column", orm.Tuple("id").In([][]int{{1}}), orm.ErrInvalidCondition},
				{"invalid name on empty", orm.Tuple("a; --", "b").In(nil), orm.ErrInvalidIdentifier},
				{"wildcard", orm.Tuple("a", "t.*").NotIn([][2]int{{1, 2}}), orm.ErrInvalidIdentifier},
				{"raw", k.In("(1,2)"), orm.ErrInvalidCondition},
				{"flat list", k.In([]int{1, 2}), orm.ErrInvalidCondition},
				{"nil row", k.In([]any{nil}), orm.ErrInvalidCondition},
				{"empty row", k.In([][]any{nil}), orm.ErrInvalidCondition},
				{"short second row", k.In([][]any{{"A", 1}, {"B"}}), orm.ErrInvalidCondition},
				{"long row", k.NotIn([][3]int{{1, 2, 3}}), orm.ErrInvalidCondition},
				{"empty not in", k.NotIn(nil), orm.ErrInvalidCondition},
				{"negated empty", orm.Not(k.In([][]int{})), orm.ErrInvalidCondition},
				{"negated empty group", orm.Not(orm.Eq("id", 1), k.In(nil)), orm.ErrInvalidCondition},
				{"column value", k.In([][]any{{1, orm.Col("b")}}), orm.ErrInvalidValues},
				{"tuple value", k.In([][]any{{1, k}}), orm.ErrInvalidValues},
				{"predicate value", k.In([][]any{{orm.IsNull("a"), 2}}), orm.ErrInvalidValues},
				{"nested query cell", k.In([][]any{{1, q}}), orm.ErrInvalidValues},
				{"nil query", k.In((*orm.Query)(nil)), orm.ErrInvalidSubquery},
				{"wrong projection", k.In(q.Select("id")), orm.ErrInvalidSubquery},
				{"wildcard branch", k.In(q.Select("a", "b").Union(q)), orm.ErrInvalidSubquery},
				{"different dialect", k.In(orm.New(colonDialect{}).Table("u").Select("a", "b")), orm.ErrInvalidDialect},
			} {
				t.Run(tc.name, func(t *testing.T) {
					chain := q.Where(orm.Eq("active", 1), tc.c)
					sql, args, err := chain.BuildSelect()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = chain.BuildUpdate(map[string]any{"active": 0})
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = chain.BuildDelete()
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
		})
	}
}

func FuzzTupleBindings(f *testing.F) {
	for _, s := range []string{"A", "' -- ? $1", "/* */ 中文\x00", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		key := orm.Tuple("merchant_id", "order_id")
		rows := [][]any{{s, 1}, {"B", s}}
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			want := "SELECT * FROM `orders` WHERE (`merchant_id`, `order_id`) IN ((?, ?), (?, ?))"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "orders" WHERE ("merchant_id", "order_id") IN (($1, $2), ($3, $4))`
			}
			assertSQL(t, orm.New(d).Table("orders").Where(key.In(rows)), want, []any{s, 1, "B", s})
		}
	})
}
