package integration_test

import (
	"context"
	"database/sql"
	"os"
	"runtime"
	rmetrics "runtime/metrics"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/lanwenhong/lgobase/orm"
	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const pressureBenchmarkTable = "orm_pressure_benchmark"
const pressureBenchmarkRows = 1024

type pressureBenchmarkRow struct {
	ID    int    `lorm:"column:id" gorm:"column:id"`
	Note  string `lorm:"column:note" gorm:"column:note"`
	Score int    `lorm:"column:score" gorm:"column:score"`
}

type pressureBenchmarkMetrics struct {
	Operations  int64
	Errors      int64
	QPS         float64
	P95         time.Duration
	P99         time.Duration
	WaitCount   int64
	WaitTime    time.Duration
	CPUSeconds  float64
	AllocBytes  uint64
	HeapAlloc   uint64
	HeapObjects uint64
}

// TestBatchPressureBenchmark is intentionally opt-in because it runs a sustained
// workload against every configured database. Set ORM_RUN_PRESSURE=1 to run it.
// ORM_PRESSURE_DURATION and ORM_PRESSURE_WORKERS can tune the default 10-second,
// 32-worker run.
func TestBatchPressureBenchmark(t *testing.T) {
	if os.Getenv("ORM_RUN_PRESSURE") != "1" {
		t.Skip("set ORM_RUN_PRESSURE=1 to run the sustained batch pressure benchmark")
	}
	duration := pressureDuration(t)
	workers := pressureWorkers(t)
	for _, target := range executionBenchmarkTargets() {
		t.Run(target.name, func(t *testing.T) {
			runBatchPressureTarget(t, target, duration, workers)
		})
	}
}

func pressureDuration(t *testing.T) time.Duration {
	t.Helper()
	if value := os.Getenv("ORM_PRESSURE_DURATION"); value != "" {
		d, err := time.ParseDuration(value)
		if err != nil || d < time.Second {
			t.Fatalf("invalid ORM_PRESSURE_DURATION %q", value)
		}
		return d
	}
	return 10 * time.Second
}

func pressureWorkers(t *testing.T) int {
	t.Helper()
	if value := os.Getenv("ORM_PRESSURE_WORKERS"); value != "" {
		workers, err := strconv.Atoi(value)
		if err != nil || workers < 1 {
			t.Fatalf("invalid ORM_PRESSURE_WORKERS %q", value)
		}
		return workers
	}
	return 32
}

func runBatchPressureTarget(t *testing.T, target executionBenchmarkTarget, duration time.Duration, workers int) {
	t.Helper()
	ormDB, ormSQL, ctx := openPressureORM(t, target, 8)
	defer ormDB.Close()
	t.Cleanup(func() {
		_, _ = ormSQL.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+pressureBenchmarkTable)
	})
	preparePressureTable(t, ormDB, ormSQL, ctx)
	ormQueryMetrics := runPressureWorkload(ctx, duration, workers, ormSQL, func(ctx context.Context, ids []int, _ int) error {
		var rows []pressureBenchmarkRow
		return ormDB.FindContext(ctx, ormDB.NewQuery().Table(pressureBenchmarkTable).
			Select("id", "note", "score").Where(orm.In("id", ids)), &rows)
	})
	preparePressureTable(t, ormDB, ormSQL, ctx)
	ormWriteMetrics := runPressureWorkload(ctx, duration, workers, ormSQL, func(ctx context.Context, ids []int, value int) error {
		query := ormDB.NewQuery().Table(pressureBenchmarkTable).Where(orm.In("id", ids))
		_, err := ormDB.ExecUpdateContext(ctx, query, map[string]any{"score": value})
		return err
	})
	preparePressureTable(t, ormDB, ormSQL, ctx)
	preparedQuery := ormDB.NewQuery().Table(pressureBenchmarkTable).Where(orm.In("id", pressureBenchmarkIDs(0)))
	prepared, err := ormDB.PrepareUpdateContext(ctx, preparedQuery, map[string]any{"score": 0})
	if err != nil {
		t.Fatalf("prepare ORM pressure update: %v", err)
	}
	defer prepared.Close()
	preparedArgs := make([][]any, workers)
	for worker := range preparedArgs {
		preparedArgs[worker] = make([]any, 33)
		for i, id := range pressureBenchmarkIDs(worker) {
			preparedArgs[worker][i+1] = id
		}
	}
	ormPreparedWriteMetrics := runPressureWorkload(ctx, duration, workers, ormSQL, func(ctx context.Context, _ []int, worker int) error {
		preparedArgs[worker][0] = worker
		_, err := prepared.ExecContext(ctx, preparedArgs[worker]...)
		return err
	})

	gormDB, gormSQL := openPressureGORM(t, target, 8)
	defer gormSQL.Close()
	preparePressureTable(t, ormDB, ormSQL, ctx)
	gormQueryMetrics := runPressureWorkload(ctx, duration, workers, gormSQL, func(ctx context.Context, ids []int, _ int) error {
		var rows []pressureBenchmarkRow
		return gormDB.WithContext(ctx).Table(pressureBenchmarkTable).
			Select("id", "note", "score").Where("id IN ?", ids).Find(&rows).Error
	})
	preparePressureTable(t, ormDB, ormSQL, ctx)
	gormWriteMetrics := runPressureWorkload(ctx, duration, workers, gormSQL, func(ctx context.Context, ids []int, value int) error {
		return gormDB.WithContext(ctx).Table(pressureBenchmarkTable).
			Where("id IN ?", ids).Updates(map[string]any{"score": value}).Error
	})

	t.Logf("duration=%s workers=%d query ORM qps=%.1f ops=%d errors=%d p95=%s p99=%s wait_count=%d wait_time=%s cpu=%.3fs alloc=%d heap=%d objects=%d | GORM qps=%.1f ops=%d errors=%d p95=%s p99=%s wait_count=%d wait_time=%s cpu=%.3fs alloc=%d heap=%d objects=%d",
		duration, workers,
		ormQueryMetrics.QPS, ormQueryMetrics.Operations, ormQueryMetrics.Errors, ormQueryMetrics.P95, ormQueryMetrics.P99, ormQueryMetrics.WaitCount, ormQueryMetrics.WaitTime,
		ormQueryMetrics.CPUSeconds, ormQueryMetrics.AllocBytes, ormQueryMetrics.HeapAlloc, ormQueryMetrics.HeapObjects,
		gormQueryMetrics.QPS, gormQueryMetrics.Operations, gormQueryMetrics.Errors, gormQueryMetrics.P95, gormQueryMetrics.P99, gormQueryMetrics.WaitCount, gormQueryMetrics.WaitTime,
		gormQueryMetrics.CPUSeconds, gormQueryMetrics.AllocBytes, gormQueryMetrics.HeapAlloc, gormQueryMetrics.HeapObjects)
	t.Logf("duration=%s workers=%d write ORM qps=%.1f ops=%d errors=%d p95=%s p99=%s wait_count=%d wait_time=%s cpu=%.3fs alloc=%d heap=%d objects=%d | prepared ORM qps=%.1f ops=%d errors=%d p95=%s p99=%s wait_count=%d wait_time=%s cpu=%.3fs alloc=%d heap=%d objects=%d | GORM qps=%.1f ops=%d errors=%d p95=%s p99=%s wait_count=%d wait_time=%s cpu=%.3fs alloc=%d heap=%d objects=%d",
		duration, workers,
		ormWriteMetrics.QPS, ormWriteMetrics.Operations, ormWriteMetrics.Errors, ormWriteMetrics.P95, ormWriteMetrics.P99, ormWriteMetrics.WaitCount, ormWriteMetrics.WaitTime,
		ormWriteMetrics.CPUSeconds, ormWriteMetrics.AllocBytes, ormWriteMetrics.HeapAlloc, ormWriteMetrics.HeapObjects,
		ormPreparedWriteMetrics.QPS, ormPreparedWriteMetrics.Operations, ormPreparedWriteMetrics.Errors, ormPreparedWriteMetrics.P95, ormPreparedWriteMetrics.P99, ormPreparedWriteMetrics.WaitCount, ormPreparedWriteMetrics.WaitTime,
		ormPreparedWriteMetrics.CPUSeconds, ormPreparedWriteMetrics.AllocBytes, ormPreparedWriteMetrics.HeapAlloc, ormPreparedWriteMetrics.HeapObjects,
		gormWriteMetrics.QPS, gormWriteMetrics.Operations, gormWriteMetrics.Errors, gormWriteMetrics.P95, gormWriteMetrics.P99, gormWriteMetrics.WaitCount, gormWriteMetrics.WaitTime,
		gormWriteMetrics.CPUSeconds, gormWriteMetrics.AllocBytes, gormWriteMetrics.HeapAlloc, gormWriteMetrics.HeapObjects)
	if totalErrors := ormQueryMetrics.Errors + ormWriteMetrics.Errors + ormPreparedWriteMetrics.Errors + gormQueryMetrics.Errors + gormWriteMetrics.Errors; totalErrors != 0 {
		t.Errorf("pressure benchmark returned %d errors", totalErrors)
	}
}

