package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestWindowFunctions(t *testing.T) {
	myWindow := orm.PartitionBy("merchant_id").OrderBy("created_at", orm.Desc).OrderBy("id", orm.Asc).
		RowsBetween(orm.UnboundedPreceding(), orm.CurrentRow())
	my := orm.New(mysql.Dialect{}).Table("orders").SelectExpr(
		orm.RowNumber().Over(myWindow).As("rn"),
		orm.Rank().Over(myWindow),
		orm.DenseRank().Over(myWindow),
		orm.Lag("amount", 1).Over(myWindow),
		orm.Lead(orm.Col("amount")).Over(myWindow),
	)
	assertSQL(t, my,
		"SELECT ROW_NUMBER() OVER (PARTITION BY `merchant_id` ORDER BY `created_at` DESC, `id` ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS `rn`, RANK() OVER (PARTITION BY `merchant_id` ORDER BY `created_at` DESC, `id` ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), DENSE_RANK() OVER (PARTITION BY `merchant_id` ORDER BY `created_at` DESC, `id` ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), LAG(`amount`, ?) OVER (PARTITION BY `merchant_id` ORDER BY `created_at` DESC, `id` ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW), LEAD(`amount`) OVER (PARTITION BY `merchant_id` ORDER BY `created_at` DESC, `id` ASC ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) FROM `orders`",
		[]any{1})

	pgWindow := orm.PartitionByExpr(orm.Col("merchant")).OrderByExpr(orm.Col("created_at"), orm.Desc).RangeBetween(orm.Preceding(5), orm.Following(2))
	pg := orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.Sum("amount").Over(pgWindow).As("running"), orm.Lag(orm.Val("fallback")).Over(pgWindow))
	assertSQL(t, pg,
		`SELECT SUM("amount") OVER (PARTITION BY "merchant" ORDER BY "created_at" DESC RANGE BETWEEN 5 PRECEDING AND 2 FOLLOWING) AS "running", LAG($1) OVER (PARTITION BY "merchant" ORDER BY "created_at" DESC RANGE BETWEEN 5 PRECEDING AND 2 FOLLOWING) FROM "orders"`,
		[]any{"fallback"})
	assertSQL(t, orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.RowNumber().Over()), `SELECT ROW_NUMBER() OVER () FROM "orders"`, nil)
}

func TestWindowImmutability(t *testing.T) {
	base := orm.PartitionBy("merchant").OrderBy("created_at", orm.Desc)
	ordered := base.OrderBy("id", orm.Asc)
	assertSQL(t, orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.RowNumber().Over(base)), `SELECT ROW_NUMBER() OVER (PARTITION BY "merchant" ORDER BY "created_at" DESC) FROM "orders"`, nil)
	assertSQL(t, orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.RowNumber().Over(ordered)), `SELECT ROW_NUMBER() OVER (PARTITION BY "merchant" ORDER BY "created_at" DESC, "id" ASC) FROM "orders"`, nil)
}

func TestWindowValidation(t *testing.T) {
	d := orm.New(postgres.Dialect{})
	base := d.Table("orders")
	bad := []struct {
		name  string
		query *orm.Query
		err   error
	}{
		{"partition injection", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant;--"))), orm.ErrInvalidIdentifier},
		{"order direction", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant").OrderBy("id", orm.Direction("DESC;--")))), orm.ErrInvalidDirection},
		{"negative preceding", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant").RowsBetween(orm.Preceding(-1), orm.CurrentRow()))), orm.ErrInvalidExpression},
		{"reversed frame", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant").RowsBetween(orm.Following(1), orm.Preceding(1)))), orm.ErrInvalidExpression},
		{"where window", base.Where(orm.RowNumber().Over(orm.PartitionBy("merchant")).Gt(1)), orm.ErrUnsupportedClause},
		{"group window", base.GroupByExpr(orm.RowNumber().Over(orm.PartitionBy("merchant"))), orm.ErrUnsupportedClause},
		{"nested window", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant")).Over(orm.PartitionBy("merchant"))), orm.ErrUnsupportedClause},
		{"lag offsets", base.SelectExpr(orm.Lag("amount", 1, 2)), orm.ErrInvalidExpression},
		{"lead negative", base.SelectExpr(orm.Lead("amount", -1)), orm.ErrInvalidExpression},
		{"lock window", base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant"))).ForUpdate(), orm.ErrUnsupportedClause},
	}
	for _, test := range bad {
		t.Run(test.name, func(t *testing.T) {
			sql, args, err := test.query.BuildSelect()
			if !errors.Is(err, test.err) || sql != "" || args != nil {
				t.Fatalf("want %v with empty SQL and nil args, got %q %#v %v", test.err, sql, args, err)
			}
		})
	}

	if sql, args, err := base.SelectExpr(orm.RowNumber().Over(orm.PartitionBy("merchant"))).BuildSelect(); err != nil || sql == "" || args != nil {
		t.Fatalf("valid window failed: %q %#v %v", sql, args, err)
	}
}
