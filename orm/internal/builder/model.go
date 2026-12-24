package builder

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
	"github.com/lanwenhong/lgobase/orm/internal/ormerr"
)

// ModelField describes one persisted struct field. Index is the reflect field
// path, including indexes through embedded structs.
type ModelField struct {
	Name            string
	Column          string
	Index           []int
	Type            reflect.Type
	PrimaryKey      bool
	AutoIncrement   bool
	Version         bool
	AutoCreateTime  bool
	AutoUpdateTime  bool
	SoftDelete      bool
	IndexName       string
	UniqueIndexName string
}

// ModelAssociation describes a structured lorm association. ForeignKey and
// References accept either a Go field name or a persisted column name.
type ModelAssociation struct {
	Name           string
	Index          []int
	Type           reflect.Type
	Kind           string
	ForeignKey     string
	References     string
	JoinTable      string
	JoinForeignKey string
	JoinReferences string
}

// ModelMeta is the immutable description produced from a model type. It is a
// metadata snapshot and does not open a database or execute SQL.
type ModelMeta struct {
	Type         reflect.Type
	Table        string
	Fields       []ModelField
	PrimaryKeys  []ModelField
	Version      *ModelField
	SoftDelete   *ModelField
	Associations []ModelAssociation
}

type cachedModelMetadata struct {
	typeOf       reflect.Type
	defaultTable string
	fields       []ModelField
	primaryKeys  []ModelField
	version      *ModelField
	softDelete   *ModelField
	associations []ModelAssociation
}

type modelMetadataCacheEntry struct {
	ready chan struct{}
	meta  *cachedModelMetadata
	err   error
}

var modelMetadataCache sync.Map // map[reflect.Type]*modelMetadataCacheEntry

// ModelKeyValue is one ordered primary-key value extracted from a model.
type ModelKeyValue struct {
	Column string
	Value  any
}

// TableNamer lets a model provide a code-defined table name. The returned
// name is still validated as an SQL identifier before it is used.
type TableNamer interface {
	TableName() string
}

type modelFieldTag struct {
	ignored         bool
	column          string
	hasColumn       bool
	primaryKey      bool
	autoIncrement   bool
	version         bool
	autoCreateTime  bool
	autoUpdateTime  bool
	softDelete      bool
	indexName       string
	uniqueIndexName string
	association     bool
	associationKind string
	foreignKey      string
	references      string
	joinTable       string
	joinForeignKey  string
	joinReferences  string
	embedded        bool
	embeddedPrefix  string
}

// DescribeModel parses the lorm tags and returns a reusable model metadata
// snapshot. The parser intentionally accepts only the lorm namespace.
func DescribeModel(model any) (*ModelMeta, error) {
	typ, err := modelStructType(model)
	if err != nil {
		return nil, err
	}
	cached, err := cachedModelMetadataFor(typ)
	if err != nil {
		return nil, err
	}
	table, err := resolveModelTableName(model, typ)
	if err != nil {
		return nil, err
	}
	return &ModelMeta{
		Type:         cached.typeOf,
		Table:        table,
		Fields:       cloneModelFields(cached.fields),
		PrimaryKeys:  cloneModelFields(cached.primaryKeys),
		Version:      cloneModelField(cached.version),
		SoftDelete:   cloneModelField(cached.softDelete),
		Associations: cloneModelAssociations(cached.associations),
	}, nil
}

func cachedModelMetadataFor(typ reflect.Type) (*cachedModelMetadata, error) {
	newEntry := &modelMetadataCacheEntry{ready: make(chan struct{})}
	actual, loaded := modelMetadataCache.LoadOrStore(typ, newEntry)
	entry := actual.(*modelMetadataCacheEntry)
	if loaded {
		<-entry.ready
		return entry.meta, entry.err
	}
	func() {
		defer close(entry.ready)
		entry.meta, entry.err = buildModelMetadata(typ)
	}()
	return entry.meta, entry.err
}

