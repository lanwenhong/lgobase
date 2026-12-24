package integration_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	ormpostgres "github.com/lanwenhong/lgobase/orm/dialect/postgres"
	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openGORMBenchmark(t *testing.B, target executionBenchmarkTarget) (*gorm.DB, *sql.DB) {
	return openGORMBenchmarkWithPool(t, target, 1)
}

func openGORMBenchmarkWithPool(t *testing.B, target executionBenchmarkTarget, maxOpen int) (*gorm.DB, *sql.DB) {
	t.Helper()
	dsn := os.Getenv(target.env)
	if dsn == "" {
		t.Skipf("set %s to run the %s GORM comparison benchmark", target.env, target.name)
	}
	var dialector gorm.Dialector
	if target.driver == "postgres" || target.driver == "pgx" {
		dialector = gormpostgres.Open(dsn)
	} else {
		dialector = gormmysql.Open(dsn)
	}
	gormDB, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open GORM %s: %v", target.name, err)
	}
	sqlDB, err := gormDB.DB()
	if err != nil {
		t.Fatalf("underlying GORM %s pool: %v", target.name, err)
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxOpen)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return gormDB, sqlDB
}

func postgresPGXBenchmarkTarget() executionBenchmarkTarget {
	return executionBenchmarkTarget{name: "postgres-pgx", driver: "pgx", env: "ORM_POSTGRES_DSN", d: ormpostgres.Dialect{}}
}

func benchmarkComparisonTarget(b *testing.B, target executionBenchmarkTarget, fn func(*testing.B, executionBenchmarkTarget, *orm.DB, *sql.DB, context.Context)) {
	b.Helper()
	b.Run(target.name, func(b *testing.B) {
		ormDB, sqlDB, ctx := openExecutionBenchmark(b, target)
		fn(b, target, ormDB, sqlDB, ctx)
	})
}

func BenchmarkGORMQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, _ *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got executionBenchmarkModel
			if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").Where("id = ?", 1).Take(&got).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMRawQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, _ *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got executionBenchmarkModel
			if err := gormDB.Raw("SELECT id, note, score FROM orm_execution_benchmark WHERE id = ?", 1).Scan(&got).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMFindStruct(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, _ *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got executionBenchmarkModel
			if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").Where("id = ?", 1).Find(&got).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMBatchQuery32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, _ *sql.DB, _ context.Context) {
		gormDB, sqlDB := openGORMBenchmark(b, target)
		if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		seed := make([]gormExecutionBenchmarkRow, 32)
		for i := range seed {
			seed[i] = gormExecutionBenchmarkRow{ID: i + 1, Note: "gorm-seed", Score: i}
		}
		if err := gormDB.Table("orm_execution_benchmark").CreateInBatches(&seed, 32).Error; err != nil {
			b.Fatal(err)
		}
		ids := make([]int, 32)
		for i := range ids {
			ids[i] = i + 1
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got []executionBenchmarkModel
			if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").Where("id IN ?", ids).Find(&got).Error; err != nil {
				b.Fatal(err)
			}
			if len(got) != 32 {
				b.Fatalf("unexpected GORM batch row count %d", len(got))
			}
		}
	})
}

func BenchmarkGORMBatchFindStruct32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		rows := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range rows {
			ids[i] = i + 1
			rows[i] = map[string]any{"id": ids[i], "note": "orm-seed", "score": i}
		}
		if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if err := gormDB.Table("orm_execution_benchmark").Create(&rows).Error; err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got []executionBenchmarkModel
			if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").
				Where("id IN ?", ids).Find(&got).Error; err != nil {
				b.Fatal(err)
			}
			if len(got) != 32 {
				b.Fatalf("unexpected GORM mapped batch row count %d", len(got))
			}
		}
	})
}

type gormExecutionBenchmarkRow struct {
	ID    int    `gorm:"column:id"`
	Note  string `gorm:"column:note"`
	Score int    `gorm:"column:score"`
}

func BenchmarkGORMBatchInsert32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, sqlDB *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		rows := make([]gormExecutionBenchmarkRow, 32)
		for i := range rows {
			rows[i] = gormExecutionBenchmarkRow{ID: i + 1, Note: "gorm-batch", Score: i}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if err := gormDB.Table("orm_execution_benchmark").CreateInBatches(&rows, 32).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMBatchUpdate32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		gormDB, _ := openGORMBenchmark(b, target)
		rows := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range rows {
			ids[i] = i + 1
			rows[i] = map[string]any{"id": ids[i], "note": "update", "score": i}
		}
		if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if err := gormDB.Table("orm_execution_benchmark").Create(&rows).Error; err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := gormDB.Table("orm_execution_benchmark").Where("id IN ?", ids).
				Updates(map[string]any{"score": 42}).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMQueryRowParallel(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, _ *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmarkWithPool(b, target, 8)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				var got executionBenchmarkModel
				if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").Where("id = ?", 1).Take(&got).Error; err != nil {
					b.Error(err)
				}
			}
		})
	})
}

func BenchmarkORMBatchInsert32PGX(b *testing.B) {
	benchmarkComparisonTarget(b, postgresPGXBenchmarkTarget(), func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		rows := make([]map[string]any, 32)
		for i := range rows {
			rows[i] = map[string]any{"id": i + 1, "note": "pgx-orm", "score": i}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if _, err := db.ExecInsertContext(ctx, q, rows...); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMBatchInsert32PGX(b *testing.B) {
	benchmarkComparisonTarget(b, postgresPGXBenchmarkTarget(), func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, sqlDB *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmarkWithPool(b, target, 1)
		rows := make([]gormExecutionBenchmarkRow, 32)
		for i := range rows {
			rows[i] = gormExecutionBenchmarkRow{ID: i + 1, Note: "pgx-gorm", Score: i}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if err := gormDB.Table("orm_execution_benchmark").CreateInBatches(&rows, 32).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMBatchFindStruct32PGX(b *testing.B) {
	benchmarkComparisonTarget(b, postgresPGXBenchmarkTarget(), func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		seed := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range seed {
			ids[i] = i + 1
			seed[i] = map[string]any{"id": ids[i], "note": "pgx-seed", "score": i}
		}
		if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, q, seed...); err != nil {
			b.Fatal(err)
		}
		query := q.Select("id", "note", "score").Where(orm.In("id", ids))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got []executionBenchmarkModel
			if err := db.FindContext(ctx, query, &got); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkGORMBatchFindStruct32PGX(b *testing.B) {
	benchmarkComparisonTarget(b, postgresPGXBenchmarkTarget(), func(b *testing.B, target executionBenchmarkTarget, _ *orm.DB, sqlDB *sql.DB, _ context.Context) {
		gormDB, _ := openGORMBenchmarkWithPool(b, target, 1)
		seed := make([]gormExecutionBenchmarkRow, 32)
		for i := range seed {
			seed[i] = gormExecutionBenchmarkRow{ID: i + 1, Note: "pgx-seed", Score: i}
		}
		if _, err := sqlDB.Exec("DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if err := gormDB.Table("orm_execution_benchmark").CreateInBatches(&seed, 32).Error; err != nil {
			b.Fatal(err)
		}
		ids := make([]int, 32)
		for i := range ids {
			ids[i] = i + 1
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got []executionBenchmarkModel
			if err := gormDB.Table("orm_execution_benchmark").Select("id", "note", "score").Where("id IN ?", ids).Find(&got).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
}
