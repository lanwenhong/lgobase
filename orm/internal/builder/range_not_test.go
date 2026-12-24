package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestRangeAndNotInQueryClauses(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			total := orm.Sum("o.amount")
			q := orm.New(d).Table("users").As("u").
				SelectExpr(orm.Col("u.id"), total.As("total")).
				Join("orders", "o").
				On(
					orm.Eq("o.user_id", orm.Col("u.id")),
					orm.Between("o.amount", orm.Col("u.minimum"), 100),
					orm.Not(orm.Eq("o.status", "void")),
				).
				Where(orm.NotLike("u.name", "test%"),
					orm.Not(orm.Or(
						orm.NotBetween("u.age", 18, 65),
						orm.And(orm.Eq("u.role", "guest"), orm.IsNull("u.email")),
					))).
				GroupBy("u.id").
				Having(orm.Not(total.NotBetween(10, 300)), orm.Max("o.memo").NotLike("tmp_")).
				Limit(20)
			want := "SELECT `u`.`id`, SUM(`o`.`amount`) AS `total` FROM `users` AS `u` " +
				"INNER JOIN `orders` AS `o` ON (`o`.`user_id` = `u`.`id` AND `o`.`amount` BETWEEN `u`.`minimum` AND ? AND NOT (`o`.`status` = ?)) " +
				"WHERE (`u`.`name` NOT LIKE ? AND NOT (`u`.`age` NOT BETWEEN ? AND ? OR (`u`.`role` = ? AND `u`.`email` IS NULL))) " +
				"GROUP BY `u`.`id` HAVING (NOT (SUM(`o`.`amount`) NOT BETWEEN ? AND ?) AND MAX(`o`.`memo`) NOT LIKE ?) LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT "u"."id", SUM("o"."amount") AS "total" FROM "users" AS "u" ` +
					`INNER JOIN "orders" AS "o" ON ("o"."user_id" = "u"."id" AND "o"."amount" BETWEEN "u"."minimum" AND $1 AND NOT ("o"."status" = $2)) ` +
					`WHERE ("u"."name" NOT LIKE $3 AND NOT ("u"."age" NOT BETWEEN $4 AND $5 OR ("u"."role" = $6 AND "u"."email" IS NULL))) ` +
					`GROUP BY "u"."id" HAVING (NOT (SUM("o"."amount") NOT BETWEEN $7 AND $8) AND MAX("o"."memo") NOT LIKE $9) LIMIT $10`
			}
			args := []any{100, "void", "test%", 18, 65, "guest", 10, 300, "tmp_", 20}
			assertSQL(t, q, want, args)
			assertSQL(t, q, want, args)
		})
	}
}

func TestRangeBoundsAndNotGrouping(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	q := db.Table("orders")
	assertSQL(t, q.Where(orm.Between("id", 0, 0), orm.NotBetween("amount", 20, -1)),
		`SELECT * FROM "orders" WHERE ("id" BETWEEN $1 AND $2 AND "amount" NOT BETWEEN $3 AND $4)`, []any{0, 0, 20, -1})
	var lower *int
	assertSQL(t, q.Where(orm.Between("amount", lower, 10)),
		`SELECT * FROM "orders" WHERE "amount" BETWEEN $1 AND $2`, []any{lower, 10})
	upper := db.Table("limits").SelectExpr(orm.Max("cap")).Where(orm.Eq("region", "east"))
	bounded := q.Where(orm.Col("amount").Between(orm.Col("minimum"), upper))
	*upper = *db.Table("changed")
	assertSQL(t, bounded, `SELECT * FROM "orders" WHERE "amount" BETWEEN "minimum" AND (SELECT MAX("cap") FROM "limits" WHERE "region" = $1)`, []any{"east"})
	assertSQL(t, q.SelectExpr(orm.Count("*")).Having(orm.Avg("amount").Between(orm.Min("amount"), orm.Max("amount"))),
		`SELECT COUNT(*) FROM "orders" HAVING AVG("amount") BETWEEN MIN("amount") AND MAX("amount")`, nil)
	c := orm.Not(orm.Eq("status", 1), orm.Or(orm.Eq("amount", 0), orm.IsNull("amount")))
	assertSQL(t, q.Where(c), `SELECT * FROM "orders" WHERE NOT ("status" = $1 AND ("amount" = $2 OR "amount" IS NULL))`, []any{1, 0})
	assertSQL(t, q.Where(orm.Not(c)), `SELECT * FROM "orders" WHERE NOT (NOT ("status" = $1 AND ("amount" = $2 OR "amount" IS NULL)))`, []any{1, 0})
	assertSQL(t, q.Where(orm.Not(orm.Or(orm.In("id", nil), orm.Eq("id", 7)))),
		`SELECT * FROM "orders" WHERE NOT (1 = 0 OR "id" = $1)`, []any{7})
	sql, args, err := q.Where(orm.Not(orm.Between("id", 1, 2)), orm.NotLike("memo", "a%")).BuildUpdate(map[string]any{"active": false})
	assertBuild(t, sql, args, err, `UPDATE "orders" SET "active" = $1 WHERE (NOT ("id" BETWEEN $2 AND $3) AND "memo" NOT LIKE $4)`, []any{false, 1, 2, "a%"})
}

func TestRangeAndNotValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			q := db.Table("orders")
			empty := orm.In("id", []int{})
			for _, tc := range []struct {
				name string
				c    orm.Condition
				want error
			}{
				{"nil lower", orm.Between("id", nil, 5), orm.ErrInvalidCondition},
				{"nil upper", orm.NotBetween("id", 5, nil), orm.ErrInvalidCondition},
				{"empty not", orm.Not(), orm.ErrInvalidCondition},
				{"zero predicate", orm.Not(orm.Condition{}), orm.ErrInvalidCondition},
				{"negated empty IN", orm.Not(empty), orm.ErrInvalidCondition},
				{"negated false AND", orm.Not(orm.Eq("id", 1), empty), orm.ErrInvalidCondition},
				{"negated false OR", orm.Not(orm.Or(empty, orm.And(empty, orm.IsNull("x")))), orm.ErrInvalidCondition},
				{"invalid column", orm.Between("id;--", 0, 1), orm.ErrInvalidIdentifier},
				{"invalid pattern column", orm.NotLike("name DESC", "x"), orm.ErrInvalidIdentifier},
				{"invalid lower column", orm.Between("id", orm.Col("bad col"), 1), orm.ErrInvalidIdentifier},
				{"wildcard upper", orm.NotBetween("id", 0, orm.Col("*")), orm.ErrInvalidIdentifier},
				{"invalid alias", orm.Not(orm.Col("name").As("n").NotLike("ok")), orm.ErrInvalidIdentifier},
				{"nil subquery", orm.Between("id", (*orm.Query)(nil), 1), orm.ErrInvalidSubquery},
				{"invalid subquery", orm.Between("id", q.Select("x", "y"), 1), orm.ErrInvalidSubquery},
				{"other dialect", orm.NotBetween("id", 0, orm.New(colonDialect{}).Table("x").Select("id")), orm.ErrInvalidDialect},
				{"aggregate subject", orm.Not(orm.Sum("x").Between(1, 5)), orm.ErrUnsupportedClause},
				{"aggregate lower", orm.Between("id", orm.Min("x"), 5), orm.ErrUnsupportedClause},
				{"aggregate upper", orm.Not(orm.Or(orm.Eq("id", 5), orm.NotBetween("id", 1, orm.Max("x")))), orm.ErrUnsupportedClause},
				{"aggregate pattern", orm.Not(orm.Max("memo").NotLike("x%")), orm.ErrUnsupportedClause},
				{"predicate bound", orm.Between("id", 0, orm.Eq("x", 1)), orm.ErrInvalidValues},
			} {
				t.Run(tc.name, func(t *testing.T) {
					chain := q.Where(tc.c).Where(orm.Eq("active", 1))
					sql, args, err := chain.BuildSelect()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = q.Where(tc.c).BuildDelete()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = q.Where(tc.c).BuildUpdate(map[string]any{"x": 1})
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
			sql, args, err := q.Join("shops", "s").On(orm.Not(orm.Between("id", 0, orm.Count("*")))).BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
		})
	}
}

func FuzzRangeAndNotBindings(f *testing.F) {
	for _, v := range []string{"", "a_%", "abc' -- ? $1", "/* */ 中文\x00"} {
		f.Add(v)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			q := orm.New(d).Table("users").Where(
				orm.Not(orm.Or(orm.Between("name", v, "end"), orm.NotLike("memo", v))),
				orm.NotBetween("tag", "start", v))
			want := "SELECT * FROM `users` WHERE (NOT (`name` BETWEEN ? AND ? OR `memo` NOT LIKE ?) AND `tag` NOT BETWEEN ? AND ?)"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "users" WHERE (NOT ("name" BETWEEN $1 AND $2 OR "memo" NOT LIKE $3) AND "tag" NOT BETWEEN $4 AND $5)`
			}
			assertSQL(t, q, want, []any{v, "end", v, "start", v})
		}
	})
}
