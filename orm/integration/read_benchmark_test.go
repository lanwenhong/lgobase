package integration_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"gorm.io/gorm"
)

const (
	readBenchmarkUsers  = "orm_read_benchmark_users"
	readBenchmarkOrders = "orm_read_benchmark_orders"
)

type readBenchmarkOrder struct {
	ID     int    `lorm:"column:id"`
	UserID int    `lorm:"column:user_id"`
	Status string `lorm:"column:status"`
	Amount int    `lorm:"column:amount"`
}

type readBenchmarkAggregate struct {
	Region     string `lorm:"column:region"`
	OrderCount int64  `lorm:"column:order_count"`
	Total      int64  `lorm:"column:total"`
}

type readBenchmarkUser struct {
	ID     int    `lorm:"column:id"`
	Region string `lorm:"column:region"`
}

type gormReadBenchmarkOrder struct {
	ID     int    `gorm:"column:id"`
	UserID int    `gorm:"column:user_id"`
	Status string `gorm:"column:status"`
	Amount int    `gorm:"column:amount"`
}

type gormReadBenchmarkAggregate struct {
	Region     string `gorm:"column:region"`
	OrderCount int64  `gorm:"column:order_count"`
	Total      int64  `gorm:"column:total"`
}

type gormReadBenchmarkUser struct {
	ID     int    `gorm:"column:id"`
	Region string `gorm:"column:region"`
}

func prepareReadBenchmarkData(b *testing.B, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
	b.Helper()
	for _, table := range []string{readBenchmarkOrders, readBenchmarkUsers} {
		if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
			b.Fatal(err)
		}
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+readBenchmarkUsers+" (id INTEGER PRIMARY KEY, region VARCHAR(16), active INTEGER)"); err != nil {
		b.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+readBenchmarkOrders+" (id INTEGER PRIMARY KEY, user_id INTEGER, status VARCHAR(16), amount INTEGER)"); err != nil {
		b.Fatal(err)
	}

	users := make([]map[string]any, 64)
	for i := range users {
		users[i] = map[string]any{
			"id":     i + 1,
			"region": "region-" + string(rune('a'+i%8)),
			"active": boolToInt(i%5 != 0),
		}
	}
	orders := make([]map[string]any, 1024)
	for i := range orders {
		status := "paid"
		if i%4 == 0 {
			status = "pending"
		}
		orders[i] = map[string]any{
			"id":      i + 1,
			"user_id": i%len(users) + 1,
			"status":  status,
			"amount":  i%100 + 1,
		}
	}
	if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(readBenchmarkUsers), users...); err != nil {
		b.Fatal(err)
	}
	if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(readBenchmarkOrders), orders...); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		for _, table := range []string{readBenchmarkOrders, readBenchmarkUsers} {
			_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
		}
	})
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func benchmarkReadORMTarget(b *testing.B, fn func(*testing.B, *orm.DB, *sql.DB, context.Context)) {
	b.Helper()
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, sqlDB, ctx := openExecutionBenchmark(b, target)
			prepareReadBenchmarkData(b, db, sqlDB, ctx)
			fn(b, db, sqlDB, ctx)
		})
	}
}

func benchmarkReadGORMTarget(b *testing.B, fn func(*testing.B, *gorm.DB, *sql.DB)) {
	b.Helper()
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			ormDB, sqlDB, ctx := openExecutionBenchmark(b, target)
			prepareReadBenchmarkData(b, ormDB, sqlDB, ctx)
			gormDB, gormSQLDB := openGORMBenchmark(b, target)
			fn(b, gormDB, gormSQLDB)
		})
	}
}

func readBenchmarkRangeQuery(db *orm.DB) *orm.Query {
	return db.NewQuery().Table(readBenchmarkOrders).As("o").
		Select("o.id", "o.user_id", "o.status", "o.amount").
		Where(orm.Gte("o.id", 1)).OrderBy("o.id", orm.Asc).Limit(256)
}

func readBenchmarkJoinAggregateQuery(db *orm.DB) *orm.Query {
	return db.NewQuery().Table(readBenchmarkOrders).As("o").
		Join(readBenchmarkUsers, "u").On(orm.Eq("o.user_id", orm.Col("u.id"))).
		SelectExpr(
			orm.Col("u.region"),
			orm.Count("*").As("order_count"),
			orm.Sum("o.amount").As("total"),
		).
		Where(orm.Eq("o.status", "paid")).
		GroupBy("u.region").OrderBy("u.region", orm.Asc)
}

