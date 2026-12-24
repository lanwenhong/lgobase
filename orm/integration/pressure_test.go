package integration_test

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/metrics"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
)

const defaultPressureDuration = 750 * time.Millisecond

func pressureTestDuration() time.Duration {
	if value, err := time.ParseDuration(os.Getenv("ORM_PRESSURE_DURATION")); err == nil && value >= 100*time.Millisecond {
		return value
	}
	return defaultPressureDuration
}

func pressureCPUSeconds() (user, total float64) {
	samples := []metrics.Sample{
		{Name: "/cpu/classes/user:cpu-seconds"},
		{Name: "/cpu/classes/total:cpu-seconds"},
	}
	metrics.Read(samples)
	return samples[0].Value.Float64(), samples[1].Value.Float64()
}

type pressureSample struct {
	duration time.Duration
	err      error
}

type pressureResult struct {
	query []pressureSample
	write []pressureSample
}

func (r *pressureResult) add(kind string, sample pressureSample) {
	if kind == "query" {
		r.query = append(r.query, sample)
		return
	}
	r.write = append(r.write, sample)
}

func pressureSummary(samples []pressureSample, elapsed time.Duration) (count, failed int, p50, p95, p99 time.Duration) {
	if len(samples) == 0 {
		return 0, 0, 0, 0, 0
	}
	latencies := make([]time.Duration, 0, len(samples))
	for _, sample := range samples {
		count++
		if sample.err != nil {
			failed++
		}
		latencies = append(latencies, sample.duration)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	percentile := func(percent int) time.Duration {
		index := (len(latencies)*percent + 99) / 100
		if index < 1 {
			index = 1
		}
		if index > len(latencies) {
			index = len(latencies)
		}
		return latencies[index-1]
	}
	return count, failed, percentile(50), percentile(95), percentile(99)
}

func firstPressureError(samples []pressureSample) error {
	for _, sample := range samples {
		if sample.err != nil {
			return sample.err
		}
	}
	return nil
}

func TestExecutionPressureDualDatabase(t *testing.T) {
	for _, target := range executionBenchmarkTargets() {
		t.Run(target.name, func(t *testing.T) {
			dsn := os.Getenv(target.env)
			if dsn == "" {
				t.Skipf("set %s to run the pressure test", target.env)
			}
			duration := pressureTestDuration()
			ctx, cancel := context.WithTimeout(t.Context(), duration+10*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:       target.driver,
				DSN:          dsn,
				Dialect:      target.d,
				MaxOpenConns: 8,
				MaxIdleConns: 8,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			const table = "orm_execution_pressure"
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
				t.Fatal(err)
			}
			base := db.NewQuery().Table(table)
			seed := make([]map[string]any, 128)
			for i := range seed {
				seed[i] = map[string]any{"id": i + 1, "note": "seed", "score": i}
			}
			if _, err := db.ExecInsertContext(ctx, base, seed...); err != nil {
				t.Fatal(err)
			}

			ids := make([]int, 32)
			for i := range ids {
				ids[i] = i + 1
			}
			query := base.Select("id", "note", "score").Where(orm.In("id", ids))
			before := sqlDB.Stats()
			var beforeMemory runtime.MemStats
			runtime.ReadMemStats(&beforeMemory)
			beforeUserCPU, beforeTotalCPU := pressureCPUSeconds()
			started := time.Now()
			result := runPressureWorkers(ctx, db, query, base, duration)
			elapsed := time.Since(started)
			after := sqlDB.Stats()
			var afterMemory runtime.MemStats
			runtime.ReadMemStats(&afterMemory)
			afterUserCPU, afterTotalCPU := pressureCPUSeconds()

			queryCount, queryFailed, queryP50, queryP95, queryP99 := pressureSummary(result.query, elapsed)
			writeCount, writeFailed, writeP50, writeP95, writeP99 := pressureSummary(result.write, elapsed)
			if queryFailed != 0 || writeFailed != 0 {
				t.Fatalf("pressure errors query=%d write=%d first_query=%v first_write=%v", queryFailed, writeFailed, firstPressureError(result.query), firstPressureError(result.write))
			}
			waitCount := after.WaitCount - before.WaitCount
			waitDuration := after.WaitDuration - before.WaitDuration
			t.Logf("server=%s connections=%d duration=%s", target.name, after.MaxOpenConnections, elapsed.Round(time.Millisecond))
			t.Logf("query count=%d qps=%.1f p50=%s p95=%s p99=%s errors=%d", queryCount, float64(queryCount)/elapsed.Seconds(), queryP50, queryP95, queryP99, queryFailed)
			t.Logf("write count=%d qps=%.1f p50=%s p95=%s p99=%s errors=%d", writeCount, float64(writeCount)/elapsed.Seconds(), writeP50, writeP95, writeP99, writeFailed)
			t.Logf("pool wait_count=%d wait_duration=%s in_use=%d idle=%d", waitCount, waitDuration.Round(time.Microsecond), after.InUse, after.Idle)
			t.Logf("memory total_alloc_delta=%d heap_alloc=%d heap_objects=%d", afterMemory.TotalAlloc-beforeMemory.TotalAlloc, afterMemory.HeapAlloc, afterMemory.HeapObjects)
			t.Logf("cpu user_seconds=%.3f total_seconds=%.3f", afterUserCPU-beforeUserCPU, afterTotalCPU-beforeTotalCPU)
		})
	}
}

func runPressureWorkers(ctx context.Context, db *orm.DB, query, base *orm.Query, duration time.Duration) pressureResult {
	deadline := time.Now().Add(duration)
	var result pressureResult
	var resultMu sync.Mutex
	var sequence atomic.Int64
	var workers sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		worker := worker
		workers.Add(1)
		go func() {
			defer workers.Done()
			local := pressureResult{}
			for time.Now().Before(deadline) {
				op := sequence.Add(1)
				if op%2 == 0 {
					started := time.Now()
					rows, err := db.QueryContext(ctx, query)
					if err == nil {
						var id, score int
						var note string
						count := 0
						for rows.Next() {
							count++
							if scanErr := rows.Scan(&id, &note, &score); scanErr != nil {
								err = scanErr
								break
							}
						}
						if closeErr := rows.Close(); err == nil {
							err = closeErr
						}
						if err == nil {
							err = rows.Err()
						}
						if err == nil && count != 32 {
							err = fmt.Errorf("batch query returned %d rows", count)
						}
					}
					local.add("query", pressureSample{duration: time.Since(started), err: err})
					continue
				}

				baseID := 1_000_000 + int(op)*8
				batch := []map[string]any{
					{"id": baseID, "note": "pressure", "score": worker},
					{"id": baseID + 1, "note": "pressure", "score": worker},
					{"id": baseID + 2, "note": "pressure", "score": worker},
					{"id": baseID + 3, "note": "pressure", "score": worker},
				}
				started := time.Now()
				_, err := db.ExecInsertContext(ctx, base, batch...)
				local.add("write", pressureSample{duration: time.Since(started), err: err})
			}
			resultMu.Lock()
			result.query = append(result.query, local.query...)
			result.write = append(result.write, local.write...)
			resultMu.Unlock()
		}()
	}
	workers.Wait()
	return result
}
