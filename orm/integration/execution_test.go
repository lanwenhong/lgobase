package integration_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

type slowTraceCall struct {
	sql     string
	rows    int64
	err     error
	elapsed time.Duration
}

type slowTraceLogger struct {
	calls []slowTraceCall
}

func (l *slowTraceLogger) Trace(_ context.Context, begin time.Time, fc func() (string, int64), err error) {
	text, rows := fc()
	l.calls = append(l.calls, slowTraceCall{
		sql:     text,
		rows:    rows,
		err:     err,
		elapsed: time.Since(begin),
	})
}

func TestExecutionLayerDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run the execution-layer integration test", tc.env)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: tc.driver, DSN: dsn, Dialect: tc.d})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS orm_execution_result"); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS orm_execution_result")
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE orm_execution_result (id INTEGER PRIMARY KEY, note VARCHAR(128))"); err != nil {
				t.Fatal(err)
			}

			q := db.NewQuery().Table("orm_execution_result")
			insertResult, err := db.ExecInsertContext(ctx, q, map[string]any{"id": 1, "note": "before"})
			if err != nil {
				t.Fatal(err)
			}
			if affected, err := insertResult.RowsAffected(); err != nil || affected != 1 {
				t.Fatalf("insert RowsAffected = %d, %v", affected, err)
			}
			// LastInsertId is intentionally capability-dependent across drivers.
			_, _ = insertResult.LastInsertId()
			if _, err := db.ExecInsertContext(ctx, q, map[string]any{"id": 1, "note": "duplicate"}); err == nil {
				t.Fatal("duplicate insert unexpectedly succeeded")
			} else {
				message := strings.ToLower(err.Error())
				if tc.name == "mysql" && !strings.Contains(message, "duplicate") && !strings.Contains(message, "1062") {
					t.Fatalf("unexpected MySQL duplicate error: %v", err)
				}
				if tc.name == "postgres" && !strings.Contains(message, "duplicate") && !strings.Contains(message, "23505") {
					t.Fatalf("unexpected PostgreSQL duplicate error: %v", err)
				}
			}

			updateResult, err := db.ExecUpdateContext(ctx, q.Where(orm.Eq("id", 1)), map[string]any{"note": "after"})
			if err != nil {
				t.Fatal(err)
			}
			if affected, err := updateResult.RowsAffected(); err != nil || affected != 1 {
				t.Fatalf("update RowsAffected = %d, %v", affected, err)
			}

			if tc.name == "mysql" {
				if _, err := db.QueryInsertContext(ctx, q.Returning("id", "note"), map[string]any{"id": 2, "note": "mysql"}); !errors.Is(err, orm.ErrUnsupportedClause) {
					t.Fatalf("MySQL RETURNING error = %v", err)
				}
				if _, err := db.QueryUpdateContext(ctx, q.Where(orm.Eq("id", 1)).Returning("id"), map[string]any{"note": "mysql"}); !errors.Is(err, orm.ErrUnsupportedClause) {
					t.Fatalf("MySQL UPDATE RETURNING error = %v", err)
				}
			} else {
				rows, err := db.QueryInsertContext(ctx, q.Returning("id", "note"), map[string]any{"id": 2, "note": "postgres"})
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				var id int
				var note string
				if !rows.Next() || rows.Scan(&id, &note) != nil || id != 2 || note != "postgres" {
					t.Fatalf("unexpected INSERT RETURNING row id=%d note=%q err=%v", id, note, rows.Err())
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				updated, err := db.QueryUpdateContext(ctx, q.Where(orm.Eq("id", 1)).Returning("id", "note"), map[string]any{"note": "returned"})
				if err != nil {
					t.Fatal(err)
				}
				defer updated.Close()
				if !updated.Next() {
					t.Fatalf("UPDATE RETURNING returned no row, err=%v", updated.Err())
				}
				if err := updated.Scan(&id, &note); err != nil || id != 1 || note != "returned" {
					t.Fatalf("unexpected UPDATE RETURNING row id=%d note=%q err=%v", id, note, err)
				}
				deleted, err := db.QueryDeleteContext(ctx, q.Where(orm.Eq("id", 1)).Returning("id"))
				if err != nil {
					t.Fatal(err)
				}
				defer deleted.Close()
				if !deleted.Next() || deleted.Scan(&id) != nil || id != 1 {
					t.Fatalf("unexpected DELETE RETURNING row id=%d err=%v", id, deleted.Err())
				}
			}

			cancelCtx, cancelQuery := context.WithCancel(context.Background())
			cancelQuery()
			if _, err := db.QueryContext(cancelCtx, q); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled QueryContext error = %v", err)
			}
			deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			defer cancelDeadline()
			if _, err := db.QueryContext(deadlineCtx, q); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expired QueryContext error = %v", err)
			}
		})
	}
}

