package builder_test

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

type User struct{}
type HTTPServer struct{}
type Category struct{}

type AuditFields struct {
	CreatedAt string `lorm:"column:created_at"`
	UpdatedAt string `lorm:"column:updated_at"`
}

type TaggedUser struct {
	ID        int         `lorm:"column:user_id;primaryKey;autoIncrement"`
	Name      string      `lorm:"column:user_name"`
	Secret    string      `lorm:"-"`
	Audit     AuditFields `lorm:"embedded;embeddedPrefix:meta_"`
	LegacyTag string      `gorm:"column:wrong_name"`
}

type DuplicateColumns struct {
	First  string `lorm:"column:value"`
	Second string `lorm:"column:VALUE"`
}

type CustomTable struct{}

func (CustomTable) TableName() string { return "report.entries" }

type PointerTable struct{}

func (*PointerTable) TableName() string { return "archive_entries" }

type InvalidCustomTable struct{}

func (InvalidCustomTable) TableName() string { return "entries; DROP TABLE users" }

type CompositeKey struct {
	TenantID int `lorm:"column:tenant_id;primaryKey"`
	ItemID   int `lorm:"column:item_id;primaryKey"`
	Note     string
}

type NoPrimaryKey struct {
	Name string
}

type MultipleAutoIncrement struct {
	First  int `lorm:"primaryKey;autoIncrement"`
	Second int `lorm:"primaryKey;autoIncrement"`
}

func TestModelInfersTableFromSupportedShapes(t *testing.T) {
	var nilUser *User
	var nilUsers []User
	var nilPointers []*User
	for _, tc := range []struct {
		name  string
		model any
		want  string
	}{
		{name: "struct", model: User{}, want: "users"},
		{name: "pointer", model: &User{}, want: "users"},
		{name: "nil pointer", model: nilUser, want: "users"},
		{name: "slice", model: []User{}, want: "users"},
		{name: "nil slice", model: nilUsers, want: "users"},
		{name: "pointer slice", model: []*User{}, want: "users"},
		{name: "nil pointer slice", model: nilPointers, want: "users"},
		{name: "initialism", model: HTTPServer{}, want: "http_servers"},
		{name: "consonant y", model: Category{}, want: "categories"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := orm.New(mysql.Dialect{}).Model(tc.model)
			sql, args, err := q.BuildSelect()
			if err != nil {
				t.Fatal(err)
			}
			want := "SELECT * FROM `" + tc.want + "`"
			if sql != want || args != nil {
				t.Fatalf("got SQL %q args %#v, want %q nil", sql, args, want)
			}
		})
	}
}
func TestModelExplicitTableWinsRegardlessOfChainOrder(t *testing.T) {
	for _, q := range []*orm.Query{
		orm.New(mysql.Dialect{}).Model(User{}).Table("audit_users"),
		orm.New(mysql.Dialect{}).Table("audit_users").Model(User{}),
	} {
		sql, args, err := q.BuildSelect()
		if err != nil {
			t.Fatal(err)
		}
		if sql != "SELECT * FROM `audit_users`" || args != nil {
			t.Fatalf("got SQL %q args %#v", sql, args)
		}
	}
}