func readBenchmarkExistsQuery(db *orm.DB) *orm.Query {
	users := db.NewQuery().Table(readBenchmarkUsers).As("u")
	paidOrder := db.NewQuery().Table(readBenchmarkOrders).As("o").
		Select("o.user_id").
		Where(orm.Eq("o.user_id", orm.Col("u.id")), orm.Eq("o.status", "paid"))
	return users.Select("u.id", "u.region").
		Where(orm.Exists(paidOrder)).OrderBy("u.id", orm.Asc)
}

func BenchmarkORMReadSelect256(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, _ *sql.DB, ctx context.Context) {
		query := readBenchmarkRangeQuery(db)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []readBenchmarkOrder
			if err := db.FindContext(ctx, query, &rows); err != nil {
				b.Fatal(err)
			}
			if len(rows) != 256 {
				b.Fatalf("unexpected ORM SELECT row count %d", len(rows))
			}
		}
	})
}

func BenchmarkGORMReadSelect256(b *testing.B) {
	benchmarkReadGORMTarget(b, func(b *testing.B, db *gorm.DB, _ *sql.DB) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []gormReadBenchmarkOrder
			if err := db.Table(readBenchmarkOrders).Select("id", "user_id", "status", "amount").
				Where("id >= ?", 1).Order("id ASC").Limit(256).Find(&rows).Error; err != nil {
				b.Fatal(err)
			}
			if len(rows) != 256 {
				b.Fatalf("unexpected GORM SELECT row count %d", len(rows))
			}
		}
	})
}

func BenchmarkORMReadJoinAggregate(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, _ *sql.DB, ctx context.Context) {
		query := readBenchmarkJoinAggregateQuery(db)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []readBenchmarkAggregate
			if err := db.FindContext(ctx, query, &rows); err != nil {
				b.Fatal(err)
			}
			if len(rows) != 6 {
				b.Fatalf("unexpected ORM aggregate row count %d", len(rows))
			}
		}
	})
}

func BenchmarkGORMReadJoinAggregate(b *testing.B) {
	benchmarkReadGORMTarget(b, func(b *testing.B, db *gorm.DB, _ *sql.DB) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []gormReadBenchmarkAggregate
			if err := db.Table(readBenchmarkOrders+" AS o").
				Select("u.region, COUNT(*) AS order_count, SUM(o.amount) AS total").
				Joins("JOIN "+readBenchmarkUsers+" AS u ON u.id = o.user_id").
				Where("o.status = ?", "paid").Group("u.region").Order("u.region ASC").Find(&rows).Error; err != nil {
				b.Fatal(err)
			}
			if len(rows) != 6 {
				b.Fatalf("unexpected GORM aggregate row count %d", len(rows))
			}
		}
	})
}

func BenchmarkSQLReadJoinAggregate(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		query := readBenchmarkJoinAggregateQuery(db)
		statement, args, err := query.BuildSelect()
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			rows, err := sqlDB.QueryContext(ctx, statement, args...)
			if err != nil {
				b.Fatal(err)
			}
			count := 0
			for rows.Next() {
				var region string
				var orderCount, total int64
				if err := rows.Scan(&region, &orderCount, &total); err != nil {
					rows.Close()
					b.Fatal(err)
				}
				count++
			}
			if err := rows.Close(); err != nil {
				b.Fatal(err)
			}
			if err := rows.Err(); err != nil {
				b.Fatal(err)
			}
			if count != 6 {
				b.Fatalf("unexpected SQL aggregate row count %d", count)
			}
		}
	})
}

func BenchmarkORMReadExists(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, _ *sql.DB, ctx context.Context) {
		query := readBenchmarkExistsQuery(db)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []readBenchmarkUser
			if err := db.FindContext(ctx, query, &rows); err != nil {
				b.Fatal(err)
			}
			if len(rows) != 48 {
				b.Fatalf("unexpected ORM EXISTS row count %d", len(rows))
			}
		}
	})
}

func BenchmarkGORMReadExists(b *testing.B) {
	benchmarkReadGORMTarget(b, func(b *testing.B, db *gorm.DB, _ *sql.DB) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var rows []gormReadBenchmarkUser
			paidOrder := db.Table(readBenchmarkOrders+" AS o").Select("1").
				Where("o.user_id = u.id").Where("o.status = ?", "paid")
			if err := db.Table(readBenchmarkUsers+" AS u").Select("u.id", "u.region").
				Where("EXISTS (?)", paidOrder).Order("u.id ASC").Find(&rows).Error; err != nil {
				b.Fatal(err)
			}
			if len(rows) != 48 {
				b.Fatalf("unexpected GORM EXISTS row count %d", len(rows))
			}
		}
	})
}

