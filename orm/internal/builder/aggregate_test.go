package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// The original string signatures still work when passed as typed callbacks.
var _ func(string) orm.Expr = orm.Sum

func TestAggregateExpressions(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("orders")
			net := orm.Col("amount").Sub(orm.Col("fee").Coalesce(0))
			paid := orm.Case().When(orm.Eq("state", "paid")).Then(net).End()
			total := orm.Sum(paid)
			summary := q.SelectExpr(orm.Col("shop"), total.As("net"), paid.Count(), orm.CountDistinct(orm.Col("buyer").NullIf(0)), net.Avg(), orm.Min(net), orm.Max(net)).
				Where(orm.Gt("id", 3)).GroupBy("shop").Having(total.Gte(50)).OrderBy("net", orm.Desc).Limit(5)
			want := "SELECT `shop`, SUM(CASE WHEN `state` = ? THEN (`amount` - COALESCE(`fee`, ?)) END) AS `net`, " +
				"COUNT(CASE WHEN `state` = ? THEN (`amount` - COALESCE(`fee`, ?)) END), COUNT(DISTINCT NULLIF(`buyer`, ?)), " +
				"AVG((`amount` - COALESCE(`fee`, ?))), MIN((`amount` - COALESCE(`fee`, ?))), MAX((`amount` - COALESCE(`fee`, ?))) " +
				"FROM `orders` WHERE `id` > ? GROUP BY `shop` HAVING SUM(CASE WHEN `state` = ? THEN (`amount` - COALESCE(`fee`, ?)) END) >= ? ORDER BY `net` DESC LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT "shop", SUM(CASE WHEN "state" = $1 THEN ("amount" - COALESCE("fee", $2)) END) AS "net", ` +
					`COUNT(CASE WHEN "state" = $3 THEN ("amount" - COALESCE("fee", $4)) END), COUNT(DISTINCT NULLIF("buyer", $5)), ` +
					`AVG(("amount" - COALESCE("fee", $6))), MIN(("amount" - COALESCE("fee", $7))), MAX(("amount" - COALESCE("fee", $8))) ` +
					`FROM "orders" WHERE "id" > $9 GROUP BY "shop" HAVING SUM(CASE WHEN "state" = $10 THEN ("amount" - COALESCE("fee", $11)) END) >= $12 ORDER BY "net" DESC LIMIT $13`
			}
			assertSQL(t, summary, want, []any{"paid", 0, "paid", 0, 0, 0, 0, 0, 3, "paid", 0, 50, 5})

			sub := q.SelectExpr(orm.Max("amount")).Where(orm.Eq("shop", 1))
			nested := q.SelectExpr(orm.Sum(orm.Scalar(sub).Add(1)), orm.Count(orm.Val(nil)), orm.Avg(orm.Val(2)))
			want = "SELECT SUM(((SELECT MAX(`amount`) FROM `orders` WHERE `shop` = ?) + ?)), COUNT(?), AVG(?) FROM `orders`"
			if d.Name() == "postgres" {
				want = `SELECT SUM(((SELECT MAX("amount") FROM "orders" WHERE "shop" = $1) + $2)), COUNT(CAST($3 AS TEXT)), AVG(CAST($4 AS NUMERIC)) FROM "orders"`
			}
			assertSQL(t, nested, want, []any{1, 1, nil, 2})
		})
	}
}

func TestAggregateParameterTypes(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		rank := orm.Case().When(orm.Eq("paid", 1)).Then(10).Else(2).End()
		code := orm.Case().When(orm.Eq("paid", 1)).Then("10").Else("2").End()
		q := orm.New(d).Table("items").SelectExpr(rank.Min(), code.Max(), orm.Avg(orm.Coalesce(nil, 3)), orm.Sum(orm.Cast(4, orm.CastInt64)))
		want := "SELECT MIN(CASE WHEN `paid` = ? THEN ? ELSE ? END), MAX(CAST(CASE WHEN `paid` = ? THEN ? ELSE ? END AS CHAR)), AVG(COALESCE(?, ?)), SUM(CAST(? AS SIGNED)) FROM `items`"
		if d.Name() == "postgres" {
			want = `SELECT MIN(CAST(CASE WHEN "paid" = $1 THEN $2 ELSE $3 END AS NUMERIC)), MAX(CAST(CASE WHEN "paid" = $4 THEN $5 ELSE $6 END AS TEXT)), AVG(CAST(COALESCE($7, $8) AS NUMERIC)), SUM(CAST($9 AS BIGINT)) FROM "items"`
		}
		assertSQL(t, q, want, []any{1, 10, 2, 1, "10", "2", nil, 3, 4})
	}
}

func TestExpressionGroupOrder(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			bucket := orm.Col("amount").Add(1)
			groups := []orm.Expr{bucket, orm.Col("fee").Coalesce(2)}
			base := orm.New(d).Table("orders").Where(orm.Eq("state", "ok")).GroupBy("shop").GroupByExpr(groups...)
			groups[0] = orm.Sum("amount")
			// Resolve ordinals against the final projection, independent of chain order.
			q := base.GroupBy("region").SelectExpr(orm.Col("shop"), bucket.As("b"), orm.Count("*")).
				Having(orm.Count("*").Gt(1)).OrderByExpr(bucket, orm.Desc)
			want := "SELECT `shop`, (`amount` + ?) AS `b`, COUNT(*) FROM `orders` WHERE `state` = ? GROUP BY `shop`, 2, COALESCE(`fee`, ?), `region` HAVING COUNT(*) > ? ORDER BY 2 DESC"
			if d.Name() == "postgres" {
				want = `SELECT "shop", ("amount" + $1) AS "b", COUNT(*) FROM "orders" WHERE "state" = $2 GROUP BY "shop", 2, COALESCE("fee", $3), "region" HAVING COUNT(*) > $4 ORDER BY 2 DESC`
			}
			assertSQL(t, q, want, []any{1, "ok", 2, 1})
			want = "SELECT COUNT(*) FROM `orders` WHERE `state` = ? GROUP BY `shop`, (`amount` + ?), COALESCE(`fee`, ?)"
			if d.Name() == "postgres" {
				want = `SELECT COUNT(*) FROM "orders" WHERE "state" = $1 GROUP BY "shop", ("amount" + $2), COALESCE("fee", $3)`
			}
			assertSQL(t, base.SelectExpr(orm.Count("*")), want, []any{"ok", 1, 2})
		})
	}
}

func TestAggregateValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			base := orm.New(d).Table("orders")
			q := base.SelectExpr(orm.Val(1))
			foreign := orm.Scalar(orm.New(colonDialect{}).Table("other").Select("id"))
			hidden := orm.Case().When(orm.Count("*").Gt(0)).Then(1).End()
			key := orm.Col("fee").Coalesce(0)
			for _, tc := range []struct {
				name string
				q    *orm.Query
				err  error
			}{
				{"raw column", q.SelectExpr(orm.Sum("amount - fee")), orm.ErrInvalidIdentifier},
				{"raw group", q.GroupBy("fee;--"), orm.ErrInvalidIdentifier},
				{"zero", q.SelectExpr(orm.Avg(orm.Expr{})), orm.ErrInvalidIdentifier},
				{"qualified star", q.SelectExpr(orm.Count(orm.Col("o.*"))), orm.ErrInvalidIdentifier},
				{"distinct star", q.SelectExpr(orm.CountDistinct(orm.Col("*"))), orm.ErrInvalidIdentifier},
				{"aliased", q.SelectExpr(orm.Max(key.As("k"))), orm.ErrInvalidIdentifier},
				{"nested aggregate", q.SelectExpr(orm.Sum(orm.Max("id").Add(1))), orm.ErrUnsupportedClause},
				{"aggregate predicate", q.SelectExpr(orm.Min(hidden)), orm.ErrUnsupportedClause},
				{"aggregate in filter", q.Where(key.Sum().Gt(0)), orm.ErrUnsupportedClause},
				{"aggregate in join", q.Join("u", "").On(orm.Count(key).Gt(1)), orm.ErrUnsupportedClause},
				{"empty group", q.GroupByExpr(), orm.ErrInvalidIdentifier},
				{"group wildcard", q.GroupByExpr(orm.Col("o.*")), orm.ErrInvalidIdentifier},
				{"group alias", q.GroupByExpr(key.As("x")), orm.ErrInvalidIdentifier},
				{"group aggregate", q.GroupByExpr(orm.Coalesce(hidden, 0)), orm.ErrUnsupportedClause},
				{"ambiguous ordinal", q.SelectExpr(orm.Col("orders.*"), key).GroupByExpr(key), orm.ErrUnsupportedClause},
				{"group after set", q.UnionAll(q).GroupByExpr(key), orm.ErrUnsupportedClause},
				{"foreign aggregate", q.SelectExpr(orm.Val(1), orm.Sum(foreign)), orm.ErrInvalidDialect},
				{"foreign group", q.GroupByExpr(foreign), orm.ErrInvalidDialect},
				{"bad branch", q.UnionAll(q.GroupByExpr(orm.Col("id;--"))), orm.ErrInvalidIdentifier},
				{"invalid case", q.SelectExpr(orm.Sum(orm.Case().End())), orm.ErrInvalidCondition},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := tc.q.BuildSelect()
					assertNoSQL(t, sql, args, err, tc.err)
				})
			}
			grouped := base.GroupByExpr(key).AllowGlobalWrite()
			assertWriteRejected(t, grouped, orm.ErrUnsupportedClause)
			sql, args, err := grouped.BuildInsert(map[string]any{"id": 1})
			assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			assertWriteRejected(t, base.Where(orm.Sum(key).Gt(0)), orm.ErrUnsupportedClause)
		})
	}
}

func FuzzAggregateBindings(f *testing.F) {
	for _, s := range []string{"paid", "", "中文\x00", "'\"`; -- ? $1 /* */"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			flag := orm.Case().When(orm.Eq("state", s)).Then(1).Else(0).End()
			key := orm.Col("region").Coalesce(s)
			q := orm.New(d).Table("orders").SelectExpr(key.As("k"), flag.Sum()).
				Where(orm.Ne("buyer", s)).GroupByExpr(key, orm.Col("shop").NullIf(s)).Having(orm.Count("*").Gt(0))
			want := "SELECT COALESCE(`region`, ?) AS `k`, SUM(CASE WHEN `state` = ? THEN ? ELSE ? END) FROM `orders` WHERE `buyer` <> ? GROUP BY 1, NULLIF(`shop`, ?) HAVING COUNT(*) > ?"
			if d.Name() == "postgres" {
				want = `SELECT COALESCE("region", $1) AS "k", SUM(CAST(CASE WHEN "state" = $2 THEN $3 ELSE $4 END AS NUMERIC)) FROM "orders" WHERE "buyer" <> $5 GROUP BY 1, NULLIF("shop", $6) HAVING COUNT(*) > $7`
			}
			assertSQL(t, q, want, []any{s, s, 1, 0, s, s, 0})
		}
	})
}
