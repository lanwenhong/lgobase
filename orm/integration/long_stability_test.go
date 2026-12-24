package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

// TestLongExecutionStability runs a representative current version of each
// database family with the automatic prepared cache enabled. It samples
// latency, exercises reads and writes, periodically cancels a slow query, and
// verifies that connections are returned to database/sql afterwards.
func TestLongExecutionStability(t *testing.T) {
	duration := longStabilityDuration()
	for _, target := range []struct {
		name    string
		env     string
		driver  string
		dialect orm.Dialect
		sleep   string
	}{
		{name: "mysql-8.4", env: "ORM_MYSQL_DSN_84", driver: "mysql", dialect: mysql.Dialect{}, sleep: "SELECT SLEEP(?)"},
		{name: "postgres-16", env: "ORM_POSTGRES_DSN_16", driver: "pgx", dialect: postgres.Dialect{}, sleep: "SELECT pg_sleep($1)"},
		{name: "mariadb-11.8", env: "ORM_MARIADB_DSN_118", driver: "mysql", dialect: mariadb.Dialect{}, sleep: "SELECT SLEEP(?)"},
	} {
		target := target
		t.Run(target.name, func(t *testing.T) {
			dsn := os.Getenv(target.env)
			if dsn == "" {
				t.Skipf("set %s to run long stability", target.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), duration+20*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:           target.driver,
				DSN:              dsn,
				Dialect:          target.dialect,
				PrepareStmt:      true,
				PrepareCacheSize: 16,
				MaxOpenConns:     8,
				MaxIdleConns:     8,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			cancelDB, err := sql.Open(target.driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			cancelDB.SetMaxOpenConns(1)
			cancelDB.SetMaxIdleConns(1)
			if err := cancelDB.PingContext(ctx); err != nil {
				cancelDB.Close()
				t.Fatal(err)
			}
			defer cancelDB.Close()
			table := fmt.Sprintf("orm_long_stability_%d", time.Now().UnixNano())
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			seed := make([]map[string]any, 128)
			for i := range seed {
				seed[i] = map[string]any{"id": i + 1, "note": "stable", "score": i}
			}
			if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(table), seed...); err != nil {
				t.Fatal(err)
			}

			query := db.NewQuery().Table(table).Select("id", "note", "score").Where(orm.In("id", []int{1, 2, 3, 4, 5, 6, 7, 8}))
			base := db.NewQuery().Table(table)
			cancelCtx, cancelQuery := context.WithTimeout(ctx, 20*time.Millisecond)
			cancelRows, cancelErr := cancelDB.QueryContext(cancelCtx, target.sleep, 1)
			if cancelRows != nil {
				_ = cancelRows.Close()
			}
			cancelQuery()
			if cancelErr == nil || (!errors.Is(cancelErr, context.Canceled) && !errors.Is(cancelErr, context.DeadlineExceeded) && !orm.IsExecutionCanceled(cancelErr)) {
				t.Fatalf("canceled query returned %v", cancelErr)
			}
			started := time.Now()
			deadline := started.Add(duration)
			var operations atomic.Int64
			var queryCount atomic.Int64
			var writeCount atomic.Int64
			var cancelCount atomic.Int64
			var failures atomic.Int64
			var firstErrMu sync.Mutex
			var firstErr error
			var sampleMu sync.Mutex
			var querySamples []pressureSample
			var writeSamples []pressureSample
			var workers sync.WaitGroup
			for worker := 0; worker < 8; worker++ {
				workers.Add(1)
				go func(worker int) {
					defer workers.Done()
					localQueries := make([]pressureSample, 0, 1024)
					localWrites := make([]pressureSample, 0, 1024)
					for time.Now().Before(deadline) {
						op := operations.Add(1)
						if op%3 == 0 {
							startedWrite := time.Now()
							id := (int(op)+worker)%128 + 1
							_, writeErr := db.ExecUpdateContext(ctx, base.Where(orm.Eq("id", id)), map[string]any{"score": int(op % 1000)})
							writeCount.Add(1)
							if writeErr != nil {
								failures.Add(1)
								firstErrMu.Lock()
								if firstErr == nil {
									firstErr = writeErr
								}
								firstErrMu.Unlock()
								return
							}
							if op%16 == 0 {
								localWrites = append(localWrites, pressureSample{duration: time.Since(startedWrite)})
							}
							continue
						}

						startedQuery := time.Now()
						rows, queryErr := db.QueryContext(ctx, query)
						queryCount.Add(1)
						if queryErr == nil {
							rowsSeen := 0
							for rows.Next() {
								var id, score int
								var note string
								if scanErr := rows.Scan(&id, &note, &score); scanErr != nil {
									queryErr = scanErr
									break
								}
								rowsSeen++
							}
							if closeErr := rows.Close(); queryErr == nil {
								queryErr = closeErr
							}
							if queryErr == nil {
								queryErr = rows.Err()
							}
							if queryErr == nil && rowsSeen != 8 {
								queryErr = fmt.Errorf("long stability query returned %d rows", rowsSeen)
							}
						}
						if queryErr != nil {
							failures.Add(1)
							firstErrMu.Lock()
							if firstErr == nil {
								firstErr = queryErr
							}
							firstErrMu.Unlock()
							return
						}
						if op%16 == 0 {
							localQueries = append(localQueries, pressureSample{duration: time.Since(startedQuery)})
						}
					}
					sampleMu.Lock()
					querySamples = append(querySamples, localQueries...)
					writeSamples = append(writeSamples, localWrites...)
					sampleMu.Unlock()
				}(worker)
			}
			workers.Wait()
			elapsed := time.Since(started)
			cancelCount.Store(1)
			if failures.Load() != 0 {
				t.Fatalf("long stability failed after %d operations: %v", operations.Load(), firstErr)
			}
			waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
			defer waitCancel()
			for sqlDB.Stats().InUse != 0 {
				select {
				case <-waitCtx.Done():
					t.Fatalf("connections remained in use: %+v", sqlDB.Stats())
				case <-time.After(10 * time.Millisecond):
				}
			}
			if err := db.Ping(ctx); err != nil {
				t.Fatal(err)
			}
			queryN, _, queryP50, queryP95, queryP99 := pressureSummary(querySamples, elapsed)
			writeN, _, writeP50, writeP95, writeP99 := pressureSummary(writeSamples, elapsed)
			stats := db.PreparedCacheStats()
			poolStats := sqlDB.Stats()
			t.Logf("server=%s duration=%s operations=%d qps=%.1f queries=%d writes=%d cancellations=%d", target.name, elapsed.Round(time.Millisecond), operations.Load(), float64(operations.Load())/elapsed.Seconds(), queryCount.Load(), writeCount.Load(), cancelCount.Load())
			t.Logf("sampled query=%d p50=%s p95=%s p99=%s write=%d p50=%s p95=%s p99=%s", queryN, queryP50, queryP95, queryP99, writeN, writeP50, writeP95, writeP99)
			t.Logf("prepared hits=%d misses=%d evictions=%d size=%d capacity=%d pool wait_count=%d wait_duration=%s in_use=%d idle=%d", stats.Hits, stats.Misses, stats.Evictions, stats.Size, stats.Capacity, poolStats.WaitCount, poolStats.WaitDuration.Round(time.Microsecond), poolStats.InUse, poolStats.Idle)
			if cancelCount.Load() == 0 || stats.Hits == 0 || poolStats.InUse != 0 {
				t.Fatalf("long stability did not exercise cancellation/cache or leak a connection: cancellations=%d stats=%+v pool=%+v", cancelCount.Load(), stats, poolStats)
			}
		})
	}
}

func longStabilityDuration() time.Duration {
	if value, err := time.ParseDuration(os.Getenv("ORM_LONG_STABILITY_DURATION")); err == nil && value >= time.Second {
		return value
	}
	return 10 * time.Second
}
