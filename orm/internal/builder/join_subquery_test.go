package builder_test

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestOnForms(t *testing.T) {
	base := orm.New(mysql.Dialect{}).Table("users").As("u")
	match := orm.Eq("o.user_id", orm.Col("u.id"))
	status := orm.Or(orm.Eq("o.status", "paid"), orm.Eq("o.status", "pending"))
	pending := base.LeftJoin("orders", "o")
	for _, q := range []*orm.Query{
		base.LeftJoin("orders", "o", match, status),
		pending.On(match, status),
		pending.On(match).On(status),
		base.LeftJoin("orders", "o", match).On(status),
	} {
		assertSQL(t, q, "SELECT * FROM `users` AS `u` LEFT JOIN `orders` AS `o` "+
			"ON (`o`.`user_id` = `u`.`id` AND (`o`.`status` = ? OR `o`.`status` = ?))", []any{"paid", "pending"})
	}
	sql, args, err := pending.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidCondition)
}

func TestOnUsesLatestJoin(t *testing.T) {
	b := orm.New(postgres.Dialect{})
	orders := b.Table("orders").Where(orm.Gt("amount", 100))
	q := b.Table("users").As("u").
		Where(orm.Eq("u.active", true)).
		InnerJoin(orders, "o").On(orm.Eq("o.user_id", orm.Col("u.id"))).On(orm.Eq("o.status", "paid")).
		RightJoin("shops", "s").On(orm.Eq("s.id", orm.Col("o.shop_id")), orm.Eq("s.region", "east"))
	assertSQL(t, q, `SELECT * FROM "users" AS "u" INNER JOIN (SELECT * FROM "orders" WHERE "amount" > $1) AS "o" `+
		`ON ("o"."user_id" = "u"."id" AND "o"."status" = $2) RIGHT JOIN "shops" AS "s" `+
		`ON ("s"."id" = "o"."shop_id" AND "s"."region" = $3) WHERE "u"."active" = $4`, []any{100, "paid", "east", true})
}