func openPressureORM(t *testing.T, target executionBenchmarkTarget, maxOpen int) (*orm.DB, *sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv(target.env)
	if dsn == "" {
		t.Skipf("set %s to run the %s pressure benchmark", target.env, target.name)
	}
	ctx := context.Background()
	db, err := orm.Open(ctx, orm.Config{Driver: target.driver, DSN: dsn, Dialect: target.d, MaxOpenConns: maxOpen, MaxIdleConns: maxOpen})
	if err != nil {
		t.Fatalf("open ORM %s: %v", target.name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		db.Close()
		t.Fatalf("underlying ORM %s pool: %v", target.name, err)
	}
	return db, sqlDB, ctx
}

func openPressureGORM(t *testing.T, target executionBenchmarkTarget, maxOpen int) (*gorm.DB, *sql.DB) {
	t.Helper()
	dsn := os.Getenv(target.env)
	var dialector gorm.Dialector
	if target.driver == "pgx" {
		dialector = gormpostgres.Open(dsn)
	} else {
		dialector = gormmysql.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open GORM %s: %v", target.name, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("underlying GORM %s pool: %v", target.name, err)
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxOpen)
	return db, sqlDB
}

func preparePressureTable(t *testing.T, db *orm.DB, sqlDB *sql.DB, ctx context.Context) {
	t.Helper()
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+pressureBenchmarkTable); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+pressureBenchmarkTable+" (id INTEGER PRIMARY KEY, note VARCHAR(128), score INTEGER)"); err != nil {
		t.Fatal(err)
	}
	rows := make([]map[string]any, pressureBenchmarkRows)
	for i := range rows {
		rows[i] = map[string]any{"id": i + 1, "note": "pressure", "score": 0}
	}
	if _, err := db.ExecInsertContext(ctx, db.NewQuery().Table(pressureBenchmarkTable), rows...); err != nil {
		t.Fatal(err)
	}
}