func buildModelMetadata(typ reflect.Type) (*cachedModelMetadata, error) {
	defaultTable := pluralizeModelName(toSnakeModelName(typ.Name()))
	if err := identifier.Validate(defaultTable, false); err != nil {
		return nil, fmt.Errorf("%w: inferred table %q", ormerr.ErrInvalidModel, defaultTable)
	}
	fields, err := describeModelFields(typ, nil, "")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ormerr.ErrInvalidModel, err)
	}
	primaryKeys := make([]ModelField, 0)
	autoIncrementCount := 0
	versionCount := 0
	softDeleteCount := 0
	for _, field := range fields {
		if field.PrimaryKey {
			primaryKeys = append(primaryKeys, field)
		}
		if field.AutoIncrement {
			autoIncrementCount++
		}
		if field.Version {
			versionCount++
			if field.PrimaryKey || field.AutoIncrement {
				return nil, fmt.Errorf("%w: version field cannot be primaryKey or autoIncrement", ormerr.ErrInvalidModel)
			}
			switch field.Type.Kind() {
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			default:
				return nil, fmt.Errorf("%w: version field %s must be an integer", ormerr.ErrInvalidModel, field.Name)
			}
		}
		if field.AutoCreateTime || field.AutoUpdateTime {
			fieldType := field.Type
			if fieldType.Kind() == reflect.Pointer {
				fieldType = fieldType.Elem()
			}
			if fieldType != reflect.TypeOf(time.Time{}) {
				return nil, fmt.Errorf("%w: timestamp field %s must be time.Time or *time.Time", ormerr.ErrInvalidModel, field.Name)
			}
		}
		if field.SoftDelete {
			softDeleteCount++
			if field.Type != reflect.TypeOf((*time.Time)(nil)) {
				return nil, fmt.Errorf("%w: softDelete field %s must be *time.Time", ormerr.ErrInvalidModel, field.Name)
			}
			if field.PrimaryKey || field.AutoIncrement {
				return nil, fmt.Errorf("%w: softDelete field cannot be primaryKey or autoIncrement", ormerr.ErrInvalidModel)
			}
		}
	}
	if autoIncrementCount > 1 {
		return nil, fmt.Errorf("%w: multiple autoIncrement fields", ormerr.ErrInvalidModel)
	}
	if versionCount > 1 {
		return nil, fmt.Errorf("%w: multiple version fields", ormerr.ErrInvalidModel)
	}
	if softDeleteCount > 1 {
		return nil, fmt.Errorf("%w: multiple softDelete fields", ormerr.ErrInvalidModel)
	}
	var version *ModelField
	var softDelete *ModelField
	for _, field := range fields {
		if field.Version {
			copy := field
			copy.Index = append([]int(nil), field.Index...)
			version = &copy
			break
		}
		if field.SoftDelete {
			copy := field
			copy.Index = append([]int(nil), field.Index...)
			softDelete = &copy
		}
	}
	associations, err := describeModelAssociations(typ, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ormerr.ErrInvalidModel, err)
	}
	return &cachedModelMetadata{
		typeOf:       typ,
		defaultTable: defaultTable,
		fields:       cloneModelFields(fields),
		primaryKeys:  cloneModelFields(primaryKeys),
		version:      version,
		softDelete:   softDelete,
		associations: cloneModelAssociations(associations),
	}, nil
}

func cloneModelFields(fields []ModelField) []ModelField {
	if fields == nil {
		return nil
	}
	cloned := make([]ModelField, len(fields))
	for i, field := range fields {
		cloned[i] = field
		cloned[i].Index = append([]int(nil), field.Index...)
	}
	return cloned
}

func cloneModelField(field *ModelField) *ModelField {
	if field == nil {
		return nil
	}
	copy := *field
	copy.Index = append([]int(nil), field.Index...)
	return &copy
}

func cloneModelAssociations(associations []ModelAssociation) []ModelAssociation {
	if associations == nil {
		return nil
	}
	cloned := make([]ModelAssociation, len(associations))
	for i, association := range associations {
		cloned[i] = association
		cloned[i].Index = append([]int(nil), association.Index...)
	}
	return cloned
}

// RequirePrimaryKey verifies that the model declares at least one primary
// key. Read-only models may omit a primary key and remain valid metadata.
func (m *ModelMeta) RequirePrimaryKey() error {
	if m == nil || len(m.PrimaryKeys) == 0 {
		return ormerr.ErrMissingPrimaryKey
	}
	return nil
}

