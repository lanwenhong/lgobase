package builder_test

import (
	"errors"
	"math"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

func TestConvertValueNumbersWithRangeChecks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  any
		target reflect.Type
		want   any
	}{
		{name: "string to int", value: "42", target: reflect.TypeOf(int32(0)), want: int32(42)},
		{name: "bytes to uint", value: []byte("42"), target: reflect.TypeOf(uint(0)), want: uint(42)},
		{name: "integer to float", value: int64(42), target: reflect.TypeOf(float32(0)), want: float32(42)},
		{name: "fraction to float", value: "12.50", target: reflect.TypeOf(float64(0)), want: 12.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := orm.ConvertValue(tc.value, tc.target)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v, err %v, want %#v", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		name  string
		value any
		target reflect.Type
	}{
		{name: "signed overflow", value: "128", target: reflect.TypeOf(int8(0))},
		{name: "unsigned negative", value: -1, target: reflect.TypeOf(uint(0))},
		{name: "fraction to int", value: 1.5, target: reflect.TypeOf(int(0))},
		{name: "float infinity", value: math.Inf(1), target: reflect.TypeOf(int64(0))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := orm.ConvertValue(tc.value, tc.target)
			if !errors.Is(err, orm.ErrInvalidConversion) || got != nil {
				t.Fatalf("got %#v, err %v", got, err)
			}
		})
	}
}

func TestConvertValueStringsBytesBooleansAndPointers(t *testing.T) {
	got, err := orm.ConvertValue([]byte("hello"), reflect.TypeOf(""))
	if err != nil || got != "hello" {
		t.Fatalf("string conversion = %#v, err %v", got, err)
	}
	got, err = orm.ConvertValue("hello", reflect.TypeOf([]byte{}))
	if err != nil || string(got.([]byte)) != "hello" {
		t.Fatalf("bytes conversion = %#v, err %v", got, err)
	}
	got, err = orm.ConvertValue("1", reflect.TypeOf(false))
	if err != nil || got != true {
		t.Fatalf("bool conversion = %#v, err %v", got, err)
	}
	got, err = orm.ConvertValue(nil, reflect.TypeOf((*string)(nil)))
	if err != nil || got != (*string)(nil) {
		t.Fatalf("nil pointer conversion = %#v, err %v", got, err)
	}
	got, err = orm.ConvertValue("value", reflect.TypeOf((*string)(nil)))
	if err != nil || got == nil || *(got.(*string)) != "value" {
		t.Fatalf("pointer conversion = %#v, err %v", got, err)
	}
	if got, err := orm.ConvertValue(nil, reflect.TypeOf(0)); !errors.Is(err, orm.ErrInvalidConversion) || got != nil {
		t.Fatalf("nil integer conversion = %#v, err %v", got, err)
	}
}

func TestConvertValueTimeFormats(t *testing.T) {
	want := time.Date(2026, time.December, 21, 10, 20, 30, 0, time.UTC)
	for _, value := range []any{"2026-12-21 10:20:30", []byte("2026-12-21"), want} {
		got, err := orm.ConvertValue(value, reflect.TypeOf(time.Time{}))
		if err != nil {
			t.Fatalf("time conversion %T: %v", value, err)
		}
		if value == want {
			if !got.(time.Time).Equal(want) {
				t.Fatalf("time = %v, want %v", got, want)
			}
		}
	}
	if got, err := orm.ConvertValue("not-a-time", reflect.TypeOf(time.Time{})); !errors.Is(err, orm.ErrInvalidConversion) || got != nil {
		t.Fatalf("invalid time conversion = %#v, err %v", got, err)
	}
}

func TestConvertValuePreservesDecimalTextAsExactRational(t *testing.T) {
	got, err := orm.ConvertValue("123.4500", reflect.TypeOf(big.Rat{}))
	if err != nil {
		t.Fatal(err)
	}
	rational, ok := got.(big.Rat)
	if !ok || rational.Cmp(new(big.Rat).SetFrac64(2469, 20)) != 0 {
		t.Fatalf("rational = %#v, want 2469/20", got)
	}
}

func TestModelFieldConversionUsesDeclaredType(t *testing.T) {
	meta, err := orm.DescribeModel(TaggedUser{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := meta.ConvertField("user_id", "7")
	if err != nil || got != 7 {
		t.Fatalf("field conversion = %#v, err %v", got, err)
	}
	if got, err := meta.ConvertField("missing", 1); !errors.Is(err, orm.ErrInvalidModel) || got != nil {
		t.Fatalf("missing field conversion = %#v, err %v", got, err)
	}
}
