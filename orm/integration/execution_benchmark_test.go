package integration_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// executionBenchmarkModel isolates the cost of the ORM's reflection mapping
// from the lower-level QueryRow benchmark.
type executionBenchmarkModel struct {
	ID    int    `lorm:"column:id"`
	Note  string `lorm:"column:note"`
	Score int    `lorm:"column:score"`
}

type executionBenchmarkTarget struct {
	name   string
	driver string
	env    string
	d      orm.Dialect
}

type benchmarkTraceLogger struct{}

func (benchmarkTraceLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	_, _ = fc()
}

type benchmarkExecutionPlugin struct{}

func (benchmarkExecutionPlugin) Name() string { return "benchmark-execution" }

func (benchmarkExecutionPlugin) BeforeExecute(_ context.Context, event *orm.ExecutionEvent) error {
	_, _ = event.SQL, event.Kind
	_ = len(event.Args)
	return nil
}

func (benchmarkExecutionPlugin) AfterExecute(_ context.Context, event *orm.ExecutionEvent, _ error) error {
	_, _ = event.SQL, event.Kind
	_ = len(event.Args)
	return nil
}

func executionBenchmarkTargets() []executionBenchmarkTarget {
	return []executionBenchmarkTarget{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres-pgx", driver: "pgx", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
		{name: "mariadb", driver: "mysql", env: "ORM_MARIADB_DSN", d: mariadb.Dialect{}},
	}
}

func openExecutionBenchmark(t *testing.B, target executionBenchmarkTarget) (*orm.DB, *sql.DB, context.Context) {
	return openExecutionBenchmarkWithPool(t, target, 1)
}

func openExecutionBenchmarkWithPool(t *testing.B, target executionBenchmarkTarget, maxOpen int) (*orm.DB, *sql.DB, context.Context) {
	return openExecutionBenchmarkWithOptions(t, target, maxOpen, nil)
}

func openExecutionBenchmarkWithOptions(t *testing.B, target executionBenchmarkTarget, maxOpen int, trace orm.TraceLogger, plugins ...orm.Plugin) (*orm.DB, *sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv(target.env)
	if dsn == "" {
		t.Skipf("set %s to run the %s execution benchmark", target.env, target.name)
	}
	ctx := context.Background()
	ormDB, err := orm.Open(ctx, orm.Config{
		Driver:       target.driver,
		DSN:          dsn,
		Dialect:      target.d,
		Logger:       trace,
		Plugins:      plugins,
		MaxOpenConns: maxOpen,
		MaxIdleConns: maxOpen,
	})
	if err != nil {
		t.Fatalf("open %s: %v", target.name, err)
	}
	sqlDB, err := ormDB.DB()
	if err != nil {
		ormDB.Close()
		t.Fatalf("underlying %s pool: %v", target.name, err)
	}
	const table = "orm_execution_benchmark"
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
		ormDB.Close()
		t.Fatalf("drop %s benchmark table: %v", target.name, err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
		ormDB.Close()
		t.Fatalf("create %s benchmark table: %v", target.name, err)
	}
	// Seed through the structured API so placeholder syntax remains portable.
	insert := ormDB.NewQuery().Table(table)
	if _, err := ormDB.ExecInsertContext(ctx, insert, map[string]any{"id": 1, "note": "benchmark", "score": 42}); err != nil {
		ormDB.Close()
		t.Fatalf("seed %s benchmark table: %v", target.name, err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
		_ = ormDB.Close()
	})
	return ormDB, sqlDB, ctx
}

func benchmarkExecutionTarget(b *testing.B, fn func(*testing.B, executionBenchmarkTarget, *orm.DB, *sql.DB, context.Context)) {
	b.Helper()
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			ormDB, sqlDB, ctx := openExecutionBenchmark(b, target)
			fn(b, target, ormDB, sqlDB, ctx)
		})
	}
}

func BenchmarkORMQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, _ *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			row, err := db.QueryRowContext(ctx, q)
			if err != nil {
				b.Fatal(err)
			}
			var got executionBenchmarkModel
			if err := row.Scan(&got.ID, &got.Note, &got.Score); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkSQLQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		query, args, err := q.BuildSelect()
		if err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var id, score int
			var note string
			if err := sqlDB.QueryRowContext(ctx, query, args...).Scan(&id, &note, &score); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMFindStruct(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, _ *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var got executionBenchmarkModel
			if err := db.FindContext(ctx, q, &got); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMBatchQuery32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		seed := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range seed {
			ids[i] = i + 1
			seed[i] = map[string]any{"id": ids[i], "note": "orm-seed", "score": i}
		}
		if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, q, seed...); err != nil {
			b.Fatal(err)
		}
		query := q.Select("id", "note", "score").Where(orm.In("id", ids))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			rows, err := db.QueryContext(ctx, query)
			if err != nil {
				b.Fatal(err)
			}
			var id, score int
			var note string
			count := 0
			for rows.Next() {
				count++
				if err := rows.Scan(&id, &note, &score); err != nil {
					rows.Close()
					b.Fatal(err)
				}
			}
			if err := rows.Close(); err != nil {
				b.Fatal(err)
			}
			if err := rows.Err(); err != nil {
				b.Fatal(err)
			}
			if count != 32 {
				b.Fatalf("unexpected ORM batch row count %d", count)
			}
		}
	})
}

