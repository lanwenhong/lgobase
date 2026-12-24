package orm

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	sqldialect "github.com/lanwenhong/lgobase/orm/dialect"
)

type modelWriteExecutor interface {
	NewQuery() *Query
	Dialect() Dialect
	execContext(context.Context, func() (string, []any, error)) (*Result, error)
	queryContext(context.Context, func() (string, []any, error)) (*Rows, error)
}

// CreateContext inserts one struct model. A selected column list is optional
// and uses model field names or mapped lorm column names. Zero auto-increment
// fields are omitted unless explicitly selected.
func (db *DB) CreateContext(ctx context.Context, model any, columns ...string) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := db.TransactionContext(ctx, func(tx *Tx) error {
			var err error
			result, err = runCreateLifecycle(ctx, tx, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyCreateTimestamps(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return createModelContext(ctx, db, model, columns)
}

func (tx *Tx) CreateContext(ctx context.Context, model any, columns ...string) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := tx.TransactionContext(ctx, func(nested *Tx) error {
			var err error
			result, err = runCreateLifecycle(ctx, nested, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyCreateTimestamps(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return createModelContext(ctx, tx, model, columns)
}

// UpdateModelContext updates one struct model using its primary key. The
// optional column list selects mapped fields and never permits primary keys.
func (db *DB) UpdateModelContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := db.TransactionContext(ctx, func(tx *Tx) error {
			var err error
			result, err = runUpdateLifecycle(ctx, tx, query, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyUpdateTimestamp(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return updateModelContext(ctx, db, query, model, columns)
}

func (tx *Tx) UpdateModelContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := tx.TransactionContext(ctx, func(nested *Tx) error {
			var err error
			result, err = runUpdateLifecycle(ctx, nested, query, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyUpdateTimestamp(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return updateModelContext(ctx, tx, query, model, columns)
}

// UpdateModelOptimisticContext updates one versioned model using its primary
// key and current version as predicates. The version column is incremented in
// the same statement. A zero affected-row result is returned as
// ErrOptimisticConflict and the model is left unchanged.
func (db *DB) UpdateModelOptimisticContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := db.TransactionContext(ctx, func(tx *Tx) error {
			var err error
			result, err = runOptimisticUpdateLifecycle(ctx, tx, query, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyUpdateTimestamp(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return updateModelOptimisticContext(ctx, db, query, model, columns)
}

func (tx *Tx) UpdateModelOptimisticContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := tx.TransactionContext(ctx, func(nested *Tx) error {
			var err error
			result, err = runOptimisticUpdateLifecycle(ctx, nested, query, model, columns)
			return err
		})
		return result, err
	}
	if value, meta, err := describeWritableModel(model); err == nil {
		if err := applyUpdateTimestamp(value, meta, columns, time.Now().UTC()); err != nil {
			return nil, err
		}
	}
	return updateModelOptimisticContext(ctx, tx, query, model, columns)
}

// UpdateModelWithVersionContext is an explicit alias for callers that prefer
// the version terminology in the method name.
func (db *DB) UpdateModelWithVersionContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	return db.UpdateModelOptimisticContext(ctx, query, model, columns...)
}

func (tx *Tx) UpdateModelWithVersionContext(ctx context.Context, query *Query, model any, columns ...string) (*Result, error) {
	return tx.UpdateModelOptimisticContext(ctx, query, model, columns...)
}

// DeleteModelContext deletes one struct model using all declared primary-key
// values. A caller query can add additional predicates but cannot remove the
// model key predicates.
func (db *DB) DeleteModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := db.TransactionContext(ctx, func(tx *Tx) error {
			var err error
			result, err = runDeleteLifecycle(ctx, tx, query, model)
			return err
		})
		return result, err
	}
	return deleteModelContext(ctx, db, query, model)
}

func (tx *Tx) DeleteModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	if hasModelLifecycleHooks(model) {
		var result *Result
		err := tx.TransactionContext(ctx, func(nested *Tx) error {
			var err error
			result, err = runDeleteLifecycle(ctx, nested, query, model)
			return err
		})
		return result, err
	}
	return deleteModelContext(ctx, tx, query, model)
}

// RestoreModelContext clears a model's soft-delete timestamp using its primary
// key. It always bypasses the default soft-delete filter for the target row.
func (db *DB) RestoreModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	if err := db.validateCall(ctx); err != nil {
		return nil, err
	}
	return restoreModelContext(ctx, db, query, model)
}

func (tx *Tx) RestoreModelContext(ctx context.Context, query *Query, model any) (*Result, error) {
	if err := tx.validateCall(ctx); err != nil {
		return nil, err
	}
	return restoreModelContext(ctx, tx, query, model)
}

func createModelContext(ctx context.Context, executor modelWriteExecutor, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	fields, explicit, err := selectModelFields(meta, selectors)
	if err != nil {
		return nil, err
	}
	ins := make(map[string]any, len(fields))
	var autoField *ModelField
	backfillAuto := false
	for _, field := range fields {
		fieldValue, ok := reflectFieldByIndexForWrite(value, field.Index)
		if !ok {
			fieldValue = reflect.Zero(field.Type)
		}
		stateNull := isNilWriteValue(fieldValue)
		if field.AutoIncrement && !explicit && (stateNull || fieldValue.IsZero()) {
			copy := field
			autoField = &copy
			backfillAuto = true
			continue
		}
		driverValue, err := field.ValueForDriver(valueInterface(fieldValue))
		if err != nil {
			return nil, fmt.Errorf("%w: insert column %s: %w", ErrInvalidValues, field.Column, err)
		}
		ins[field.Column] = driverValue
		if field.AutoIncrement {
			copy := field
			autoField = &copy
		}
	}
	if len(ins) == 0 && autoField == nil {
		return nil, fmt.Errorf("%w: model has no insertable fields", ErrInvalidValues)
	}
	query := executor.NewQuery().Table(meta.Table)
	if backfillAuto && returningSupported(executor.Dialect()) {
		query = query.Returning(autoField.Column)
		rows, err := executor.queryContext(ctx, func() (string, []any, error) {
			return query.BuildInsert(ins)
		})
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return nil, err
			}
			return nil, sql.ErrNoRows
		}
		var raw any
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		converted, err := autoField.Convert(raw)
		if err != nil {
			return nil, err
		}
		if err := setWriteField(value, autoField.Index, converted); err != nil {
			return nil, err
		}
		rowsAffected := int64(1)
		return &Result{rowsAffected: &rowsAffected}, nil
	}
	result, err := executor.execContext(ctx, func() (string, []any, error) {
		return query.BuildInsert(ins)
	})
	if err != nil {
		return nil, err
	}
	if backfillAuto {
		id, idErr := result.LastInsertId()
		if idErr != nil {
			return nil, idErr
		}
		converted, convertErr := autoField.Convert(id)
		if convertErr != nil {
			return nil, convertErr
		}
		if err := setWriteField(value, autoField.Index, converted); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func updateModelContext(ctx context.Context, executor modelWriteExecutor, base *Query, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	keys, err := meta.PrimaryKeyValues(model)
	if err != nil {
		return nil, err
	}
	fields, explicit, err := selectModelFields(meta, selectors)
	if err != nil {
		return nil, err
	}
	values := make(map[string]any, len(fields))
	for _, field := range fields {
		if field.PrimaryKey {
			if explicit {
				return nil, fmt.Errorf("%w: primary key %s cannot be updated", ErrInvalidValues, field.Column)
			}
			continue
		}
		if field.AutoIncrement && !explicit {
			continue
		}
		fieldValue, ok := reflectFieldByIndexForWrite(value, field.Index)
		if !ok {
			fieldValue = reflect.Zero(field.Type)
		}
		driverValue, err := field.ValueForDriver(valueInterface(fieldValue))
		if err != nil {
			return nil, fmt.Errorf("%w: update column %s: %w", ErrInvalidValues, field.Column, err)
		}
		values[field.Column] = driverValue
	}
	if len(values) == 0 {
		return nil, fmt.Errorf("%w: model has no updatable fields", ErrInvalidValues)
	}
	if base == nil {
		base = executor.NewQuery().Model(model)
	}
	base = addModelKeyConditions(base, keys)
	return executor.execContext(ctx, func() (string, []any, error) {
		return base.BuildUpdate(values)
	})
}

func updateModelOptimisticContext(ctx context.Context, executor modelWriteExecutor, base *Query, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	if meta.Version == nil {
		return nil, fmt.Errorf("%w: model has no lorm version field", ErrInvalidModel)
	}
	keys, err := meta.PrimaryKeyValues(model)
	if err != nil {
		return nil, err
	}
	versionValue, ok := reflectFieldByIndexForWrite(value, meta.Version.Index)
	if !ok || isNilWriteValue(versionValue) {
		return nil, fmt.Errorf("%w: %s", ErrMissingKeyValue, meta.Version.Column)
	}
	versionDriver, err := meta.Version.ValueForDriver(valueInterface(versionValue))
	if err != nil {
		return nil, fmt.Errorf("%w: version column %s: %w", ErrInvalidValues, meta.Version.Column, err)
	}
	fields, explicit, err := selectModelFields(meta, selectors)
	if err != nil {
		return nil, err
	}
	values := make(map[string]any, len(fields)+1)
	for _, field := range fields {
		if field.PrimaryKey || field.AutoIncrement {
			continue
		}
		if field.Version && explicit {
			return nil, fmt.Errorf("%w: version column %s is managed automatically", ErrInvalidValues, field.Column)
		}
		if field.Version {
			continue
		}
		fieldValue, ok := reflectFieldByIndexForWrite(value, field.Index)
		if !ok {
			fieldValue = reflect.Zero(field.Type)
		}
		driverValue, err := field.ValueForDriver(valueInterface(fieldValue))
		if err != nil {
			return nil, fmt.Errorf("%w: update column %s: %w", ErrInvalidValues, field.Column, err)
		}
		values[field.Column] = driverValue
	}
	values[meta.Version.Column] = Col(meta.Version.Column).Add(1)
	if base == nil {
		base = executor.NewQuery().Model(model)
	}
	base = addModelKeyConditions(base, keys).Where(Eq(meta.Version.Column, versionDriver))
	result, err := executor.execContext(ctx, func() (string, []any, error) {
		return base.BuildUpdateExpr(values)
	})
	if err != nil {
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, fmt.Errorf("%w: %s", ErrOptimisticConflict, meta.Version.Column)
	}
	if err := incrementVersionField(value, meta.Version); err != nil {
		return nil, err
	}
	return result, nil
}

func incrementVersionField(root reflect.Value, field *ModelField) error {
	value, ok := reflectFieldByIndexForWrite(root, field.Index)
	if !ok || !value.CanSet() {
		return fmt.Errorf("%w: version field %s is not settable", ErrInvalidModel, field.Column)
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return fmt.Errorf("%w: version field %s is nil", ErrInvalidModel, field.Column)
		}
		value = value.Elem()
	}
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bits := value.Type().Bits()
		max := int64(^uint64(0) >> 1)
		if bits < 64 {
			max = (int64(1) << (bits - 1)) - 1
		}
		if value.Int() == max {
			return fmt.Errorf("%w: version overflow for %s", ErrInvalidValues, field.Column)
		}
		value.SetInt(value.Int() + 1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		bits := value.Type().Bits()
		max := ^uint64(0)
		if bits < 64 {
			max = (uint64(1) << bits) - 1
		}
		if value.Uint() == max {
			return fmt.Errorf("%w: version overflow for %s", ErrInvalidValues, field.Column)
		}
		value.SetUint(value.Uint() + 1)
	default:
		return fmt.Errorf("%w: version field %s must be an integer", ErrInvalidModel, field.Column)
	}
	return nil
}

func deleteModelContext(ctx context.Context, executor modelWriteExecutor, base *Query, model any) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	keys, err := meta.PrimaryKeyValues(model)
	if err != nil {
		return nil, err
	}
	if base == nil {
		base = executor.NewQuery().Model(model)
	}
	base = addModelKeyConditions(base, keys)
	if meta.SoftDelete != nil && !base.UnscopedEnabled() {
		now := time.Now().UTC()
		driverValue, err := meta.SoftDelete.ValueForDriver(&now)
		if err != nil {
			return nil, fmt.Errorf("%w: soft-delete column %s: %w", ErrInvalidValues, meta.SoftDelete.Column, err)
		}
		result, err := executor.execContext(ctx, func() (string, []any, error) {
			return base.BuildUpdate(map[string]any{meta.SoftDelete.Column: driverValue})
		})
		if err != nil {
			return nil, err
		}
		if err := setWriteField(value, meta.SoftDelete.Index, &now); err != nil {
			return nil, err
		}
		return result, nil
	}
	return executor.execContext(ctx, func() (string, []any, error) {
		return base.BuildDelete()
	})
}

func restoreModelContext(ctx context.Context, executor modelWriteExecutor, base *Query, model any) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	if meta.SoftDelete == nil {
		return nil, fmt.Errorf("%w: model has no lorm softDelete field", ErrInvalidModel)
	}
	keys, err := meta.PrimaryKeyValues(model)
	if err != nil {
		return nil, err
	}
	if base == nil {
		base = executor.NewQuery().Table(meta.Table)
	} else {
		base = base.Unscoped()
	}
	base = addModelKeyConditions(base, keys)
	result, err := executor.execContext(ctx, func() (string, []any, error) {
		return base.BuildUpdate(map[string]any{meta.SoftDelete.Column: nil})
	})
	if err != nil {
		return nil, err
	}
	if err := setWriteField(value, meta.SoftDelete.Index, nil); err != nil {
		return nil, err
	}
	return result, nil
}

func describeWritableModel(model any) (reflect.Value, *ModelMeta, error) {
	value := reflect.ValueOf(model)
	if !value.IsValid() {
		return reflect.Value{}, nil, fmt.Errorf("%w: nil model", ErrInvalidModel)
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return reflect.Value{}, nil, fmt.Errorf("%w: nil model", ErrInvalidModel)
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct || value.Type().Name() == "" {
		return reflect.Value{}, nil, fmt.Errorf("%w: write requires one named struct", ErrInvalidModel)
	}
	meta, err := DescribeModel(model)
	if err != nil {
		return reflect.Value{}, nil, err
	}
	return value, meta, nil
}

func selectModelFields(meta *ModelMeta, selectors []string) ([]ModelField, bool, error) {
	if len(selectors) == 0 {
		return append([]ModelField(nil), meta.Fields...), false, nil
	}
	selected := make([]ModelField, 0, len(selectors))
	seen := make(map[string]struct{}, len(selectors))
	for _, selector := range selectors {
		var found *ModelField
		for i := range meta.Fields {
			if strings.EqualFold(selector, meta.Fields[i].Name) || strings.EqualFold(selector, meta.Fields[i].Column) {
				copy := meta.Fields[i]
				found = &copy
				break
			}
		}
		if found == nil {
			return nil, false, fmt.Errorf("%w: unknown model field %q", ErrInvalidValues, selector)
		}
		key := strings.ToLower(found.Column)
		if _, ok := seen[key]; ok {
			return nil, false, fmt.Errorf("%w: duplicate model field %q", ErrInvalidValues, selector)
		}
		seen[key] = struct{}{}
		selected = append(selected, *found)
	}
	return selected, true, nil
}

func addModelKeyConditions(query *Query, keys []ModelKeyValue) *Query {
	conditions := make([]Condition, 0, len(keys))
	for _, key := range keys {
		conditions = append(conditions, Eq(key.Column, key.Value))
	}
	return query.Where(And(conditions...))
}

func returningSupported(dialect Dialect) bool {
	if dialect == nil {
		return false
	}
	if d, ok := dialect.(sqldialect.ReturningCapabilityDialect); ok {
		return d.ReturningSupportedFor(sqldialect.ReturningInsert)
	}
	if d, ok := dialect.(interface{ ReturningSupported() bool }); ok {
		return d.ReturningSupported()
	}
	return false
}

func reflectFieldByIndexForWrite(value reflect.Value, index []int) (reflect.Value, bool) {
	for _, position := range index {
		for value.Kind() == reflect.Pointer {
			if value.IsNil() {
				return reflect.Value{}, false
			}
			value = value.Elem()
		}
		if value.Kind() != reflect.Struct || position < 0 || position >= value.NumField() {
			return reflect.Value{}, false
		}
		value = value.Field(position)
	}
	return value, value.IsValid()
}

func valueInterface(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}
	return value.Interface()
}

func isNilWriteValue(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
		return value.IsNil()
	default:
		return false
	}
}

func setWriteField(root reflect.Value, index []int, converted any) error {
	field, err := settableFieldByIndex(root, index)
	if err != nil {
		return err
	}
	if converted == nil {
		field.Set(reflect.Zero(field.Type()))
		return nil
	}
	value := reflect.ValueOf(converted)
	if !value.Type().AssignableTo(field.Type()) {
		return fmt.Errorf("%w: generated value cannot populate %s", ErrInvalidConversion, field.Type())
	}
	field.Set(value)
	return nil
}