func TestModelUsesCustomTableNameBeforeDefault(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model any
		want  string
		sql   string
	}{
		{name: "value receiver", model: CustomTable{}, want: "report.entries", sql: `SELECT * FROM "report"."entries"`},
		{name: "pointer receiver", model: PointerTable{}, want: "archive_entries", sql: `SELECT * FROM "archive_entries"`},
		{name: "nil pointer receiver", model: (*PointerTable)(nil), want: "archive_entries", sql: `SELECT * FROM "archive_entries"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := orm.New(postgres.Dialect{}).Model(tc.model)
			sql, args, err := q.BuildSelect()
			if err != nil || sql != tc.sql || args != nil {
				t.Fatalf("got SQL %q args %#v err %v", sql, args, err)
			}
		})
	}
	meta, err := orm.DescribeModel(CustomTable{})
	if err != nil || meta.Table != "report.entries" {
		t.Fatalf("DescribeModel custom table = %#v, err %v", meta, err)
	}
}

func TestModelExplicitTableOverridesCustomTableName(t *testing.T) {
	for _, q := range []*orm.Query{
		orm.New(mysql.Dialect{}).Model(CustomTable{}).Table("forced_entries"),
		orm.New(mysql.Dialect{}).Table("forced_entries").Model(CustomTable{}),
	} {
		sql, args, err := q.BuildSelect()
		if err != nil || sql != "SELECT * FROM `forced_entries`" || args != nil {
			t.Fatalf("got SQL %q args %#v err %v", sql, args, err)
		}
	}
}

func TestModelRejectsUnsafeCustomTableName(t *testing.T) {
	q := orm.New(mysql.Dialect{}).Model(InvalidCustomTable{})
	sql, args, err := q.BuildSelect()
	if !errors.Is(err, orm.ErrInvalidModel) || sql != "" || args != nil {
		t.Fatalf("got SQL %q args %#v err %v", sql, args, err)
	}
}
func TestModelUsesConfiguredDialect(t *testing.T) {
	q := orm.New(postgres.Dialect{}).Model(User{}).Select("id")
	sql, args, err := q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if sql != `SELECT "id" FROM "users"` || args != nil {
		t.Fatalf("got SQL %q args %#v", sql, args)
	}
}

func TestDescribeModelParsesOnlyLormTags(t *testing.T) {
	meta, err := orm.DescribeModel(TaggedUser{})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Table != "tagged_users" || meta.Type != reflect.TypeOf(TaggedUser{}) {
		t.Fatalf("metadata identity = %#v", meta)
	}
	if len(meta.Fields) != 5 {
		t.Fatalf("field count = %d, want 5: %#v", len(meta.Fields), meta.Fields)
	}
	want := []struct {
		name, column string
		index        []int
		primary      bool
		auto         bool
	}{
		{"ID", "user_id", []int{0}, true, true},
		{"Name", "user_name", []int{1}, false, false},
		{"CreatedAt", "meta_created_at", []int{3, 0}, false, false},
		{"UpdatedAt", "meta_updated_at", []int{3, 1}, false, false},
		{"LegacyTag", "legacy_tag", []int{4}, false, false},
	}
	for i, field := range meta.Fields {
		if field.Name != want[i].name || field.Column != want[i].column || !reflect.DeepEqual(field.Index, want[i].index) || field.PrimaryKey != want[i].primary || field.AutoIncrement != want[i].auto {
			t.Fatalf("field %d = %#v, want %#v", i, field, want[i])
		}
	}
	if len(meta.PrimaryKeys) != 1 || meta.PrimaryKeys[0].Column != "user_id" {
		t.Fatalf("primary keys = %#v", meta.PrimaryKeys)
	}
}

func TestPrimaryKeyMetadataAndValues(t *testing.T) {
	meta, err := orm.DescribeModel(CompositeKey{})
	if err != nil {
		t.Fatal(err)
	}
	if err := meta.RequirePrimaryKey(); err != nil || len(meta.PrimaryKeys) != 2 {
		t.Fatalf("primary key metadata = %#v, err %v", meta.PrimaryKeys, err)
	}
	keys, err := meta.PrimaryKeyValues(CompositeKey{TenantID: 7, ItemID: 42})
	if err != nil {
		t.Fatal(err)
	}
	want := []orm.ModelKeyValue{{Column: "tenant_id", Value: 7}, {Column: "item_id", Value: 42}}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("key values = %#v, want %#v", keys, want)
	}
	for _, model := range []any{CompositeKey{TenantID: 0, ItemID: 42}, CompositeKey{TenantID: 7}, (*CompositeKey)(nil)} {
		if keys, err := meta.PrimaryKeyValues(model); !errors.Is(err, orm.ErrMissingKeyValue) || keys != nil {
			t.Fatalf("missing key values = %#v, err %v", keys, err)
		}
	}
	if keys, err := meta.PrimaryKeyValues(User{}); !errors.Is(err, orm.ErrInvalidModel) || keys != nil {
		t.Fatalf("mismatched key model = %#v, err %v", keys, err)
	}
}

func TestModelsWithoutPrimaryKeyRemainReadable(t *testing.T) {
	meta, err := orm.DescribeModel(NoPrimaryKey{})
	if err != nil {
		t.Fatal(err)
	}
	if err := meta.RequirePrimaryKey(); !errors.Is(err, orm.ErrMissingPrimaryKey) {
		t.Fatalf("RequirePrimaryKey error = %v", err)
	}
	if keys, err := meta.PrimaryKeyValues(NoPrimaryKey{Name: "read-only"}); !errors.Is(err, orm.ErrMissingPrimaryKey) || keys != nil {
		t.Fatalf("no primary key values = %#v, err %v", keys, err)
	}
}

func TestModelRejectsMultipleAutoIncrementFields(t *testing.T) {
	if meta, err := orm.DescribeModel(MultipleAutoIncrement{}); !errors.Is(err, orm.ErrInvalidModel) || meta != nil {
		t.Fatalf("multiple autoIncrement metadata = %#v, err %v", meta, err)
	}
}

func TestDescribeModelCacheIsConcurrentAndIsolated(t *testing.T) {
	const workers = 32
	results := make(chan *orm.ModelMeta, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			meta, err := orm.DescribeModel(TaggedUser{})
			if err != nil {
				t.Errorf("DescribeModel error = %v", err)
				return
			}
			results <- meta
		}()
	}
	wg.Wait()
	close(results)
	var first *orm.ModelMeta
	for meta := range results {
		if first == nil {
			first = meta
			continue
		}
		if meta == first || meta.Table != first.Table || !reflect.DeepEqual(meta.Fields, first.Fields) {
			t.Fatalf("metadata cache shared or inconsistent: first=%p current=%p", first, meta)
		}
	}
	if first == nil {
		t.Fatal("no metadata results")
	}
	first.Fields[0].Column = "tampered"
	first.Fields[0].Index[0] = 99
	second, err := orm.DescribeModel(TaggedUser{})
	if err != nil {
		t.Fatal(err)
	}
	if second.Fields[0].Column == "tampered" || second.Fields[0].Index[0] == 99 {
		t.Fatalf("metadata mutation leaked into cache: %#v", second.Fields[0])
	}
}

func TestDescribeModelRejectsInvalidLormTagsWithoutPartialMetadata(t *testing.T) {
	type invalid struct {
		ID string `lorm:"column:id;unknown"`
	}
	if meta, err := orm.DescribeModel(invalid{}); !errors.Is(err, orm.ErrInvalidModel) || meta != nil {
		t.Fatalf("invalid tag metadata = %#v, err %v", meta, err)
	}
	if meta, err := orm.DescribeModel(DuplicateColumns{}); !errors.Is(err, orm.ErrInvalidModel) || meta != nil {
		t.Fatalf("duplicate columns metadata = %#v, err %v", meta, err)
	}
	type invalidPrefix struct {
		Audit AuditFields `lorm:"embedded;embeddedPrefix:meta_;--"`
	}
	if meta, err := orm.DescribeModel(invalidPrefix{}); !errors.Is(err, orm.ErrInvalidModel) || meta != nil {
		t.Fatalf("invalid prefix metadata = %#v, err %v", meta, err)
	}
}

func TestModelRejectsInvalidValuesWithoutSQL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model any
	}{
		{name: "nil", model: nil},
		{name: "integer", model: 1},
		{name: "string", model: "users"},
		{name: "map", model: map[string]any{}},
		{name: "anonymous struct", model: struct{}{}},
		{name: "anonymous pointer", model: &struct{}{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := orm.New(mysql.Dialect{}).Model(tc.model)
			sql, args, err := q.BuildSelect()
			if !errors.Is(err, orm.ErrInvalidModel) || sql != "" || args != nil {
				t.Fatalf("got SQL %q args %#v err %v", sql, args, err)
			}
		})
	}
}

type associationParentModel struct {
	ID      int64                    `lorm:"column:id;primaryKey"`
	Orders  []associationChildModel  `lorm:"hasMany;foreignKey:user_id;references:id"`
	Profile *associationProfileModel `lorm:"hasOne;foreignKey:user_id;references:id"`
	Roles   []associationRoleModel   `lorm:"manyToMany:user_roles;foreignKey:id;references:id;joinForeignKey:user_id;joinReferences:role_id"`
}

type associationChildModel struct {
	ID     int64 `lorm:"column:id;primaryKey"`
	UserID int64 `lorm:"column:user_id"`
}

type associationProfileModel struct {
	ID     int64 `lorm:"column:id;primaryKey"`
	UserID int64 `lorm:"column:user_id"`
}

type associationRoleModel struct {
	ID int64 `lorm:"column:id;primaryKey"`
}

func TestDescribeModelAssociations(t *testing.T) {
	meta, err := orm.DescribeModel(&associationParentModel{})
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Fields) != 1 || len(meta.Associations) != 3 {
		t.Fatalf("fields=%d associations=%d", len(meta.Fields), len(meta.Associations))
	}
	if meta.Associations[0].Name != "Orders" || meta.Associations[0].Kind != "hasMany" || meta.Associations[0].Type != reflect.TypeOf(associationChildModel{}) {
		t.Fatalf("orders association = %#v", meta.Associations[0])
	}
	if meta.Associations[1].Name != "Profile" || meta.Associations[1].Kind != "hasOne" {
		t.Fatalf("profile association = %#v", meta.Associations[1])
	}
	if meta.Associations[2].Name != "Roles" || meta.Associations[2].Kind != "manyToMany" || meta.Associations[2].JoinTable != "user_roles" {
		t.Fatalf("roles association = %#v", meta.Associations[2])
	}
}

func TestDescribeModelRejectsInvalidAssociation(t *testing.T) {
	type invalid struct {
		ID     int64                 `lorm:"column:id;primaryKey"`
		Orders associationChildModel `lorm:"hasMany;foreignKey:user_id;references:id"`
	}
	if _, err := orm.DescribeModel(&invalid{}); err == nil {
		t.Fatal("non-slice hasMany association accepted")
	}
}