// PrimaryKeyValues extracts ordered, non-zero primary-key values from one
// struct model. Slices and arrays are rejected because a single key cannot be
// inferred from a collection.
func (m *ModelMeta) PrimaryKeyValues(model any) ([]ModelKeyValue, error) {
	if err := m.RequirePrimaryKey(); err != nil {
		return nil, err
	}
	typ, err := modelStructType(model)
	if err != nil || typ != m.Type {
		return nil, fmt.Errorf("%w: model type does not match metadata", ormerr.ErrInvalidModel)
	}
	value := reflect.ValueOf(model)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, ormerr.ErrMissingKeyValue
		}
		value = value.Elem()
	}
	if value.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%w: primary keys require one struct", ormerr.ErrInvalidModel)
	}
	keys := make([]ModelKeyValue, 0, len(m.PrimaryKeys))
	for _, field := range m.PrimaryKeys {
		fieldValue, ok := reflectFieldByIndex(value, field.Index)
		if !ok {
			return nil, fmt.Errorf("%w: %s", ormerr.ErrMissingKeyValue, field.Column)
		}
		for fieldValue.Kind() == reflect.Pointer {
			if fieldValue.IsNil() {
				return nil, fmt.Errorf("%w: %s", ormerr.ErrMissingKeyValue, field.Column)
			}
			fieldValue = fieldValue.Elem()
		}
		if !fieldValue.IsValid() || fieldValue.IsZero() {
			return nil, fmt.Errorf("%w: %s", ormerr.ErrMissingKeyValue, field.Column)
		}
		keys = append(keys, ModelKeyValue{Column: field.Column, Value: fieldValue.Interface()})
	}
	return keys, nil
}

// inferModelTable extracts the concrete struct type accepted by Model and
// applies the default snake_case plural table naming strategy. It intentionally
// does not inspect fields or tags. Those belong to the metadata layer.
func inferModelTable(model any) (string, error) {
	typ, err := modelStructType(model)
	if err != nil {
		return "", err
	}
	return resolveModelTableName(model, typ)
}

func modelStructType(model any) (reflect.Type, error) {
	typ := reflect.TypeOf(model)
	if typ == nil {
		return nil, fmt.Errorf("%w: nil model", ormerr.ErrInvalidModel)
	}
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct || typ.Name() == "" {
		return nil, fmt.Errorf("%w: expected a named struct, got %s", ormerr.ErrInvalidModel, typ)
	}
	return typ, nil
}

func resolveModelTableName(model any, typ reflect.Type) (string, error) {
	defaultName := pluralizeModelName(toSnakeModelName(typ.Name()))
	candidates := make([]any, 0, 3)
	if value := reflect.ValueOf(model); value.IsValid() {
		switch value.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if !value.IsNil() {
				candidates = append(candidates, model)
			}
		default:
			candidates = append(candidates, model)
		}
	}
	zeroPointer := reflect.New(typ).Interface()
	if value, ok := zeroPointer.(TableNamer); ok {
		candidates = append(candidates, value)
	}
	zeroValue := reflect.New(typ).Elem().Interface()
	if value, ok := zeroValue.(TableNamer); ok {
		candidates = append(candidates, value)
	}
	for _, candidate := range candidates {
		namer, ok := candidate.(TableNamer)
		if !ok {
			continue
		}
		table, panicked := safeTableName(namer)
		if panicked || table == "" {
			return "", fmt.Errorf("%w: invalid TableName", ormerr.ErrInvalidModel)
		}
		if err := identifier.Validate(table, false); err != nil {
			return "", fmt.Errorf("%w: invalid TableName %q", ormerr.ErrInvalidModel, table)
		}
		return table, nil
	}
	if err := identifier.Validate(defaultName, false); err != nil {
		return "", fmt.Errorf("%w: inferred table %q", ormerr.ErrInvalidModel, defaultName)
	}
	return defaultName, nil
}

func safeTableName(namer TableNamer) (name string, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return namer.TableName(), false
}

func describeModelFields(typ reflect.Type, parentIndex []int, prefix string) ([]ModelField, error) {
	fields := make([]ModelField, 0, typ.NumField())
	seen := make(map[string]string)
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag, err := parseModelFieldTag(field.Tag.Get("lorm"))
		if err != nil {
			return nil, fmt.Errorf("%w: field %s: %v", ormerr.ErrInvalidModel, field.Name, err)
		}
		if tag.ignored {
			continue
		}
		if tag.association {
			continue
		}
		fieldIndex := append(append([]int(nil), parentIndex...), i)
		fieldType := field.Type
		for fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		embedded := tag.embedded || field.Anonymous && fieldType.Kind() == reflect.Struct
		if embedded {
			if fieldType.Kind() != reflect.Struct {
				return nil, fmt.Errorf("embedded field must be a struct")
			}
			if tag.hasColumn || tag.primaryKey || tag.autoIncrement || tag.version || tag.autoCreateTime || tag.autoUpdateTime || tag.softDelete {
				return nil, fmt.Errorf("embedded field cannot have column or key options")
			}
			childPrefix := prefix + tag.embeddedPrefix
			children, err := describeModelFields(fieldType, fieldIndex, childPrefix)
			if err != nil {
				return nil, err
			}
			for _, child := range children {
				if previous, ok := seen[strings.ToLower(child.Column)]; ok {
					return nil, fmt.Errorf("duplicate column %q on fields %s and %s", child.Column, previous, child.Name)
				}
				seen[strings.ToLower(child.Column)] = child.Name
				fields = append(fields, child)
			}
			continue
		}
		if field.PkgPath != "" {
			continue
		}
		column := tag.column
		if !tag.hasColumn {
			column = toSnakeModelName(field.Name)
		}
		column = prefix + column
		if !identifier.ValidComponent(column) {
			return nil, fmt.Errorf("invalid column %q", column)
		}
		key := strings.ToLower(column)
		if previous, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate column %q on fields %s and %s", column, previous, field.Name)
		}
		seen[key] = field.Name
		fields = append(fields, ModelField{
			Name:            field.Name,
			Column:          column,
			Index:           fieldIndex,
			Type:            field.Type,
			PrimaryKey:      tag.primaryKey,
			AutoIncrement:   tag.autoIncrement,
			Version:         tag.version,
			AutoCreateTime:  tag.autoCreateTime,
			AutoUpdateTime:  tag.autoUpdateTime,
			SoftDelete:      tag.softDelete,
			IndexName:       tag.indexName,
			UniqueIndexName: tag.uniqueIndexName,
		})
	}
	return fields, nil
}

