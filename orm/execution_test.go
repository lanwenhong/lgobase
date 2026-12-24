package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func init() { sql.Register("mysql", executionTestDriver{}) }

type executionTestDriver struct{}

func (executionTestDriver) Open(name string) (driver.Conn, error) {
	return executionTestConn{mode: name}, nil
}

type executionTestConn struct{ mode string }

var executionTestBeginState struct {
	sync.Mutex
	options driver.TxOptions
	calls   int
}

func (c executionTestConn) Prepare(string) (driver.Stmt, error) {
	if c.mode == "prepared-cache" {
		executionTestPreparedCachePrepareCalls.Add(1)
	}
	return executionTestStmt{mode: c.mode}, nil
}
func (c executionTestConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.Prepare(query)
}
func (executionTestConn) Close() error                { return nil }
func (c executionTestConn) Begin() (driver.Tx, error) { return executionTestTx{mode: c.mode}, nil }
func (c executionTestConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	executionTestBeginState.Lock()
	executionTestBeginState.options = opts
	executionTestBeginState.calls++
	executionTestBeginState.Unlock()
	return executionTestTx{mode: c.mode}, nil
}
func (executionTestConn) Ping(context.Context) error { return nil }

type executionTestStmt struct{ mode string }

func (executionTestStmt) Close() error  { return nil }
func (executionTestStmt) NumInput() int { return -1 }
func (executionTestStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}
func (s executionTestStmt) ExecContext(ctx context.Context, _ []driver.NamedValue) (driver.Result, error) {
	if s.mode == "tx-block" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return driver.RowsAffected(1), nil
}
func (s executionTestStmt) Query([]driver.Value) (driver.Rows, error) {
	if s.mode == "test-query-error" {
		return nil, errors.New("execution test query error")
	}
	return &executionTestRows{mode: s.mode}, nil
}
func (s executionTestStmt) QueryContext(ctx context.Context, _ []driver.NamedValue) (driver.Rows, error) {
	if s.mode == "tx-block" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.Query(nil)
}

var (
	executionTestCommitErr                 = errors.New("execution test commit error")
	executionTestRollbackErr               = errors.New("execution test rollback error")
	executionTestPreparedCachePrepareCalls atomic.Int64
)

type executionTestTx struct{ mode string }

func (tx executionTestTx) Commit() error {
	if tx.mode == "tx-commit-error" || tx.mode == "tx-commit-rollback-error" {
		return executionTestCommitErr
	}
	return nil
}
func (tx executionTestTx) Rollback() error {
	if tx.mode == "tx-rollback-error" || tx.mode == "tx-commit-rollback-error" {
		return executionTestRollbackErr
	}
	return nil
}

type executionTestRows struct {
	sent bool
	mode string
}

type executionModel struct{}

type executionTraceCall struct {
	sql  string
	rows int64
	err  error
}

type executionTraceLogger struct {
	calls []executionTraceCall
}

func (l *executionTraceLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), err error) {
	text, rows := fc()
	l.calls = append(l.calls, executionTraceCall{sql: text, rows: rows, err: err})
}

func (executionTestRows) Columns() []string { return []string{"id"} }
func (r executionTestRows) Close() error {
	if r.mode == "test-close-error" {
		return errors.New("execution test close error")
	}
	return nil
}
func (r *executionTestRows) Next(dest []driver.Value) error {
	if !r.sent && r.mode == "test-empty" {
		r.sent = true
		return io.EOF
	}
	if r.sent {
		if r.mode == "test-next-error" {
			return errors.New("execution test iteration error")
		}
		return io.EOF
	}
	dest[0] = int64(1)
	r.sent = true
	return nil
}

