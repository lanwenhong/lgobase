package orm

import (
	"context"
	"fmt"
	"reflect"
)

// PreloadContext loads the named lorm associations after reading the parent
// models. Each association uses one parameterized IN query for all parents,
// avoiding one query per parent. Supported association tags are hasMany,
// hasOne and belongsTo with explicit foreignKey and references options.
func (db *DB) PreloadContext(ctx context.Context, query *Query, dest any, associations ...string) error {
	if err := db.validateCall(ctx); err != nil {
		return err
	}
	return preloadContext(ctx, db, query, dest, associations...)
}

// PreloadContext loads associations inside the transaction connection.
func (tx *Tx) PreloadContext(ctx context.Context, query *Query, dest any, associations ...string) error {
	if err := tx.validateCall(ctx); err != nil {
		return err
	}
	return preloadContext(ctx, tx, query, dest, associations...)
}

type associationExecutor interface {
	modelQueryExecutor
	Model(any) *Query
	NewQuery() *Query
}

type preloadParents struct {
	root       reflect.Value
	parents    []reflect.Value
	structType reflect.Type
}

func preloadContext(ctx context.Context, executor associationExecutor, query *Query, dest any, names ...string) error {
	if len(names) == 0 {
		return fmt.Errorf("%w: preload requires at least one association", ErrInvalidConfig)
	}
	parents, err := describePreloadParents(dest)
	if err != nil {
		return err
	}
	meta, err := DescribeModel(dest)
	if err != nil {
		return err
	}
	if query == nil {
		query = executor.Model(dest)
	}
	if err := scanModelContext(ctx, executor, query, dest, modelReadAll); err != nil {
		return err
	}
	parents, err = describePreloadParents(dest)
	if err != nil {
		return err
	}
	for _, name := range names {
		association, err := findModelAssociation(meta, name)
		if err != nil {
			return err
		}
		if err := preloadAssociation(ctx, executor, meta, parents, association); err != nil {
			return err
		}
	}
	return nil
}

func describePreloadParents(dest any) (preloadParents, error) {
	value := reflect.ValueOf(dest)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return preloadParents{}, fmt.Errorf("%w: preload destination must be a non-nil pointer", ErrInvalidModel)
	}
	root := value.Elem()
	if root.Kind() == reflect.Slice {
		element := root.Type().Elem()
		if element.Kind() == reflect.Pointer {
			element = element.Elem()
		}
		if element.Kind() != reflect.Struct || element.Name() == "" {
			return preloadParents{}, fmt.Errorf("%w: preload destination slice must contain named structs", ErrInvalidModel)
		}
		parents := make([]reflect.Value, 0, root.Len())
		for i := 0; i < root.Len(); i++ {
			item := root.Index(i)
			for item.Kind() == reflect.Pointer {
				if item.IsNil() {
					item = reflect.Value{}
					break
				}
				item = item.Elem()
			}
			if item.IsValid() && item.Kind() == reflect.Struct {
				parents = append(parents, item)
			}
		}
		return preloadParents{root: root, parents: parents, structType: element}, nil
	}
	if root.Kind() != reflect.Struct || root.Type().Name() == "" {
		return preloadParents{}, fmt.Errorf("%w: preload destination must point to a named struct or slice", ErrInvalidModel)
	}
	return preloadParents{root: root, parents: []reflect.Value{root}, structType: root.Type()}, nil
}

func findModelAssociation(meta *ModelMeta, name string) (ModelAssociation, error) {
	for _, association := range meta.Associations {
		if association.Name == name {
			return association, nil
		}
	}
	return ModelAssociation{}, fmt.Errorf("%w: association %q is not declared on %s", ErrInvalidModel, name, meta.Type.Name())
}