func describeModelAssociations(typ reflect.Type, parentIndex []int) ([]ModelAssociation, error) {
	associations := make([]ModelAssociation, 0)
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		tag, err := parseModelFieldTag(field.Tag.Get("lorm"))
		if err != nil {
			return nil, fmt.Errorf("field %s: %v", field.Name, err)
		}
		if tag.ignored {
			continue
		}
		fieldIndex := append(append([]int(nil), parentIndex...), i)
		fieldType := field.Type
		for fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		embedded := tag.embedded || field.Anonymous && fieldType.Kind() == reflect.Struct
		if embedded {
			if fieldType.Kind() != reflect.Struct {
				return nil, fmt.Errorf("embedded field %s must be a struct", field.Name)
			}
			children, err := describeModelAssociations(fieldType, fieldIndex)
			if err != nil {
				return nil, err
			}
			associations = append(associations, children...)
			continue
		}
		if !tag.association {
			continue
		}
		if tag.hasColumn || tag.primaryKey || tag.autoIncrement || tag.version || tag.autoCreateTime || tag.autoUpdateTime || tag.softDelete || tag.embedded || tag.embeddedPrefix != "" {
			return nil, fmt.Errorf("association field %s cannot use persisted or embedded options", field.Name)
		}
		if field.PkgPath != "" {
			return nil, fmt.Errorf("association field %s must be exported", field.Name)
		}
		associationType := field.Type
		if tag.associationKind == "hasMany" || tag.associationKind == "manyToMany" {
			if associationType.Kind() != reflect.Slice {
				return nil, fmt.Errorf("hasMany field %s must be a slice", field.Name)
			}
			associationType = associationType.Elem()
		}
		for associationType.Kind() == reflect.Pointer {
			associationType = associationType.Elem()
		}
		if associationType.Kind() != reflect.Struct || associationType.Name() == "" {
			return nil, fmt.Errorf("association field %s must contain a named struct", field.Name)
		}
		if tag.foreignKey == "" || tag.references == "" {
			return nil, fmt.Errorf("association field %s requires foreignKey and references", field.Name)
		}
		if tag.associationKind == "manyToMany" && (tag.joinTable == "" || tag.joinForeignKey == "" || tag.joinReferences == "") {
			return nil, fmt.Errorf("manyToMany field %s requires joinForeignKey and joinReferences", field.Name)
		}
		associations = append(associations, ModelAssociation{
			Name:           field.Name,
			Index:          fieldIndex,
			Type:           associationType,
			Kind:           tag.associationKind,
			ForeignKey:     tag.foreignKey,
			References:     tag.references,
			JoinTable:      tag.joinTable,
			JoinForeignKey: tag.joinForeignKey,
			JoinReferences: tag.joinReferences,
		})
	}
	return associations, nil
}

