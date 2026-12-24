package orm

import (
	"database/sql"
	"errors"
)

// Result wraps database/sql.Result and keeps write-result handling on the ORM
// execution layer. It also implements sql.Result for integrations that accept
// the standard interface.
type Result struct {
	result       sql.Result
	rowsAffected *int64
}

// LastInsertId returns the driver-provided generated identifier. PostgreSQL
// drivers commonly return an unsupported-operation error here, so callers must
// handle the error instead of assuming every driver implements it.
func (r *Result) LastInsertId() (int64, error) {
	if r == nil || r.result == nil {
		return 0, ErrInvalidConfig
	}
	return r.result.LastInsertId()
}

// RowsAffected returns the number of rows reported by the driver.
func (r *Result) RowsAffected() (int64, error) {
	if r == nil {
		return 0, ErrInvalidConfig
	}
	if r.result == nil {
		if r.rowsAffected != nil {
			return *r.rowsAffected, nil
		}
		return 0, ErrInvalidConfig
	}
	return r.result.RowsAffected()
}

// Rows wraps database/sql.Rows while keeping result-set handling on the ORM
// execution layer. Callers remain responsible for closing rows after use.
type Rows struct {
	rows     *sql.Rows
	trace    func(int64, error)
	count    int64
	finished bool
}

// Next advances to the next row.
func (r *Rows) Next() bool {
	if r == nil || r.rows == nil {
		return false
	}
	if r.rows.Next() {
		r.count++
		return true
	}
	r.finish(r.rows.Err())
	return false
}

// Scan copies the current row into dest.
func (r *Rows) Scan(dest ...any) error {
	if r == nil || r.rows == nil {
		return ErrInvalidConfig
	}
	return r.rows.Scan(dest...)
}

// Close releases the underlying result set.
func (r *Rows) Close() error {
	if r == nil || r.rows == nil {
		return nil
	}
	err := r.rows.Close()
	if err != nil {
		r.finish(err)
	} else {
		r.finish(r.rows.Err())
	}
	return err
}

// Err reports an error encountered during iteration.
func (r *Rows) Err() error {
	if r == nil || r.rows == nil {
		return ErrInvalidConfig
	}
	err := r.rows.Err()
	if err != nil {
		r.finish(err)
	}
	return err
}

// Columns returns the result column names.
func (r *Rows) Columns() ([]string, error) {
	if r == nil || r.rows == nil {
		return nil, ErrInvalidConfig
	}
	return r.rows.Columns()
}

// ColumnTypes returns metadata for the result columns.
func (r *Rows) ColumnTypes() ([]*sql.ColumnType, error) {
	if r == nil || r.rows == nil {
		return nil, ErrInvalidConfig
	}
	return r.rows.ColumnTypes()
}

// NextResultSet advances to the next result set when the driver supports it.
func (r *Rows) NextResultSet() bool {
	if r == nil || r.rows == nil {
		return false
	}
	if r.rows.NextResultSet() {
		return true
	}
	r.finish(r.rows.Err())
	return false
}

func (r *Rows) finish(err error) {
	if r == nil || r.finished {
		return
	}
	r.finished = true
	if r.trace != nil {
		r.trace(r.count, err)
	}
}

// Row wraps database/sql.Row and preserves its deferred error behavior.
type Row struct {
	row      *sql.Row
	trace    func(int64, error)
	finished bool
}

// Scan copies the single result row into dest.
func (r *Row) Scan(dest ...any) error {
	if r == nil || r.row == nil {
		return ErrInvalidConfig
	}
	err := r.row.Scan(dest...)
	count := int64(1)
	if errors.Is(err, sql.ErrNoRows) {
		count = 0
	}
	r.finish(count, err)
	return err
}

// Err reports an error deferred by the underlying row.
func (r *Row) Err() error {
	if r == nil || r.row == nil {
		return ErrInvalidConfig
	}
	err := r.row.Err()
	if err != nil {
		r.finish(0, err)
	}
	return err
}

func (r *Row) finish(count int64, err error) {
	if r == nil || r.finished {
		return
	}
	r.finished = true
	if r.trace != nil {
		r.trace(count, err)
	}
}