func preloadAssociation(ctx context.Context, executor associationExecutor, parentMeta *ModelMeta, parents preloadParents, association ModelAssociation) error {
	if association.Kind == "manyToMany" {
		return preloadManyToMany(ctx, executor, parentMeta, parents, association)
	}
	parentField, err := findAssociationField(parentMeta, association.References)
	if err != nil {
		return fmt.Errorf("%w: association %s references: %v", ErrInvalidModel, association.Name, err)
	}
	childValue := reflect.New(association.Type).Interface()
	childMeta, err := DescribeModel(childValue)
	if err != nil {
		return err
	}
	childFieldName := association.ForeignKey
	if association.Kind == "belongsTo" {
		parentField, err = findAssociationField(parentMeta, association.ForeignKey)
		if err != nil {
			return fmt.Errorf("%w: association %s foreignKey: %v", ErrInvalidModel, association.Name, err)
		}
		childFieldName = association.References
	}
	childField, err := findAssociationField(childMeta, childFieldName)
	if err != nil {
		return fmt.Errorf("%w: association %s child field: %v", ErrInvalidModel, association.Name, err)
	}

	values := make([]any, 0, len(parents.parents))
	seen := make(map[string]struct{}, len(parents.parents))
	parentKeys := make([]string, len(parents.parents))
	for i, parent := range parents.parents {
		field, ok := reflectFieldByIndexForWrite(parent, parentField.Index)
		if !ok {
			continue
		}
		value, ok := associationFieldValue(field)
		if !ok {
			continue
		}
		key := associationValueKey(value)
		parentKeys[i] = key
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return clearPreloadedAssociations(parents.parents, association)
	}

	childQuery := executor.Model(childValue).Where(In(childField.Column, values))
	childSlice := reflect.New(reflect.SliceOf(association.Type)).Elem()
	if err := scanModelContext(ctx, executor, childQuery, childSlice.Addr().Interface(), modelReadAll); err != nil {
		return err
	}
	children := make(map[string][]reflect.Value, childSlice.Len())
	for i := 0; i < childSlice.Len(); i++ {
		child := childSlice.Index(i)
		field, ok := reflectFieldByIndexForWrite(child, childField.Index)
		if !ok {
			continue
		}
		value, ok := associationFieldValue(field)
		if !ok {
			continue
		}
		key := associationValueKey(value)
		children[key] = append(children[key], child)
	}
	for i, parent := range parents.parents {
		matches := children[parentKeys[i]]
		if err := assignPreloadedAssociation(parent, association, matches); err != nil {
			return err
		}
	}
	return nil
}

func preloadManyToMany(ctx context.Context, executor associationExecutor, parentMeta *ModelMeta, parents preloadParents, association ModelAssociation) error {
	parentField, err := findAssociationField(parentMeta, association.References)
	if err != nil {
		return fmt.Errorf("%w: association %s references: %v", ErrInvalidModel, association.Name, err)
	}
	childValue := reflect.New(association.Type).Interface()
	childMeta, err := DescribeModel(childValue)
	if err != nil {
		return err
	}
	childField, err := findAssociationField(childMeta, association.ForeignKey)
	if err != nil {
		return fmt.Errorf("%w: association %s child field: %v", ErrInvalidModel, association.Name, err)
	}
	values := make([]any, 0, len(parents.parents))
	parentKeys := make([]string, len(parents.parents))
	seenValues := make(map[string]struct{}, len(parents.parents))
	for i, parent := range parents.parents {
		field, ok := reflectFieldByIndexForWrite(parent, parentField.Index)
		if !ok {
			continue
		}
		value, ok := associationFieldValue(field)
		if !ok {
			continue
		}
		key := associationValueKey(value)
		parentKeys[i] = key
		if _, exists := seenValues[key]; !exists {
			seenValues[key] = struct{}{}
			values = append(values, value)
		}
	}
	if len(values) == 0 {
		return clearPreloadedAssociations(parents.parents, association)
	}
	joinQuery := executor.NewQuery().Table(association.JoinTable).
		Select(association.JoinForeignKey, association.JoinReferences).
		Where(In(association.JoinForeignKey, values))
	joinRows, err := executor.QueryContext(ctx, joinQuery)
	if err != nil {
		return err
	}
	defer joinRows.Close()
	childValues := make([]any, 0)
	joinChildren := make(map[string][]string)
	seenChildren := make(map[string]map[string]struct{})
	for joinRows.Next() {
		var parentRaw, childRaw any
		if err := joinRows.Scan(&parentRaw, &childRaw); err != nil {
			return err
		}
		parentValue, err := ConvertValue(parentRaw, parentField.Type)
		if err != nil || parentValue == nil {
			if err != nil {
				return err
			}
			continue
		}
		childValue, err := ConvertValue(childRaw, childField.Type)
		if err != nil || childValue == nil {
			if err != nil {
				return err
			}
			continue
		}
		parentKey := associationValueKey(parentValue)
		childKey := associationValueKey(childValue)
		if seenChildren[parentKey] == nil {
			seenChildren[parentKey] = make(map[string]struct{})
		}
		if _, exists := seenChildren[parentKey][childKey]; exists {
			continue
		}
		seenChildren[parentKey][childKey] = struct{}{}
		joinChildren[parentKey] = append(joinChildren[parentKey], childKey)
		childValues = append(childValues, childValue)
	}
	if err := joinRows.Err(); err != nil {
		return err
	}
	if len(childValues) == 0 {
		return clearPreloadedAssociations(parents.parents, association)
	}
	childQuery := executor.Model(childValue).Where(In(childField.Column, childValues))
	childSlice := reflect.New(reflect.SliceOf(association.Type)).Elem()
	if err := scanModelContext(ctx, executor, childQuery, childSlice.Addr().Interface(), modelReadAll); err != nil {
		return err
	}
	children := make(map[string]reflect.Value, childSlice.Len())
	for i := 0; i < childSlice.Len(); i++ {
		child := childSlice.Index(i)
		field, ok := reflectFieldByIndexForWrite(child, childField.Index)
		if !ok {
			continue
		}
		value, ok := associationFieldValue(field)
		if ok {
			children[associationValueKey(value)] = child
		}
	}
	for i, parent := range parents.parents {
		childKeys := joinChildren[parentKeys[i]]
		matches := make([]reflect.Value, 0, len(childKeys))
		for _, childKey := range childKeys {
			if child, ok := children[childKey]; ok {
				matches = append(matches, child)
			}
		}
		if err := assignPreloadedAssociation(parent, association, matches); err != nil {
			return err
		}
	}
	return nil
}