func TestExecutionLayerConnectionFailure(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		d      orm.Dialect
		dsn    string
	}{
		{name: "mysql", driver: "mysql", d: mysql.Dialect{}, dsn: "root@tcp(127.0.0.1:1)/orm_test?charset=utf8mb4&parseTime=true"},
		{name: "postgres", driver: "postgres", d: postgres.Dialect{}, dsn: "postgres://orm_test:orm_test@127.0.0.1:1/orm_test?sslmode=disable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: tc.driver, DSN: tc.dsn, Dialect: tc.d})
			if err == nil {
				db.Close()
				t.Fatal("connection to invalid port unexpectedly succeeded")
			}
			if db != nil {
				t.Fatal("Open returned a database after connection failure")
			}
		})
	}
}

func TestExecutionLayerSlowQueryTraceDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
		table  string
		fn     string
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}, table: "information_schema.tables", fn: "SLEEP(?)"},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}, table: "pg_catalog.pg_class", fn: "pg_sleep(?)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run the slow-query integration test", tc.env)
			}
			traceLogger := new(slowTraceLogger)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:  tc.driver,
				DSN:     dsn,
				Dialect: tc.d,
				Logger:  traceLogger,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			q := db.NewQuery().Table(tc.table).
				SelectExpr(orm.RawExpr(tc.fn, 0.02)).Limit(1)
			rows, err := db.QueryContext(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if len(traceLogger.calls) != 1 {
				t.Fatalf("trace calls = %+v, want one", traceLogger.calls)
			}
			call := traceLogger.calls[0]
			if call.err != nil || call.rows != 1 {
				t.Fatalf("slow query trace = %+v", call)
			}
			if call.elapsed < 10*time.Millisecond {
				t.Fatalf("slow query elapsed = %v, want at least 10ms", call.elapsed)
			}
			if strings.Contains(call.sql, "0.02") || !strings.Contains(call.sql, "SLEEP") && tc.name == "mysql" {
				t.Fatalf("trace SQL exposed or lost MySQL expression: %q", call.sql)
			}
			if tc.name == "postgres" && !strings.Contains(call.sql, "pg_sleep($1)") {
				t.Fatalf("trace SQL = %q, want PostgreSQL placeholder", call.sql)
			}
		})
	}
}

func TestExecutionLayerCrossMonthCRUDDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run the CRUD integration test", tc.env)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: tc.driver, DSN: dsn, Dialect: tc.d})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			const table = "orm_execution_cross_month"
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, occurred_at DATE NOT NULL, note VARCHAR(64) NOT NULL)"); err != nil {
				t.Fatal(err)
			}

			q := db.NewQuery().Table(table)
			inserted, err := db.ExecInsertContext(ctx, q,
				map[string]any{"id": 1, "occurred_at": "2026-01-31", "note": "january"},
				map[string]any{"id": 2, "occurred_at": "2026-02-01", "note": "february"},
				map[string]any{"id": 3, "occurred_at": "2026-03-01", "note": "march"},
			)
			if err != nil {
				t.Fatal(err)
			}
			if affected, err := inserted.RowsAffected(); err != nil || affected != 3 {
				t.Fatalf("insert RowsAffected = %d, %v", affected, err)
			}

			rows, err := db.QueryContext(ctx, q.Select("id", "note").
				Where(orm.Gte("occurred_at", "2026-01-31"), orm.Lt("occurred_at", "2026-03-01")).
				OrderBy("id", orm.Asc))
			if err != nil {
				t.Fatal(err)
			}
			var ids []int
			for rows.Next() {
				var id int
				var note string
				if err := rows.Scan(&id, &note); err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
				t.Fatalf("cross-month ids = %v, want [1 2]", ids)
			}

			updated, err := db.ExecUpdateContext(ctx, q.Where(orm.Eq("id", 1)), map[string]any{"note": "updated"})
			if err != nil {
				t.Fatal(err)
			}
			if affected, err := updated.RowsAffected(); err != nil || affected != 1 {
				t.Fatalf("update RowsAffected = %d, %v", affected, err)
			}
			deleted, err := db.ExecDeleteContext(ctx, q.Where(orm.Eq("id", 2)))
			if err != nil {
				t.Fatal(err)
			}
			if affected, err := deleted.RowsAffected(); err != nil || affected != 1 {
				t.Fatalf("delete RowsAffected = %d, %v", affected, err)
			}
			if _, err := db.ExecInsertContext(ctx, q, map[string]any{"id": 1, "occurred_at": "2026-04-01", "note": "duplicate"}); err == nil {
				t.Fatal("duplicate insert unexpectedly succeeded")
			}
			row, err := db.QueryRowContext(ctx, q.SelectExpr(orm.Count("*")).Where(orm.Eq("id", 1)))
			if err != nil {
				t.Fatal(err)
			}
			var count int
			if err := row.Scan(&count); err != nil || count != 1 {
				t.Fatalf("remaining row count = %d, %v", count, err)
			}
		})
	}
}
