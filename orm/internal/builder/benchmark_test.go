package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// benchmarkDialects keeps the SQL-build baselines comparable between MySQL and
// PostgreSQL. Values are fixed so the benchmark measures the builder, not test
// data generation or database execution.
func benchmarkDialects(b *testing.B, build func(*testing.B, *orm.Query)) {
	b.Helper()
	for _, dialect := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		b.Run(dialect.Name(), func(b *testing.B) {
			build(b, orm.New(dialect))
		})
	}
}

func BenchmarkBuildSingleTable(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		q := db.Table("orders").Select("id", "merchant_id", "amount").
			Where(orm.And(orm.Eq("state", "paid"), orm.Gt("amount", 10))).
			OrderBy("id", orm.Desc).Limit(50).Offset(10)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := q.BuildSelect(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBuildJoinAggregate(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		total := orm.Sum(orm.Col("o.amount"))
		q := db.Table("users").As("u").
			Join("orders", "o").On(orm.Eq("u.id", orm.Col("o.user_id"))).
			SelectExpr(orm.Col("u.id"), orm.Count(orm.Col("o.id")), total).
			Where(orm.Eq("u.state", "active")).
			GroupBy("u.id").Having(orm.Sum(orm.Col("o.amount")).Gt(0)).OrderBy("u.id", orm.Asc)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := q.BuildSelect(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBuildNestedSubquery(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		inner := db.Table("orders").SelectExpr(
			orm.Col("user_id"),
			orm.Sum("amount").As("total"),
		).Where(orm.Eq("state", "paid")).GroupBy("user_id")
		q := db.FromSub(inner, "totals").Select("user_id", "total").
			Where(orm.Gt("totals.total", 100)).OrderBy("total", orm.Desc)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := q.BuildSelect(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBuildUnionAll(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		branch := func(table string, state string) *orm.Query {
			return db.Table(table).Select("trade_id", "amount").Where(orm.Eq("state", state))
		}
		q := branch("orders_nov", "paid").UnionAll(branch("orders_dec", "paid")).
			OrderBy("trade_id", orm.Desc).Limit(20).Offset(40)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := q.BuildSelect(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBuildBatchInsert(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		rows := make([]map[string]any, 32)
		for i := range rows {
			rows[i] = map[string]any{
				"merchant_id": 1000 + i%4,
				"trade_id":    200000 + i,
				"amount":      i * 25,
				"state":       "paid",
			}
		}
		q := db.Table("orders")
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := q.BuildInsert(rows...); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkBuildConcurrentReuse(b *testing.B) {
	benchmarkDialects(b, func(b *testing.B, db *orm.Query) {
		q := db.Table("orders").As("o").
			SelectExpr(orm.Col("o.merchant_id"), orm.Sum(orm.Col("o.amount")).As("total")).
			Where(orm.And(orm.Eq("o.state", "paid"), orm.Gt("o.amount", 10))).
			GroupBy("o.merchant_id").OrderBy("total", orm.Desc).Limit(20)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if _, _, err := q.BuildSelect(); err != nil {
					b.Error(err)
				}
			}
		})
	})
}
