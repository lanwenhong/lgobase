package orm

import (
	"context"
	"fmt"
	"reflect"
)

// FindInBatchesContext reads a slice in LIMIT/OFFSET batches. The callback is
// called after each non-empty batch with a one-based batch number. The caller
// should provide a deterministic ORDER BY for stable pagination.
func (db *DB) FindInBatchesContext(ctx context.Context, query *Query, dest any, batchSize int, callback func(batch int, dest any) error) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	return findInBatchesContext(ctx, db, query, dest, batchSize, callback)
}

func (tx *Tx) FindInBatchesContext(ctx context.Context, query *Query, dest any, batchSize int, callback func(batch int, dest any) error) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return findInBatchesContext(ctx, tx, query, dest, batchSize, callback)
}

func findInBatchesContext(ctx context.Context, executor modelQueryExecutor, query *Query, dest any, batchSize int, callback func(batch int, dest any) error) error {
	if batchSize <= 0 {
		return fmt.Errorf("%w: batch size must be positive", ErrInvalidPagination)
	}
	if callback == nil {
		return fmt.Errorf("%w: nil batch callback", ErrInvalidConfig)
	}
	destination, err := describeDestination(dest)
	if err != nil {
		return err
	}
	if !destination.isSlice {
		return fmt.Errorf("%w: batch destination must be a slice", ErrInvalidModel)
	}
	if query == nil {
		switch value := executor.(type) {
		case *DB:
			query = value.Model(dest)
		case *Tx:
			query = value.Model(dest)
		default:
			return fmt.Errorf("%w: cannot infer batch model", ErrInvalidModel)
		}
	}
	for batch, offset := 1, 0; ; batch++ {
		batchQuery := query.Limit(batchSize).Offset(offset)
		if err := scanModelContext(ctx, executor, batchQuery, dest, modelReadAll); err != nil {
			return err
		}
		batchLen := destination.root.Len()
		if batchLen == 0 {
			return nil
		}
		if err := callback(batch, dest); err != nil {
			return err
		}
		if batchLen < batchSize {
			return nil
		}
		if offset > int(^uint(0)>>1)-batchLen {
			return fmt.Errorf("%w: batch offset overflow", ErrInvalidPagination)
		}
		offset += batchLen
	}
}

// CreateInBatchesContext inserts a slice of struct models in chunks and
// returns the total affected rows. Explicit IDs are supported for MySQL batch
// inserts. Auto-increment backfill is supported for PostgreSQL RETURNING and
// single-row MySQL CreateContext. MySQL multi-row generated-ID backfill is
// rejected because contiguous IDs are not guaranteed by every InnoDB mode.
func (db *DB) CreateInBatchesContext(ctx context.Context, models any, batchSize int, columns ...string) (int64, error) {
	if err := db.validateCall(ctx); err != nil {
		return 0, err
	}
	if batchSize <= 0 {
		return 0, fmt.Errorf("%w: batch size must be positive", ErrInvalidPagination)
	}
	hasHooks, err := modelCollectionHasLifecycleHooks(models)
	if err != nil {
		return 0, err
	}
	if hasHooks {
		var affected int64
		err := db.TransactionContext(ctx, func(tx *Tx) error {
			var err error
			affected, err = runCreateBatchLifecycle(ctx, tx, models, batchSize, columns)
			return err
		})
		return affected, err
	}
	return runCreateBatchLifecycle(ctx, db, models, batchSize, columns)
}

func (tx *Tx) CreateInBatchesContext(ctx context.Context, models any, batchSize int, columns ...string) (int64, error) {
	if err := tx.validateCall(ctx); err != nil {
		return 0, err
	}
	if batchSize <= 0 {
		return 0, fmt.Errorf("%w: batch size must be positive", ErrInvalidPagination)
	}
	hasHooks, err := modelCollectionHasLifecycleHooks(models)
	if err != nil {
		return 0, err
	}
	if hasHooks {
		var affected int64
		err := tx.TransactionContext(ctx, func(nested *Tx) error {
			var err error
			affected, err = runCreateBatchLifecycle(ctx, nested, models, batchSize, columns)
			return err
		})
		return affected, err
	}
	return runCreateBatchLifecycle(ctx, tx, models, batchSize, columns)
}

type modelBatchItem struct {
	model      any
	value      reflect.Value
	meta       *ModelMeta
	row        map[string]any
	autoField  *ModelField
	backfillID bool
}

func createInBatchesContext(ctx context.Context, executor modelWriteExecutor, models any, batchSize int, selectors []string) (int64, error) {
	if batchSize <= 0 {
		return 0, fmt.Errorf("%w: batch size must be positive", ErrInvalidPagination)
	}
	collection, elementType, err := describeModelCollection(models)
	if err != nil {
		return 0, err
	}
	if collection.Len() == 0 {
		return 0, nil
	}
	var total int64
	var expectedType reflect.Type
	var expectedTable string
	for start := 0; start < collection.Len(); start += batchSize {
		end := start + batchSize
		if end > collection.Len() {
			end = collection.Len()
		}
		items := make([]modelBatchItem, 0, end-start)
		for index := start; index < end; index++ {
			model, writable, err := collectionModel(collection.Index(index), elementType)
			if err != nil {
				return total, err
			}
			value, meta, err := describeWritableModel(model)
			if err != nil {
				return total, err
			}
			if expectedType == nil {
				expectedType, expectedTable = meta.Type, meta.Table
			} else if meta.Type != expectedType || meta.Table != expectedTable {
				return total, fmt.Errorf("%w: batch models must share one type and table", ErrInvalidModel)
			}
			item, err := prepareModelBatchItem(value, meta, selectors, writable)
			if err != nil {
				return total, err
			}
			items = append(items, item)
		}
		chunkAffected, err := executeModelBatch(ctx, executor, items, expectedTable)
		if err != nil {
			return total, err
		}
		total += chunkAffected
	}
	return total, nil
}

