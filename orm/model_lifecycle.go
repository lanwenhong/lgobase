package orm

import (
	"context"
	"fmt"
	"reflect"
	"time"
)

// Lifecycle hooks run around a model write. Hook failures abort the write. DB
// writes with hooks run in an ORM-managed transaction, while Tx writes use a
// savepoint so an outer transaction remains usable after a hook failure.
type BeforeCreateHook interface {
	BeforeCreate(context.Context) error
}

type AfterCreateHook interface {
	AfterCreate(context.Context) error
}

type BeforeUpdateHook interface {
	BeforeUpdate(context.Context) error
}

type AfterUpdateHook interface {
	AfterUpdate(context.Context) error
}

type BeforeDeleteHook interface {
	BeforeDelete(context.Context) error
}

type AfterDeleteHook interface {
	AfterDelete(context.Context) error
}

func hasModelLifecycleHooks(model any) bool {
	_, beforeCreate := model.(BeforeCreateHook)
	_, afterCreate := model.(AfterCreateHook)
	_, beforeUpdate := model.(BeforeUpdateHook)
	_, afterUpdate := model.(AfterUpdateHook)
	_, beforeDelete := model.(BeforeDeleteHook)
	_, afterDelete := model.(AfterDeleteHook)
	return beforeCreate || afterCreate || beforeUpdate || afterUpdate || beforeDelete || afterDelete
}

func runCreateLifecycle(ctx context.Context, executor modelWriteExecutor, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(BeforeCreateHook); ok {
		if err := hook.BeforeCreate(ctx); err != nil {
			return nil, err
		}
	}
	if err := applyCreateTimestamps(value, meta, selectors, time.Now().UTC()); err != nil {
		return nil, err
	}
	result, err := createModelContext(ctx, executor, model, selectors)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(AfterCreateHook); ok {
		if err := hook.AfterCreate(ctx); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func runUpdateLifecycle(ctx context.Context, executor modelWriteExecutor, query *Query, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(BeforeUpdateHook); ok {
		if err := hook.BeforeUpdate(ctx); err != nil {
			return nil, err
		}
	}
	if err := applyUpdateTimestamp(value, meta, selectors, time.Now().UTC()); err != nil {
		return nil, err
	}
	result, err := updateModelContext(ctx, executor, query, model, selectors)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(AfterUpdateHook); ok {
		if err := hook.AfterUpdate(ctx); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func runOptimisticUpdateLifecycle(ctx context.Context, executor modelWriteExecutor, query *Query, model any, selectors []string) (*Result, error) {
	value, meta, err := describeWritableModel(model)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(BeforeUpdateHook); ok {
		if err := hook.BeforeUpdate(ctx); err != nil {
			return nil, err
		}
	}
	if err := applyUpdateTimestamp(value, meta, selectors, time.Now().UTC()); err != nil {
		return nil, err
	}
	result, err := updateModelOptimisticContext(ctx, executor, query, model, selectors)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(AfterUpdateHook); ok {
		if err := hook.AfterUpdate(ctx); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func runDeleteLifecycle(ctx context.Context, executor modelWriteExecutor, query *Query, model any) (*Result, error) {
	if hook, ok := model.(BeforeDeleteHook); ok {
		if err := hook.BeforeDelete(ctx); err != nil {
			return nil, err
		}
	}
	result, err := deleteModelContext(ctx, executor, query, model)
	if err != nil {
		return nil, err
	}
	if hook, ok := model.(AfterDeleteHook); ok {
		if err := hook.AfterDelete(ctx); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func runCreateBatchLifecycle(ctx context.Context, executor modelWriteExecutor, models any, batchSize int, selectors []string) (int64, error) {
	items, err := collectLifecycleBatchModels(models)
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC()
	for _, item := range items {
		if hook, ok := item.model.(BeforeCreateHook); ok {
			if err := hook.BeforeCreate(ctx); err != nil {
				return 0, err
			}
		}
		if err := applyCreateTimestamps(item.value, item.meta, selectors, now); err != nil {
			return 0, err
		}
	}
	affected, err := createInBatchesContext(ctx, executor, models, batchSize, selectors)
	if err != nil {
		return affected, err
	}
	for _, item := range items {
		if hook, ok := item.model.(AfterCreateHook); ok {
			if err := hook.AfterCreate(ctx); err != nil {
				return 0, err
			}
		}
	}
	return affected, nil
}

type lifecycleBatchModel struct {
	model any
	value reflect.Value
	meta  *ModelMeta
}

func collectLifecycleBatchModels(models any) ([]lifecycleBatchModel, error) {
	collection, elementType, err := describeModelCollection(models)
	if err != nil {
		return nil, err
	}
	items := make([]lifecycleBatchModel, 0, collection.Len())
	for index := 0; index < collection.Len(); index++ {
		model, writable, err := collectionModel(collection.Index(index), elementType)
		if err != nil {
			return nil, err
		}
		value, meta, err := describeWritableModel(model)
		if err != nil {
			return nil, err
		}
		items = append(items, lifecycleBatchModel{model: model, value: value, meta: meta})
		_ = writable
	}
	return items, nil
}

func modelCollectionHasLifecycleHooks(models any) (bool, error) {
	items, err := collectLifecycleBatchModels(models)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if hasModelLifecycleHooks(item.model) {
			return true, nil
		}
	}
	return false, nil
}

func applyCreateTimestamps(value reflect.Value, meta *ModelMeta, selectors []string, now time.Time) error {
	for _, field := range meta.Fields {
		if !field.AutoCreateTime && !field.AutoUpdateTime {
			continue
		}
		if len(selectors) > 0 {
			continue
		}
		if err := setLifecycleTime(value, field, now, true); err != nil {
			return err
		}
	}
	return nil
}

func applyUpdateTimestamp(value reflect.Value, meta *ModelMeta, selectors []string, now time.Time) error {
	for _, field := range meta.Fields {
		if !field.AutoUpdateTime {
			continue
		}
		if len(selectors) > 0 {
			continue
		}
		if err := setLifecycleTime(value, field, now, false); err != nil {
			return err
		}
	}
	return nil
}

func setLifecycleTime(root reflect.Value, field ModelField, now time.Time, onlyIfZero bool) error {
	target, ok := reflectFieldByIndexForWrite(root, field.Index)
	if !ok || !target.CanSet() {
		return fmt.Errorf("%w: timestamp field %s is not settable", ErrInvalidModel, field.Column)
	}
	if target.Type() == reflect.TypeOf(time.Time{}) {
		if onlyIfZero && !target.IsZero() {
			return nil
		}
		target.Set(reflect.ValueOf(now))
		return nil
	}
	if target.Type() == reflect.TypeOf((*time.Time)(nil)) {
		if onlyIfZero && !target.IsNil() {
			return nil
		}
		copy := now
		target.Set(reflect.ValueOf(&copy))
		return nil
	}
	return fmt.Errorf("%w: timestamp field %s must be time.Time or *time.Time", ErrInvalidModel, field.Column)
}
