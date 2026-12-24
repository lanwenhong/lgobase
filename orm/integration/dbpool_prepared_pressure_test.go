package integration_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/dbenc"
	"github.com/lanwenhong/lgobase/dbpool"
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

const defaultPreparedPressureDuration = 5 * time.Second

// TestDbpoolPreparedPressureDualDatabase keeps the dbpool -> ORM ->
// database/sql path under concurrent load. It deliberately uses two stable
// query shapes so the bounded cache is exercised without putting values into
// SQL text. Set ORM_PREPARED_PRESSURE_DURATION to run a longer soak.
func TestDbpoolPreparedPressureDualDatabase(t *testing.T) {
	duration := preparedPressureDuration()
	for _, target := range []struct {
		name   string
		env    string
		driver string
		d      orm.Dialect
	}{
		{name: "mysql", env: "ORM_MYSQL_DSN", driver: "mysql", d: mysql.Dialect{}},
		{name: "postgres", env: "ORM_POSTGRES_DSN", driver: "postgres", d: postgres.Dialect{}},
		{name: "mariadb", env: "ORM_MARIADB_DSN", driver: "mariadb", d: mariadb.Dialect{}},
	} {
		t.Run(target.name, func(t *testing.T) {
			dsn := os.Getenv(target.env)
			if dsn == "" {
				t.Skipf("set %s to run dbpool prepared pressure", target.env)
			}
			ini, err := dbpoolPreparedINI(target.name, target.driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			path := t.TempDir() + "/db.ini"
			if err := os.WriteFile(path, []byte(ini), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), duration+20*time.Second)
			defer cancel()
			conf := dbenc.DbConfNew(ctx, path)
			pool := dbpool.DbpoolNew(conf)
			// Pressure output is reported by this test. Disable the legacy SQL
			// logger so the large number of successful iterations does not flood stdout.
			pool.Logobj = nil
			if err := pool.Add(ctx, target.name, "qfconf://"+target.name+"?maxopen=8&maxidle=8", dbpool.USE_LGOORM); err != nil {
				t.Fatal(err)
			}
			db := pool.LgoPools[target.name]
			if db == nil {
				t.Fatal("LGO ORM pool was not registered")
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			table := "orm_dbpool_prepared_pressure_" + target.name
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 64; i++ {
				if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(table), map[string]any{
					"id": i, "note": "prepared-pressure", "score": i * 2,
				}); err != nil {
					t.Fatal(err)
				}
			}

			beforePool := sqlDB.Stats()
			var beforeMemory runtime.MemStats
			runtime.ReadMemStats(&beforeMemory)
			started := time.Now()
			var queries atomic.Int64
			var failures atomic.Int64
			var firstErrMu sync.Mutex
			var firstErr error
			var latencyMu sync.Mutex
			var latencies []time.Duration
			deadline := started.Add(duration)
			var workers sync.WaitGroup
			for worker := 0; worker < 8; worker++ {
				workers.Add(1)
				go func(worker int) {
					defer workers.Done()
					localLatencies := make([]time.Duration, 0, 1024)
					for time.Now().Before(deadline) {
						queryStarted := time.Now()
						id := (worker*17+int(queries.Add(1)))%64 + 1
						var query *orm.Query
						if id%2 == 0 {
							query = db.NewQuery().Table(table).Select("id", "note").Where(orm.Eq("id", id))
						} else {
							query = db.NewQuery().Table(table).Select("id", "note", "score").Where(orm.Eq("id", id))
						}
						rows, queryErr := db.QueryContext(ctx, query)
						if queryErr == nil {
							if !rows.Next() {
								queryErr = fmt.Errorf("prepared pressure query returned no row")
							} else if id%2 == 0 {
								var gotID int
								var note string
								queryErr = rows.Scan(&gotID, &note)
							} else {
								var gotID, score int
								var note string
								queryErr = rows.Scan(&gotID, &note, &score)
							}
							if closeErr := rows.Close(); queryErr == nil {
								queryErr = closeErr
							}
							if queryErr == nil {
								queryErr = rows.Err()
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
						localLatencies = append(localLatencies, time.Since(queryStarted))
					}
					latencyMu.Lock()
					latencies = append(latencies, localLatencies...)
					latencyMu.Unlock()
				}(worker)
			}
			workers.Wait()
			elapsed := time.Since(started)
			var afterMemory runtime.MemStats
			runtime.ReadMemStats(&afterMemory)
			afterPool := sqlDB.Stats()
			stats := db.PreparedCacheStats()
			if failures.Load() != 0 {
				t.Fatalf("prepared pressure failed after %d queries: %v", queries.Load(), firstErr)
			}
			if queries.Load() == 0 || stats.Hits == 0 || stats.Misses == 0 {
				t.Fatalf("prepared pressure did not exercise cache: queries=%d stats=%+v", queries.Load(), stats)
			}
			if stats.Size > stats.Capacity || stats.Capacity != 2 {
				t.Fatalf("prepared pressure cache exceeded capacity: %+v", stats)
			}
			sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
			percentile := func(percent int) time.Duration {
				if len(latencies) == 0 {
					return 0
				}
				index := (len(latencies)*percent + 99) / 100
				if index < 1 {
					index = 1
				}
				if index > len(latencies) {
					index = len(latencies)
				}
				return latencies[index-1]
			}
			waitCount := afterPool.WaitCount - beforePool.WaitCount
			t.Logf("server=%s duration=%s queries=%d qps=%.1f p50=%s p95=%s p99=%s errors=%d", target.name, elapsed.Round(time.Millisecond), queries.Load(), float64(queries.Load())/elapsed.Seconds(), percentile(50), percentile(95), percentile(99), failures.Load())
			t.Logf("prepared hits=%d misses=%d evictions=%d size=%d capacity=%d hit_rate=%.2f%%", stats.Hits, stats.Misses, stats.Evictions, stats.Size, stats.Capacity, float64(stats.Hits)*100/float64(stats.Hits+stats.Misses))
			t.Logf("pool wait_count=%d in_use=%d idle=%d total_alloc_delta=%d", waitCount, afterPool.InUse, afterPool.Idle, afterMemory.TotalAlloc-beforeMemory.TotalAlloc)
		})
	}
}

func preparedPressureDuration() time.Duration {
	if value, err := time.ParseDuration(os.Getenv("ORM_PREPARED_PRESSURE_DURATION")); err == nil && value >= 100*time.Millisecond {
		return value
	}
	return defaultPreparedPressureDuration
}
