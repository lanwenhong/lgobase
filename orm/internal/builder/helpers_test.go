package builder_test

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func assertSQL(t *testing.T, query *orm.Query, want string, wantArgs []any) {
	t.Helper()
	sql, args, err := query.BuildSelect()
	assertBuild(t, sql, args, err, want, wantArgs)
}

func assertBuild(t *testing.T, sql string, args []any, err error, want string, wantArgs []any) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if sql != want || !reflect.DeepEqual(args, wantArgs) {
		t.Fatalf("got SQL %q args %#v; want SQL %q args %#v", sql, args, want, wantArgs)
	}
}

func assertNoSQL(t *testing.T, sql string, args []any, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || sql != "" || args != nil {
		t.Fatalf("want %v without SQL, got %q %#v %v", want, sql, args, err)
	}
}

type colonDialect struct{ mysql.Dialect }

func (colonDialect) Name() string             { return "test-colon" }
func (colonDialect) BindVar(index int) string { return fmt.Sprintf(":%d", index) }
