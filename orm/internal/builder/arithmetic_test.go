package builder_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestArithmeticBindings(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			amount, fee := orm.Col("o.amount"), orm.Col("o.fee")
			net := amount.Sub(fee).Add(5)
			q := orm.New(d).Table("orders").As("o").
				SelectExpr(orm.Val("USD").As("currency"), net.Mul(2).Div(orm.Col("o.qty").Add(1)).As("unit_net")).
				Join("shops", "s").On(orm.Eq("o.shop_id", orm.Col("s.id")), orm.Col("s.cap").Sub(10).Gte(net)).
				Where(net.Between(orm.Val(0), amount.Sub(3))).
				OrderByExpr(net, orm.Desc).Limit(8)
			want := "SELECT ? AS `currency`, ((((`o`.`amount` - `o`.`fee`) + ?) * ?) / (`o`.`qty` + ?)) AS `unit_net` FROM `orders` AS `o` " +
				"INNER JOIN `shops` AS `s` ON (`o`.`shop_id` = `s`.`id` AND (`s`.`cap` - ?) >= ((`o`.`amount` - `o`.`fee`) + ?)) " +
				"WHERE ((`o`.`amount` - `o`.`fee`) + ?) BETWEEN ? AND (`o`.`amount` - ?) ORDER BY ((`o`.`amount` - `o`.`fee`) + ?) DESC LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT $1 AS "currency", (((("o"."amount" - "o"."fee") + $2) * $3) / ("o"."qty" + $4)) AS "unit_net" FROM "orders" AS "o" ` +
					`INNER JOIN "shops" AS "s" ON ("o"."shop_id" = "s"."id" AND ("s"."cap" - $5) >= (("o"."amount" - "o"."fee") + $6)) ` +
					`WHERE (("o"."amount" - "o"."fee") + $7) BETWEEN $8 AND ("o"."amount" - $9) ORDER BY (("o"."amount" - "o"."fee") + $10) DESC LIMIT $11`
			}
			args := []any{"USD", 5, 2, 1, 10, 5, 5, 0, 3, 5, 8}
			assertSQL(t, q, want, args)
			assertSQL(t, q, want, args)
		})
	}
}

func TestArithmeticGroupingAndValues(t *testing.T) {
	a, b, c := orm.Col("a"), orm.Col("b"), orm.Col("c")
	base := orm.New(postgres.Dialect{}).Table("t")
	assertSQL(t, base.SelectExpr(a.Add(b).Mul(c), a.Add(b.Mul(c)), a.Sub(b.Sub(c)), a.Div(b.Div(c)), orm.Val(10).Sub(a)),
		`SELECT (("a" + "b") * "c"), ("a" + ("b" * "c")), ("a" - ("b" - "c")), ("a" / ("b" / "c")), ($1 - "a") FROM "t"`, []any{10})
	assertSQL(t, base.SelectExpr(orm.Val(nil), orm.Val(false), orm.Val([]byte("v")), orm.Val(uint64(1<<63)), a.Sub("b"), a.Add(nil)).Where(a.Eq(nil), b.Eq(orm.Val(nil))),
		`SELECT $1, $2, $3, $4, ("a" - $5), ("a" + $6) FROM "t" WHERE ("a" IS NULL AND "b" = $7)`, []any{nil, false, []byte("v"), uint64(1 << 63), "b", nil, nil})
	total := orm.Sum("a").Sub(orm.Sum("b")).Div(orm.Count("*"))
	assertSQL(t, base.SelectExpr(total.As("avg_net")).Having(total.Gt(2)),
		`SELECT ((SUM("a") - SUM("b")) / COUNT(*)) AS "avg_net" FROM "t" HAVING ((SUM("a") - SUM("b")) / COUNT(*)) > $1`, []any{2})
	sql, args, err := base.Where(a.Sub(2).Gte(10)).BuildUpdate(map[string]any{"active": true})
	assertBuild(t, sql, args, err, `UPDATE "t" SET "active" = $1 WHERE ("a" - $2) >= $3`, []any{true, 2, 10})
}

func TestArithmeticSubqueriesAndSets(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	sub := db.Table("rates").SelectExpr(orm.Max("rate").Add(2)).Where(orm.Eq("region", "east"))
	factor := orm.Col("price").Mul(sub)
	left := db.Table("a").SelectExpr(factor.As("cost")).Where(factor.Gt(1))
	right := db.Table("b").SelectExpr(orm.Col("price").Add(3))
	*sub = *db.Table("changed")
	assertSQL(t, left.UnionAll(right).OrderBy("cost", orm.Desc),
		`SELECT ("price" * (SELECT (MAX("rate") + $1) FROM "rates" WHERE "region" = $2)) AS "cost" FROM "a" `+
			`WHERE ("price" * (SELECT (MAX("rate") + $3) FROM "rates" WHERE "region" = $4)) > $5 UNION ALL SELECT ("price" + $6) FROM "b" ORDER BY "cost" DESC`,
		[]any{2, "east", 2, "east", 1, 3})
}

func TestArithmeticValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			q := db.Table("t")
			x := orm.Col("x")
			agg := x.Add(orm.Sum("y").Sub(1))
			set := q.SelectExpr(x.Add(1)).Union(q.Select("x"))
			for _, tc := range []struct {
				name string
				q    *orm.Query
				want error
			}{
				{"bad column", q.SelectExpr(x.Add(orm.Col("y; --")).Mul(3)), orm.ErrInvalidIdentifier},
				{"bad alias", q.SelectExpr(x.Div(2).As("x, y")), orm.ErrInvalidIdentifier},
				{"wildcard", q.SelectExpr(orm.Col("t.*").Sub(1)), orm.ErrInvalidIdentifier},
				{"nested alias", q.SelectExpr(x.Mul(x.Add(1).As("v"))), orm.ErrInvalidIdentifier},
				{"zero", q.SelectExpr(x.Add(orm.Expr{})), orm.ErrInvalidIdentifier},
				{"invalid overwritten", q.SelectExpr(x.Add(orm.Col("*"))).Select("id"), orm.ErrInvalidIdentifier},
				{"bound expression", q.SelectExpr(orm.Val(x)), orm.ErrInvalidValues},
				{"bound query", q.SelectExpr(orm.Val(q)), orm.ErrInvalidValues},
				{"bound pointer", q.SelectExpr(orm.Val(&x)), orm.ErrInvalidValues},
				{"condition", q.SelectExpr(x.Div(orm.Eq("y", 1))), orm.ErrInvalidValues},
				{"tuple", q.SelectExpr(x.Add(orm.Tuple("a", "b"))), orm.ErrInvalidValues},
				{"invalid scalar", q.SelectExpr(x.Sub(q.Select("a", "b"))), orm.ErrInvalidSubquery},
				{"foreign scalar", q.SelectExpr(orm.Val(1), x.Add(orm.New(colonDialect{}).Table("u").Select("x"))), orm.ErrInvalidDialect},
				{"nested aggregate", q.Where(agg.Gt(0)), orm.ErrUnsupportedClause},
				{"aggregate right", q.Where(x.Gt(agg)), orm.ErrUnsupportedClause},
				{"aggregate null", q.Where(agg.IsNull()), orm.ErrUnsupportedClause},
				{"aggregate in", q.Where(agg.In([]int{1})), orm.ErrUnsupportedClause},
				{"aggregate range", q.Join("u", "").On(x.Between(0, agg)), orm.ErrUnsupportedClause},
				{"set order", set.OrderByExpr(x.Add(1), orm.Asc), orm.ErrUnsupportedClause},
				{"set has no alias", set.OrderBy("x", orm.Asc), orm.ErrInvalidIdentifier},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := tc.q.BuildSelect()
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
			sql, args, err := q.Where(x.Add(orm.Col("a;--")).Gt(0)).BuildDelete()
			assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
			sql, args, err = q.Where(x.Gt(0)).BuildUpdate(map[string]any{"x": x.Add(1)})
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
		})
	}
}

func TestConcurrentArithmetic(t *testing.T) {
	e := orm.Col("price").Sub(2)
	base := orm.New(postgres.Dialect{}).Table("t")
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sql, args, err := base.SelectExpr(e.Mul(i).As("v")).Where(e.Gt(i)).BuildSelect()
			if err != nil || sql != `SELECT (("price" - $1) * $2) AS "v" FROM "t" WHERE ("price" - $3) > $4` || !reflect.DeepEqual(args, []any{2, i, 2, i}) {
				t.Errorf("branch %d: %q %#v %v", i, sql, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, base.SelectExpr(e), `SELECT ("price" - $1) FROM "t"`, []any{2})
}

func FuzzArithmeticBindings(f *testing.F) {
	for _, s := range []string{"", "amount", "' /* ? */ $1 --", "中文\x00", "0) + 1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			x := orm.Col("amount")
			q := orm.New(d).Table("t").SelectExpr(orm.Val(v).Sub(x.Mul(v))).Where(x.Add(v).Div(2).Gt(orm.Val(v)))
			want := "SELECT (? - (`amount` * ?)) FROM `t` WHERE ((`amount` + ?) / ?) > ?"
			if d.Name() == "postgres" {
				want = `SELECT ($1 - ("amount" * $2)) FROM "t" WHERE (("amount" + $3) / $4) > $5`
			}
			assertSQL(t, q, want, []any{v, v, v, 2, v})
		}
	})
}
