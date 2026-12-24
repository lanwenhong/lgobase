package orm

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
)

type modelDestination struct {
	root        reflect.Value
	structType  reflect.Type
	isSlice     bool
	elemPointer bool
}

// ScanContext reads model fields from the query result. A nil query derives
// the table from dest through Model.
func (db *DB) ScanContext(ctx context.Context, query *Query, dest any) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, db, query, dest, modelReadAll)
}

// FindContext reads all result rows into a struct or slice destination.
func (db *DB) FindContext(ctx context.Context, query *Query, dest any) error {
	return db.ScanContext(ctx, query, dest)
}

// FirstContext reads the first row ordered by primary key when one is
// declared, returning sql.ErrNoRows when the result is empty.
func (db *DB) FirstContext(ctx context.Context, query *Query, dest any) error {
	return db.readOneContext(ctx, query, dest, modelReadFirst)
}

// LastContext reads the last row ordered by primary key when one is declared.
func (db *DB) LastContext(ctx context.Context, query *Query, dest any) error {
	return db.readOneContext(ctx, query, dest, modelReadLast)
}

// TakeContext reads one row without adding an ordering clause.
func (db *DB) TakeContext(ctx context.Context, query *Query, dest any) error {
	return db.readOneContext(ctx, query, dest, modelReadTake)
}

func (db *DB) readOneContext(ctx context.Context, query *Query, dest any, mode modelReadMode) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, db, query, dest, mode)
}

func (tx *Tx) ScanContext(ctx context.Context, query *Query, dest any) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, tx, query, dest, modelReadAll)
}

func (tx *Tx) FindContext(ctx context.Context, query *Query, dest any) error {
	return tx.ScanContext(ctx, query, dest)
}

func (tx *Tx) FirstContext(ctx context.Context, query *Query, dest any) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, tx, query, dest, modelReadFirst)
}

func (tx *Tx) LastContext(ctx context.Context, query *Query, dest any) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, tx, query, dest, modelReadLast)
}

func (tx *Tx) TakeContext(ctx context.Context, query *Query, dest any) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return scanModelContext(ctx, tx, query, dest, modelReadTake)
}

type modelQueryExecutor interface {
	QueryContext(context.Context, *Query) (*Rows, error)
}

type modelReadMode uint8

const (
	modelReadAll modelReadMode = iota
	modelReadFirst
	modelReadLast
	modelReadTake
)

type modelRowPlan interface {
	DirectScanSupported() bool
	DirectScanArgs(reflect.Value, []any) bool
	Decode([]any) ([]ModelFieldValue, error)
}

type modelRowPlanCacheKey struct {
	typ     reflect.Type
	columns string
}

const maxModelRowPlanCacheEntries = 1024

var (
	modelRowPlanCache      sync.Map // map[modelRowPlanCacheKey]modelRowPlan
	modelRowPlanCacheCount atomic.Uint64
)

func cachedModelRowPlan(typ reflect.Type, meta *ModelMeta, columns []string) (modelRowPlan, error) {
	key := modelRowPlanCacheKey{typ: typ, columns: strings.Join(columns, "\x00")}
	if cached, ok := modelRowPlanCache.Load(key); ok {
		return cached.(modelRowPlan), nil
	}
	plan, err := meta.PrepareRow(columns)
	if err != nil {
		return nil, err
	}
	if modelRowPlanCacheCount.Load() >= maxModelRowPlanCacheEntries {
		return plan, nil
	}
	actual, _ := modelRowPlanCache.LoadOrStore(key, modelRowPlan(plan))
	if actual == plan {
		modelRowPlanCacheCount.Add(1)
	}
	return actual.(modelRowPlan), nil
}

