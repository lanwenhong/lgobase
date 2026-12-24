package builder

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// FieldValueState distinguishes a database column that was omitted from a
// result, returned NULL, returned a Go zero value, or returned a non-zero value.
type FieldValueState uint8

const (
	FieldUnselected FieldValueState = iota
	FieldNull
	FieldZero
	FieldPresent
)

// ModelFieldValue pairs a model field with its state and converted value.
type ModelFieldValue struct {
	Field ModelField
	State FieldValueState
	Value any
}

// ModelRowPlan validates result columns once and reuses the field lookup for
// every row in the result set. The plan is immutable and safe for concurrent
// Decode calls.
type ModelRowPlan struct {
	fields  []ModelField
	columns []modelRowColumn
	direct  bool
}

type modelRowColumn struct {
	name  string
	field int
}

// PrepareRow validates result columns and builds a reusable model mapping.
// Unknown columns are retained in the plan and ignored during Decode, matching
// DecodeRow behavior.
func (m *ModelMeta) PrepareRow(columns []string) (*ModelRowPlan, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: nil metadata", ormerr.ErrInvalidRow)
	}
	fieldByColumn := make(map[string]int, len(m.Fields))
	for i, field := range m.Fields {
		fieldByColumn[strings.ToLower(field.Column)] = i
	}
	seen := make(map[string]struct{}, len(columns))
	plan := &ModelRowPlan{fields: m.Fields, columns: make([]modelRowColumn, len(columns))}
	for i, column := range columns {
		key := strings.ToLower(column)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("%w: duplicate result column %q", ormerr.ErrInvalidRow, column)
		}
		seen[key] = struct{}{}
		fieldIndex, ok := fieldByColumn[key]
		if !ok {
			fieldIndex = -1
		}
		plan.columns[i] = modelRowColumn{name: column, field: fieldIndex}
	}
	plan.direct = plan.canDirectScan()
	return plan, nil
}

// DirectScanSupported reports whether every selected column can be scanned
// directly into a flat primitive field. Complex, embedded, pointer and
// Scanner-backed fields use the conversion-safe Decode path instead.
func (p *ModelRowPlan) DirectScanSupported() bool {
	return p != nil && p.direct
}

func (p *ModelRowPlan) canDirectScan() bool {
	for _, column := range p.columns {
		if column.field < 0 {
			return false
		}
		field := p.fields[column.field]
		if len(field.Index) != 1 || !directScanType(field.Type) {
			return false
		}
	}
	return true
}

// DirectScanArgs fills a reusable argument slice with pointers into target.
// target must be a settable struct value when DirectScanSupported is true.
func (p *ModelRowPlan) DirectScanArgs(target reflect.Value, args []any) bool {
	if p == nil || !p.DirectScanSupported() || target.Kind() != reflect.Struct || len(args) != len(p.columns) {
		return false
	}
	for i, column := range p.columns {
		field := target.Field(p.fields[column.field].Index[0])
		if !field.CanAddr() || !field.CanSet() {
			return false
		}
		args[i] = field.Addr().Interface()
	}
	return true
}

func directScanType(typ reflect.Type) bool {
	if typ == reflect.TypeOf(time.Time{}) {
		return true
	}
	if typ.PkgPath() != "" {
		return false
	}
	switch typ.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.String:
		return true
	default:
		return false
	}
}

// Decode converts one scanned row using a previously prepared column plan.
func (p *ModelRowPlan) Decode(values []any) ([]ModelFieldValue, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil row plan", ormerr.ErrInvalidRow)
	}
	if len(p.columns) != len(values) {
		return nil, fmt.Errorf("%w: %d columns for %d values", ormerr.ErrInvalidRow, len(p.columns), len(values))
	}
	result := make([]ModelFieldValue, len(p.fields))
	for i, field := range p.fields {
		result[i] = ModelFieldValue{Field: field, State: FieldUnselected}
	}
	for i, column := range p.columns {
		if column.field < 0 {
			continue
		}
		field := &p.fields[column.field]
		if isNilAny(values[i]) {
			result[column.field].State = FieldNull
			result[column.field].Value = nil
			continue
		}
		converted, err := field.Convert(values[i])
		if err != nil {
			return nil, fmt.Errorf("%w: column %s: %v", ormerr.ErrInvalidRow, column.name, err)
		}
		result[column.field].Value = converted
		if isModelZero(converted) {
			result[column.field].State = FieldZero
		} else {
			result[column.field].State = FieldPresent
		}
	}
	return result, nil
}

// DecodeRow maps selected result columns to model fields. Unknown result
// columns are ignored, while omitted model fields remain FieldUnselected.
// SQL NULL is preserved as FieldNull even for non-pointer Go fields.
func (m *ModelMeta) DecodeRow(columns []string, values []any) ([]ModelFieldValue, error) {
	plan, err := m.PrepareRow(columns)
	if err != nil {
		return nil, err
	}
	return plan.Decode(values)
}

// InspectModel extracts model fields while preserving nil pointers and zero
// values. Every metadata field is included because a Go model instance has no
// implicit selected-column list.
func (m *ModelMeta) InspectModel(model any) ([]ModelFieldValue, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: nil metadata", ormerr.ErrInvalidModel)
	}
	typ, err := modelStructType(model)
	if err != nil || typ != m.Type {
		return nil, fmt.Errorf("%w: model type does not match metadata", ormerr.ErrInvalidModel)
	}
	value := reflect.ValueOf(model)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, fmt.Errorf("%w: nil model value", ormerr.ErrInvalidModel)
		}
		value = value.Elem()
	}
	result := make([]ModelFieldValue, len(m.Fields))
	for i, field := range m.Fields {
		result[i].Field = field
		fieldValue, ok := reflectFieldByIndex(value, field.Index)
		if !ok {
			result[i].State = FieldNull
			continue
		}
		result[i].Value = fieldValue.Interface()
		if isNilReflectValue(fieldValue) {
			result[i].State = FieldNull
		} else if isModelZero(fieldValue.Interface()) {
			result[i].State = FieldZero
		} else {
			result[i].State = FieldPresent
		}
	}
	return result, nil
}

func isNilReflectValue(value reflect.Value) bool {
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return true
		}
		value = value.Elem()
	}
	return !value.IsValid()
}

func isNilAny(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

func isModelZero(value any) bool {
	if value == nil {
		return false
	}
	reflected := reflect.ValueOf(value)
	for reflected.IsValid() && reflected.Kind() == reflect.Pointer {
		if reflected.IsNil() {
			return false
		}
		reflected = reflected.Elem()
	}
	return reflected.IsValid() && reflected.IsZero()
}