func pressureBenchmarkIDs(worker int) []int {
	ids := make([]int, 32)
	for i := range ids {
		ids[i] = worker*len(ids) + i + 1
	}
	return ids
}

func runPressureWorkload(ctx context.Context, duration time.Duration, workers int, sqlDB *sql.DB, operation func(context.Context, []int, int) error) pressureBenchmarkMetrics {
	workerIDs := make([][]int, workers)
	for worker := range workerIDs {
		workerIDs[worker] = pressureBenchmarkIDs(worker % (pressureBenchmarkRows / 32))
	}
	stop := make(chan struct{})
	timer := time.AfterFunc(duration, func() { close(stop) })
	defer timer.Stop()
	startStats := sqlDB.Stats()
	beforeCPU, beforeMemory := readPressureBenchmarkRuntime()
	var wg sync.WaitGroup
	var errors atomic.Int64
	var operations atomic.Int64
	latencyCh := make(chan []int64, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			local := make([]int64, 0, 256)
			for {
				select {
				case <-stop:
					latencyCh <- local
					return
				default:
				}
				start := time.Now()
				err := operation(ctx, workerIDs[worker], worker)
				local = append(local, time.Since(start).Nanoseconds())
				operations.Add(1)
				if err != nil {
					errors.Add(1)
				}
			}
		}(worker)
	}
	wg.Wait()
	close(latencyCh)
	latencies := make([]int64, 0, operations.Load())
	for samples := range latencyCh {
		latencies = append(latencies, samples...)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	elapsed := duration.Seconds()
	metrics := pressureBenchmarkMetrics{Operations: operations.Load(), Errors: errors.Load(), QPS: float64(operations.Load()) / elapsed}
	if len(latencies) > 0 {
		metrics.P95 = time.Duration(latencies[percentileIndex(len(latencies), 0.95)])
		metrics.P99 = time.Duration(latencies[percentileIndex(len(latencies), 0.99)])
	}
	stats := sqlDB.Stats()
	afterCPU, afterMemory := readPressureBenchmarkRuntime()
	metrics.WaitCount = stats.WaitCount - startStats.WaitCount
	metrics.WaitTime = stats.WaitDuration - startStats.WaitDuration
	metrics.CPUSeconds = afterCPU - beforeCPU
	metrics.AllocBytes = afterMemory.TotalAlloc - beforeMemory.TotalAlloc
	metrics.HeapAlloc = afterMemory.HeapAlloc
	metrics.HeapObjects = afterMemory.HeapObjects
	return metrics
}

func readPressureBenchmarkRuntime() (float64, runtime.MemStats) {
	samples := []rmetrics.Sample{{Name: "/cpu/classes/total:cpu-seconds"}}
	rmetrics.Read(samples)
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	return samples[0].Value.Float64(), memory
}

func percentileIndex(length int, percentile float64) int {
	index := int(float64(length-1) * percentile)
	if index < 0 {
		return 0
	}
	if index >= length {
		return length - 1
	}
	return index
}
