package orm

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
)

// Config describes an ORM-owned SQLX connection pool. Driver registration is
// deliberately left to the application, just as database/sql requires.
type Config struct {
	Driver          string
	DSN             string
	Dialect         Dialect
	Logger          TraceLogger
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
	Plugins         []Plugin
	// PrepareStmt enables the database-level automatic prepared statement
	// cache. It is disabled by default to preserve the existing execution
	// baseline. Explicit PrepareContext calls are independent of this setting.
	PrepareStmt bool
	// PrepareCacheSize limits the number of automatically cached statements.
	// Zero selects DefaultPrepareCacheSize when PrepareStmt is enabled.
	PrepareCacheSize int
}

// DefaultPrepareCacheSize is the automatic prepared statement cache capacity
// used when PrepareStmt is enabled and PrepareCacheSize is zero.
const DefaultPrepareCacheSize = 256

// TraceLogger is the small part of the database logger contract needed by the
// execution layer. logger.MyDBlogger implements this interface, so dbpool can
// reuse its SQLLOG, SQLSLOWLOG and SQLERRLOG format without coupling the ORM to
// the logger package.
type TraceLogger interface {
	Trace(context.Context, time.Time, func() (string, int64), error)
}

type sourceTraceLogger interface {
	TraceWithSource(context.Context, time.Time, func() (string, int64), error, string)
}

// DB owns an SQLX pool when created by Open. It is the execution-layer object
// selected by dbpool alongside its existing GORM pool.
type DB struct {
	pool         *sqlx.DB
	dialect      Dialect
	logger       TraceLogger
	owned        bool
	plugins      *pluginRegistry
	prepareCache *statementCache

	closeOnce sync.Once
	closeErr  error
}

type sqlExecutor interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Tx is a transaction bound to the dialect of its parent DB. It uses the same
// structured execution methods as DB and never accepts arbitrary SQL text.
type Tx struct {
	tx           *sqlx.Tx
	dialect      Dialect
	logger       TraceLogger
	plugins      *pluginRegistry
	prepareCache *statementCache
	onCommit     func()
}

// Open creates, configures and pings an ORM-owned SQLX pool. A failed ping
// closes the newly created pool before returning the error.
func Open(ctx context.Context, config Config) (*DB, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if err := validateExecutionConfig(config); err != nil {
		return nil, err
	}
	pool, err := sqlx.Open(config.Driver, config.DSN)
	if err != nil {
		return nil, err
	}
	applyPoolConfig(pool, config)
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, err
	}
	db := &DB{pool: pool, dialect: config.Dialect, logger: config.Logger, owned: true, plugins: newPluginRegistry()}
	if config.PrepareStmt {
		db.prepareCache = newStatementCache(config.PrepareCacheSize, config.Dialect.Name())
	}
	for _, plugin := range config.Plugins {
		if err := db.Use(ctx, plugin); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

// WrapSQLDB wraps an existing database/sql pool without taking ownership of
// it. The caller remains responsible for closing that pool.
func WrapSQLDB(pool *sql.DB, d Dialect) (*DB, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: nil *sql.DB", ErrInvalidConfig)
	}
	if err := validateDialect(d); err != nil {
		return nil, err
	}
	return &DB{pool: sqlx.NewDb(pool, driverForDialect(d)), dialect: d, plugins: newPluginRegistry()}, nil
}

// WrapSQLX wraps an existing SQLX pool without taking ownership of it. This is
// the adapter used by dbpool when it has already created the pool.
func WrapSQLX(pool *sqlx.DB, d Dialect) (*DB, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: nil *sqlx.DB", ErrInvalidConfig)
	}
	if err := validateDialect(d); err != nil {
		return nil, err
	}
	return &DB{pool: pool, dialect: d, plugins: newPluginRegistry()}, nil
}

// Use registers and initializes plugins in the given order. Registration is
// safe while other operations are running. A failed initializer is removed.
func (db *DB) Use(ctx context.Context, plugins ...Plugin) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	if db.plugins == nil {
		db.plugins = newPluginRegistry()
	}
	for _, plugin := range plugins {
		if err := db.plugins.register(ctx, db, plugin); err != nil {
			return err
		}
	}
	return nil
}

// Plugins returns the names of registered plugins in registration order.
func (db *DB) Plugins() []string {
	if db == nil || db.plugins == nil {
		return nil
	}
	plugins := db.plugins.snapshot()
	names := make([]string, len(plugins))
	for i, plugin := range plugins {
		names[i] = plugin.Name()
	}
	return names
}