func TestOpenOwnsSQLXPoolAndDBAccessor(t *testing.T) {
	db, err := Open(context.Background(), Config{
		Driver:       "mysql",
		DSN:          "test",
		Dialect:      mysql.Dialect{},
		MaxOpenConns: 3,
		MaxIdleConns: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil || sqlDB == nil {
		t.Fatalf("DB() = %v, %v", sqlDB, err)
	}
	if db.Dialect().Name() != "mysql" {
		t.Fatalf("unexpected dialect %s", db.Dialect().Name())
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWrapSQLDBDoesNotOwnExternalPool(t *testing.T) {
	sqlDB := new(sql.DB)
	db, err := WrapSQLDB(sqlDB, postgres.Dialect{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.DB()
	if err != nil || got != sqlDB {
		t.Fatalf("DB() = %p, %v, want %p", got, err, sqlDB)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExecutionConfigValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  Config
		want error
	}{
		{"driver mismatch", Config{Driver: "mysql", DSN: "x", Dialect: postgres.Dialect{}}, ErrInvalidConfig},
		{"empty DSN", Config{Driver: "mysql", Dialect: mysql.Dialect{}}, ErrInvalidConfig},
		{"negative pool", Config{Driver: "mysql", DSN: "x", Dialect: mysql.Dialect{}, MaxOpenConns: -1}, ErrInvalidConfig},
		{"negative prepared cache", Config{Driver: "mysql", DSN: "x", Dialect: mysql.Dialect{}, PrepareCacheSize: -1}, ErrInvalidConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Open(context.Background(), tc.cfg)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := Open(nil, Config{Driver: "mysql", DSN: "x", Dialect: mysql.Dialect{}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil context error = %v", err)
	}
}

func TestStructuredContextExecution(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	rows, err := db.QueryContext(ctx, db.NewQuery().Table("items"))
	if err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecUpdateContext(ctx, db.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "done"})
	if err != nil {
		t.Fatal(err)
	}
	var standardResult sql.Result = result
	if standardResult == nil {
		t.Fatal("ExecUpdateContext returned a nil result")
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("RowsAffected = %d, %v", affected, err)
	}
	// Drivers may legitimately return an unsupported-operation error here.
	_, _ = result.LastInsertId()
	if _, err := db.ExecDeleteContext(ctx, db.NewQuery().Table("items")); !errors.Is(err, ErrMissingWhere) {
		t.Fatalf("unprotected delete error = %v", err)
	}
	if _, err := db.QueryContext(ctx, db.NewQuery()); !errors.Is(err, ErrMissingTable) {
		t.Fatalf("invalid SELECT error = %v", err)
	}
}

func TestDBAndTxModelUseConfiguredDialect(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	query, args, err := db.Model(executionModel{}).BuildSelect()
	if err != nil || query != "SELECT * FROM `execution_models`" || args != nil {
		t.Fatalf("DB.Model = %q %#v %v", query, args, err)
	}
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	query, args, err = tx.Model(&executionModel{}).BuildSelect()
	if err != nil || query != "SELECT * FROM `execution_models`" || args != nil {
		t.Fatalf("Tx.Model = %q %#v %v", query, args, err)
	}
}

func TestExecutionUsesCompatibleParameterizedTraceLogger(t *testing.T) {
	traceLogger := new(executionTraceLogger)
	db, err := Open(context.Background(), Config{
		Driver:  "mysql",
		DSN:     "test",
		Dialect: mysql.Dialect{},
		Logger:  traceLogger,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	secret := "sensitive-value' OR 1=1 --"
	if _, err := db.ExecUpdateContext(context.Background(), db.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": secret}); err != nil {
		t.Fatal(err)
	}
	if len(traceLogger.calls) != 1 {
		t.Fatalf("trace calls = %d, want 1", len(traceLogger.calls))
	}
	call := traceLogger.calls[0]
	if call.err != nil || call.rows != 1 {
		t.Fatalf("trace result rows=%d err=%v", call.rows, call.err)
	}
	if strings.Contains(call.sql, secret) || !strings.Contains(call.sql, "?") {
		t.Fatalf("trace SQL exposed bound value: %q", call.sql)
	}

	traceLogger.calls = nil
	rows, err := db.QueryContext(context.Background(), db.NewQuery().Table("items"))
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal("expected one fake row")
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(traceLogger.calls) != 1 || traceLogger.calls[0].rows != 1 {
		t.Fatalf("query trace = %+v, want one row", traceLogger.calls)
	}

	traceLogger.calls = nil
	row, err := db.QueryRowContext(context.Background(), db.NewQuery().Table("items"))
	if err != nil {
		t.Fatal(err)
	}
	if len(traceLogger.calls) != 0 {
		t.Fatalf("query row traced before Scan = %+v", traceLogger.calls)
	}
	var rowID int64
	if err := row.Scan(&rowID); err != nil || rowID != 1 {
		t.Fatalf("query row scan = %d, %v", rowID, err)
	}
	if len(traceLogger.calls) != 1 || traceLogger.calls[0].rows != 1 || traceLogger.calls[0].err != nil {
		t.Fatalf("query row trace = %+v, want one successful row", traceLogger.calls)
	}
}

func TestExecutionLogsQueryRowAndRowsErrors(t *testing.T) {
	traceLogger := new(executionTraceLogger)
	for _, tc := range []struct {
		name string
		mode string
		want string
		call func(*DB) error
	}{
		{
			name: "query error",
			mode: "test-query-error",
			want: "execution test query error",
			call: func(db *DB) error {
				_, err := db.QueryContext(context.Background(), db.NewQuery().Table("items"))
				return err
			},
		},
		{
			name: "row scan error",
			mode: "test",
			want: "expected 1 destination arguments in Scan, not 0",
			call: func(db *DB) error {
				row, err := db.QueryRowContext(context.Background(), db.NewQuery().Table("items"))
				if err != nil {
					return err
				}
				return row.Scan()
			},
		},
		{
			name: "row no rows",
			mode: "test-empty",
			want: "sql: no rows in result set",
			call: func(db *DB) error {
				row, err := db.QueryRowContext(context.Background(), db.NewQuery().Table("items"))
				if err != nil {
					return err
				}
				var id int64
				return row.Scan(&id)
			},
		},
		{
			name: "rows iteration error",
			mode: "test-next-error",
			want: "execution test iteration error",
			call: func(db *DB) error {
				rows, err := db.QueryContext(context.Background(), db.NewQuery().Table("items"))
				if err != nil {
					return err
				}
				for rows.Next() {
				}
				return rows.Err()
			},
		},
		{
			name: "rows close error",
			mode: "test-close-error",
			want: "execution test close error",
			call: func(db *DB) error {
				rows, err := db.QueryContext(context.Background(), db.NewQuery().Table("items"))
				if err != nil {
					return err
				}
				if !rows.Next() {
					return rows.Err()
				}
				return rows.Close()
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			traceLogger.calls = nil
			db, err := Open(context.Background(), Config{
				Driver:  "mysql",
				DSN:     tc.mode,
				Dialect: mysql.Dialect{},
				Logger:  traceLogger,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := tc.call(db); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("call error = %v, want %q", err, tc.want)
			}
			if len(traceLogger.calls) != 1 {
				t.Fatalf("trace calls = %+v, want one", traceLogger.calls)
			}
			if traceLogger.calls[0].err == nil || !strings.Contains(traceLogger.calls[0].err.Error(), tc.want) {
				t.Fatalf("trace error = %v, want %q", traceLogger.calls[0].err, tc.want)
			}
		})
	}
}

func TestResultWrappersAndQueryRow(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.QueryContext(context.Background(), db.NewQuery().Table("items"))
	if err != nil {
		t.Fatal(err)
	}
	columns, err := rows.Columns()
	if err != nil || len(columns) != 1 || columns[0] != "id" {
		t.Fatalf("Columns = %v, %v", columns, err)
	}
	if !rows.Next() {
		t.Fatal("Rows.Next returned false")
	}
	var id int64
	if err := rows.Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id != 1 {
		t.Fatalf("scanned id = %d, want 1", id)
	}
	if rows.Next() {
		t.Fatal("Rows.Next returned an unexpected second row")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	row, err := db.QueryRowContext(context.Background(), db.NewQuery().Table("items"))
	if err != nil {
		t.Fatal(err)
	}
	var rowID int64
	if err := row.Scan(&rowID); err != nil {
		t.Fatal(err)
	}
	if rowID != 1 {
		t.Fatalf("QueryRow scanned id = %d, want 1", rowID)
	}
	if err := row.Err(); err != nil {
		t.Fatal(err)
	}

	if _, err := db.QueryRowContext(context.Background(), db.NewQuery()); !errors.Is(err, ErrMissingTable) {
		t.Fatalf("invalid QueryRow error = %v", err)
	}
}

func TestExecutionRejectsNilContextBeforeBuild(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.QueryContext(nil, db.NewQuery()); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil context error = %v", err)
	}
}

func TestTransactionUsesExplicitContextAndStructuredMethods(t *testing.T) {
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: mysql.Dialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecUpdateContext(context.Background(), db.NewQuery().Table("items").Where(Eq("id", 1)), map[string]any{"state": "done"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
