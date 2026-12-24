package orm

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
)

// Prepared is an ORM-owned prepared statement. The SQL text is built
// and validated before preparation. Callers may omit arguments to reuse the
// values captured during preparation, or provide exactly one value per
// placeholder to execute the same safe SQL with different data.
type Prepared struct {
	stmt    *sql.Stmt
	text    string
	args    []any
	logger  TraceLogger
	plugins *pluginRegistry

	closeOnce sync.Once
	closeErr  error
}

type preparedExecutor struct{ stmt *sql.Stmt }

func (e preparedExecutor) QueryContext(ctx context.Context, _ string, args ...any) (*sql.Rows, error) {
	return e.stmt.QueryContext(ctx, args...)
}

func (e preparedExecutor) QueryRowContext(ctx context.Context, _ string, args ...any) *sql.Row {
	return e.stmt.QueryRowContext(ctx, args...)
}

func (e preparedExecutor) ExecContext(ctx context.Context, _ string, args ...any) (sql.Result, error) {
	return e.stmt.ExecContext(ctx, args...)
}

func newPrepared(stmt *sql.Stmt, text string, args []any, logger TraceLogger, plugins *pluginRegistry) *Prepared {
	return &Prepared{
		stmt:    stmt,
		text:    text,
		args:    append([]any(nil), args...),
		logger:  logger,
		plugins: plugins,
	}
}

func (p *Prepared) arguments(args []any) ([]any, error) {
	if p == nil || p.stmt == nil {
		return nil, fmt.Errorf("%w: nil prepared statement", ErrInvalidConfig)
	}
	if len(args) == 0 {
		return p.args, nil
	}
	if len(args) != len(p.args) {
		return nil, fmt.Errorf("%w: prepared statement expects %d arguments, got %d", ErrInvalidValues, len(p.args), len(args))
	}
	return args, nil
}

// SQL returns the validated SQL text owned by the prepared statement.
func (p *Prepared) SQL() string {
	if p == nil {
		return ""
	}
	return p.text
}

// QueryContext executes a prepared statement that returns rows. This includes
// SELECT and dialect-supported DML with RETURNING.
func (p *Prepared) QueryContext(ctx context.Context, args ...any) (*Rows, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	values, err := p.arguments(args)
	if err != nil {
		return nil, err
	}
	return queryContextWithPlugins(ctx, preparedExecutor{stmt: p.stmt}, p.logger, p.plugins, func() (string, []any, error) {
		return p.text, values, nil
	})
}

// QueryRowContext executes a prepared row-returning statement and returns one
// deferred row.
func (p *Prepared) QueryRowContext(ctx context.Context, args ...any) (*Row, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	values, err := p.arguments(args)
	if err != nil {
		return nil, err
	}
	return queryRowContextWithPlugins(ctx, preparedExecutor{stmt: p.stmt}, p.logger, p.plugins, func() (string, []any, error) {
		return p.text, values, nil
	})
}

// ExecContext executes the prepared statement without returning rows.
func (p *Prepared) ExecContext(ctx context.Context, args ...any) (*Result, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	values, err := p.arguments(args)
	if err != nil {
		return nil, err
	}
	return executeContextWithPlugins(ctx, preparedExecutor{stmt: p.stmt}, p.logger, p.plugins, func() (string, []any, error) {
		return p.text, values, nil
	})
}

// Close releases the underlying prepared statement.
func (p *Prepared) Close() error {
	if p == nil || p.stmt == nil {
		return nil
	}
	p.closeOnce.Do(func() { p.closeErr = p.stmt.Close() })
	return p.closeErr
}

func buildPrepared(query *Query) (string, []any, error) {
	if query == nil {
		return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	return query.BuildSelect()
}

func prepareWithContext(ctx context.Context, prepare func(context.Context, string) (*sql.Stmt, error), logger TraceLogger, plugins *pluginRegistry, build func() (string, []any, error)) (*Prepared, error) {
	text, args, err := build()
	if err != nil {
		return nil, err
	}
	stmt, err := prepare(ctx, text)
	if err != nil {
		return nil, err
	}
	return newPrepared(stmt, text, args, logger, plugins), nil
}

func (db *DB) prepareContext(ctx context.Context, build func() (string, []any, error)) (*Prepared, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	return prepareWithContext(ctx, db.pool.PrepareContext, db.logger, db.plugins, build)
}

func (tx *Tx) prepareContext(ctx context.Context, build func() (string, []any, error)) (*Prepared, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	return prepareWithContext(ctx, tx.tx.PrepareContext, tx.logger, tx.plugins, build)
}

// PrepareContext builds and prepares a SELECT using the database pool.
func (db *DB) PrepareContext(ctx context.Context, query *Query) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) { return buildPrepared(query) })
}

// PrepareContext builds and prepares a SELECT on the transaction connection.
func (tx *Tx) PrepareContext(ctx context.Context, query *Query) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) { return buildPrepared(query) })
}

// PrepareInsertContext prepares a structured INSERT with a fixed column and
// row shape. Values can be replaced at execution time with Prepared.ExecContext.
func (db *DB) PrepareInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildInsert(rows...)
	})
}

func (tx *Tx) PrepareInsertContext(ctx context.Context, query *Query, rows ...map[string]any) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildInsert(rows...)
	})
}

// PrepareUpdateContext prepares a value-only UPDATE with a fixed SET shape.
func (db *DB) PrepareUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildUpdate(values)
	})
}

func (tx *Tx) PrepareUpdateContext(ctx context.Context, query *Query, values map[string]any) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildUpdate(values)
	})
}

// PrepareUpdateExprContext prepares an expression UPDATE with a fixed SET shape.
func (db *DB) PrepareUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildUpdateExpr(values)
	})
}

func (tx *Tx) PrepareUpdateExprContext(ctx context.Context, query *Query, values map[string]any) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildUpdateExpr(values)
	})
}

// PrepareDeleteContext prepares a DELETE with a fixed predicate shape.
func (db *DB) PrepareDeleteContext(ctx context.Context, query *Query) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildDelete()
	})
}

func (tx *Tx) PrepareDeleteContext(ctx context.Context, query *Query) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) {
		if query == nil {
			return "", nil, fmt.Errorf("%w: nil query", ErrInvalidConfig)
		}
		return query.BuildDelete()
	})
}

// PrepareUpsertContext prepares an INSERT with a fixed upsert and row shape.
func (db *DB) PrepareUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Prepared, error) {
	return db.prepareContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}

func (tx *Tx) PrepareUpsertContext(ctx context.Context, upsert Upsert, rows ...map[string]any) (*Prepared, error) {
	return tx.prepareContext(ctx, func() (string, []any, error) { return upsert.BuildInsert(rows...) })
}
