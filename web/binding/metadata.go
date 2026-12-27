package binding

import (
	"reflect"
	"strings"
	"sync"
	"time"
)

type fieldMeta struct {
	index      []int
	name       string
	jsonName   string
	source     string
	sourceName string
	rules      []validationRule
	typeOf     reflect.Type
}

type validationRule struct {
	name     string
	argument string
	options  []string
}

type structMeta struct {
	fields []fieldMeta
}

var metadataCache sync.Map // map[reflect.Type]*structMeta

var timeType = reflect.TypeOf(time.Time{})

func metadataFor(typ reflect.Type) *structMeta {
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	if metadata, ok := metadataCache.Load(typ); ok {
		return metadata.(*structMeta)
	}
	metadata := &structMeta{}
	buildMetadata(typ, nil, "", metadata, make(map[reflect.Type]bool))
	actual, _ := metadataCache.LoadOrStore(typ, metadata)
	return actual.(*structMeta)
}

func buildMetadata(typ reflect.Type, prefix []int, prefixName string, metadata *structMeta, visiting map[reflect.Type]bool) {
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ == timeType || visiting[typ] {
		return
	}
	visiting[typ] = true
	defer delete(visiting, typ)
	for fieldIndex := 0; fieldIndex < typ.NumField(); fieldIndex++ {
		field := typ.Field(fieldIndex)
		if field.PkgPath != "" && !field.Anonymous {
			continue
		}
		index := append(append([]int(nil), prefix...), fieldIndex)
		jsonName, jsonSkip := tagName(field.Tag.Get("json"), field.Name)
		if jsonSkip {
			continue
		}
		name := field.Name
		if prefixName != "" {
			name = prefixName + "." + name
		}
		fieldType := field.Type
		baseType := fieldType
		for baseType.Kind() == reflect.Ptr {
			baseType = baseType.Elem()
		}
		if baseType.Kind() == reflect.Struct && baseType != timeType && field.Tag.Get("query") == "" && field.Tag.Get("path") == "" && field.Tag.Get("header") == "" && field.Tag.Get("cookie") == "" && field.Tag.Get("form") == "" {
			buildMetadata(baseType, index, name, metadata, visiting)
			continue
		}
		source, sourceName, skip := sourceTag(field)
		if skip {
			continue
		}
		if sourceName == "" {
			sourceName = field.Name
		}
		metadata.fields = append(metadata.fields, fieldMeta{
			index:      index,
			name:       name,
			jsonName:   jsonName,
			source:     source,
			sourceName: sourceName,
			rules:      compileValidationRules(field.Tag.Get("validate")),
			typeOf:     fieldType,
		})
	}
}

func compileValidationRules(tag string) []validationRule {
	if tag == "" {
		return nil
	}
	parts := strings.Split(tag, ",")
	rules := make([]validationRule, 0, len(parts))
	for _, part := range parts {
		name, argument := splitRule(part)
		if name == "" || name == "-" {
			continue
		}
		rule := validationRule{name: name, argument: argument}
		if name == "oneof" {
			rule.options = strings.Fields(argument)
		}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return nil
	}
	return rules
}

func sourceTag(field reflect.StructField) (source, name string, skip bool) {
	for _, source := range []string{"query", "path", "header", "cookie", "form"} {
		if value, ok := field.Tag.Lookup(source); ok {
			name, skip = tagName(value, field.Name)
			return source, name, skip
		}
	}
	if value, ok := field.Tag.Lookup("json"); ok {
		name, skip = tagName(value, field.Name)
		return "", name, skip
	}
	return "query", field.Name, false
}

func tagName(value, fallback string) (name string, skip bool) {
	name = strings.Split(value, ",")[0]
	if name == "-" {
		return "", true
	}
	if name == "" {
		return fallback, false
	}
	return name, false
}

func fieldByIndex(value reflect.Value, index []int, allocate bool) (reflect.Value, bool) {
	for _, fieldIndex := range index {
		for value.Kind() == reflect.Ptr {
			if value.IsNil() {
				if !allocate || !value.CanSet() {
					return reflect.Value{}, false
				}
				value.Set(reflect.New(value.Type().Elem()))
			}
			value = value.Elem()
		}
		if value.Kind() != reflect.Struct || fieldIndex >= value.NumField() {
			return reflect.Value{}, false
		}
		value = value.Field(fieldIndex)
	}
	return value, value.IsValid()
}