func BenchmarkORMBatchFindStruct32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		seed := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range seed {
			ids[i] = i + 1
			seed[i] = map[string]any{"id": ids[i], "note": "orm-seed", "score": i}
		}
		if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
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
			if len(got) != 32 {
				b.Fatalf("unexpected ORM mapped batch row count %d", len(got))
			}
		}
	})
}

func BenchmarkORMBatchInsert32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		rows := make([]map[string]any, 32)
		for i := range rows {
			rows[i] = map[string]any{
				"id":    i + 1,
				"note":  "batch",
				"score": i,
			}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if _, err := db.ExecInsertContext(ctx, q, rows...); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMBatchUpdate32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		rows := make([]map[string]any, 32)
		ids := make([]int, 32)
		for i := range rows {
			ids[i] = i + 1
			rows[i] = map[string]any{"id": ids[i], "note": "update", "score": i}
		}
		if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
			b.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, q, rows...); err != nil {
			b.Fatal(err)
		}
		updateQuery := q.Where(orm.In("id", ids))
		values := map[string]any{"score": 42}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := db.ExecUpdateContext(ctx, updateQuery, values); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMPreparedBatchInsert32(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark")
		rows := make([]map[string]any, 32)
		args := make([]any, 0, len(rows)*3)
		for i := range rows {
			id := i + 1
			rows[i] = map[string]any{"id": id, "note": "prepared-batch", "score": i}
			args = append(args, id, "prepared-batch", i)
		}
		prepared, err := db.PrepareInsertContext(ctx, q, rows...)
		if err != nil {
			b.Fatal(err)
		}
		defer prepared.Close()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			if _, err := sqlDB.ExecContext(ctx, "DELETE FROM orm_execution_benchmark"); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
			if _, err := prepared.ExecContext(ctx, args...); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkPreparedSQLQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		query, args, err := q.BuildSelect()
		if err != nil {
			b.Fatal(err)
		}
		stmt, err := sqlDB.PrepareContext(ctx, query)
		if err != nil {
			b.Fatal(err)
		}
		defer stmt.Close()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			var id, score int
			var note string
			if err := stmt.QueryRowContext(ctx, args...).Scan(&id, &note, &score); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMPreparedQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, _ *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		prepared, err := db.PrepareContext(ctx, q)
		if err != nil {
			b.Fatal(err)
		}
		defer prepared.Close()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			row, err := prepared.QueryRowContext(ctx, 1)
			if err != nil {
				b.Fatal(err)
			}
			var got executionBenchmarkModel
			if err := row.Scan(&got.ID, &got.Note, &got.Score); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMPrepareEachQueryRow(b *testing.B) {
	benchmarkExecutionTarget(b, func(b *testing.B, _ executionBenchmarkTarget, db *orm.DB, _ *sql.DB, ctx context.Context) {
		q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			prepared, err := db.PrepareContext(ctx, q)
			if err != nil {
				b.Fatal(err)
			}
			row, err := prepared.QueryRowContext(ctx, 1)
			if err != nil {
				prepared.Close()
				b.Fatal(err)
			}
			var got executionBenchmarkModel
			if err := row.Scan(&got.ID, &got.Note, &got.Score); err != nil {
				prepared.Close()
				b.Fatal(err)
			}
			if err := prepared.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkORMQueryRowParallel(b *testing.B) {
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, _, ctx := openExecutionBenchmarkWithPool(b, target, 8)
			q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					row, err := db.QueryRowContext(ctx, q)
					if err != nil {
						b.Error(err)
						continue
					}
					var got executionBenchmarkModel
					if err := row.Scan(&got.ID, &got.Note, &got.Score); err != nil {
						b.Error(err)
					}
				}
			})
		})
	}
}

func benchmarkORMQueryRowConfigured(b *testing.B, trace orm.TraceLogger, plugins ...orm.Plugin) {
	b.Helper()
	for _, target := range executionBenchmarkTargets() {
		b.Run(target.name, func(b *testing.B) {
			db, _, ctx := openExecutionBenchmarkWithOptions(b, target, 1, trace, plugins...)
			q := db.NewQuery().Table("orm_execution_benchmark").Select("id", "note", "score").Where(orm.Eq("id", 1))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				row, err := db.QueryRowContext(ctx, q)
				if err != nil {
					b.Fatal(err)
				}
				var got executionBenchmarkModel
				if err := row.Scan(&got.ID, &got.Note, &got.Score); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkORMQueryRowLogger(b *testing.B) {
	benchmarkORMQueryRowConfigured(b, benchmarkTraceLogger{})
}

func BenchmarkORMQueryRowPlugin(b *testing.B) {
	benchmarkORMQueryRowConfigured(b, nil, benchmarkExecutionPlugin{})
}

func BenchmarkORMQueryRowLoggerPlugin(b *testing.B) {
	benchmarkORMQueryRowConfigured(b, benchmarkTraceLogger{}, benchmarkExecutionPlugin{})
}
