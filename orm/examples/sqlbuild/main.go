// Run from the repository root: go run ./orm/examples/sqlbuild
package main

import (
	"fmt"
	"log"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func printSQL(sql string, args []any, err error) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(sql)
	fmt.Printf("args: %#v\n\n", args)
}

func main() {
	for _, dialect := range []orm.Dialect{mysql.Dialect{ServerVersion: "8.0.31"}, postgres.Dialect{}} {
		fmt.Printf("=== %s ===\n", dialect.Name())
		builder := orm.New(dialect)
		query := builder.Table("users").Select("id", "name").
			Where(orm.Eq("status", 1), orm.Or(orm.Gte("age", 18), orm.Eq("role", "admin"))).
			OrderBy("id", orm.Desc).Limit(20).Offset(40)
		printSQL(query.BuildSelect())

		// Match only (A, 1) and (B, 2), keeping merchant and order IDs paired.
		key := orm.Tuple("merchant_id", "order_id")
		rows := [][]any{{"A", 1}, {"B", 2}}
		printSQL(builder.Table("orders").Where(key.In(rows)).BuildSelect())

		// Match both shared keys and keep orders without a payment.
		matched := builder.Table("orders").As("o").
			LeftJoin("payments", "p").
			Using("merchant_id", "order_id").
			Select("merchant_id", "order_id", "p.amount").
			Where(key.In(rows))
		printSQL(matched.BuildSelect())

		// Keep the calculation unaliased for use in WHERE.
		net := orm.Col("amount").Sub(orm.Col("fee")).Add(5)
		payouts := builder.Table("orders").
			SelectExpr(orm.Col("id"), net.As("net"), orm.Val("CNY").As("currency")).
			Where(net.Gte(15)).
			OrderBy("net", orm.Desc)
		printSQL(payouts.BuildSelect())

		// Keep monetary inputs exact and use an explicit text fallback for NULL.
		label := orm.Col("trade_id").Cast(orm.CastText).NullIf("").Coalesce("unknown")
		balance := orm.Cast(net, orm.CastDecimal, 18, 4).Abs().Round(2)
		printSQL(builder.Table("orders").SelectExpr(
			orm.Concat("order-", label).As("label"), balance.As("balance"),
		).BuildSelect())

		// The first matching branch wins. A simple CASE compares one column.
		paidOrder := orm.Eq("status", "paid")
		grade := orm.Case().
			When(orm.And(paidOrder, orm.Gte("amount", 100))).Then("large").
			When(paidOrder).Then("regular").
			Else("other").End()
		state := orm.Case(orm.Col("status")).
			When("paid").Then("done").
			When("void").Then("cancelled").
			Else("open").End()
		printSQL(builder.Table("orders").
			SelectExpr(orm.Col("id"), grade.As("grade"), state.As("state")).
			OrderBy("id", orm.Asc).BuildSelect())

		// Only paid orders contribute. Missing fees count as zero.
		fee := orm.Col("fee").Coalesce(0)
		amount := orm.Col("amount")
		paidValue := func(e orm.Expr) orm.Expr { return orm.Case().When(paidOrder).Then(e).End() }
		printSQL(builder.Table("orders").SelectExpr(
			orm.Col("merchant_id"),
			orm.Sum(paidValue(amount)).Coalesce(0).As("gross"),
			paidValue(fee).Sum().Coalesce(0).As("fees"),
			paidValue(amount.Sub(fee)).Sum().Coalesce(0).As("net"),
			paidValue(orm.Col("buyer_id")).CountDistinct().As("buyers"),
		).GroupBy("merchant_id").BuildSelect())

		// Reuse grade so SQL can group and order by the same projection.
		printSQL(builder.Table("orders").SelectExpr(grade.As("grade"), orm.Count("*").As("n")).
			GroupByExpr(grade).OrderByExpr(grade, orm.Asc).BuildSelect())

		orders := builder.Table("orders").
			SelectExpr(orm.Col("user_id"), orm.Sum("amount").As("total")).
			Where(
				orm.Between("amount", 100, 500),
				orm.NotLike("trade_id", "test%"),
				orm.Not(orm.Or(orm.Eq("status", "cancelled"), orm.Eq("status", "refunded"))),
			).
			GroupBy("user_id").
			Having(orm.Sum("amount").NotBetween(500, 1000))
		printSQL(orders.BuildSelect())

		totals := builder.Table("orders").
			SelectExpr(orm.Col("user_id"), orm.Sum("amount").As("total")).
			Where(orm.Eq("status", "paid")).
			GroupBy("user_id").Having(orm.Sum("amount").Gte(100))
		report := builder.Table("users").As("u").
			Join(totals, "t").
			On(orm.Eq("u.id", orm.Col("t.user_id"))).
			Select("u.id", "t.total").Where(orm.Eq("u.active", true)).
			OrderBy("t.total", orm.Desc).Limit(20)
		printSQL(report.BuildSelect())

		month := func(table string) *orm.Query {
			return builder.Table(table).Select("trade_id", "created_at", "amount").
				Where(orm.Eq("merchant_id", 42))
		}
		all := month("record_202611").UnionAll(month("record_202612"))
		printSQL(builder.Table("record_archive").BuildInsertSelect(
			[]string{"trade_id", "created_at", "amount"}, all,
		))
		printSQL(all.OrderBy("created_at", orm.Desc).OrderBy("trade_id", orm.Desc).
			Limit(20).Offset(40).BuildSelect())
		printSQL(builder.FromSub(all, "r").SelectExpr(
			orm.Count("*").As("cnt"), orm.Sum("r.amount").As("total"),
		).BuildSelect())

		// Reconcile the same batch on both sides. ALL accounts for duplicate IDs.
		batch := func(table string) *orm.Query {
			return builder.Table(table).Select("trade_id").Where(orm.Eq("batch_id", 42))
		}
		paid, settled := batch("payments"), batch("settlements")
		printSQL(paid.Intersect(settled).BuildSelect())
		printSQL(paid.IntersectAll(settled).BuildSelect())
		printSQL(paid.Except(settled).BuildSelect())
		printSQL(paid.ExceptAll(settled).OrderBy("trade_id", orm.Asc).BuildSelect())

		// This table has a single unique key (merchant_id, trade_date).
		daily := builder.Table("merchant_daily_report")
		conflict := daily.OnConflict("merchant_id", "trade_date")
		if dialect.Name() == "mysql" {
			conflict = daily.OnAnyConflict()
		}
		upsert := conflict.DoUpdate(map[string]any{
			"trade_count":  orm.Incoming("trade_count"),
			"total_amount": orm.Incoming("total_amount"),
		})
		summary := builder.Table("trade_record").SelectExpr(
			orm.Col("merchant_id"), orm.Cast("2026-12-14", orm.CastDate),
			orm.Count("*"), orm.Sum("amount"),
		).Where(orm.Eq("status", "SUCCESS"),
			orm.Gte("created_at", "2026-12-14"), orm.Lt("created_at", "2026-12-15"),
		).GroupBy("merchant_id")
		printSQL(upsert.BuildInsertSelect(
			[]string{"merchant_id", "trade_date", "trade_count", "total_amount"}, summary,
		))
		printSQL(upsert.BuildInsert(
			map[string]any{"merchant_id": 42, "trade_date": "2026-12-14", "trade_count": 2, "total_amount": 300},
			map[string]any{"merchant_id": 43, "trade_date": "2026-12-14", "trade_count": 1, "total_amount": 200},
		))

		printSQL(builder.Table("users").BuildInsert(
			map[string]any{"name": "Alice", "id": 1},
			map[string]any{"id": 2, "name": "Bob"}))
		printSQL(builder.Table("users").Where(orm.Eq("id", 1)).BuildUpdate(
			map[string]any{"enabled": false, "count": 0}))
		// Check the available balance and subtract in a single statement.
		debit := 30
		account := builder.Table("account").Where(orm.Eq("user_id", 42))
		printSQL(account.Where(orm.Gte("balance", debit)).BuildUpdateExpr(map[string]any{
			"balance": orm.Col("balance").Sub(debit),
		}))
		// Save the original balance while applying a credit.
		printSQL(account.BuildUpdateExpr(map[string]any{
			"previous": orm.Col("balance"),
			"balance":  orm.Col("balance").Add(10),
		}))
		total := builder.Table("orders").As("o").SelectExpr(orm.Sum("o.amount").Coalesce(0)).
			Where(orm.Eq("o.user_id", orm.Col("account.user_id")), orm.Eq("o.status", "paid"))
		printSQL(account.BuildUpdateExpr(map[string]any{"paid_total": orm.Scalar(total)}))
		printSQL(builder.Table("users").Where(orm.In("id", []int64{1, 2})).BuildDelete())
		_, _, err := builder.Table("users").BuildDelete()
		fmt.Println("无条件删除被拦截：", err)
	}
}