// DB returns the underlying *sql.DB, matching the GORM DB() integration point.
// The returned pool is not transferred and must not be closed by the caller
// when this DB was created by Open.
func (db *DB) DB() (*sql.DB, error) {
	if db == nil || db.pool == nil {
		return nil, fmt.Errorf("%w: nil ORM database", ErrInvalidConfig)
	}
	return db.pool.DB, nil
}

// SQLX returns the underlying SQLX pool for integrations that need SQLX-only
// helpers. Its lifecycle remains owned by the ORM when Open created it.
func (db *DB) SQLX() (*sqlx.DB, error) {
	if db == nil || db.pool == nil {
		return nil, fmt.Errorf("%w: nil ORM database", ErrInvalidConfig)
	}
	return db.pool, nil
}

// Dialect returns the dialect used by this execution object.
func (db *DB) Dialect() Dialect {
	if db == nil {
		return nil
	}
	return db.dialect
}

// NewQuery starts a query using this DB's configured dialect.
func (db *DB) NewQuery() *Query {
	if db == nil {
		return New(nil)
	}
	return New(db.dialect)
}

// Model starts a query using the DB dialect and derives its table from a
// struct, pointer, slice or array model.
func (db *DB) Model(model any) *Query {
	return db.NewQuery().Model(model)
}

// Ping verifies the underlying connection pool with the supplied context.
func (db *DB) Ping(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if db == nil || db.pool == nil {
		return fmt.Errorf("%w: nil ORM database", ErrInvalidConfig)
	}
	return db.pool.PingContext(ctx)
}

// Close closes only pools created by Open. Wrapped SQLX or database/sql pools
// remain owned by dbpool or the original caller.
func (db *DB) Close() error {
	if db == nil {
		return nil
	}
	var cacheErr error
	if db.prepareCache != nil {
		cacheErr = db.prepareCache.Close()
	}
	if db.pool == nil || !db.owned {
		return cacheErr
	}
	db.closeOnce.Do(func() { db.closeErr = db.pool.Close() })
	if db.closeErr != nil {
		return db.closeErr
	}
	return cacheErr
}

// ResetPreparedCache closes and removes every automatically cached statement.
// It is safe to call while other operations are using the DB. Explicitly
// prepared statements returned by PrepareContext are not affected.
func (db *DB) ResetPreparedCache() error {
	if db == nil || db.prepareCache == nil {
		return nil
	}
	return db.prepareCache.Reset()
}

// PreparedCacheSize reports the current number of automatically cached
// statements. It returns zero when automatic preparation is disabled.
func (db *DB) PreparedCacheSize() int {
	if db == nil || db.prepareCache == nil {
		return 0
	}
	return db.prepareCache.Len()
}

// PreparedCacheStats returns cumulative hit, miss and eviction counters plus
// the current size and capacity. It returns a zero snapshot when automatic
// preparation is disabled.
func (db *DB) PreparedCacheStats() PreparedCacheStats {
	if db == nil || db.prepareCache == nil {
		return PreparedCacheStats{}
	}
	return db.prepareCache.Stats()
}

// QueryContext builds and executes a SELECT. The query object remains a pure
// SQL description and is not modified by execution.
func (db *DB) QueryContext(ctx context.Context, query *Query) (*Rows, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildSelect() })
}

// ExecInsertContext builds and executes a regular INSERT.
func (db *DB) ExecInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// ExecReplaceContext executes MariaDB REPLACE. REPLACE has delete-and-insert
// semantics and is intentionally separate from ExecUpsertContext.
func (db *DB) ExecReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

// ExecReplaceSelectContext executes MariaDB REPLACE ... SELECT.
func (db *DB) ExecReplaceSelectContext(ctx context.Context, query *Query, columns []string, source *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) {
		return query.BuildReplaceSelect(columns, source)
	})
}

// ExecInsertSelectContext builds and executes INSERT ... SELECT.
func (db *DB) ExecInsertSelectContext(ctx context.Context, query *Query, columns []string, source *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) {
		return query.BuildInsertSelect(columns, source)
	})
}

// ExecUpdateContext builds and executes a value-only UPDATE.
func (db *DB) ExecUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

// ExecUpdateExprContext builds and executes an expression UPDATE.
func (db *DB) ExecUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

