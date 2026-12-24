package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildLockingClauses(t *testing.T) {
	tests := []struct {
		name  string
		query *orm.Query
		sql   string
		args  []any
	}{
		{
			"mysql update nowait after paging",
			orm.New(mysql.Dialect{}).Table("orders").Select("id").Where(orm.Eq("status", "open")).OrderBy("id", orm.Asc).Limit(10).ForUpdate().NoWait(),
			"SELECT `id` FROM `orders` WHERE `status` = ? ORDER BY `id` ASC LIMIT ? FOR UPDATE NOWAIT",
			[]any{"open", 10},
		},
		{
			"mysql share skip locked",
			orm.New(mysql.Dialect{}).Table("orders").ForShare().SkipLocked(),
			"SELECT * FROM `orders` FOR SHARE SKIP LOCKED",
			nil,
		},
		{
			"postgres update skip locked",
			orm.New(postgres.Dialect{}).Table("orders").Select("id").Where(orm.Eq("status", "open")).Limit(10).ForUpdate().SkipLocked(),
			`SELECT "id" FROM "orders" WHERE "status" = $1 LIMIT $2 FOR UPDATE SKIP LOCKED`,
			[]any{"open", 10},
		},
		{
			"postgres share nowait",
			orm.New(postgres.Dialect{}).Table("orders").ForShare().NoWait(),
			`SELECT * FROM "orders" FOR SHARE NOWAIT`,
			nil,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertSQL(t, test.query, test.sql, test.args)
		})
	}
}

func TestLockingValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			base := orm.New(d).Table("orders")
			tests := []struct {
				name  string
				query *orm.Query
				err   error
			}{
				{"option without strength", base.NoWait(), orm.ErrUnsupportedClause},
				{"skip option without strength", base.SkipLocked(), orm.ErrUnsupportedClause},
				{"mutually exclusive options", base.ForUpdate().NoWait().SkipLocked(), orm.ErrUnsupportedClause},
				{"distinct", base.Distinct().ForUpdate(), orm.ErrUnsupportedClause},
				{"group by", base.GroupBy("status").ForUpdate(), orm.ErrUnsupportedClause},
				{"having", base.Having(orm.Eq("status", "open")).ForUpdate(), orm.ErrUnsupportedClause},
				{"aggregate projection", base.SelectExpr(orm.Count("id")).ForUpdate(), orm.ErrUnsupportedClause},
				{"set operation", base.Select("id").ForUpdate().Union(base.Select("id")), orm.ErrUnsupportedClause},
				{"insert", base.ForUpdate(), orm.ErrUnsupportedClause},
			}
			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					var sql string
					var args []any
					var err error
					if test.name == "insert" {
						sql, args, err = test.query.BuildInsert(map[string]any{"id": 1})
					} else {
						sql, args, err = test.query.BuildSelect()
					}
					if !errors.Is(err, test.err) || sql != "" || args != nil {
						t.Fatalf("want %v with empty SQL and nil args, got %q %#v %v", test.err, sql, args, err)
					}
				})
			}
		})
	}
}

func TestLockingBranchesAreImmutable(t *testing.T) {
	base := orm.New(postgres.Dialect{}).Table("orders").Where(orm.Eq("status", "open"))
	locked := base.ForUpdate().SkipLocked()
	shared := base.ForShare().NoWait()
	assertSQL(t, base, `SELECT * FROM "orders" WHERE "status" = $1`, []any{"open"})
	assertSQL(t, locked, `SELECT * FROM "orders" WHERE "status" = $1 FOR UPDATE SKIP LOCKED`, []any{"open"})
	assertSQL(t, shared, `SELECT * FROM "orders" WHERE "status" = $1 FOR SHARE NOWAIT`, []any{"open"})
}

func TestLockingSourceIsRejectedByInsertSelect(t *testing.T) {
	d := orm.New(postgres.Dialect{})
	target := d.Table("archive")
	source := d.Table("orders").Select("id").ForUpdate()
	sql, args, err := target.BuildInsertSelect([]string{"id"}, source)
	if !errors.Is(err, orm.ErrUnsupportedClause) || sql != "" || args != nil {
		t.Fatalf("want INSERT ... SELECT locking rejection, got %q %#v %v", sql, args, err)
	}
}