func scanModelContext(ctx context.Context, executor modelQueryExecutor, query *Query, dest any, mode modelReadMode) (err error) {
	destination, err := describeDestination(dest)
	if err != nil {
		return err
	}
	meta, err := DescribeModel(reflect.New(destination.structType).Interface())
	if err != nil {
		return err
	}
	if mode != modelReadAll && destination.isSlice {
		return fmt.Errorf("%w: single-row read requires a struct destination", ErrInvalidModel)
	}
	if query == nil {
		query = New(nil)
		if d, ok := executor.(*DB); ok {
			query = d.Model(dest)
		} else if tx, ok := executor.(*Tx); ok {
			query = tx.Model(dest)
		}
	}
	if mode != modelReadAll {
		query = query.Limit(1)
		if mode == modelReadFirst || mode == modelReadLast {
			direction := Desc
			if mode == modelReadFirst {
				direction = Asc
			}
			for _, key := range meta.PrimaryKeys {
				query = query.OrderBy(key.Column, direction)
			}
		}
	}
	rows, err := executor.QueryContext(ctx, query)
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
	plan, err := cachedModelRowPlan(destination.structType, meta, columns)
	if err != nil {
		return err
	}
	if destination.isSlice {
		const initialModelSliceCapacity = 16
		destination.root.Set(reflect.MakeSlice(destination.root.Type(), 0, initialModelSliceCapacity))
	}
	raw := make([]any, len(columns))
	scanArgs := make([]any, len(columns))
	for i := range raw {
		scanArgs[i] = &raw[i]
	}
	directScan := plan.DirectScanSupported()
	directArgs := make([]any, len(columns))
	count := 0
	for rows.Next() {
		if directScan {
			if !destination.isSlice && count > 0 {
				return fmt.Errorf("%w: multiple rows for struct destination", ErrInvalidRow)
			}
			target := destination.root
			var element reflect.Value
			if destination.isSlice {
				element = reflect.New(destination.structType).Elem()
				target = element
			}
			if plan.DirectScanArgs(target, directArgs) {
				if err := rows.Scan(directArgs...); err != nil {
					return err
				}
				if destination.isSlice {
					if destination.elemPointer {
						pointer := reflect.New(destination.structType)
						pointer.Elem().Set(element)
						appendModelSliceValue(destination.root, pointer)
					} else {
						appendModelSliceValue(destination.root, element)
					}
				}
				count++
				continue
			}
		}
		if err := rows.Scan(scanArgs...); err != nil {
			return err
		}
		values, err := plan.Decode(raw)
		if err != nil {
			return err
		}
		if destination.isSlice {
			element := reflect.New(destination.structType).Elem()
			if err := assignModelValues(element, values); err != nil {
				return err
			}
			if destination.elemPointer {
				pointer := reflect.New(destination.structType)
				pointer.Elem().Set(element)
				appendModelSliceValue(destination.root, pointer)
			} else {
				appendModelSliceValue(destination.root, element)
			}
		} else {
			if count > 0 {
				return fmt.Errorf("%w: multiple rows for struct destination", ErrInvalidRow)
			}
			if err := assignModelValues(destination.root, values); err != nil {
				return err
			}
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !destination.isSlice && count == 0 && mode != modelReadAll {
		return sql.ErrNoRows
	}
	return nil
}

func appendModelSliceValue(slice, value reflect.Value) {
	length := slice.Len()
	if length == slice.Cap() {
		newCapacity := slice.Cap() * 2
		if newCapacity < 1 {
			newCapacity = 1
		}
		grown := reflect.MakeSlice(slice.Type(), length, newCapacity)
		reflect.Copy(grown, slice)
		slice.Set(grown)
	}
	slice.SetLen(length + 1)
	slice.Index(length).Set(value)
}

func describeDestination(dest any) (modelDestination, error) {
	value := reflect.ValueOf(dest)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return modelDestination{}, fmt.Errorf("%w: destination must be a non-nil pointer", ErrInvalidModel)
	}
	target := value.Elem()
	if target.Kind() == reflect.Slice {
		element := target.Type().Elem()
		elemPointer := element.Kind() == reflect.Pointer
		if elemPointer {
			element = element.Elem()
		}
		if element.Kind() != reflect.Struct || element.Name() == "" {
			return modelDestination{}, fmt.Errorf("%w: destination slice must contain named structs", ErrInvalidModel)
		}
		return modelDestination{root: target, structType: element, isSlice: true, elemPointer: elemPointer}, nil
	}
	if target.Kind() != reflect.Struct || target.Type().Name() == "" {
		return modelDestination{}, fmt.Errorf("%w: destination must point to a named struct or slice", ErrInvalidModel)
	}
	return modelDestination{root: target, structType: target.Type()}, nil
}

func assignModelValues(target reflect.Value, values []ModelFieldValue) error {
	for _, value := range values {
		if value.State == FieldUnselected {
			continue
		}
		field, err := settableFieldByIndex(target, value.Field.Index)
		if err != nil {
			return err
		}
		if value.State == FieldNull {
			// Scanner-backed value types need to see SQL NULL themselves. This
			// preserves database/sql semantics for types such as sql.NullString
			// while ordinary non-nullable fields still fail explicitly below.
			if converted, convertErr := value.Field.Convert(nil); convertErr == nil {
				convertedValue := reflect.ValueOf(converted)
				if convertedValue.IsValid() && convertedValue.Type().AssignableTo(field.Type()) {
					field.Set(convertedValue)
					continue
				}
			} else if isScannerField(field) {
				return convertErr
			}
			switch field.Kind() {
			case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
				field.Set(reflect.Zero(field.Type()))
			default:
				return fmt.Errorf("%w: NULL cannot populate %s", ErrInvalidConversion, value.Field.Column)
			}
			continue
		}
		converted := reflect.ValueOf(value.Value)
		if !converted.IsValid() || !converted.Type().AssignableTo(field.Type()) {
			return fmt.Errorf("%w: column %s has incompatible value", ErrInvalidConversion, value.Field.Column)
		}
		field.Set(converted)
	}
	return nil
}

func isScannerField(field reflect.Value) bool {
	typeOfScanner := reflect.TypeOf((*sql.Scanner)(nil)).Elem()
	if field.Type().Implements(typeOfScanner) {
		return true
	}
	return field.CanAddr() && field.Addr().Type().Implements(typeOfScanner)
}

func settableFieldByIndex(value reflect.Value, index []int) (reflect.Value, error) {
	for _, position := range index {
		for value.Kind() == reflect.Pointer {
			if value.IsNil() {
				if !value.CanSet() {
					return reflect.Value{}, fmt.Errorf("%w: embedded field cannot be allocated", ErrInvalidModel)
				}
				value.Set(reflect.New(value.Type().Elem()))
			}
			value = value.Elem()
		}
		if value.Kind() != reflect.Struct || position < 0 || position >= value.NumField() {
			return reflect.Value{}, fmt.Errorf("%w: invalid field path", ErrInvalidModel)
		}
		value = value.Field(position)
	}
	if !value.CanSet() {
		return reflect.Value{}, fmt.Errorf("%w: field is not settable", ErrInvalidModel)
	}
	return value, nil
}