// ExecDeleteContext builds and executes a DELETE.
func (db *DB) ExecDeleteContext(ctx context.Context, query *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.execContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

// ExecUpsertContext builds and executes an INSERT with a conflict policy.
func (db *DB) ExecUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Result, error) {
	return db.execContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

// QueryInsertContext executes INSERT ... RETURNING and returns its rows.
func (db *DB) QueryInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// QueryReplaceContext executes REPLACE ... RETURNING and returns its rows.
func (db *DB) QueryReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

// QueryUpdateContext executes UPDATE ... RETURNING and returns its rows.
func (db *DB) QueryUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

// QueryUpdateExprContext executes expression UPDATE ... RETURNING.
func (db *DB) QueryUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

// QueryDeleteContext executes DELETE ... RETURNING and returns its rows.
func (db *DB) QueryDeleteContext(ctx context.Context, query *Query) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

// QueryUpsertContext executes an upsert with RETURNING and returns its rows.
func (db *DB) QueryUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Rows, error) {
	return db.queryContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

// QueryRowContext builds and executes a SELECT whose first result row is read
// through Row.Scan. The query is built before the database is touched.
func (db *DB) QueryRowContext(ctx context.Context, query *Query) (*Row, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildSelect() })
}

// QueryRowInsertContext executes INSERT ... RETURNING and exposes one row.
func (db *DB) QueryRowInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// QueryRowReplaceContext executes REPLACE ... RETURNING and exposes one row.
func (db *DB) QueryRowReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

// QueryRowUpdateContext executes UPDATE ... RETURNING and exposes one row.
func (db *DB) QueryRowUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

// QueryRowUpdateExprContext executes expression UPDATE ... RETURNING and
// exposes one row.
func (db *DB) QueryRowUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

// QueryRowDeleteContext executes DELETE ... RETURNING and exposes one row.
func (db *DB) QueryRowDeleteContext(ctx context.Context, query *Query) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return db.queryRowContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

// QueryRowUpsertContext executes an upsert with RETURNING and exposes one row.
func (db *DB) QueryRowUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Row, error) {
	return db.queryRowContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

// BeginTx starts a transaction using the supplied context and options.
func (db *DB) BeginTx(ctx context.Context, opts *sql.TxOptions) (*Tx, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	tx, err := db.pool.BeginTxx(ctx, opts)
	if err != nil {
		return nil, err
	}
	result := &Tx{tx: tx, dialect: db.dialect, logger: db.logger, plugins: db.plugins}
	if db.prepareCache != nil {
		result.prepareCache = newStatementCache(db.prepareCache.MaxSize(), db.dialect.Name())
	}
	return result, nil
}

// Dialect returns the transaction's dialect.
func (tx *Tx) Dialect() Dialect {
	if tx == nil {
		return nil
	}
	return tx.dialect
}

// NewQuery starts a query using the transaction's dialect.
func (tx *Tx) NewQuery() *Query {
	if tx == nil {
		return New(nil)
	}
	return New(tx.dialect)
}

// Model starts a transaction query using the transaction dialect and derives
// its table from a struct, pointer, slice or array model.
func (tx *Tx) Model(model any) *Query {
	return tx.NewQuery().Model(model)
}

// Commit commits the transaction.
func (tx *Tx) Commit() error {
	if tx == nil || tx.tx == nil {
		return fmt.Errorf("%w: nil transaction", ErrInvalidConfig)
	}
	if err := tx.tx.Commit(); err != nil {
		if tx.prepareCache != nil {
			_ = tx.prepareCache.Close()
		}
		return err
	}
	if tx.prepareCache != nil {
		_ = tx.prepareCache.Close()
	}
	if tx.onCommit != nil {
		tx.onCommit()
	}
	return nil
}

// Rollback rolls back the transaction. database/sql.ErrTxDone is preserved on
// repeated completion calls so callers can distinguish an already-finished tx.
func (tx *Tx) Rollback() error {
	if tx == nil || tx.tx == nil {
		return fmt.Errorf("%w: nil transaction", ErrInvalidConfig)
	}
	err := tx.tx.Rollback()
	if tx.prepareCache != nil {
		_ = tx.prepareCache.Close()
	}
	return err
}

func (tx *Tx) QueryContext(ctx context.Context, query *Query) (*Rows, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildSelect() })
}

func (tx *Tx) ExecInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// ExecReplaceContext executes MariaDB REPLACE inside the transaction.
func (tx *Tx) ExecReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