func TestOnConcurrentBranches(t *testing.T) {
	base := orm.New(postgres.Dialect{}).Table("users").
		Join("orders", "o").On(orm.Eq("o.user_id", orm.Col("users.id")))
	const prefix = `SELECT * FROM "users" INNER JOIN "orders" AS "o" ON `
	const match = `"o"."user_id" = "users"."id"`
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sql, args, err := base.On(orm.Eq("o.status", i)).BuildSelect()
			if err != nil || sql != prefix+"("+match+` AND "o"."status" = $1)` || !reflect.DeepEqual(args, []any{i}) {
				t.Errorf("branch %d: %q %#v %v", i, sql, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, base, prefix+match, nil)
}

func TestJoinAndAggregate(t *testing.T) {
	b := orm.New(mysql.Dialect{})
	base := b.Table("users").As("u")
	q := base.SelectExpr(orm.Col("u.id").As("uid"), orm.Count("o.id").As("n"),
		orm.CountDistinct("o.shop_id"), orm.Sum("o.amount").As("total"),
		orm.Avg("o.amount"), orm.Min("o.amount"), orm.Max("o.amount")).
		LeftJoin("app.orders", "o", orm.Eq("o.user_id", orm.Col("u.id")), orm.Eq("o.status", "paid")).
		Where(orm.Eq("u.active", true)).
		GroupBy("u.id").GroupBy("u.region", "u.city").
		Having(orm.Sum("o.amount").Gte(100)).
		Having(orm.Or(orm.Count("o.id").Gt(2), orm.Max("o.amount").IsNull())).
		OrderByExpr(orm.Sum("o.amount"), orm.Desc).OrderBy("uid", orm.Asc).Limit(5)
	assertSQL(t, q, "SELECT `u`.`id` AS `uid`, COUNT(`o`.`id`) AS `n`, COUNT(DISTINCT `o`.`shop_id`), "+
		"SUM(`o`.`amount`) AS `total`, AVG(`o`.`amount`), MIN(`o`.`amount`), MAX(`o`.`amount`) "+
		"FROM `users` AS `u` LEFT JOIN `app`.`orders` AS `o` ON (`o`.`user_id` = `u`.`id` AND `o`.`status` = ?) "+
		"WHERE `u`.`active` = ? GROUP BY `u`.`id`, `u`.`region`, `u`.`city` "+
		"HAVING (SUM(`o`.`amount`) >= ? AND (COUNT(`o`.`id`) > ? OR MAX(`o`.`amount`) IS NULL)) "+
		"ORDER BY SUM(`o`.`amount`) DESC, `uid` ASC LIMIT ?", []any{"paid", true, 100, 2, 5})
	assertSQL(t, base.InnerJoin("orders", "o", orm.Eq("o.id", orm.Col("u.id"))).
		RightJoin("shops", "", orm.Eq("shops.id", orm.Col("o.shop_id"))).
		CrossJoin("cities", "c").SelectExpr(orm.Col("c.*")).Where(orm.Eq("c.name", "u.name")),
		"SELECT `c`.* FROM `users` AS `u` INNER JOIN `orders` AS `o` ON `o`.`id` = `u`.`id` "+
			"RIGHT JOIN `shops` ON `shops`.`id` = `o`.`shop_id` CROSS JOIN `cities` AS `c` WHERE `c`.`name` = ?", []any{"u.name"})
	assertSQL(t, base.SelectExpr(orm.Count("*")).Having(orm.Count("*").In([]int{1, 2})),
		"SELECT COUNT(*) FROM `users` AS `u` HAVING COUNT(*) IN (?, ?)", []any{1, 2})
}

func TestSubqueriesShareBindOrder(t *testing.T) {
	b := orm.New(postgres.Dialect{})
	users := b.Table("users").Select("id").Where(orm.Eq("active", true))
	orders := b.Table("orders").Select("user_id", "amount").Where(orm.Eq("status", "paid"))
	last := b.Table("events").Select("time").Where(orm.Eq("user_id", orm.Col("u.id")), orm.Eq("type", "login")).
		OrderBy("time", orm.Desc).Limit(1)
	blocked := b.Table("blocked").Where(orm.Eq("user_id", orm.Col("u.id")), orm.Eq("region", "east"))
	q := b.FromSub(users, "u").
		Join(orders, "o", orm.Eq("o.user_id", orm.Col("u.id")), orm.Gt("o.amount", 10)).
		Where(orm.NotExists(blocked), orm.In("u.id", users)).
		SelectExpr(orm.Col("u.id"), orm.Scalar(last).As("last_login"), orm.Count("*")).
		GroupBy("u.id").Having(orm.Count("*").Gt(3)).Limit(20).Offset(5)
	for range 2 {
		assertSQL(t, q, `SELECT "u"."id", (SELECT "time" FROM "events" WHERE ("user_id" = "u"."id" AND "type" = $1) ORDER BY "time" DESC LIMIT $2) AS "last_login", COUNT(*) `+
			`FROM (SELECT "id" FROM "users" WHERE "active" = $3) AS "u" `+
			`INNER JOIN (SELECT "user_id", "amount" FROM "orders" WHERE "status" = $4) AS "o" ON ("o"."user_id" = "u"."id" AND "o"."amount" > $5) `+
			`WHERE (NOT EXISTS (SELECT * FROM "blocked" WHERE ("user_id" = "u"."id" AND "region" = $6)) AND "u"."id" IN (SELECT "id" FROM "users" WHERE "active" = $7)) `+
			`GROUP BY "u"."id" HAVING COUNT(*) > $8 LIMIT $9 OFFSET $10`, []any{"login", 1, true, "paid", 10, "east", true, 3, 20, 5})
	}
	avg := orders.SelectExpr(orm.Avg("amount"))
	ids := orders.Select("user_id").Where(orm.Gt("amount", avg))
	assertSQL(t, b.Table("accounts").Where(orm.NotIn("id", ids), orm.NotIn("type", []int{3, 4})),
		`SELECT * FROM "accounts" WHERE ("id" NOT IN (SELECT "user_id" FROM "orders" WHERE ("status" = $1 AND "amount" > (SELECT AVG("amount") FROM "orders" WHERE "status" = $2))) AND "type" NOT IN ($3, $4))`,
		[]any{"paid", "paid", 3, 4})
	sql, args, err := b.Table("accounts").Where(orm.In("id", users)).BuildUpdate(map[string]any{"valid": true})
	assertBuild(t, sql, args, err, `UPDATE "accounts" SET "valid" = $1 WHERE "id" IN (SELECT "id" FROM "users" WHERE "active" = $2)`, []any{true, true})
	sql, args, err = b.Table("archives").Where(orm.Exists(users)).BuildDelete()
	assertBuild(t, sql, args, err, `DELETE FROM "archives" WHERE EXISTS (SELECT "id" FROM "users" WHERE "active" = $1)`, []any{true})
}

func TestAdvancedValidation(t *testing.T) {
	t.Run("mysql", func(t *testing.T) { testAdvancedValidation(t, mysql.Dialect{}, postgres.Dialect{}) })
	t.Run("postgres", func(t *testing.T) { testAdvancedValidation(t, postgres.Dialect{}, mysql.Dialect{}) })
}

func testAdvancedValidation(t *testing.T, d, other orm.Dialect) {
	b := orm.New(d)
	q := b.Table("users")
	on := orm.Eq("u.id", orm.Col("o.id"))
	var nilQuery *orm.Query
	foreign := orm.New(other).Table("other").Select("id")
	for _, tc := range []struct {
		name string
		q    *orm.Query
		want error
	}{
		{"missing ON", q.Join("orders", "o"), orm.ErrInvalidCondition},
		{"earlier missing ON", q.Join("orders", "o").LeftJoin("shops", "s").On(on), orm.ErrInvalidCondition},
		{"nested missing ON", b.FromSub(q.Join("orders", "o"), "s"), orm.ErrInvalidCondition},
		{"ON without join", q.On(on), orm.ErrUnsupportedClause},
		{"ON after cross", q.Join("orders", "o", on).CrossJoin("shops", "s").On(on), orm.ErrUnsupportedClause},
		{"empty explicit ON", q.Join("orders", "o", on).On(), orm.ErrInvalidCondition},
		{"invalid explicit ON", q.Join("orders", "o").On(orm.Condition{}).On(on), orm.ErrInvalidCondition},
		{"explicit aggregate", q.Join("orders", "o").On(orm.Count("*").Gt(0)), orm.ErrUnsupportedClause},
		{"bad ON", q.Join("orders", "o", orm.Condition{}), orm.ErrInvalidCondition},
		{"table", q.Join("orders;--", "o", on), orm.ErrInvalidIdentifier},
		{"join source", q.Join(1, "o", on), orm.ErrInvalidIdentifier},
		{"alias", q.CrossJoin("orders", "o.x"), orm.ErrInvalidIdentifier},
		{"join alias required", q.LeftJoin(q, "", on), orm.ErrInvalidIdentifier},
		{"nil join", q.Join(nilQuery, "s", on), orm.ErrInvalidSubquery},
		{"column", q.Where(orm.Eq("x", orm.Col("u.id;--"))), orm.ErrInvalidIdentifier},
		{"ON aggregate", q.Join("orders", "o", orm.Or(on, orm.Eq("id", orm.Count("*")))), orm.ErrUnsupportedClause},
		{"where aggregate", q.Where(orm.Count("*").Gt(1)), orm.ErrUnsupportedClause},
		{"empty IN aggregate", q.Where(orm.Count("*").In(nil)), orm.ErrUnsupportedClause},
		{"group", q.GroupBy("id DESC"), orm.ErrInvalidIdentifier},
		{"empty group", q.GroupBy(), orm.ErrInvalidIdentifier},
		{"having", q.Having(), orm.ErrInvalidCondition},
		{"bad alias", q.SelectExpr(orm.Count("*").As("x)")).Select("id"), orm.ErrInvalidIdentifier},
		{"star alias", q.SelectExpr(orm.Col("u.*").As("all")), orm.ErrInvalidIdentifier},
		{"bad aggregate", q.SelectExpr(orm.Sum("x);--")), orm.ErrInvalidIdentifier},
		{"count distinct star", q.SelectExpr(orm.CountDistinct("*")), orm.ErrInvalidIdentifier},
		{"qualified count star", q.SelectExpr(orm.Count("u.*")), orm.ErrInvalidIdentifier},
		{"sum star", q.SelectExpr(orm.Sum("*")), orm.ErrInvalidIdentifier},
		{"alias in having", q.Having(orm.Count("*").As("x").Gt(0)), orm.ErrInvalidIdentifier},
		{"empty expression", q.SelectExpr(orm.Expr{}), orm.ErrInvalidIdentifier},
		{"order alias", q.OrderByExpr(orm.Col("a").As("x"), orm.Asc), orm.ErrInvalidIdentifier},
		{"subquery alias", b.FromSub(q, ""), orm.ErrInvalidIdentifier},
		{"invalid nested", q.Where(orm.Exists(q.Limit(-1))), orm.ErrInvalidPagination},
		{"missing table", b.FromSub(b, "s"), orm.ErrMissingTable},
		{"nil scalar", q.SelectExpr(orm.Scalar(nil)), orm.ErrInvalidSubquery},
		{"nil IN", q.Where(orm.In("id", nilQuery)), orm.ErrInvalidSubquery},
		{"star IN", q.Where(orm.In("id", q)), orm.ErrInvalidSubquery},
		{"star scalar", q.Where(orm.Eq("id", q.Select("u.*"))), orm.ErrInvalidSubquery},
		{"multiple columns", q.Where(orm.Gt("id", q.Select("id", "name"))), orm.ErrInvalidSubquery},
		{"different dialect", q.Where(orm.Eq("id", 3), orm.Exists(foreign)), orm.ErrInvalidDialect},
		{"nested mismatch", q.Where(orm.In("id", q.Select("id").Where(orm.Exists(foreign)))), orm.ErrInvalidDialect},
		{"invalid joined subquery", q.Join(q.Where(orm.Eq("id;--", 1)), "o", on), orm.ErrInvalidIdentifier},
		{"foreign HAVING scalar", q.Where(orm.Eq("id", 1)).Having(orm.Count("*").Gt(foreign)), orm.ErrInvalidDialect},
		{"invalid HAVING", q.GroupBy("id").Having(orm.Or(orm.Sum("amount").Gt(1), orm.Eq("id;--", 1))), orm.ErrInvalidIdentifier},
		{"empty NOT IN", q.Where(orm.NotIn("id", []int{})), orm.ErrInvalidCondition},
		{"expression in list", q.Where(orm.In("id", []any{1, orm.Col("id")})), orm.ErrInvalidValues},
	} {
		t.Run(tc.name, func(t *testing.T) { sql, args, err := tc.q.BuildSelect(); assertNoSQL(t, sql, args, err, tc.want) })
	}
	assertWriteRejected(t, q.Where(orm.Eq("id", 1), orm.Exists(q.Where(orm.Exists(foreign)))), orm.ErrInvalidDialect)
	for _, s := range []*orm.Query{q.Join("orders", "o", on), q.GroupBy("id"), q.Having(orm.Count("*").Gt(1)), q.SelectExpr(orm.Sum("amount")), b.FromSub(q, "s")} {
		s = s.AllowGlobalWrite()
		sql, args, err := s.BuildDelete()
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
		sql, args, err = s.BuildUpdate(map[string]any{"x": 1})
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
		sql, args, err = s.BuildInsert(map[string]any{"x": 1})
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	}
}

func TestAdvancedConcurrentBranches(t *testing.T) {
	b := orm.New(colonDialect{})
	sub := b.Table("orders").Select("user_id").Where(orm.Eq("status", 1))
	cols := []orm.Expr{orm.Col("id"), orm.Count("*")}
	groups := []string{"id"}
	base := b.Table("users").SelectExpr(cols...).Where(orm.In("id", sub)).GroupBy(groups...)
	cols[0] = orm.Col("wrong")
	groups[0] = "wrong"
	*sub = *b.Table("wrong")
	const prefix = "SELECT `id`, COUNT(*) FROM `users`"
	const suffix = " WHERE `id` IN (SELECT `user_id` FROM `orders` WHERE `status` = :1) GROUP BY `id`"
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprintf("t%d", i)
			sql, args, err := base.CrossJoin(name, "").GroupBy(name + ".id").Having(orm.Count("*").Gt(i)).BuildSelect()
			want := prefix + " CROSS JOIN `" + name + "`" + suffix + ", `" + name + "`.`id` HAVING COUNT(*) > :2"
			if err != nil || sql != want || !reflect.DeepEqual(args, []any{1, i}) {
				t.Errorf("%q %#v %v", sql, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, base, prefix+suffix, []any{1})
}

func FuzzJoinSubqueryBindings(f *testing.F) {
	for _, s := range []string{"", "paid", "'; /* */ -- ? $1", "中文\x00"} {
		f.Add(s, "region:"+s)
	}
	f.Fuzz(func(t *testing.T, status, region string) {
		for _, tc := range []struct {
			d    orm.Dialect
			want string
		}{
			{mysql.Dialect{}, "SELECT `u`.`id`, COUNT(`o`.`id`) AS `n` FROM `users` AS `u` " +
				"LEFT JOIN (SELECT `id`, `uid`, `state` FROM `orders` WHERE `amount` > ?) AS `o` " +
				"ON (`o`.`uid` = `u`.`id` AND `o`.`state` = ?) " +
				"WHERE (`u`.`region` = ? AND NOT EXISTS (SELECT * FROM `blocked` WHERE (`uid` = `u`.`id` AND `reason` = ?))) " +
				"GROUP BY `u`.`id` HAVING COUNT(`o`.`id`) > ? ORDER BY `n` DESC LIMIT ?"},
			{postgres.Dialect{}, `SELECT "u"."id", COUNT("o"."id") AS "n" FROM "users" AS "u" ` +
				`LEFT JOIN (SELECT "id", "uid", "state" FROM "orders" WHERE "amount" > $1) AS "o" ` +
				`ON ("o"."uid" = "u"."id" AND "o"."state" = $2) ` +
				`WHERE ("u"."region" = $3 AND NOT EXISTS (SELECT * FROM "blocked" WHERE ("uid" = "u"."id" AND "reason" = $4))) ` +
				`GROUP BY "u"."id" HAVING COUNT("o"."id") > $5 ORDER BY "n" DESC LIMIT $6`},
		} {
			b := orm.New(tc.d)
			orders := b.Table("orders").Select("id", "uid", "state").Where(orm.Gt("amount", 0))
			blocked := b.Table("blocked").Where(orm.Eq("uid", orm.Col("u.id")), orm.Eq("reason", status))
			users := b.Table("users").As("u").SelectExpr(orm.Col("u.id"), orm.Count("o.id").As("n"))
			match := orm.Eq("o.uid", orm.Col("u.id"))
			state := orm.Eq("o.state", status)
			for _, join := range []*orm.Query{users.LeftJoin(orders, "o", match, state), users.LeftJoin(orders, "o").On(match).On(state)} {
				q := join.Where(orm.Eq("u.region", region), orm.NotExists(blocked)).GroupBy("u.id").
					Having(orm.Count("o.id").Gt(1)).OrderBy("n", orm.Desc).Limit(5)
				assertSQL(t, q, tc.want, []any{0, status, region, status, 1, 5})
			}
		}
	})
}