func BenchmarkSQLReadExists(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		query := readBenchmarkExistsQuery(db)
		statement, args, err := query.BuildSelect()
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			rows, err := sqlDB.QueryContext(ctx, statement, args...)
			if err != nil {
				b.Fatal(err)
			}
			count := 0
			for rows.Next() {
				var id int
				var region string
				if err := rows.Scan(&id, &region); err != nil {
					rows.Close()
					b.Fatal(err)
				}
				count++
			}
			if err := rows.Close(); err != nil {
				b.Fatal(err)
			}
			if err := rows.Err(); err != nil {
				b.Fatal(err)
			}
			if count != 48 {
				b.Fatalf("unexpected SQL EXISTS row count %d", count)
			}
		}
	})
}

func BenchmarkORMReadCount(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, _ *sql.DB, ctx context.Context) {
		query := db.NewQuery().Table(readBenchmarkOrders).Where(orm.Eq("status", "paid"))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			count, err := db.CountContext(ctx, query)
			if err != nil {
				b.Fatal(err)
			}
			if count != 768 {
				b.Fatalf("unexpected ORM count %d", count)
			}
		}
	})
}

func BenchmarkGORMReadCount(b *testing.B) {
	benchmarkReadGORMTarget(b, func(b *testing.B, db *gorm.DB, _ *sql.DB) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var count int64
			if err := db.Table(readBenchmarkOrders).Where("status = ?", "paid").Count(&count).Error; err != nil {
				b.Fatal(err)
			}
			if count != 768 {
				b.Fatalf("unexpected GORM count %d", count)
			}
		}
	})
}

func BenchmarkSQLReadCount(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		query := db.NewQuery().Table(readBenchmarkOrders).Where(orm.Eq("status", "paid"))
		statement, args, err := query.BuildCount()
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var count int64
			if err := sqlDB.QueryRowContext(ctx, statement, args...).Scan(&count); err != nil {
				b.Fatal(err)
			}
			if count != 768 {
				b.Fatalf("unexpected SQL count %d", count)
			}
		}
	})
}

func BenchmarkORMReadPluck(b *testing.B) {
	benchmarkReadORMTarget(b, func(b *testing.B, db *orm.DB, _ *sql.DB, ctx context.Context) {
		query := db.NewQuery().Table(readBenchmarkOrders).Where(orm.Eq("status", "paid")).OrderBy("id", orm.Asc).Limit(256)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var ids []int
			if err := db.PluckContext(ctx, query, "id", &ids); err != nil {
				b.Fatal(err)
			}
			if len(ids) != 256 {
				b.Fatalf("unexpected ORM pluck count %d", len(ids))
			}
		}
	})
}

func BenchmarkGORMReadPluck(b *testing.B) {
	benchmarkReadGORMTarget(b, func(b *testing.B, db *gorm.DB, _ *sql.DB) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var ids []int
			if err := db.Table(readBenchmarkOrders).Where("status = ?", "paid").Order("id ASC").Limit(256).Pluck("id", &ids).Error; err != nil {
				b.Fatal(err)
			}
			if len(ids) != 256 {
				b.Fatalf("unexpected GORM pluck count %d", len(ids))
			}
		}
	})
}

func BenchmarkORMReadSelect256Parallel(b *testing.B) {
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, sqlDB, ctx := openExecutionBenchmarkWithPool(b, target, 8)
			prepareReadBenchmarkData(b, db, sqlDB, ctx)
			query := readBenchmarkRangeQuery(db)

			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					var rows []readBenchmarkOrder
					if err := db.FindContext(ctx, query, &rows); err != nil {
						b.Error(err)
						continue
					}
					if len(rows) != 256 {
						b.Errorf("unexpected ORM parallel SELECT row count %d", len(rows))
					}
				}
			})
		})
	}
}

func BenchmarkGORMReadSelect256Parallel(b *testing.B) {
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			ormDB, sqlDB, ctx := openExecutionBenchmarkWithPool(b, target, 8)
			prepareReadBenchmarkData(b, ormDB, sqlDB, ctx)
			gormDB, _ := openGORMBenchmarkWithPool(b, target, 8)

			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					var rows []gormReadBenchmarkOrder
					if err := gormDB.Table(readBenchmarkOrders).Select("id", "user_id", "status", "amount").
						Where("id >= ?", 1).Order("id ASC").Limit(256).Find(&rows).Error; err != nil {
						b.Error(err)
						continue
					}
					if len(rows) != 256 {
						b.Errorf("unexpected GORM parallel SELECT row count %d", len(rows))
					}
				}
			})
		})
	}
}