// ExecReplaceSelectContext executes MariaDB REPLACE ... SELECT in the transaction.
func (tx *Tx) ExecReplaceSelectContext(ctx context.Context, query *Query, columns []string, source *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) {
		return query.BuildReplaceSelect(columns, source)
	})
}

func (tx *Tx) ExecInsertSelectContext(ctx context.Context, query *Query, columns []string, source *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildInsertSelect(columns, source) })
}

func (tx *Tx) ExecUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

func (tx *Tx) ExecUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

func (tx *Tx) ExecDeleteContext(ctx context.Context, query *Query) (*Result, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.execContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

func (tx *Tx) ExecUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Result, error) {
	return tx.execContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

func (tx *Tx) QueryInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// QueryReplaceContext executes REPLACE ... RETURNING inside the transaction.
func (tx *Tx) QueryReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

func (tx *Tx) QueryUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

func (tx *Tx) QueryUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

func (tx *Tx) QueryDeleteContext(ctx context.Context, query *Query) (*Rows, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

func (tx *Tx) QueryUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Rows, error) {
	return tx.queryContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

// QueryRowContext builds and executes a SELECT whose first result row is read
// through Row.Scan. The query is built before the database is touched.
func (tx *Tx) QueryRowContext(ctx context.Context, query *Query) (*Row, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildSelect() })
}

// QueryRowInsertContext executes INSERT ... RETURNING and exposes one row.
func (tx *Tx) QueryRowInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildInsert(rows...) })
}

// QueryRowReplaceContext executes REPLACE ... RETURNING in the transaction.
func (tx *Tx) QueryRowReplaceContext(ctx context.Context, query *Query, rows ...map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildReplace(rows...) })
}

// QueryRowUpdateContext executes UPDATE ... RETURNING and exposes one row.
func (tx *Tx) QueryRowUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildUpdate(values) })
}

// QueryRowUpdateExprContext executes expression UPDATE ... RETURNING and
// exposes one row.
func (tx *Tx) QueryRowUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildUpdateExpr(values) })
}

// QueryRowDeleteContext executes DELETE ... RETURNING and exposes one row.
func (tx *Tx) QueryRowDeleteContext(ctx context.Context, query *Query) (*Row, error) {
	if query == nil {
		return nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return tx.queryRowContext(ctx, func() (string, []any, error) { return query.BuildDelete() })
}

// QueryRowUpsertContext executes an upsert with RETURNING and exposes one row.
func (tx *Tx) QueryRowUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Row, error) {
	return tx.queryRowContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

func (tx *Tx) validateCall(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if tx == nil || tx.tx == nil {
		return fmt.Errorf("%w: nil transaction", ErrInvalidConfig)
	}
	return nil
}

func (tx *Tx) execContext(ctx context.Context, build func() (string, []any, error)) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	return executeContextWithPlugins(ctx, tx.executionExecutor(), tx.logger, tx.plugins, build)
}

func (tx *Tx) queryContext(ctx context.Context, build func() (string, []any, error)) (*Rows, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	return queryContextWithPlugins(ctx, tx.executionExecutor(), tx.logger, tx.plugins, build)
}

func (tx *Tx) queryRowContext(ctx context.Context, build func() (string, []any, error)) (*Row, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	return queryRowContextWithPlugins(ctx, tx.executionExecutor(), tx.logger, tx.plugins, build)
}

func (db *DB) execContext(ctx context.Context, build func() (string, []any, error)) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	return executeContextWithPlugins(ctx, db.executionExecutor(), db.logger, db.plugins, build)
}

func (db *DB) queryContext(ctx context.Context, build func() (string, []any, error)) (*Rows, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	return queryContextWithPlugins(ctx, db.executionExecutor(), db.logger, db.plugins, build)
}

func (db *DB) queryRowContext(ctx context.Context, build func() (string, []any, error)) (*Row, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	return queryRowContextWithPlugins(ctx, db.executionExecutor(), db.logger, db.plugins, build)
}

func (db *DB) executionExecutor() sqlExecutor {
	if db != nil && db.prepareCache != nil {
		return cachedExecutor{cache: db.prepareCache, preparer: db.pool.DB, fallback: db.pool.DB}
	}
	return db.pool.DB
}

