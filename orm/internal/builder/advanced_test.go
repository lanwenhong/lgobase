package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestNullOrdering(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("items").OrderByNulls("score", orm.Asc, orm.NullsLast)
	sql, args, err := pg.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT * FROM "items" ORDER BY "score" ASC NULLS LAST`, nil)
	my := orm.New(mysql.Dialect{}).Table("items").OrderByNulls("score", orm.Desc, orm.NullsFirst)
	sql, args, err = my.BuildSelect()
	assertBuild(t, sql, args, err, "SELECT * FROM `items` ORDER BY (`score` IS NULL) DESC, `score` DESC", nil)

	invalid := pg.OrderByNulls("score", orm.Asc, orm.NullsOrder(99))
	sql, args, err = invalid.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidDirection)
}

func TestDistinctOn(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("events").DistinctOn("account_id").Select("account_id", "created_at").OrderBy("account_id", orm.Asc).OrderBy("created_at", orm.Desc)
	sql, args, err := pg.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT DISTINCT ON ("account_id") "account_id", "created_at" FROM "events" ORDER BY "account_id" ASC, "created_at" DESC`, nil)
	my := orm.New(mysql.Dialect{}).Table("events").DistinctOn("account_id")
	sql, args, err = my.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	bad := orm.New(postgres.Dialect{}).Table("events").Distinct().DistinctOn("account_id")
	sql, args, err = bad.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
}

func TestAggregateFilter(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("orders").SelectExpr(
		orm.Col("merchant"), orm.Sum("amount").Filter(orm.Eq("state", "paid")).As("paid_total"),
	).GroupBy("merchant")
	sql, args, err := pg.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT "merchant", SUM("amount") FILTER (WHERE "state" = $1) AS "paid_total" FROM "orders" GROUP BY "merchant"`, []any{"paid"})
	my := orm.New(mysql.Dialect{}).Table("orders").SelectExpr(orm.Sum("amount").Filter(orm.Eq("state", "paid")))
	sql, args, err = my.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	bad := pg.SelectExpr(orm.Col("amount").Filter(orm.Eq("state", "paid")))
	sql, args, err = bad.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
}

func TestGroupingSetsAndCube(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("orders").SelectExpr(orm.Col("merchant"), orm.Col("state"), orm.Sum("amount")).
		GroupByGroupingSets([]string{"merchant", "state"}, []string{"merchant"}, []string{})
	sql, args, err := pg.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT "merchant", "state", SUM("amount") FROM "orders" GROUP BY GROUPING SETS (("merchant", "state"), ("merchant"), ())`, nil)
	cube := orm.New(postgres.Dialect{}).Table("orders").Select("merchant", "state").GroupByCube("merchant", "state")
	sql, args, err = cube.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT "merchant", "state" FROM "orders" GROUP BY CUBE ("merchant", "state")`, nil)
	my := orm.New(mysql.Dialect{}).Table("orders").GroupByGroupingSets([]string{"merchant"})
	sql, args, err = my.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	bad := orm.New(postgres.Dialect{}).Table("orders").GroupByGroupingSets([]string{"merchant"}).GroupBy("state")
	sql, args, err = bad.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
}

func TestAdvancedGroupingValidation(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("orders")
	cases := []*orm.Query{
		pg.GroupByGroupingSets(),
		pg.GroupByCube(),
		pg.GroupByGroupingSets([]string{"merchant;--"}),
		pg.GroupByCube("merchant;--"),
		pg.GroupByGroupingSetsExpr([]orm.Expr{orm.Sum("amount")}),
	}
	for _, q := range cases {
		sql, args, err := q.BuildSelect()
		if sql != "" || args != nil || err == nil {
			t.Fatalf("invalid advanced grouping produced SQL=%q args=%#v err=%v", sql, args, err)
		}
	}
}