func reflectFieldByIndex(value reflect.Value, index []int) (reflect.Value, bool) {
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

func parseModelFieldTag(raw string) (modelFieldTag, error) {
	var tag modelFieldTag
	if raw == "" {
		return tag, nil
	}
	parts := strings.Split(raw, ";")
	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			return tag, fmt.Errorf("empty tag option")
		}
		if part == "-" {
			if len(parts) != 1 {
				return tag, fmt.Errorf("ignore option cannot be combined")
			}
			tag.ignored = true
			return tag, nil
		}
		name, value, hasValue := strings.Cut(part, ":")
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		switch name {
		case "column":
			if !hasValue || value == "" || tag.hasColumn {
				return tag, fmt.Errorf("invalid column option")
			}
			tag.column, tag.hasColumn = value, true
		case "primaryKey":
			if hasValue || tag.primaryKey {
				return tag, fmt.Errorf("invalid primaryKey option")
			}
			tag.primaryKey = true
		case "autoIncrement":
			if hasValue || tag.autoIncrement {
				return tag, fmt.Errorf("invalid autoIncrement option")
			}
			tag.autoIncrement = true
		case "version":
			if hasValue || tag.version {
				return tag, fmt.Errorf("invalid version option")
			}
			tag.version = true
		case "autoCreateTime":
			if hasValue || tag.autoCreateTime {
				return tag, fmt.Errorf("invalid autoCreateTime option")
			}
			tag.autoCreateTime = true
		case "autoUpdateTime":
			if hasValue || tag.autoUpdateTime {
				return tag, fmt.Errorf("invalid autoUpdateTime option")
			}
			tag.autoUpdateTime = true
		case "softDelete":
			if hasValue || tag.softDelete {
				return tag, fmt.Errorf("invalid softDelete option")
			}
			tag.softDelete = true
		case "index", "uniqueIndex":
			indexName := value
			if !hasValue || !identifier.ValidComponent(indexName) {
				return tag, fmt.Errorf("invalid %s option", name)
			}
			if name == "index" {
				if tag.indexName != "" {
					return tag, fmt.Errorf("invalid index option")
				}
				tag.indexName = indexName
			} else {
				if tag.uniqueIndexName != "" {
					return tag, fmt.Errorf("invalid uniqueIndex option")
				}
				tag.uniqueIndexName = indexName
			}
		case "hasMany", "hasOne", "belongsTo":
			if hasValue || tag.association {
				return tag, fmt.Errorf("invalid association option")
			}
			tag.association = true
			tag.associationKind = name
		case "manyToMany":
			if !hasValue || tag.association || identifier.Validate(value, false) != nil {
				return tag, fmt.Errorf("invalid manyToMany option")
			}
			tag.association = true
			tag.associationKind = name
			tag.joinTable = value
		case "foreignKey":
			if !hasValue || value == "" || tag.foreignKey != "" || !identifier.ValidComponent(value) {
				return tag, fmt.Errorf("invalid foreignKey option")
			}
			tag.foreignKey = value
		case "references":
			if !hasValue || value == "" || tag.references != "" || !identifier.ValidComponent(value) {
				return tag, fmt.Errorf("invalid references option")
			}
			tag.references = value
		case "joinForeignKey":
			if !hasValue || value == "" || tag.joinForeignKey != "" || !identifier.ValidComponent(value) {
				return tag, fmt.Errorf("invalid joinForeignKey option")
			}
			tag.joinForeignKey = value
		case "joinReferences":
			if !hasValue || value == "" || tag.joinReferences != "" || !identifier.ValidComponent(value) {
				return tag, fmt.Errorf("invalid joinReferences option")
			}
			tag.joinReferences = value
		case "embedded":
			if hasValue || tag.embedded {
				return tag, fmt.Errorf("invalid embedded option")
			}
			tag.embedded = true
		case "embeddedPrefix":
			if !hasValue || value == "" || tag.embeddedPrefix != "" || !identifier.ValidComponent(value) {
				return tag, fmt.Errorf("invalid embeddedPrefix option")
			}
			tag.embeddedPrefix = value
		default:
			return tag, fmt.Errorf("unsupported lorm option %q", name)
		}
	}
	if tag.embeddedPrefix != "" {
		tag.embedded = true
	}
	return tag, nil
}

func toSnakeModelName(name string) string {
	runes := []rune(name)
	var out strings.Builder
	for i, r := range runes {
		if i > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			var next rune
			if i+1 < len(runes) {
				next = runes[i+1]
			}
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || unicode.IsLower(next) {
				out.WriteByte('_')
			}
		}
		out.WriteRune(unicode.ToLower(r))
	}
	return out.String()
}

func pluralizeModelName(name string) string {
	if irregular, ok := map[string]string{
		"person": "people",
		"man":    "men",
		"child":  "children",
		"mouse":  "mice",
		"goose":  "geese",
	}[name]; ok {
		return irregular
	}
	if strings.HasSuffix(name, "y") && len(name) > 1 && !strings.ContainsRune("aeiou", rune(name[len(name)-2])) {
		return name[:len(name)-1] + "ies"
	}
	for _, suffix := range []string{"s", "x", "z", "ch", "sh"} {
		if strings.HasSuffix(name, suffix) {
			return name + "es"
		}
	}
	return name + "s"
}