func (tx *Tx) executionExecutor() sqlExecutor {
	if tx != nil && tx.prepareCache != nil {
		return cachedExecutor{cache: tx.prepareCache, preparer: tx.tx.Tx, fallback: tx.tx.Tx}
	}
	return tx.tx.Tx
}

func executeContext(ctx context.Context, executor sqlExecutor, logger TraceLogger, build func() (string, []any, error)) (*Result, error) {
	return executeContextWithPlugins(ctx, executor, logger, nil, build)
}

func executeContextWithPlugins(ctx context.Context, executor sqlExecutor, logger TraceLogger, plugins *pluginRegistry, build func() (string, []any, error)) (*Result, error) {
	begin := time.Now()
	text, args, err := build()
	if err != nil {
		traceExecution(logger, ctx, begin, "", -1, err)
		return nil, err
	}
	activePlugins := plugins != nil && plugins.hasExecutionPlugins()
	var event *ExecutionEvent
	if activePlugins {
		event = &ExecutionEvent{Kind: ExecutionKindExec, SQL: text, Args: append([]any(nil), args...), StartedAt: begin, Rows: -1}
		if err := plugins.before(ctx, event); err != nil {
			traceExecution(logger, ctx, begin, text, -1, err)
			return nil, err
		}
	}
	result, err := executor.ExecContext(ctx, text, args...)
	rows := int64(-1)
	if result != nil {
		if affected, affectedErr := result.RowsAffected(); affectedErr == nil {
			rows = affected
		}
	}
	if activePlugins {
		event.Rows = rows
		err = joinPluginErrors(err, plugins.after(ctx, event, err))
	}
	traceExecution(logger, ctx, begin, text, rows, err)
	if err != nil {
		return nil, err
	}
	return &Result{result: result}, nil
}

func queryContext(ctx context.Context, executor sqlExecutor, logger TraceLogger, build func() (string, []any, error)) (*Rows, error) {
	return queryContextWithPlugins(ctx, executor, logger, nil, build)
}

func queryContextWithPlugins(ctx context.Context, executor sqlExecutor, logger TraceLogger, plugins *pluginRegistry, build func() (string, []any, error)) (*Rows, error) {
	begin := time.Now()
	source := ""
	if logger != nil {
		source = executionCaller()
	}
	text, args, err := build()
	if err != nil {
		traceExecutionSource(logger, ctx, begin, "", -1, err, source)
		return nil, err
	}
	activePlugins := plugins != nil && plugins.hasExecutionPlugins()
	var event *ExecutionEvent
	if activePlugins {
		event = &ExecutionEvent{Kind: ExecutionKindQuery, SQL: text, Args: append([]any(nil), args...), StartedAt: begin, Rows: -1}
		if err := plugins.before(ctx, event); err != nil {
			traceExecutionSource(logger, ctx, begin, text, -1, err, source)
			return nil, err
		}
	}
	rows, err := executor.QueryContext(ctx, text, args...)
	if activePlugins {
		err = joinPluginErrors(err, plugins.after(ctx, event, err))
	}
	if err != nil {
		// A successful QueryContext may still be rejected by an AfterExecute
		// hook. Release the driver's result set before returning that hook error.
		if rows != nil {
			_ = rows.Close()
		}
		traceExecutionSource(logger, ctx, begin, text, -1, err, source)
		return nil, err
	}
	result := &Rows{rows: rows}
	if logger != nil {
		result.trace = func(count int64, iterationErr error) {
			traceExecutionSource(logger, ctx, begin, text, count, iterationErr, source)
		}
	}
	return result, nil
}

func queryRowContext(ctx context.Context, executor sqlExecutor, logger TraceLogger, build func() (string, []any, error)) (*Row, error) {
	return queryRowContextWithPlugins(ctx, executor, logger, nil, build)
}

func queryRowContextWithPlugins(ctx context.Context, executor sqlExecutor, logger TraceLogger, plugins *pluginRegistry, build func() (string, []any, error)) (*Row, error) {
	begin := time.Now()
	source := ""
	if logger != nil {
		source = executionCaller()
	}
	text, args, err := build()
	if err != nil {
		traceExecutionSource(logger, ctx, begin, "", -1, err, source)
		return nil, err
	}
	activePlugins := plugins != nil && plugins.hasExecutionPlugins()
	var event *ExecutionEvent
	if activePlugins {
		event = &ExecutionEvent{Kind: ExecutionKindQueryRow, SQL: text, Args: append([]any(nil), args...), StartedAt: begin, Rows: -1}
		if err := plugins.before(ctx, event); err != nil {
			traceExecutionSource(logger, ctx, begin, text, -1, err, source)
			return nil, err
		}
	}
	row := executor.QueryRowContext(ctx, text, args...)
	if activePlugins {
		if hookErr := plugins.after(ctx, event, nil); hookErr != nil {
			traceExecutionSource(logger, ctx, begin, text, -1, hookErr, source)
			return nil, hookErr
		}
	}
	result := &Row{row: row}
	if logger != nil {
		result.trace = func(count int64, iterationErr error) {
			traceExecutionSource(logger, ctx, begin, text, count, iterationErr, source)
		}
	}
	return result, nil
}

