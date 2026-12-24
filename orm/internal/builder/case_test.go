package builder_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestCaseNestedBranches(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			label := orm.Case(orm.Col("status")).When("paid").Then("ok").When("void").Then("cancelled").Else("pending").End()
			grade := orm.Case().
				When(orm.Or(orm.IsNull("fee"), orm.Lt("fee", 0))).Then("review").
				When(orm.Col("amount").Sub(orm.Col("fee")).Gte(100)).Then(label).
				Else("small").End()
			q := orm.New(d).Table("orders").SelectExpr(grade.As("grade")).Where(orm.Eq("shop", 7)).Limit(5)
			want := "SELECT CASE WHEN (`fee` IS NULL OR `fee` < ?) THEN ? WHEN (`amount` - `fee`) >= ? THEN " +
				"CASE `status` WHEN ? THEN ? WHEN ? THEN ? ELSE ? END ELSE ? END AS `grade` FROM `orders` WHERE `shop` = ? LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT CASE WHEN ("fee" IS NULL OR "fee" < $1) THEN $2 WHEN ("amount" - "fee") >= $3 THEN ` +
					`CASE "status" WHEN $4 THEN $5 WHEN $6 THEN $7 ELSE $8 END ELSE $9 END AS "grade" FROM "orders" WHERE "shop" = $10 LIMIT $11`
			}
			args := []any{0, "review", 100, "paid", "ok", "void", "cancelled", "pending", "small", 7, 5}
			assertSQL(t, q, want, args)
			assertSQL(t, q, want, args)
		})
	}
}

func TestCaseOptionalElseAndComposition(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	q := db.Table("orders")
	base := orm.Case().When(orm.Eq("status", "paid")).Then(orm.Col("amount"))
	assertSQL(t, q.SelectExpr(base.End(), base.Else(nil).End(), base.Else(0).End().Add(2)),
		`SELECT CASE WHEN "status" = $1 THEN "amount" END, CASE WHEN "status" = $2 THEN "amount" ELSE $3 END, (CASE WHEN "status" = $4 THEN "amount" ELSE $5 END + $6) FROM "orders"`,
		[]any{"paid", "paid", nil, "paid", 0, 2})
	simple := orm.Case(orm.Col("qty").Add(1)).When(orm.Col("amount")).Then(nil).Else(orm.Val(0)).End()
	assertSQL(t, q.SelectExpr(simple), `SELECT CASE ("qty" + $1) WHEN "amount" THEN $2 ELSE $3 END FROM "orders"`, []any{1, nil, 0})
	rate := db.Table("rates").SelectExpr(orm.Max("rate")).Where(orm.Eq("shop", 2))
	fee := orm.Case().When(orm.Gt("amount", 10)).Then(rate).Else(orm.Col("fee")).End()
	*rate = *db.Table("changed")
	assertSQL(t, q.Where(fee.Gt(0)).OrderByExpr(fee, orm.Desc),
		`SELECT * FROM "orders" WHERE CASE WHEN "amount" > $1 THEN (SELECT MAX("rate") FROM "rates" WHERE "shop" = $2) ELSE "fee" END > $3 ORDER BY CASE WHEN "amount" > $4 THEN (SELECT MAX("rate") FROM "rates" WHERE "shop" = $5) ELSE "fee" END DESC`,
		[]any{10, 2, 0, 10, 2})
	count := orm.Case().When(orm.Sum("amount").Gt(10)).Then(orm.Count("*")).Else(0).End()
	assertSQL(t, q.Select("shop").GroupBy("shop").Having(count.Gt(1)),
		`SELECT "shop" FROM "orders" GROUP BY "shop" HAVING CASE WHEN SUM("amount") > $1 THEN COUNT(*) ELSE $2 END > $3`, []any{10, 0, 1})
}

func TestCaseValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("orders")
			x := orm.Col("x")
			pred := x.Gt(1)
			pending := orm.Case().When(pred)
			first := pending.Then(1)
			done := first.Else(0)
			for _, tc := range []struct {
				name string
				e    orm.Expr
				want error
			}{
				{"empty", orm.Case().End(), orm.ErrInvalidCondition},
				{"extra subject", orm.Case(x, x).When(1).Then(2).End(), orm.ErrInvalidCondition},
				{"raw condition", orm.Case().When("x > 1").Then(2).End(), orm.ErrInvalidCondition},
				{"zero condition", orm.Case().When(orm.Condition{}).Then(2).End(), orm.ErrInvalidCondition},
				{"missing then", first.When(pred).End(), orm.ErrInvalidCondition},
				{"second when", pending.When(pred).Then(2).End(), orm.ErrInvalidCondition},
				{"missing when", orm.Case().Then(1).End(), orm.ErrInvalidCondition},
				{"second then", first.Then(2).End(), orm.ErrInvalidCondition},
				{"missing branch", orm.Case().Else(1).End(), orm.ErrInvalidCondition},
				{"early else", pending.Else(0).End(), orm.ErrInvalidCondition},
				{"second else", done.Else(1).End(), orm.ErrInvalidCondition},
				{"when after else", done.When(pred).Then(2).End(), orm.ErrInvalidCondition},
				{"subject alias", orm.Case(x.As("v")).When(1).Then(2).End(), orm.ErrInvalidIdentifier},
				{"bad condition", orm.Case().When(orm.Eq("id;--", 1)).Then(1).Else(0).End(), orm.ErrInvalidIdentifier},
				{"wildcard", pending.Then(orm.Col("t.*")).End(), orm.ErrInvalidIdentifier},
				{"alias in else", first.Else(x.As("v")).End(), orm.ErrInvalidIdentifier},
				{"invalid alias", done.End().As("x, y"), orm.ErrInvalidIdentifier},
				{"invalid nested", first.Else(orm.Case().End()).End(), orm.ErrInvalidCondition},
				{"unfinished case", first.Else(pending).End(), orm.ErrInvalidValues},
				{"builder as value", orm.Val(&done), orm.ErrInvalidValues},
				{"condition as value", pending.Then(pred).End(), orm.ErrInvalidValues},
				{"invalid scalar", first.Else(q.Select("x", "y")).End(), orm.ErrInvalidSubquery},
				{"foreign scalar", pending.Then(orm.New(colonDialect{}).Table("other").Select("id")).End(), orm.ErrInvalidDialect},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := q.SelectExpr(orm.Val(1), tc.e).BuildSelect()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = q.Where(pred, tc.e.Gt(0)).BuildDelete()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = q.Where(tc.e.Gt(0)).BuildUpdate(map[string]any{"active": 1})
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
			sql, args, err := q.Where(pred).BuildUpdate(map[string]any{"x": done})
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			for _, e := range []orm.Expr{
				orm.Case(orm.Sum("x")).When(1).Then(1).End(),
				orm.Case(x).When(orm.Max("x")).Then(1).End(),
				orm.Case().When(orm.Count("*").Gt(1)).Then(1).End(),
				pending.Then(orm.Sum("x")).End(),
				first.Else(pending.Then(orm.Avg("x")).End()).End(),
			} {
				for _, bad := range []*orm.Query{q.Where(e.Gt(1)), q.Join("u", "").On(e.Gt(1))} {
					sql, args, err := bad.BuildSelect()
					assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
				}
			}
		})
	}
}

func TestConcurrentCaseBranches(t *testing.T) {
	base := orm.Case(orm.Col("status")).When("paid").Then(1)
	pending := base.When("pending")
	q := orm.New(postgres.Dialect{}).Table("orders")
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := pending.Then(i).When("review").Then(i + 1).Else(0).End()
			sql, args, err := q.SelectExpr(e).BuildSelect()
			if err != nil || sql != `SELECT CASE "status" WHEN $1 THEN $2 WHEN $3 THEN $4 WHEN $5 THEN $6 ELSE $7 END FROM "orders"` || !reflect.DeepEqual(args, []any{"paid", 1, "pending", i, "review", i + 1, 0}) {
				t.Errorf("branch %d: %q %#v %v", i, sql, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, q.SelectExpr(base.End()), `SELECT CASE "status" WHEN $1 THEN $2 END FROM "orders"`, []any{"paid", 1})
}

func FuzzCaseBindings(f *testing.F) {
	for _, s := range []string{"", "paid", "' -- $1 ?", "a /* */ 中文\x00", "x END;--"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			inner := orm.Case(orm.Col("status")).When(v).Then(v).Else("unknown").End()
			expr := orm.Case().When(orm.Eq("name", v)).Then(inner).Else(v).End()
			want := "SELECT CASE WHEN `name` = ? THEN CASE `status` WHEN ? THEN ? ELSE ? END ELSE ? END FROM `orders`"
			if d.Name() == "postgres" {
				want = `SELECT CASE WHEN "name" = $1 THEN CASE "status" WHEN $2 THEN $3 ELSE $4 END ELSE $5 END FROM "orders"`
			}
			assertSQL(t, orm.New(d).Table("orders").SelectExpr(expr), want, []any{v, v, v, "unknown", v})
		}
	})
}
