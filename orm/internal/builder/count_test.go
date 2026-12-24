package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildCountKeepsDialectBindsAndDropsPagination(t *testing.T) {
	mySQL, myArgs, err := orm.New(mysql.Dialect{}).Table("orders").Where(orm.Eq("state", "paid")).OrderBy("id", orm.Desc).Limit(10).Offset(4).BuildCount()
	if err != nil || mySQL != "SELECT COUNT(*) FROM `orders` WHERE `state` = ?" || len(myArgs) != 1 || myArgs[0] != "paid" {
		t.Fatalf("mysql count = %q %#v %v", mySQL, myArgs, err)
	}
	pgSQL, pgArgs, err := orm.New(postgres.Dialect{}).Table("orders").Where(orm.Eq("state", "paid")).Limit(10).BuildCount()
	if err != nil || pgSQL != `SELECT COUNT(*) FROM "orders" WHERE "state" = $1` || len(pgArgs) != 1 || pgArgs[0] != "paid" {
		t.Fatalf("postgres count = %q %#v %v", pgSQL, pgArgs, err)
	}
}

func TestBuildCountUsesDerivedTableForDistinctAndGroups(t *testing.T) {
	grouped := orm.New(mysql.Dialect{}).Table("orders").Select("merchant_id").GroupBy("merchant_id").Limit(10)
	sql, args, err := grouped.BuildCount()
	if err != nil || sql != "SELECT COUNT(*) FROM (SELECT `merchant_id` FROM `orders` GROUP BY `merchant_id`) AS `lorm_count`" || args != nil {
		t.Fatalf("group count = %q %#v %v", sql, args, err)
	}
	distinct := orm.New(postgres.Dialect{}).Table("orders").Select("merchant_id").Distinct().Limit(10)
	sql, args, err = distinct.BuildCount()
	if err != nil || sql != `SELECT COUNT(*) FROM (SELECT DISTINCT "merchant_id" FROM "orders") AS "lorm_count"` || args != nil {
		t.Fatalf("distinct count = %q %#v %v", sql, args, err)
	}
}

func TestBuildCountRejectsUnsafeQueryWithoutSQL(t *testing.T) {
	sql, args, err := orm.New(mysql.Dialect{}).Table("orders; DROP TABLE orders").BuildCount()
	if !errors.Is(err, orm.ErrInvalidIdentifier) || sql != "" || args != nil {
		t.Fatalf("unsafe count = %q %#v %v", sql, args, err)
	}
}
