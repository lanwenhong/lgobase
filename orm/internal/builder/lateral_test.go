package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestLateralJoins(t *testing.T) {
	pg := orm.New(postgres.Dialect{})
	sub := pg.Table("orders").Select("id", "amount").
		Where(orm.Eq("uid", orm.Col("u.id"))).OrderBy("amount", orm.Desc).Limit(1)
	q := pg.Table("users").As("u").LeftJoinLateral(sub, "o").
		On(orm.Eq("o.uid", orm.Col("u.id"))).Select("u.id", "o.amount")
	assertSQL(t, q,
		`SELECT "u"."id", "o"."amount" FROM "users" AS "u" LEFT JOIN LATERAL (SELECT "id", "amount" FROM "orders" WHERE "uid" = "u"."id" ORDER BY "amount" DESC LIMIT $1) AS "o" ON "o"."uid" = "u"."id"`,
		[]any{1})

	my := orm.New(mysql.Dialect{})
	mySub := my.Table("orders").Select("id").Where(orm.Eq("uid", orm.Col("u.id")))
	assertSQL(t, my.Table("users").As("u").JoinLateral(mySub, "o").On(orm.Eq("o.uid", orm.Col("u.id"))).Select("u.id", "o.id"),
		"SELECT `u`.`id`, `o`.`id` FROM `users` AS `u` INNER JOIN LATERAL (SELECT `id` FROM `orders` WHERE `uid` = `u`.`id`) AS `o` ON `o`.`uid` = `u`.`id`", nil)

	assertSQL(t, pg.FromLateral(pg.Table("orders").Select("id"), "o").Select("o.id"),
		`SELECT "o"."id" FROM LATERAL (SELECT "id" FROM "orders") AS "o"`, nil)
	assertSQL(t, pg.Table("users").CrossJoinLateral(pg.Table("orders").Select("id"), "o").Select("users.id", "o.id"),
		`SELECT "users"."id", "o"."id" FROM "users" CROSS JOIN LATERAL (SELECT "id" FROM "orders") AS "o"`, nil)
}

func TestFullOuterJoin(t *testing.T) {
	pg := orm.New(postgres.Dialect{})
	q := pg.Table("users").FullOuterJoin("orders", "o", orm.Eq("users.id", orm.Col("o.uid"))).Select("users.id", "o.uid")
	assertSQL(t, q, `SELECT "users"."id", "o"."uid" FROM "users" FULL OUTER JOIN "orders" AS "o" ON "users"."id" = "o"."uid"`, nil)

	my := orm.New(mysql.Dialect{}).Table("users").FullOuterJoin("orders", "o", orm.Eq("users.id", orm.Col("o.uid"))).Select("users.id", "o.uid")
	if sql, args, err := my.BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) || sql != "" || args != nil {
		t.Fatalf("want MySQL FULL OUTER JOIN rejection, got %q %#v %v", sql, args, err)
	}
}

func TestLateralValidationAndImmutability(t *testing.T) {
	base := orm.New(postgres.Dialect{}).Table("users")
	sub := orm.New(postgres.Dialect{}).Table("orders").Select("id")
	parent := base.Select("id")
	assertSQL(t, parent, `SELECT "id" FROM "users"`, nil)
	assertSQL(t, base.FromLateral(sub, "o").Select("o.id"), `SELECT "o"."id" FROM LATERAL (SELECT "id" FROM "orders") AS "o"`, nil)

	bad := []struct {
		name  string
		query *orm.Query
		err   error
	}{
		{"nil from source", base.FromLateral(nil, "o"), orm.ErrInvalidSubquery},
		{"invalid from alias", base.FromLateral(sub, "o;--"), orm.ErrInvalidIdentifier},
		{"invalid join alias", base.JoinLateral(sub, "o;--"), orm.ErrInvalidIdentifier},
		{"nil join source", base.JoinLateral(nil, "o"), orm.ErrInvalidSubquery},
		{"mysql old lateral", orm.New(mysql.Dialect{ServerVersion: "5.7.44"}).Table("users").FromLateral(orm.New(mysql.Dialect{ServerVersion: "5.7.44"}).Table("orders"), "o"), orm.ErrUnsupportedClause},
		{"foreign lateral dialect", base.FromLateral(orm.New(mysql.Dialect{}).Table("orders"), "o"), orm.ErrInvalidDialect},
		{"full join missing condition", base.FullOuterJoin("orders", "o"), orm.ErrInvalidCondition},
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
