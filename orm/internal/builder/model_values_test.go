package builder_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

type PointerModelForValues struct {
	Name   *string
	Count  *int
	Active bool
}

func DescribeModelForValues() (*orm.ModelMeta, error) { return orm.DescribeModel(TaggedUser{}) }
func DescribePointerModelForValues() (*orm.ModelMeta, error) {
	return orm.DescribeModel(PointerModelForValues{})
}
func ErrInvalidRowForValues() error   { return orm.ErrInvalidRow }
func ErrInvalidModelForValues() error { return orm.ErrInvalidModel }
func pointerForValues(value int) *int { return &value }

func TestDecodeRowDistinguishesUnselectedNullZeroAndPresent(t *testing.T) {
	meta, err := DescribeModelForValues()
	if err != nil {
		t.Fatal(err)
	}
	values, err := meta.DecodeRow(
		[]string{"user_id", "user_name", "meta_created_at", "extra"},
		[]any{nil, "alice", "", "ignored"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		column string
		state  orm.FieldValueState
		value  any
	}{
		{"user_id", orm.FieldNull, nil},
		{"user_name", orm.FieldPresent, "alice"},
		{"meta_created_at", orm.FieldZero, ""},
		{"meta_updated_at", orm.FieldUnselected, nil},
		{"legacy_tag", orm.FieldUnselected, nil},
	}
	if len(values) != len(want) {
		t.Fatalf("decoded fields = %d, want %d", len(values), len(want))
	}
	for i, field := range values {
		if field.Field.Column != want[i].column || field.State != want[i].state || !reflect.DeepEqual(field.Value, want[i].value) {
			t.Fatalf("field %d = %#v, want column=%s state=%d value=%#v", i, field, want[i].column, want[i].state, want[i].value)
		}
	}
}

func TestDecodeRowPreservesNullForNonPointerAndPointerFields(t *testing.T) {
	meta, err := DescribePointerModelForValues()
	if err != nil {
		t.Fatal(err)
	}
	values, err := meta.DecodeRow([]string{"name", "count", "active"}, []any{nil, nil, 0})
	if err != nil {
		t.Fatal(err)
	}
	if values[0].State != orm.FieldNull || values[1].State != orm.FieldNull || values[2].State != orm.FieldZero {
		t.Fatalf("states = %#v", values)
	}
}

func TestDecodeRowTreatsTypedNilBytesAsNull(t *testing.T) {
	meta, err := DescribePointerModelForValues()
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	values, err := meta.DecodeRow([]string{"name", "count", "active"}, []any{raw, 0, false})
	if err != nil {
		t.Fatal(err)
	}
	if values[0].State != orm.FieldNull {
		t.Fatalf("typed nil state = %#v", values[0])
	}
}

func TestDecodeRowRejectsShapeAndDuplicateErrors(t *testing.T) {
	meta, err := DescribeModelForValues()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		columns []string
		values  []any
	}{
		{name: "length", columns: []string{"user_id"}, values: nil},
		{name: "duplicate", columns: []string{"user_id", "USER_ID"}, values: []any{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if values, err := meta.DecodeRow(tc.columns, tc.values); !errors.Is(err, ErrInvalidRowForValues()) || values != nil {
				t.Fatalf("values = %#v, err %v", values, err)
			}
		})
	}
}

func TestInspectModelDistinguishesNilPointersAndZeroValues(t *testing.T) {
	meta, err := DescribePointerModelForValues()
	if err != nil {
		t.Fatal(err)
	}
	model := PointerModelForValues{Count: pointerForValues(0), Active: false}
	values, err := meta.InspectModel(model)
	if err != nil {
		t.Fatal(err)
	}
	if values[0].State != orm.FieldNull || values[1].State != orm.FieldZero || values[2].State != orm.FieldZero {
		t.Fatalf("states = %#v", values)
	}
	if _, err := meta.InspectModel(User{}); !errors.Is(err, ErrInvalidModelForValues()) {
		t.Fatalf("mismatched InspectModel error = %v", err)
	}
}
