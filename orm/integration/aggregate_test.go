package integration_test

import (
	"database/sql"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkAggregates(t *testing.T, b *orm.Query) {
	if _, err := f.tx.ExecContext(f.ctx, "CREATE TEMPORARY TABLE orm_agg (merchant INTEGER, buyer INTEGER, state VARCHAR(128), amount INTEGER, fee INTEGER)"); err != nil {
		t.Fatal(err)
	}
	orders := b.Table("orm_agg")
	f.affected(t, 5, func() (string, []any, error) {
		return orders.BuildInsert(
			map[string]any{"merchant": 1, "buyer": 10, "state": special, "amount": 100, "fee": 4},
			map[string]any{"merchant": 1, "buyer": 10, "state": special, "amount": 50, "fee": nil},
			map[string]any{"merchant": 1, "buyer": 11, "state": "failed", "amount": 999, "fee": 9},
			map[string]any{"merchant": 2, "buyer": 12, "state": "failed", "amount": 60, "fee": 8},
			map[string]any{"merchant": 3, "buyer": nil, "state": special, "amount": nil, "fee": nil})
	})
	paid := orm.Eq("state", special)
	amount, fee := orm.Col("amount"), orm.Col("fee").Coalesce(0)
	net := amount.Sub(fee)
	whenPaid := func(e orm.Expr) orm.Expr { return orm.Case().When(paid).Then(e).End() }
	flag := orm.Case().When(paid).Then(1).Else(0).End()
	t.Run("merchant_totals", func(t *testing.T) {
		summary := orders.SelectExpr(orm.Col("merchant"),
			orm.Sum(whenPaid(amount)).As("gross"),
			whenPaid(fee).Sum().Coalesce(0).As("fees"),
			orm.Sum(whenPaid(net)).As("net"),
			orm.Count(whenPaid(orm.Col("buyer"))).As("buyers"),
			orm.CountDistinct(whenPaid(orm.Col("buyer"))).As("unique_buyers"),
			flag.Sum().As("matches")).GroupBy("merchant")
		for _, tc := range []struct {
			merchant         int
			gross, fees, net sql.NullFloat64
			buyers, distinct int
			matches          float64
		}{
			{1, sql.NullFloat64{Float64: 150, Valid: true}, sql.NullFloat64{Float64: 4, Valid: true}, sql.NullFloat64{Float64: 146, Valid: true}, 2, 1, 2},
			{2, sql.NullFloat64{}, sql.NullFloat64{Valid: true}, sql.NullFloat64{}, 0, 0, 0},
			{3, sql.NullFloat64{}, sql.NullFloat64{Valid: true}, sql.NullFloat64{}, 0, 0, 1},
		} {
			var gross, fees, sum sql.NullFloat64
			var count, distinct int
			var matches float64
			q := b.FromSub(summary, "s").Select("gross", "fees", "net", "buyers", "unique_buyers", "matches").Where(orm.Eq("merchant", tc.merchant))
			f.one(t, q, &gross, &fees, &sum, &count, &distinct, &matches)
			if gross != tc.gross || fees != tc.fees || sum != tc.net || count != tc.buyers || distinct != tc.distinct || matches != tc.matches {
				t.Fatalf("merchant %d: gross=%v fees=%v net=%v buyers=%d distinct=%d matches=%g", tc.merchant, gross, fees, sum, count, distinct, matches)
			}
		}
	})
	t.Run("grouped_case", func(t *testing.T) {
		label := orm.Case().When(paid).Then("ok").Else("other").End()
		total := orm.Sum(net)
		q := orders.SelectExpr(orm.Col("merchant"), label.As("label"), total, net.Avg(), orm.Min(net), orm.Max(net)).
			GroupBy("merchant").GroupByExpr(label).Having(total.Gt(0)).OrderByExpr(label, orm.Asc)
		var id int
		var bucket string
		var sum, avg, lo, hi float64
		f.one(t, q.Where(orm.Eq("merchant", 1)).Having(orm.Count("*").Gt(1)), &id, &bucket, &sum, &avg, &lo, &hi)
		if id != 1 || bucket != "ok" || sum != 146 || avg != 73 || lo != 50 || hi != 96 {
			t.Fatalf("grouped case: %d %q %g %g %g %g", id, bucket, sum, avg, lo, hi)
		}
		var n int
		f.one(t, orders.SelectExpr(orm.Count("*")).GroupByExpr(orm.Coalesce(orm.Col("buyer"), 0)).Having(orm.Count("*").Gt(1)), &n)
		if n != 2 {
			t.Fatalf("unprojected group: %d", n)
		}
	})
	t.Run("numeric_branches", func(t *testing.T) {
		rank := orm.Case().When(paid).Then(10).Else(2).End()
		var lo, hi float64
		f.one(t, orders.SelectExpr(rank.Min(), rank.Max()), &lo, &hi)
		if lo != 2 || hi != 10 {
			t.Fatalf("numeric min/max: %g %g", lo, hi)
		}
	})
	t.Run("text_branches", func(t *testing.T) {
		code := orm.Case().When(paid).Then("10").Else("2").End()
		var lo, hi string
		f.one(t, orders.SelectExpr(code.Min(), code.Max()), &lo, &hi)
		if lo != "10" || hi != "2" {
			t.Fatalf("text min/max: %q %q", lo, hi)
		}
	})
	t.Run("bound_inputs", func(t *testing.T) {
		var n int
		var sum, avg float64
		f.one(t, orders.SelectExpr(orm.Count(orm.Val(nil)), orm.Sum(orm.Val(2)), flag.Avg()), &n, &sum, &avg)
		if n != 0 || sum != 10 || avg != 0.6 {
			t.Fatalf("bound aggregates: %d %g %g", n, sum, avg)
		}
	})
}