func traceExecution(logger TraceLogger, ctx context.Context, begin time.Time, text string, rows int64, err error) {
	if logger == nil {
		return
	}
	traceExecutionSource(logger, ctx, begin, text, rows, err, executionCaller())
}

func traceExecutionSource(logger TraceLogger, ctx context.Context, begin time.Time, text string, rows int64, err error, source string) {
	if logger == nil {
		return
	}
	fc := func() (string, int64) { return text, rows }
	if sourceLogger, ok := logger.(sourceTraceLogger); ok {
		sourceLogger.TraceWithSource(ctx, begin, fc, err, source)
		return
	}
	logger.Trace(ctx, begin, fc, err)
}

func executionCaller() string {
	pcs := make([]uintptr, 16)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		file := filepath.Base(frame.File)
		if file != "execution.go" && file != "result.go" {
			return fmt.Sprintf("%s:%d", filepath.Base(frame.File), frame.Line)
		}
		if !more {
			break
		}
	}
	return "execution.go:0"
}

func (db *DB) validateCall(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if db == nil || db.pool == nil {
		return fmt.Errorf("%w: nil ORM database", ErrInvalidConfig)
	}
	return nil
}

func validateExecutionConfig(config Config) error {
	if config.DSN == "" {
		return fmt.Errorf("%w: empty DSN", ErrInvalidConfig)
	}
	if err := validateDialect(config.Dialect); err != nil {
		return err
	}
	if config.Driver == "" {
		return fmt.Errorf("%w: empty driver", ErrInvalidConfig)
	}
	if !driverMatchesDialect(config.Driver, config.Dialect) {
		return fmt.Errorf("%w: driver %q does not match %s dialect", ErrInvalidConfig, config.Driver, config.Dialect.Name())
	}
	if config.MaxOpenConns < 0 || config.MaxIdleConns < 0 || config.ConnMaxLifetime < 0 || config.ConnMaxIdleTime < 0 {
		return fmt.Errorf("%w: negative pool setting", ErrInvalidConfig)
	}
	if config.PrepareCacheSize < 0 {
		return fmt.Errorf("%w: negative prepared statement cache size", ErrInvalidConfig)
	}
	return nil
}

func validateDialect(d Dialect) error {
	if d == nil {
		return fmt.Errorf("%w: nil dialect", ErrInvalidConfig)
	}
	if name := strings.ToLower(d.Name()); name != "mysql" && name != "mariadb" && name != "postgres" {
		return fmt.Errorf("%w: unsupported execution dialect %q", ErrInvalidConfig, d.Name())
	}
	return nil
}

func driverMatchesDialect(driver string, d Dialect) bool {
	driver = strings.ToLower(strings.TrimSpace(driver))
	switch strings.ToLower(d.Name()) {
	case "mysql":
		return driver == "mysql"
	case "mariadb":
		return driver == "mysql"
	case "postgres":
		return driver == "postgres" || driver == "pgx"
	default:
		return false
	}
}

func driverForDialect(d Dialect) string {
	if strings.EqualFold(d.Name(), "mysql") || strings.EqualFold(d.Name(), "mariadb") {
		return "mysql"
	}
	return "pgx"
}

func applyPoolConfig(pool *sqlx.DB, config Config) {
	if config.MaxOpenConns > 0 {
		pool.SetMaxOpenConns(config.MaxOpenConns)
	}
	if config.MaxIdleConns > 0 {
		pool.SetMaxIdleConns(config.MaxIdleConns)
	}
	if config.ConnMaxLifetime > 0 {
		pool.SetConnMaxLifetime(config.ConnMaxLifetime)
	}
	if config.ConnMaxIdleTime > 0 {
		pool.SetConnMaxIdleTime(config.ConnMaxIdleTime)
	}
}
