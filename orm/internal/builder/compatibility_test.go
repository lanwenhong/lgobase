package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestMySQLInSubqueryPagination(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	users := db.Table("users").Where(orm.Eq("active", true))
	ids := db.Table("orders").Select("user_id").Where(orm.Eq("status", 1))
	for _, tc := range []struct {
		name string
		sub  *orm.Query
	}{
		{"limit", ids.Limit(10)},
		{"limit zero", ids.Limit(0)},
		{"offset only", ids.Offset(1)},
		{"offset zero", ids.Offset(0)},
		{"both", ids.Limit(10).Offset(1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, c := range []orm.Condition{orm.In("id", tc.sub), orm.NotIn("id", tc.sub)} {
				q := users.Where(orm.Or(orm.Eq("id", 10), c))
				sql, args, err := q.BuildSelect()
				assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
				sql, args, err = q.BuildUpdate(map[string]any{"active": false})
				assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
				sql, args, err = q.BuildDelete()
				assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			}
		})
	}
	bad := orm.In("id", ids.Limit(1))
	for _, q := range []*orm.Query{
		users.Join("shops", "s").On(bad),
		users.GroupBy("id").Having(bad),
		db.Table("shops").Where(orm.Exists(users.Where(bad))),
	} {
		sql, args, err := q.BuildSelect()
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	}
	assertSQL(t, users.Where(orm.In("id", ids)).Limit(2),
		"SELECT * FROM `users` WHERE (`active` = ? AND `id` IN (SELECT `user_id` FROM `orders` WHERE `status` = ?)) LIMIT ?",
		[]any{true, 1, 2})
}

func TestAllowedSubqueryPagination(t *testing.T) {
	my := orm.New(mysql.Dialect{})
	top := my.Table("orders").Select("user_id").Where(orm.Eq("status", 1)).
		OrderBy("amount", orm.Desc).OrderBy("id", orm.Desc).Limit(10).Offset(2)
	ids := my.FromSub(top, "s").Select("s.user_id")
	assertSQL(t, my.Table("users").Where(orm.In("id", ids)).Limit(5),
		"SELECT * FROM `users` WHERE `id` IN (SELECT `s`.`user_id` FROM "+
			"(SELECT `user_id` FROM `orders` WHERE `status` = ? ORDER BY `amount` DESC, `id` DESC LIMIT ? OFFSET ?) AS `s`) LIMIT ?",
		[]any{1, 10, 2, 5})

	// LIMIT remains valid in scalar and EXISTS subqueries.
	first := my.Table("orders").Select("user_id").Limit(1)
	assertSQL(t, my.Table("users").Where(orm.Eq("id", first), orm.Exists(first)),
		"SELECT * FROM `users` WHERE (`id` = (SELECT `user_id` FROM `orders` LIMIT ?) AND EXISTS (SELECT `user_id` FROM `orders` LIMIT ?))",
		[]any{1, 1})

	pg := orm.New(postgres.Dialect{})
	sub := pg.Table("orders").Select("user_id")
	assertSQL(t, pg.Table("users").Where(orm.Eq("active", true), orm.In("id", sub.Limit(10)), orm.NotIn("id", sub.Offset(2))).Limit(3),
		`SELECT * FROM "users" WHERE ("active" = $1 AND "id" IN (SELECT "user_id" FROM "orders" LIMIT $2) AND "id" NOT IN (SELECT "user_id" FROM "orders" OFFSET $3)) LIMIT $4`,
		[]any{true, 10, 2, 3})
}

func TestDialectWildcardPosition(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	q := db.Table("orders").As("o")
	for _, bad := range []*orm.Query{
		q.Select("id", "*"),
		q.SelectExpr(orm.Col("id"), orm.Col("*")),
		q.Select("id", "*").Select("id"),
		db.FromSub(q.Select("id", "*"), "s"),
	} {
		sql, args, err := bad.BuildSelect()
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	}
	assertSQL(t, q.Select("*"), "SELECT * FROM `orders` AS `o`", nil)
	assertSQL(t, q.Select("*", "id"), "SELECT *, `id` FROM `orders` AS `o`", nil)
	assertSQL(t, q.Select("id", "o.*"), "SELECT `id`, `o`.* FROM `orders` AS `o`", nil)
	assertSQL(t, q.SelectExpr(orm.Col("id"), orm.Count("*")).GroupBy("id"),
		"SELECT `id`, COUNT(*) FROM `orders` AS `o` GROUP BY `id`", nil)
	assertSQL(t, orm.New(postgres.Dialect{}).Table("orders").Select("id", "*"),
		`SELECT "id", * FROM "orders"`, nil)
}

// These cases depend on schema, optimizer behavior or SQL NULL semantics.
// Keep the SQL explicit rather than inferring aliases, materialization or NULL policy.
func TestDialectSemanticBoundaries(t *testing.T) {
	my := orm.New(mysql.Dialect{})
	orders := my.Table("orders")
	// MySQL may reject direct self-reads. A non-mergeable derived table
	// with LIMIT is a valid way to target a bounded set of rows.
	inactive := orders.Select("id").Where(orm.Eq("status", 0))
	sql, args, err := orders.Where(orm.In("id", inactive)).BuildDelete()
	assertBuild(t, sql, args, err, "DELETE FROM `orders` WHERE `id` IN (SELECT `id` FROM `orders` WHERE `status` = ?)", []any{0})
	batch := my.FromSub(inactive.OrderBy("id", orm.Asc).Limit(20), "batch").Select("batch.id")
	sql, args, err = orders.Where(orm.In("id", batch)).BuildDelete()
	assertBuild(t, sql, args, err, "DELETE FROM `orders` WHERE `id` IN (SELECT `batch`.`id` FROM (SELECT `id` FROM `orders` WHERE `status` = ? ORDER BY `id` ASC LIMIT ?) AS `batch`)", []any{0, 20})

	pg := orm.New(postgres.Dialect{})
	total := orm.Sum("amount")
	grouped := pg.Table("orders").SelectExpr(orm.Col("user_id"), total.As("total")).GroupBy("user_id")
	assertSQL(t, grouped.Having(total.Gt(10)),
		`SELECT "user_id", SUM("amount") AS "total" FROM "orders" GROUP BY "user_id" HAVING SUM("amount") > $1`, []any{10})
	// "total" can also be a real input column. Do not rewrite it to SUM(...).
	assertSQL(t, grouped.GroupBy("total").Having(orm.Gt("total", 10)),
		`SELECT "user_id", SUM("amount") AS "total" FROM "orders" GROUP BY "user_id", "total" HAVING "total" > $1`, []any{10})
	users := my.Table("users")
	assertSQL(t, users.Where(orm.NotIn("id", []any{1, nil})),
		"SELECT * FROM `users` WHERE `id` NOT IN (?, ?)", []any{1, nil})
	assertSQL(t, users.Where(orm.NotIn("id", orders.Select("user_id").Where(orm.IsNotNull("user_id")))),
		"SELECT * FROM `users` WHERE `id` NOT IN (SELECT `user_id` FROM `orders` WHERE `user_id` IS NOT NULL)", nil)
}
