package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildCTEs(t *testing.T) {
	my := orm.New(mysql.Dialect{})
	orders := my.Table("orders")
	active := orders.Select("id").Where(orm.Eq("state", "open"))
	amounts := orders.Select("id").Where(orm.Gt("amount", 10))
	q := my.With("active", active).With("amounts", amounts).Table("active").Select("id").Where(orm.In("id", []int{1, 2}))
	assertSQL(t, q,
		"WITH `active` AS (SELECT `id` FROM `orders` WHERE `state` = ?), `amounts` AS (SELECT `id` FROM `orders` WHERE `amount` > ?) SELECT `id` FROM `active` WHERE `id` IN (?, ?)",
		[]any{"open", 10, 1, 2})

	pg := orm.New(postgres.Dialect{})
	anchor := pg.Table("seed").Select("id").Where(orm.Eq("id", 1))
	step := pg.Table("tree").Select("id").Where(orm.Lt("id", 4))
	recursive := anchor.UnionAll(step)
	recursiveQuery := pg.WithRecursive("tree", recursive, "id").Table("tree").Select("id").OrderBy("id", orm.Asc)
	assertSQL(t, recursiveQuery,
		`WITH RECURSIVE "tree"("id") AS (SELECT "id" FROM "seed" WHERE "id" = $1 UNION ALL SELECT "id" FROM "tree" WHERE "id" < $2) SELECT "id" FROM "tree" ORDER BY "id" ASC`,
		[]any{1, 4})
}

func TestCTEParameterOrderAndWriteStatements(t *testing.T) {
	d := orm.New(postgres.Dialect{})
	ids := d.Table("source").Select("id").Where(orm.Eq("kind", "new"))
	q := d.With("ids", ids).Table("orders").Where(orm.In("id", d.Table("ids").Select("id")))
	assertSQL(t, q, `WITH "ids" AS (SELECT "id" FROM "source" WHERE "kind" = $1) SELECT * FROM "orders" WHERE "id" IN (SELECT "id" FROM "ids")`, []any{"new"})

	update := d.With("ids", ids).Table("orders").Where(orm.Eq("id", 10))
	sql, args, err := update.BuildUpdate(map[string]any{"state": "done"})
	assertBuild(t, sql, args, err, `WITH "ids" AS (SELECT "id" FROM "source" WHERE "kind" = $1) UPDATE "orders" SET "state" = $2 WHERE "id" = $3`, []any{"new", "done", 10})

	insertSource := d.With("ids", ids).Table("ids").Select("id")
	sql, args, err = d.With("ids", ids).Table("archive").BuildInsertSelect([]string{"id"}, insertSource)
	assertBuild(t, sql, args, err, `WITH "ids" AS (SELECT "id" FROM "source" WHERE "kind" = $1) INSERT INTO "archive" ("id") WITH "ids" AS (SELECT "id" FROM "source" WHERE "kind" = $2) SELECT "id" FROM "ids"`, []any{"new", "new"})
}

func TestCTEImmutabilityAndValidation(t *testing.T) {
	base := orm.New(mysql.Dialect{}).Table("orders")
	source := base.Select("id").Where(orm.Eq("state", "open"))
	with := base.With("active", source)
	assertSQL(t, base, "SELECT * FROM `orders`", nil)
	assertSQL(t, with.Table("active").Select("id"), "WITH `active` AS (SELECT `id` FROM `orders` WHERE `state` = ?) SELECT `id` FROM `active`", []any{"open"})

	bad := []struct {
		name  string
		query *orm.Query
		err   error
	}{
		{"invalid name", base.With("active;--", source), orm.ErrInvalidIdentifier},
		{"qualified name", base.With("app.active", source), orm.ErrInvalidIdentifier},
		{"invalid column", base.With("active", source, "id;--"), orm.ErrInvalidIdentifier},
		{"duplicate column", base.With("active", source, "id", "id"), orm.ErrInvalidIdentifier},
		{"duplicate CTE", base.With("active", source).With("active", source), orm.ErrInvalidIdentifier},
		{"nil source", base.With("active", nil), orm.ErrInvalidSubquery},
		{"foreign dialect", base.With("active", orm.New(postgres.Dialect{}).Table("orders")), orm.ErrInvalidDialect},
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

func TestCTESetOperandsAreHoisted(t *testing.T) {
	d := orm.New(postgres.Dialect{})
	left := d.With("left_rows", d.Table("a").Select("id")).Table("left_rows").Select("id")
	right := d.With("right_rows", d.Table("b").Select("id")).Table("right_rows").Select("id")
	q := left.UnionAll(right)
	assertSQL(t, q, `WITH "left_rows" AS (SELECT "id" FROM "a"), "right_rows" AS (SELECT "id" FROM "b") SELECT "id" FROM "left_rows" UNION ALL SELECT "id" FROM "right_rows"`, nil)
}
