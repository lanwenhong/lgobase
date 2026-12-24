package builder_test

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

var errScannerSentinel = errors.New("scanner sentinel")
var errValuerSentinel = errors.New("valuer sentinel")

type scannedNumber struct {
	Value int64
	Null  bool
}

func (s *scannedNumber) Scan(source any) error {
	if source == nil {
		s.Null = true
		return nil
	}
	text, ok := source.(string)
	if !ok {
		return fmt.Errorf("%w: %T", errScannerSentinel, source)
	}
	var parsed int64
	if _, err := fmt.Sscan(text, &parsed); err != nil {
		return err
	}
	s.Value = parsed
	return nil
}

type scannerModel struct {
	Amount scannedNumber  `lorm:"column:amount"`
	Maybe  *scannedNumber `lorm:"column:maybe"`
}

type valuedAmount struct{ Cents int64 }

func (v valuedAmount) Value() (driver.Value, error) {
	return fmt.Sprintf("%d.%02d", v.Cents/100, v.Cents%100), nil
}

type pointerValuer struct{ ValueText string }

func (v *pointerValuer) Value() (driver.Value, error) { return v.ValueText, nil }

type failingValuer struct{}

func (failingValuer) Value() (driver.Value, error) { return nil, errValuerSentinel }

type unsupportedValuer struct{}

func (unsupportedValuer) Value() (driver.Value, error) { return struct{}{}, nil }

func TestConvertValueUsesScannerAndPreservesErrors(t *testing.T) {
	got, err := orm.ConvertValue("42", reflect.TypeOf(scannedNumber{}))
	if err != nil {
		t.Fatal(err)
	}
	if scanned, ok := got.(scannedNumber); !ok || scanned.Value != 42 || scanned.Null {
		t.Fatalf("scanned value = %#v", got)
	}
	got, err = orm.ConvertValue(nil, reflect.TypeOf(scannedNumber{}))
	if err != nil {
		t.Fatal(err)
	}
	if scanned := got.(scannedNumber); !scanned.Null {
		t.Fatalf("NULL scanner value = %#v", scanned)
	}
	if got, err := orm.ConvertValue(42, reflect.TypeOf(scannedNumber{})); !errors.Is(err, errScannerSentinel) || got != nil {
		t.Fatalf("scanner error = %#v, %v", got, err)
	}
}

func TestDecodeRowUsesScannerFields(t *testing.T) {
	meta, err := orm.DescribeModel(scannerModel{})
	if err != nil {
		t.Fatal(err)
	}
	values, err := meta.DecodeRow([]string{"amount", "maybe"}, []any{"9", nil})
	if err != nil {
		t.Fatal(err)
	}
	amount := values[0].Value.(scannedNumber)
	if values[0].State != orm.FieldPresent || amount.Value != 9 || values[1].State != orm.FieldNull {
		t.Fatalf("scanner row = %#v", values)
	}
}

func TestConvertValueForDriverUsesValuerAndPreservesErrors(t *testing.T) {
	got, err := orm.ConvertValueForDriver(valuedAmount{Cents: 12345})
	if err != nil || got != "123.45" {
		t.Fatalf("valuer = %#v, err %v", got, err)
	}
	got, err = orm.ConvertValueForDriver(pointerValuer{ValueText: "pointer"})
	if err != nil || got != "pointer" {
		t.Fatalf("pointer valuer = %#v, err %v", got, err)
	}
	if got, err := orm.ConvertValueForDriver(failingValuer{}); !errors.Is(err, errValuerSentinel) || got != nil {
		t.Fatalf("valuer error = %#v, %v", got, err)
	}
	if got, err := orm.ConvertValueForDriver(unsupportedValuer{}); !errors.Is(err, orm.ErrDriverValue) || got != nil {
		t.Fatalf("unsupported valuer = %#v, %v", got, err)
	}
}

func TestModelMetaValueForColumnUsesValuer(t *testing.T) {
	meta, err := orm.DescribeModel(TaggedUser{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := meta.ValueForColumn("user_name", valuedAmount{Cents: 500})
	if err != nil || got != "5.00" {
		t.Fatalf("column valuer = %#v, err %v", got, err)
	}
	if got, err := meta.ValueForColumn("missing", 1); !errors.Is(err, orm.ErrInvalidModel) || got != nil {
		t.Fatalf("missing column valuer = %#v, %v", got, err)
	}
}
