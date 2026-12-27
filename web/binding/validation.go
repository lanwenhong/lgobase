package binding

import (
	"reflect"
	"strconv"
	"strings"
)

func validate(destination any) error {
	value := reflect.ValueOf(destination)
	for value.Kind() == reflect.Ptr {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil
	}
	metadata := metadataFor(value.Type())
	var fieldErrors Errors
	for _, field := range metadata.fields {
		if len(field.rules) == 0 {
			continue
		}
		fieldValue, ok := fieldByIndex(value, field.index, false)
		if !ok {
			fieldValue = reflect.Value{}
		}
		for _, rule := range field.rules {
			if rule.name == "omitempty" {
				if !fieldValue.IsValid() || isZeroValue(fieldValue) {
					break
				}
				continue
			}
			if !checkRule(fieldValue, rule.name, rule.argument, rule.options) {
				if fieldErrors == nil {
					fieldErrors = newFieldErrors(len(metadata.fields))
				}
				appendError(&fieldErrors, field.name, rule.name, validationMessage(rule.name))
			}
		}
	}
	if len(fieldErrors) > 0 {
		return fieldErrors
	}
	return nil
}

func splitRule(rule string) (name, argument string) {
	parts := strings.SplitN(strings.TrimSpace(rule), "=", 2)
	name = strings.TrimSpace(parts[0])
	if len(parts) == 2 {
		argument = strings.TrimSpace(parts[1])
	}
	return name, argument
}

func checkRule(value reflect.Value, rule, argument string, options []string) bool {
	if rule == "required" {
		return value.IsValid() && !isZeroValue(value)
	}
	if !value.IsValid() || isZeroValue(value) {
		return true
	}
	for value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	switch rule {
	case "min", "max", "len":
		limit, err := strconv.ParseInt(argument, 10, 64)
		if err != nil {
			return false
		}
		length, ok := valueLength(value)
		if !ok {
			return false
		}
		switch rule {
		case "min":
			return length >= limit
		case "max":
			return length <= limit
		default:
			return length == limit
		}
	case "gt", "gte", "lt", "lte":
		limit, err := strconv.ParseFloat(argument, 64)
		if err != nil {
			return false
		}
		current, ok := numericValue(value)
		if !ok {
			return false
		}
		switch rule {
		case "gt":
			return current > limit
		case "gte":
			return current >= limit
		case "lt":
			return current < limit
		default:
			return current <= limit
		}
	case "oneof":
		for _, candidate := range options {
			if valueMatches(value, candidate) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func isZeroValue(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	return value.IsZero()
}

func valueLength(value reflect.Value) (int64, bool) {
	switch value.Kind() {
	case reflect.String, reflect.Array, reflect.Slice, reflect.Map:
		return int64(value.Len()), true
	default:
		number, ok := numericValue(value)
		return int64(number), ok
	}
}

func numericValue(value reflect.Value) (float64, bool) {
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(value.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(value.Uint()), true
	case reflect.Float32, reflect.Float64:
		return value.Float(), true
	default:
		return 0, false
	}
}

func valueMatches(value reflect.Value, candidate string) bool {
	switch value.Kind() {
	case reflect.String:
		return value.String() == candidate
	case reflect.Bool:
		parsed, err := strconv.ParseBool(candidate)
		return err == nil && value.Bool() == parsed
	default:
		number, ok := numericValue(value)
		if !ok {
			return false
		}
		parsed, err := strconv.ParseFloat(candidate, 64)
		return err == nil && number == parsed
	}
}

func validationMessage(rule string) string {
	switch rule {
	case "required":
		return "is required"
	case "oneof":
		return "has an unsupported value"
	default:
		return "failed validation"
	}
}
