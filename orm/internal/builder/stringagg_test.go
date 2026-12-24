package builder_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestStringAggAndRollup(t *testing.T) {
	myAgg := orm.StringAgg("state", ",").Distinct().OrderBy("state", orm.Asc).As("states")
	my := orm.New(mysql.Dialect{}).Table("orders").SelectExpr(orm.Col("merchant"), myAgg).
		GroupByRollup("merchant", "state")
	assertSQL(t, my,
		"SELECT `merchant`, GROUP_CONCAT(DISTINCT `state` ORDER BY `state` ASC SEPARATOR ',') AS `states` FROM `orders` GROUP BY `merchant`, `state` WITH ROLLUP",
		nil)

	pgAgg := orm.StringAgg(orm.Col("state"), orm.Val("|")).OrderBy("state", orm.Desc)
	pg := orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.Col("merchant"), pgAgg).
		GroupByRollup("merchant")
	assertSQL(t, pg,
		`SELECT "merchant", STRING_AGG("state", $1 ORDER BY "state" DESC) FROM "orders" GROUP BY ROLLUP ("merchant")`,
		[]any{"|"})

	assertSQL(t, orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.StringAgg(orm.Val(nil), ",")),
		`SELECT STRING_AGG($1, $2) FROM "orders"`, []any{nil, ","})
}

func TestStringAggValidation(t *testing.T) {
	base := orm.New(postgres.Dialect{}).Table("orders")
	bad := []struct {
		name  string
		query *orm.Query
		err   error
	}{
		{"value injection", base.SelectExpr(orm.StringAgg("state;--", ",")), orm.ErrInvalidIdentifier},
		{"distinct ordinary expr", base.SelectExpr(orm.Col("state").Distinct()), orm.ErrUnsupportedClause},
		{"order ordinary expr", base.SelectExpr(orm.Col("state").OrderBy("state", orm.Asc)), orm.ErrUnsupportedClause},
		{"invalid aggregate order", base.SelectExpr(orm.StringAgg("state", ",").OrderBy("state;--", orm.Asc)), orm.ErrInvalidIdentifier},
		{"invalid aggregate direction", base.SelectExpr(orm.StringAgg("state", ",").OrderBy("state", orm.Direction("DESC;--"))), orm.ErrInvalidDirection},
		{"nested aggregate", base.SelectExpr(orm.StringAgg(orm.Sum("amount"), ",")), orm.ErrUnsupportedClause},
		{"empty rollup", base.GroupByRollup(), orm.ErrInvalidIdentifier},
	}
	for _, test := range bad {
		t.Run(test.name, func(t *testing.T) {
			sql, args, err := test.query.BuildSelect()
			if !errors.Is(err, test.err) || sql != "" || args != nil {
				t.Fatalf("want %v with empty SQL and nil args, got %q %#v %v", test.err, sql, args, err)
			}
		})
	}
}

func TestMySQLStringAggDelimiterEscaping(t *testing.T) {
	query := orm.New(mysql.Dialect{}).Table("orders").SelectExpr(orm.StringAgg("state", "x'\\y"))
	sql, args, err := query.BuildSelect()
	if err != nil || args != nil || !strings.Contains(sql, "SEPARATOR 'x''\\\\y'") {
		t.Fatalf("unsafe or invalid MySQL separator rendering: %q %#v %v", sql, args, err)
	}
}

func TestStringAggImmutability(t *testing.T) {
	base := orm.StringAgg("state", ",")
	distinct := base.Distinct()
	ordered := distinct.OrderBy("state", orm.Desc)
	q := orm.New(postgres.Dialect{}).Table("orders")
	assertSQL(t, q.SelectExpr(base), `SELECT STRING_AGG("state", $1) FROM "orders"`, []any{","})
	assertSQL(t, q.SelectExpr(distinct), `SELECT STRING_AGG(DISTINCT "state", $1) FROM "orders"`, []any{","})
	assertSQL(t, q.SelectExpr(ordered), `SELECT STRING_AGG(DISTINCT "state", $1 ORDER BY "state" DESC) FROM "orders"`, []any{","})
}
