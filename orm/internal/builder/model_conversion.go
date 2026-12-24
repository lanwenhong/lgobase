package builder

import (
	"database/sql"
	"database/sql/driver"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

var bigRatType = reflect.TypeOf(big.Rat{})
var scannerType = reflect.TypeOf((*sql.Scanner)(nil)).Elem()

// ConvertValue converts a database value to a model field type with explicit
// range and format checks. It does not invoke Scanner or Valuer hooks.
func ConvertValue(value any, target reflect.Type) (any, error) {
	if target == nil {
		return nil, fmt.Errorf("%w: nil target type", ormerr.ErrInvalidConversion)
	}
	converted, err := convertReflectValue(reflect.ValueOf(value), target)
	if err != nil {
		return nil, err
	}
	if !converted.IsValid() {
		return nil, nil
	}
	return converted.Interface(), nil
}

// ConvertValueForDriver converts a model value using database/sql's standard
// parameter rules, including driver.Valuer, and validates the resulting value.
func ConvertValueForDriver(value any) (driver.Value, error) {
	if isNilAny(value) {
		return nil, nil
	}
	if _, ok := value.(driver.Valuer); !ok {
		reflected := reflect.ValueOf(value)
		if reflected.IsValid() && reflected.Kind() != reflect.Pointer {
			pointer := reflect.New(reflected.Type())
			pointer.Elem().Set(reflected)
			if _, ok := pointer.Interface().(driver.Valuer); ok {
				value = pointer.Interface()
			}
		}
	}
	converted, err := driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ormerr.ErrDriverValue, err)
	}
	if !driver.IsValue(converted) {
		return nil, fmt.Errorf("%w: unsupported %T", ormerr.ErrDriverValue, converted)
	}
	return converted, nil
}

// Convert converts a value to this model field's declared Go type.
func (f ModelField) Convert(value any) (any, error) {
	return ConvertValue(value, f.Type)
}

// ValueForDriver converts a model value for database/sql execution.
func (f ModelField) ValueForDriver(value any) (driver.Value, error) {
	return ConvertValueForDriver(value)
}

// ConvertField converts a value using a column in this model's metadata.
func (m *ModelMeta) ConvertField(column string, value any) (any, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: nil metadata", ormerr.ErrInvalidModel)
	}
	for _, field := range m.Fields {
		if strings.EqualFold(field.Column, column) {
			return field.Convert(value)
		}
	}
	return nil, fmt.Errorf("%w: unknown model column %q", ormerr.ErrInvalidModel, column)
}

// ValueForColumn converts a model value for the named database column.
func (m *ModelMeta) ValueForColumn(column string, value any) (driver.Value, error) {
	if m == nil {
		return nil, fmt.Errorf("%w: nil metadata", ormerr.ErrInvalidModel)
	}
	for _, field := range m.Fields {
		if strings.EqualFold(field.Column, column) {
			return field.ValueForDriver(value)
		}
	}
	return nil, fmt.Errorf("%w: unknown model column %q", ormerr.ErrInvalidModel, column)
}

func convertReflectValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	if target.Kind() == reflect.Struct || target.Kind() == reflect.Pointer {
		if converted, handled, err := convertWithScanner(value, target); handled {
			return converted, err
		}
	}
	if !value.IsValid() {
		if acceptsNil(target.Kind()) {
			return reflect.Zero(target), nil
		}
		return reflect.Value{}, conversionError("nil", target)
	}
	if target.Kind() == reflect.Interface {
		if value.Type().AssignableTo(target) || target.NumMethod() == 0 {
			return value, nil
		}
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	if target.Kind() == reflect.Pointer {
		converted, err := convertReflectValue(value, target.Elem())
		if err != nil {
			return reflect.Value{}, err
		}
		result := reflect.New(target.Elem())
		result.Elem().Set(converted)
		return result, nil
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return reflect.Value{}, conversionError("nil", target)
		}
		value = value.Elem()
	}
	if value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 {
		value = reflect.ValueOf(string(value.Bytes()))
	}
	if value.Type().AssignableTo(target) {
		return value, nil
	}
	if target == reflect.TypeOf(time.Time{}) {
		return convertTimeValue(value)
	}
	if target == bigRatType {
		return convertRatValue(value, target)
	}
	if isByteSliceType(target) {
		return convertBytesValue(value, target)
	}
	switch target.Kind() {
	case reflect.String:
		return convertStringValue(value, target)
	case reflect.Bool:
		return convertBoolValue(value, target)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return convertSignedValue(value, target)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return convertUnsignedValue(value, target)
	case reflect.Float32, reflect.Float64:
		return convertFloatValue(value, target)
	}
	return reflect.Value{}, conversionError(value.Type().String(), target)
}