func describeModelCollection(models any) (reflect.Value, reflect.Type, error) {
	value := reflect.ValueOf(models)
	if !value.IsValid() {
		return reflect.Value{}, nil, fmt.Errorf("%w: nil model collection", ErrInvalidModel)
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return reflect.Value{}, nil, fmt.Errorf("%w: nil model collection", ErrInvalidModel)
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Slice && value.Kind() != reflect.Array {
		return reflect.Value{}, nil, fmt.Errorf("%w: batch models must be a slice or array", ErrInvalidModel)
	}
	element := value.Type().Elem()
	if element.Kind() == reflect.Pointer {
		element = element.Elem()
	}
	if element.Kind() != reflect.Struct || element.Name() == "" {
		return reflect.Value{}, nil, fmt.Errorf("%w: batch models must contain named structs", ErrInvalidModel)
	}
	return value, element, nil
}

func collectionModel(item reflect.Value, elementType reflect.Type) (any, reflect.Value, error) {
	if item.Kind() == reflect.Pointer {
		if item.IsNil() {
			return nil, reflect.Value{}, fmt.Errorf("%w: nil model in batch", ErrInvalidModel)
		}
		return item.Interface(), item.Elem(), nil
	}
	if item.Type() != elementType {
		return nil, reflect.Value{}, fmt.Errorf("%w: inconsistent batch model type", ErrInvalidModel)
	}
	if item.CanAddr() {
		return item.Addr().Interface(), item, nil
	}
	return item.Interface(), item, nil
}

func prepareModelBatchItem(value reflect.Value, meta *ModelMeta, selectors []string, writable reflect.Value) (modelBatchItem, error) {
	fields, explicit, err := selectModelFields(meta, selectors)
	if err != nil {
		return modelBatchItem{}, err
	}
	row := make(map[string]any, len(fields))
	var autoField *ModelField
	backfill := false
	for _, field := range fields {
		fieldValue, ok := reflectFieldByIndexForWrite(value, field.Index)
		if !ok {
			fieldValue = reflect.Zero(field.Type)
		}
		if field.AutoIncrement && !explicit && (isNilWriteValue(fieldValue) || fieldValue.IsZero()) {
			copy := field
			autoField = &copy
			backfill = true
			continue
		}
		driverValue, err := field.ValueForDriver(valueInterface(fieldValue))
		if err != nil {
			return modelBatchItem{}, fmt.Errorf("%w: insert column %s: %w", ErrInvalidValues, field.Column, err)
		}
		row[field.Column] = driverValue
	}
	if len(row) == 0 && autoField == nil {
		return modelBatchItem{}, fmt.Errorf("%w: model has no insertable fields", ErrInvalidValues)
	}
	if backfill && !writable.CanAddr() {
		return modelBatchItem{}, fmt.Errorf("%w: auto-increment backfill requires an addressable model slice", ErrInvalidModel)
	}
	model := valueInterface(writable)
	if writable.CanAddr() {
		model = writable.Addr().Interface()
	}
	return modelBatchItem{model: model, value: writable, meta: meta, row: row, autoField: autoField, backfillID: backfill}, nil
}

func executeModelBatch(ctx context.Context, executor modelWriteExecutor, items []modelBatchItem, table string) (int64, error) {
	if len(items) == 1 && items[0].backfillID && !returningSupported(executor.Dialect()) {
		result, err := createModelContext(ctx, executor, items[0].model, nil)
		if err != nil {
			return 0, err
		}
		return result.RowsAffected()
	}
	var returningField *ModelField
	for _, item := range items {
		if item.backfillID {
			returningField = item.autoField
			break
		}
	}
	if returningField != nil && !returningSupported(executor.Dialect()) {
		return 0, fmt.Errorf("%w: MySQL batch auto-increment backfill requires one row per CreateContext call", ErrUnsupportedClause)
	}
	rows := make([]map[string]any, len(items))
	for i, item := range items {
		rows[i] = item.row
	}
	query := executor.NewQuery().Table(table)
	if returningField != nil {
		query = query.Returning(returningField.Column)
		resultRows, err := executor.queryContext(ctx, func() (string, []any, error) {
			return query.BuildInsert(rows...)
		})
		if err != nil {
			return 0, err
		}
		defer resultRows.Close()
		for i := range items {
			if !resultRows.Next() {
				if err := resultRows.Err(); err != nil {
					return int64(i), err
				}
				return int64(i), fmt.Errorf("%w: RETURNING returned fewer rows than inserted", ErrInvalidRow)
			}
			var raw any
			if err := resultRows.Scan(&raw); err != nil {
				return int64(i), err
			}
			converted, err := returningField.Convert(raw)
			if err != nil {
				return int64(i), err
			}
			if err := setWriteField(items[i].value, returningField.Index, converted); err != nil {
				return int64(i), err
			}
		}
		return int64(len(items)), nil
	}
	result, err := executor.execContext(ctx, func() (string, []any, error) {
		return query.BuildInsert(rows...)
	})
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
