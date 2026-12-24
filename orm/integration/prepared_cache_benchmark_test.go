package integration_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const preparedCacheBenchmarkTable = "orm_prepared_cache_benchmark"

func openPreparedCacheORMBenchmark(b *testing.B, target executionBenchmarkTarget, prepared bool) (*orm.DB, context.Context) {
	b.Helper()
	dsn := os.Getenv(target.env)
	if dsn == "" {
		b.Skipf("set %s to run the %s prepared cache benchmark", target.env, target.name)
	}
	ctx := context.Background()
	db, err := orm.Open(ctx, orm.Config{
		Driver:       target.driver,
		DSN:          dsn,
		Dialect:      target.d,
		PrepareStmt:  prepared,
		MaxOpenConns: 1,
		MaxIdleConns: 1,
	})
	if err != nil {
		b.Fatalf("open ORM %s: %v", target.name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		db.Close()
		b.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+preparedCacheBenchmarkTable); err != nil {
		db.Close()
		b.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+preparedCacheBenchmarkTable+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
		db.Close()
		b.Fatal(err)
	}
	if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(preparedCacheBenchmarkTable), map[string]any{
		"id": 1, "note": "prepared-cache", "score": 42,
	}); err != nil {
		db.Close()
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+preparedCacheBenchmarkTable)
		_ = db.Close()
	})
	return db, ctx
}

func openPreparedCacheGORMBenchmark(b *testing.B, target executionBenchmarkTarget, prepared bool) (*gorm.DB, *sql.DB) {
	b.Helper()
	dsn := os.Getenv(target.env)
	if dsn == "" {
		b.Skipf("set %s to run the %s GORM prepared cache benchmark", target.env, target.name)
	}
	var dialector gorm.Dialector
	if target.driver == "pgx" || target.driver == "postgres" {
		dialector = gormpostgres.Open(dsn)
	} else {
		dialector = gormmysql.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger:      logger.Default.LogMode(logger.Silent),
		PrepareStmt: prepared,
	})
	if err != nil {
		b.Fatalf("open GORM %s: %v", target.name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if _, err := sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+preparedCacheBenchmarkTable); err != nil {
		sqlDB.Close()
		b.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(context.Background(), "CREATE TABLE "+preparedCacheBenchmarkTable+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
		sqlDB.Close()
		b.Fatal(err)
	}
	placeholders := "?, ?, ?"
	if target.driver == "pgx" || target.driver == "postgres" {
		placeholders = "$1, $2, $3"
	}
	if _, err := sqlDB.ExecContext(context.Background(), "INSERT INTO "+preparedCacheBenchmarkTable+" (id, note, score) VALUES ("+placeholders+")", 1, "prepared-cache", 42); err != nil {
		sqlDB.Close()
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+preparedCacheBenchmarkTable)
		_ = sqlDB.Close()
	})
	return db, sqlDB
}

func benchmarkPreparedCacheORM(b *testing.B, prepared bool) {
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, ctx := openPreparedCacheORMBenchmark(b, target, prepared)
			query := db.NewQuery().Table(preparedCacheBenchmarkTable).Select("id", "note", "score").Where(orm.Eq("id", 1))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var got executionBenchmarkModel
				if err := db.FindContext(ctx, query, &got); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func benchmarkPreparedCacheGORM(b *testing.B, prepared bool) {
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, _ := openPreparedCacheGORMBenchmark(b, target, prepared)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var got executionBenchmarkModel
				if err := db.Table(preparedCacheBenchmarkTable).Select("id", "note", "score").Where("id = ?", 1).Take(&got).Error; err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkORMDefaultPreparedCache(b *testing.B) { benchmarkPreparedCacheORM(b, false) }

func BenchmarkORMAutoPreparedCache(b *testing.B) { benchmarkPreparedCacheORM(b, true) }

func BenchmarkGORMDefaultPreparedCache(b *testing.B) { benchmarkPreparedCacheGORM(b, false) }

func BenchmarkGORMAutoPreparedCache(b *testing.B) { benchmarkPreparedCacheGORM(b, true) }
