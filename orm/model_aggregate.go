package orm

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
)

const pluckInitialCapacity = 16

// CountContext returns the number of rows matched by query. Final ordering and
// pagination are ignored. DISTINCT, GROUP BY, HAVING and set operations retain
// their semantics through a derived-table count.
func (db *DB) CountContext(ctx context.Context, query *Query) (int64, error) {
	if err := db.validateCall(ctx); err != nil {
		return 0, err
	}
	return countContext(ctx, db, query)
}

// PluckContext selects one validated column into a scalar slice.
func (db *DB) PluckContext(ctx context.Context, query *Query, column string, dest any) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	return pluckContext(ctx, db, query, column, dest)
}

func (tx *Tx) CountContext(ctx context.Context, query *Query) (int64, error) {
	if err := tx.validateCall(ctx); err != nil {
		return 0, err
	}
	return countContext(ctx, tx, query)
}

func (tx *Tx) PluckContext(ctx context.Context, query *Query, column string, dest any) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return pluckContext(ctx, tx, query, column, dest)
}

type modelCountExecutor interface {
	queryContext(context.Context, func() (string, []any, error)) (*Rows, error)
}

func countContext(ctx context.Context, executor modelCountExecutor, query *Query) (count int64, err error) {
	if query == nil {
		return 0, fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	rows, err := executor.queryContext(ctx, func() (string, []any, error) {
		return query.BuildCount()
	})
	if err != nil {
		return 0, err
	}
	defer func() {
		if closeErr := rows.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, err
		}
		return 0, sql.ErrNoRows
	}
	if err := rows.Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func pluckContext(ctx context.Context, executor modelQueryExecutor, query *Query, column string, dest any) (err error) {
	target, element, err := describePluckDestination(dest)
	if err != nil {
		return err
	}
	if query == nil {
		return fmt.Errorf("%w: nil query", ErrInvalidConfig)
	}
	selected := query.Select(column)
	rows, err := executor.QueryContext(ctx, selected)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := rows.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
	}()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	if len(columns) != 1 {
		return fmt.Errorf("%w: pluck requires one result column", ErrInvalidRow)
	}
	if handled, err := fastPluckInt(rows, target); handled {
		return err
	}
	target.Set(reflect.MakeSlice(target.Type(), 0, pluckInitialCapacity))
	for rows.Next() {
		var raw any
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		converted, err := ConvertValue(raw, element)
		if err != nil {
			return err
		}
		if converted == nil {
			target.Set(reflect.Append(target, reflect.Zero(element)))
			continue
		}
		value := reflect.ValueOf(converted)
		if !value.Type().AssignableTo(element) {
			return fmt.Errorf("%w: pluck value cannot populate %s", ErrInvalidConversion, element)
		}
		target.Set(reflect.Append(target, value))
	}
	return rows.Err()
}

// fastPluckInt keeps the common []int path out of reflect.Append and the
// general conversion interface. It deliberately handles only the exact []int
// destination so named types, pointers, Scanner implementations and NULL
// semantics continue through the generic conversion path below.
func fastPluckInt(rows *Rows, target reflect.Value) (bool, error) {
	if target.Type() != reflect.TypeOf([]int{}) {
		return false, nil
	}
	element := reflect.TypeOf(int(0))
	values := make([]int, 0, pluckInitialCapacity)
	setTarget := func() { target.Set(reflect.ValueOf(values)) }
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	for rows.Next() {
		var raw sql.NullInt64
		if err := rows.Scan(&raw); err != nil {
			setTarget()
			return true, err
		}
		if !raw.Valid {
			_, err := ConvertValue(nil, element)
			setTarget()
			return true, err
		}
		if raw.Int64 < minInt || raw.Int64 > maxInt {
			_, err := ConvertValue(raw.Int64, element)
			setTarget()
			return true, err
		}
		values = append(values, int(raw.Int64))
	}
	setTarget()
	return true, rows.Err()
}

func describePluckDestination(dest any) (reflect.Value, reflect.Type, error) {
	value := reflect.ValueOf(dest)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return reflect.Value{}, nil, fmt.Errorf("%w: pluck destination must be a non-nil pointer", ErrInvalidModel)
	}
	target := value.Elem()
	if target.Kind() != reflect.Slice {
		return reflect.Value{}, nil, fmt.Errorf("%w: pluck destination must point to a slice", ErrInvalidModel)
	}
	return target, target.Type().Elem(), nil
}