func convertWithScanner(value reflect.Value, target reflect.Type) (reflect.Value, bool, error) {
	receiverType := target
	if !receiverType.Implements(scannerType) && receiverType.Kind() != reflect.Pointer {
		receiverType = reflect.PointerTo(receiverType)
	}
	if !receiverType.Implements(scannerType) {
		return reflect.Value{}, false, nil
	}
	if !value.IsValid() && target.Kind() == reflect.Pointer {
		return reflect.Zero(target), true, nil
	}
	var receiver reflect.Value
	if target.Kind() == reflect.Pointer {
		receiver = reflect.New(target.Elem())
	} else {
		receiver = reflect.New(target)
	}
	var source any
	if value.IsValid() {
		source = value.Interface()
	}
	scanner := receiver.Interface().(sql.Scanner)
	if err := scanner.Scan(source); err != nil {
		return reflect.Value{}, true, fmt.Errorf("%w: scanner: %w", ormerr.ErrInvalidConversion, err)
	}
	if target.Kind() == reflect.Pointer {
		return receiver, true, nil
	}
	return receiver.Elem(), true, nil
}

func conversionError(source string, target reflect.Type) error {
	return fmt.Errorf("%w: cannot convert %s to %s", ormerr.ErrInvalidConversion, source, target)
}

func acceptsNil(kind reflect.Kind) bool {
	switch kind {
	case reflect.Interface, reflect.Pointer, reflect.Slice, reflect.Map, reflect.Func, reflect.Chan:
		return true
	default:
		return false
	}
}

func isByteSliceType(typ reflect.Type) bool {
	return typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Uint8
}

func convertStringValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	var text string
	switch value.Kind() {
	case reflect.String:
		text = value.String()
	case reflect.Slice:
		if value.Type().Elem().Kind() != reflect.Uint8 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		text = string(value.Bytes())
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	result := reflect.New(target).Elem()
	result.SetString(text)
	return result, nil
}

func convertBytesValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	var bytes []byte
	switch value.Kind() {
	case reflect.String:
		bytes = []byte(value.String())
	case reflect.Slice:
		if value.Type().Elem().Kind() != reflect.Uint8 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		bytes = append([]byte(nil), value.Bytes()...)
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	result := reflect.MakeSlice(target, len(bytes), len(bytes))
	reflect.Copy(result, reflect.ValueOf(bytes))
	return result, nil
}

func convertBoolValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	var result bool
	switch value.Kind() {
	case reflect.Bool:
		result = value.Bool()
	case reflect.String:
		text := strings.TrimSpace(value.String())
		parsed, err := strconv.ParseBool(text)
		if err != nil {
			switch text {
			case "0":
				result = false
			case "1":
				result = true
			default:
				return reflect.Value{}, conversionError(value.Type().String(), target)
			}
		} else {
			result = parsed
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if value.Int() != 0 && value.Int() != 1 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = value.Int() == 1
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if value.Uint() > 1 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = value.Uint() == 1
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	output := reflect.New(target).Elem()
	output.SetBool(result)
	return output, nil
}

func convertSignedValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	bits := target.Bits()
	var result int64
	switch value.Kind() {
	case reflect.String:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value.String()), 10, bits)
		if err != nil {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = parsed
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		result = value.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		unsigned := value.Uint()
		if bits < 64 && unsigned > uint64((int64(1)<<(bits-1))-1) || bits == 64 && unsigned > math.MaxInt64 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = int64(unsigned)
	case reflect.Float32, reflect.Float64:
		floatValue := value.Float()
		if !validIntegralFloat(floatValue, bits, true) {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = int64(floatValue)
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	if bits < 64 {
		min := -(int64(1) << (bits - 1))
		max := (int64(1) << (bits - 1)) - 1
		if result < min || result > max {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
	}
	output := reflect.New(target).Elem()
	output.SetInt(result)
	return output, nil
}

func convertUnsignedValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	bits := target.Bits()
	var result uint64
	switch value.Kind() {
	case reflect.String:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value.String()), 10, bits)
		if err != nil {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = parsed
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		result = value.Uint()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if value.Int() < 0 {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = uint64(value.Int())
	case reflect.Float32, reflect.Float64:
		floatValue := value.Float()
		if !validIntegralFloat(floatValue, bits, false) {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = uint64(floatValue)
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	if bits < 64 && result > (uint64(1)<<bits)-1 {
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	output := reflect.New(target).Elem()
	output.SetUint(result)
	return output, nil
}

func validIntegralFloat(value float64, bits int, signed bool) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) || math.Trunc(value) != value {
		return false
	}
	if signed {
		if bits == 64 {
			return value >= -math.Exp2(63) && value < math.Exp2(63)
		}
		return value >= -math.Exp2(float64(bits-1)) && value < math.Exp2(float64(bits-1))
	}
	if value < 0 {
		return false
	}
	if bits == 64 {
		return value < math.Exp2(64)
	}
	return value < math.Exp2(float64(bits))
}

func convertFloatValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	var result float64
	switch value.Kind() {
	case reflect.String:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value.String()), target.Bits())
		if err != nil {
			return reflect.Value{}, conversionError(value.Type().String(), target)
		}
		result = parsed
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		result = float64(value.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		result = float64(value.Uint())
	case reflect.Float32, reflect.Float64:
		result = value.Float()
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	if target.Bits() == 32 && (math.IsInf(float64(float32(result)), 0) || math.IsNaN(result)) {
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	output := reflect.New(target).Elem()
	output.SetFloat(result)
	return output, nil
}

func convertTimeValue(value reflect.Value) (reflect.Value, error) {
	if value.Type() == reflect.TypeOf(time.Time{}) {
		return value, nil
	}
	var text string
	switch value.Kind() {
	case reflect.String:
		text = strings.TrimSpace(value.String())
	case reflect.Slice:
		if value.Type().Elem().Kind() != reflect.Uint8 {
			return reflect.Value{}, conversionError(value.Type().String(), reflect.TypeOf(time.Time{}))
		}
		text = strings.TrimSpace(string(value.Bytes()))
	default:
		return reflect.Value{}, conversionError(value.Type().String(), reflect.TypeOf(time.Time{}))
	}
	for _, layout := range []string{time.RFC3339Nano, time.DateTime, "2006-01-02 15:04:05.999999999", time.DateOnly} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return reflect.ValueOf(parsed), nil
		}
	}
	return reflect.Value{}, conversionError(value.Type().String(), reflect.TypeOf(time.Time{}))
}

func convertRatValue(value reflect.Value, target reflect.Type) (reflect.Value, error) {
	var text string
	switch value.Kind() {
	case reflect.String:
		text = strings.TrimSpace(value.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		text = strconv.FormatInt(value.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		text = strconv.FormatUint(value.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		text = strconv.FormatFloat(value.Float(), 'f', -1, value.Type().Bits())
	default:
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	rational, ok := new(big.Rat).SetString(text)
	if !ok {
		return reflect.Value{}, conversionError(value.Type().String(), target)
	}
	return reflect.ValueOf(*rational), nil
}
