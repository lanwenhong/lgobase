package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestIndexHints(t *testing.T) {
	q := orm.New(mysql.Dialect{}).Table("orders").UseIndex("idx_state", "idx_date").Select("id")
	sql, args, err := q.BuildSelect()
	assertBuild(t, sql, args, err, "SELECT `id` FROM `orders` USE INDEX (`idx_state`, `idx_date`)", nil)

	q = orm.New(mysql.Dialect{}).Table("orders").ForceIndex("idx_state").IgnoreIndex("idx_date")
	sql, args, err = q.BuildSelect()
	assertBuild(t, sql, args, err, "SELECT * FROM `orders` FORCE INDEX (`idx_state`) IGNORE INDEX (`idx_date`)", nil)

	sql, args, err = orm.New(postgres.Dialect{}).Table("orders").UseIndex("idx_state").BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	sql, args, err = orm.New(mysql.Dialect{}).Table("orders").UseIndex("idx_state; DROP TABLE x").BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
}

func TestExplain(t *testing.T) {
	q := orm.New(postgres.Dialect{}).Table("orders").Where(orm.Eq("state", "open")).Limit(5)
	sql, args, err := q.BuildExplain()
	assertBuild(t, sql, args, err, `EXPLAIN SELECT * FROM "orders" WHERE "state" = $1 LIMIT $2`, []any{"open", 5})
	sql, args, err = q.BuildExplain(orm.ExplainAnalyze, orm.ExplainVerbose, orm.ExplainFormatJSON)
	assertBuild(t, sql, args, err, `EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) SELECT * FROM "orders" WHERE "state" = $1 LIMIT $2`, []any{"open", 5})
	sql, args, err = orm.New(mysql.Dialect{}).Table("orders").BuildExplain(orm.ExplainFormatJSON)
	assertBuild(t, sql, args, err, "EXPLAIN FORMAT=JSON SELECT * FROM `orders`", nil)
	sql, args, err = orm.New(mysql.Dialect{}).Table("orders").BuildExplain(orm.ExplainVerbose)
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	sql, args, err = orm.New(mysql.Dialect{}).Table("orders").MaxExecutionTime(2500).BuildSelect()
	assertBuild(t, sql, args, err, "SELECT /*+ MAX_EXECUTION_TIME(2500) */ * FROM `orders`", nil)
	sql, args, err = orm.New(postgres.Dialect{}).Table("orders").MaxExecutionTime(2500).BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	sql, args, err = orm.New(mysql.Dialect{}).Table("orders").MaxExecutionTime(-1).BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidPagination)
}

func TestMySQLLimitedWrites(t *testing.T) {
	q := orm.New(mysql.Dialect{}).Table("items").Where(orm.Eq("state", "queued")).OrderByWrite("id", orm.Asc).LimitWrite(10)
	sql, args, err := q.BuildUpdate(map[string]any{"state": "done"})
	assertBuild(t, sql, args, err, "UPDATE `items` SET `state` = ? WHERE `state` = ? ORDER BY `id` ASC LIMIT ?", []any{"done", "queued", 10})
	sql, args, err = q.BuildDelete()
	assertBuild(t, sql, args, err, "DELETE FROM `items` WHERE `state` = ? ORDER BY `id` ASC LIMIT ?", []any{"queued", 10})

	sql, args, err = orm.New(postgres.Dialect{}).Table("items").Where(orm.Eq("id", 1)).LimitWrite(1).BuildDelete()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	sql, args, err = orm.New(mysql.Dialect{}).Table("items").LimitWrite(1).BuildDelete()
	assertNoSQL(t, sql, args, err, orm.ErrMissingWhere)
	sql, args, err = orm.New(mysql.Dialect{}).Table("items").Where(orm.Eq("id", 1)).OrderByWrite("id; --", orm.Asc).BuildDelete()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
}

func TestPostgresMerge(t *testing.T) {
	d := postgres.Dialect{}
	source := orm.New(d).Table("incoming").Select("id", "name").Where(orm.Eq("active", true))
	m := orm.NewMerge(d).Into("users").As("u").Using(source, "s").
		On(orm.Eq("u.id", orm.Col("s.id"))).
		WhenMatchedUpdate(map[string]any{"name": orm.Col("s.name")}).
		WhenNotMatchedInsert([]string{"id", "name"}, []any{orm.Col("s.id"), orm.Col("s.name")})
	sql, args, err := m.Build()
	want := `MERGE INTO "users" AS "u" USING (SELECT "id", "name" FROM "incoming" WHERE "active" = $1) AS "s" ON "u"."id" = "s"."id" WHEN MATCHED THEN UPDATE SET "name" = "s"."name" WHEN NOT MATCHED THEN INSERT ("id", "name") VALUES ("s"."id", "s"."name")`
	assertBuild(t, sql, args, err, want, []any{true})

	sql, args, err = orm.NewMerge(mysql.Dialect{}).Into("users").Build()
	assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	sql, args, err = orm.NewMerge(d).Into("users").Using("incoming", "s").On(orm.Eq("users.id", orm.Col("s.id"))).WhenMatchedUpdate(map[string]any{"name": "x; DROP TABLE users"}).Build()
	assertBuild(t, sql, args, err, `MERGE INTO "users" USING "incoming" AS "s" ON "users"."id" = "s"."id" WHEN MATCHED THEN UPDATE SET "name" = $1`, []any{"x; DROP TABLE users"})
}
