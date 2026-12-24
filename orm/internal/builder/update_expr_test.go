package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildUpdateExpr(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			base := b.Table("account")
			target := base.Where(orm.Eq("user_id", 42), orm.Gte("balance", 30))
			values := map[string]any{"balance": orm.Col("balance").Sub(30)}
			sql, args, err := target.BuildUpdateExpr(values)
			want := "UPDATE `account` SET `balance` = (`balance` - ?) WHERE (`user_id` = ? AND `balance` >= ?)"
			if d.Name() == "postgres" {
				want = `UPDATE "account" SET "balance" = ("balance" - $1) WHERE ("user_id" = $2 AND "balance" >= $3)`
			}
			assertBuild(t, sql, args, err, want, []any{30, 42, 30})
			// The value-only APIs remain strict.
			sql, args, err = target.BuildUpdate(values)
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			sql, args, err = base.BuildInsert(values)
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)

			sub := b.Table("orders").As("o").SelectExpr(orm.Sum("o.amount").Coalesce(0)).
				Where(orm.Eq("o.uid", orm.Col("account.user_id")), orm.Eq("o.state", "paid"))
			ids := b.Table("users").Select("id").Where(orm.Eq("region", "east"))
			q := base.Where(orm.In("user_id", ids), orm.Eq("active", true))
			values = map[string]any{"total": sub, "revision": orm.Col("revision").Add(1), "a": false, "b": 0, "c": "", "d": nil, "note": "other_column"}
			want = "UPDATE `account` SET `a` = ?, `b` = ?, `c` = ?, `d` = ?, `note` = ?, `revision` = (`revision` + ?), " +
				"`total` = (SELECT COALESCE(SUM(`o`.`amount`), ?) FROM `orders` AS `o` WHERE (`o`.`uid` = `account`.`user_id` AND `o`.`state` = ?)) " +
				"WHERE (`user_id` IN (SELECT `id` FROM `users` WHERE `region` = ?) AND `active` = ?)"
			if d.Name() == "postgres" {
				want = `UPDATE "account" SET "a" = $1, "b" = $2, "c" = $3, "d" = $4, "note" = $5, "revision" = ("revision" + $6), ` +
					`"total" = (SELECT COALESCE(SUM("o"."amount"), $7) FROM "orders" AS "o" WHERE ("o"."uid" = "account"."user_id" AND "o"."state" = $8)) ` +
					`WHERE ("user_id" IN (SELECT "id" FROM "users" WHERE "region" = $9) AND "active" = $10)`
			}
			for range 3 {
				sql, args, err = q.BuildUpdateExpr(values)
				assertBuild(t, sql, args, err, want, []any{false, 0, "", nil, "other_column", 1, 0, "paid", "east", true})
				values["total"] = orm.Scalar(sub)
			}
			values = map[string]any{"flag": orm.Val(false)}
			sql, args, err = base.AllowGlobalWrite().BuildUpdateExpr(values)
			want = "UPDATE `account` SET `flag` = ?"
			if d.Name() == "postgres" {
				want = `UPDATE "account" SET "flag" = $1`
			}
			assertBuild(t, sql, args, err, want, []any{false})
			sql, args, err = base.BuildUpdateExpr(values)
			assertNoSQL(t, sql, args, err, orm.ErrMissingWhere)
			sql, args, err = base.Where(orm.In("id", nil)).BuildUpdateExpr(values)
			assertBuild(t, sql, args, err, want+" WHERE 1 = 0", []any{false})
		})
	}
}

func TestUpdateReadsOriginalRow(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("app.items").Where(orm.Eq("id", 7))
			changes := map[string]any{"a": 0, "b": orm.Col("items.a").Add(10), "c": orm.Col("b").Mul(2)}
			want := "UPDATE `app`.`items` SET `c` = (`b` * ?), `b` = (`items`.`a` + ?), `a` = ? WHERE `id` = ?"
			params := []any{2, 10, 0, 7}
			if d.Name() == "postgres" {
				want = `UPDATE "app"."items" SET "a" = $1, "b" = ("items"."a" + $2), "c" = ("b" * $3) WHERE "id" = $4`
				params = []any{0, 10, 2, 7}
			}
			for range 4 {
				sql, args, err := q.BuildUpdateExpr(changes)
				assertBuild(t, sql, args, err, want, params)
			}
			sql, args, err := q.BuildUpdateExpr(map[string]any{"a": orm.Col("b"), "b": orm.Col("a")})
			if d.Name() == "mysql" {
				assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			} else {
				assertBuild(t, sql, args, err, `UPDATE "app"."items" SET "a" = "b", "b" = "a" WHERE "id" = $1`, []any{7})
			}
		})
	}
	q := orm.New(mysql.Dialect{}).Table("items").Where(orm.Eq("id", 1))
	test := orm.Tuple("items.A", "id").In([][]int{{0, 1}})
	sql, args, err := q.BuildUpdateExpr(map[string]any{"a": 9, "z": orm.Case().When(test).Then(1).Else(0).End()})
	assertBuild(t, sql, args, err, "UPDATE `items` SET `z` = CASE WHEN (`items`.`A`, `id`) IN ((?, ?)) THEN ? ELSE ? END, `a` = ? WHERE `id` = ?", []any{0, 1, 1, 0, 9, 1})
	sql, args, err = q.BuildUpdateExpr(map[string]any{"a": 1, "A": 2})
	assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
}