func findAssociationField(meta *ModelMeta, name string) (ModelField, error) {
	for _, field := range meta.Fields {
		if field.Name == name || field.Column == name {
			return field, nil
		}
	}
	return ModelField{}, fmt.Errorf("field %q not found", name)
}

func associationFieldValue(value reflect.Value) (any, bool) {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, false
		}
		value = value.Elem()
	}
	if !value.IsValid() || !value.CanInterface() {
		return nil, false
	}
	return value.Interface(), true
}

func associationValueKey(value any) string { return fmt.Sprintf("%T:%#v", value, value) }

func clearPreloadedAssociations(parents []reflect.Value, association ModelAssociation) error {
	for _, parent := range parents {
		field, err := settableFieldByIndex(parent, association.Index)
		if err != nil {
			return err
		}
		switch field.Kind() {
		case reflect.Slice:
			field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		case reflect.Pointer, reflect.Struct:
			field.Set(reflect.Zero(field.Type()))
		default:
			return fmt.Errorf("%w: association %s has unsupported field type", ErrInvalidModel, association.Name)
		}
	}
	return nil
}

func assignPreloadedAssociation(parent reflect.Value, association ModelAssociation, matches []reflect.Value) error {
	field, err := settableFieldByIndex(parent, association.Index)
	if err != nil {
		return err
	}
	if association.Kind == "hasMany" || association.Kind == "manyToMany" {
		if field.Kind() != reflect.Slice {
			return fmt.Errorf("%w: hasMany association %s must be a slice", ErrInvalidModel, association.Name)
		}
		result := reflect.MakeSlice(field.Type(), 0, len(matches))
		for _, match := range matches {
			if field.Type().Elem().Kind() == reflect.Pointer {
				pointer := reflect.New(match.Type())
				pointer.Elem().Set(match)
				result = reflect.Append(result, pointer)
			} else {
				result = reflect.Append(result, match)
			}
		}
		field.Set(result)
		return nil
	}
	if len(matches) == 0 {
		field.Set(reflect.Zero(field.Type()))
		return nil
	}
	match := matches[0]
	if field.Kind() == reflect.Pointer {
		pointer := reflect.New(match.Type())
		pointer.Elem().Set(match)
		field.Set(pointer)
	} else if field.Kind() == reflect.Struct {
		field.Set(match)
	} else {
		return fmt.Errorf("%w: association %s has unsupported field type", ErrInvalidModel, association.Name)
	}
	return nil
}