func TestUpdateSubqueryDependencies(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	base := db.Table("items").Where(orm.Eq("id", 5))
	// The qualified name r.b belongs to the inner query. items.a reads the old outer value.
	sub := db.Table("rates").As("r").Select("r.b").Where(orm.Eq("r.id", orm.Col("items.a"))).Limit(1)
	sql, args, err := base.BuildUpdateExpr(map[string]any{"a": 1, "b": sub})
	assertBuild(t, sql, args, err, "UPDATE `items` SET `b` = (SELECT `r`.`b` FROM `rates` AS `r` WHERE `r`.`id` = `items`.`a` LIMIT ?), `a` = ? WHERE `id` = ?", []any{1, 1, 5})
	local := db.Table("rates").As("r").Select("r.b").Where(orm.Eq("r.id", 7))
	sql, args, err = base.BuildUpdateExpr(map[string]any{"a": local, "b": orm.Col("a")})
	assertBuild(t, sql, args, err, "UPDATE `items` SET `b` = `a`, `a` = (SELECT `r`.`b` FROM `rates` AS `r` WHERE `r`.`id` = ?) WHERE `id` = ?", []any{7, 5})
}

func TestUpdateExprValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d).Table("items")
			q := b.Where(orm.Eq("id", 7))
			expr := orm.Col("amount").Add(1)
			foreign := orm.New(colonDialect{}).Table("rates").Select("rate")
			var missing *orm.Query
			for _, tc := range []struct {
				name  string
				value any
				want  error
			}{
				{"column", orm.Col("price; --"), orm.ErrInvalidIdentifier},
				{"zero expression", orm.Expr{}, orm.ErrInvalidIdentifier},
				{"star", orm.Col("items.*"), orm.ErrInvalidIdentifier},
				{"alias", expr.As("x"), orm.ErrInvalidIdentifier},
				{"aggregate", orm.Sum("a").Add(1), orm.ErrUnsupportedClause},
				{"hidden aggregate", orm.Case().When(orm.Count("*").Gt(1)).Then(3).End(), orm.ErrUnsupportedClause},
				{"condition", orm.Eq("id", 1), orm.ErrInvalidValues},
				{"tuple", orm.Tuple("a", "b"), orm.ErrInvalidValues},
				{"pointer", &expr, orm.ErrInvalidValues},
				{"incomplete", orm.Case(), orm.ErrInvalidValues},
				{"invalid cast", orm.Cast(1, "text);--"), orm.ErrInvalidExpression},
				{"typed nil", missing, orm.ErrInvalidSubquery},
				{"wildcard subquery", b, orm.ErrInvalidSubquery},
				{"wide subquery", q.Select("a", "b"), orm.ErrInvalidSubquery},
				{"invalid subquery", b.Select("id;--"), orm.ErrInvalidIdentifier},
				{"foreign", foreign, orm.ErrInvalidDialect},
				{"nested foreign", orm.Coalesce(orm.Scalar(foreign), 0), orm.ErrInvalidDialect},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := q.BuildUpdateExpr(map[string]any{"a": 1, "z": tc.value})
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
			for _, name := range []string{"", "x.y", "x = ?", "x;--", "`x`", "*"} {
				sql, args, err := q.BuildUpdateExpr(map[string]any{name: expr})
				assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
			}
			sql, args, err := q.BuildUpdateExpr(nil)
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			for _, invalid := range []*orm.Query{q.As("i"), q.Distinct(), q.Select("x"), q.Limit(1), q.GroupBy("id"), q.CrossJoin("u", ""), q.Union(q)} {
				sql, args, err := invalid.AllowGlobalWrite().BuildUpdateExpr(map[string]any{"x": expr})
				assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			}
			for _, cond := range []orm.Condition{orm.NotIn("id", nil), orm.Not(orm.In("id", nil)), orm.Or(orm.Condition{}, orm.Eq("id", 1))} {
				sql, args, err := q.AllowGlobalWrite().Where(cond).BuildUpdateExpr(map[string]any{"x": expr})
				assertNoSQL(t, sql, args, err, orm.ErrInvalidCondition)
			}
			sql, args, err = q.Where(orm.Exists(foreign)).BuildUpdateExpr(map[string]any{"x": expr})
			assertNoSQL(t, sql, args, err, orm.ErrInvalidDialect)
		})
	}
}

func FuzzUpdateExprBindings(f *testing.F) {
	for _, s := range []string{"", "ok", "amount + 1", "'\"`; -- /* */ ? $1", "中文\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			b := orm.New(d)
			sub := b.Table("labels").Select("name").Where(orm.Eq("code", s)).Limit(1)
			sql, args, err := b.Table("items").Where(orm.Eq("note", s)).BuildUpdateExpr(map[string]any{
				"label": orm.Coalesce(sub, s), "note": s, "rev": orm.Col("rev").Add(1),
			})
			want := "UPDATE `items` SET `label` = COALESCE((SELECT `name` FROM `labels` WHERE `code` = ? LIMIT ?), ?), `note` = ?, `rev` = (`rev` + ?) WHERE `note` = ?"
			if d.Name() == "postgres" {
				want = `UPDATE "items" SET "label" = COALESCE((SELECT "name" FROM "labels" WHERE "code" = $1 LIMIT $2), $3), "note" = $4, "rev" = ("rev" + $5) WHERE "note" = $6`
			}
			assertBuild(t, sql, args, err, want, []any{s, 1, s, s, 1, s})
		}
	})
}
