package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestStringExtensions(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("items").SelectExpr(
				orm.Upper(orm.Col("name")), orm.Lower(orm.Col("name")), orm.Trim(orm.Col("name")), orm.Length(orm.Col("name")),
				orm.Replace(orm.Col("name"), "a", "b"), orm.Left(orm.Col("name"), 2), orm.Right(orm.Col("name"), 3),
			)
			sql, args, err := q.BuildSelect()
			want := "SELECT UPPER(`name`), LOWER(`name`), TRIM(`name`), CHAR_LENGTH(`name`), REPLACE(`name`, ?, ?), LEFT(`name`, ?), RIGHT(`name`, ?) FROM `items`"
			if d.Name() == "postgres" {
				want = `SELECT UPPER("name"), LOWER("name"), TRIM("name"), CHAR_LENGTH("name"), REPLACE("name", $1, $2), LEFT("name", $3), RIGHT("name", $4) FROM "items"`
			}
			assertBuild(t, sql, args, err, want, []any{"a", "b", 2, 3})
			q = orm.New(d).Table("items").SelectExpr(orm.Col("name").Upper().Trim().Length())
			sql, args, err = q.BuildSelect()
			want = "SELECT CHAR_LENGTH(TRIM(UPPER(`name`))) FROM `items`"
			if d.Name() == "postgres" {
				want = `SELECT CHAR_LENGTH(TRIM(UPPER("name"))) FROM "items"`
			}
			assertBuild(t, sql, args, err, want, nil)
		})
	}
}

func TestDateExtensions(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("events").SelectExpr(
				orm.CurrentDate(), orm.CurrentTime(), orm.CurrentTimestamp(),
				orm.DateAdd(orm.Col("created_at"), 2, orm.DateDay),
				orm.DateSub(orm.Col("created_at"), 1, orm.DateMonth),
			)
			sql, args, err := q.BuildSelect()
			want := "SELECT CURRENT_DATE, CURRENT_TIME, CURRENT_TIMESTAMP, DATE_ADD(`created_at`, INTERVAL ? DAY), DATE_SUB(`created_at`, INTERVAL ? MONTH) FROM `events`"
			if d.Name() == "postgres" {
				want = `SELECT CURRENT_DATE, CURRENT_TIME, CURRENT_TIMESTAMP, ("created_at" + ($1 * INTERVAL '1 DAY')), ("created_at" - ($2 * INTERVAL '1 MONTH')) FROM "events"`
			}
			assertBuild(t, sql, args, err, want, []any{2, 1})
		})
	}
	q := orm.New(postgres.Dialect{}).Table("events").SelectExpr(orm.DateAdd("created_at", 1, "bad"))
	sql, args, err := q.BuildSelect()
	assertNoSQL(t, sql, args, err, orm.ErrInvalidExpression)
}

func TestJSONExtensions(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("items").SelectExpr(
				orm.JSONExtract(orm.Col("document"), "$.customer.name"),
				orm.JSONExtractText(orm.Col("document"), "$.customer.name"),
				orm.JSONSet(orm.Col("document"), "$.customer.name", "new"),
				orm.JSONContains(orm.Col("document"), `{"active":true}`),
				orm.JSONExists(orm.Col("document"), "$.customer"),
			)
			sql, args, err := q.BuildSelect()
			want := "SELECT JSON_EXTRACT(`document`, ?), JSON_UNQUOTE(JSON_EXTRACT(`document`, ?)), JSON_SET(`document`, ?, ?), JSON_CONTAINS(`document`, ?), JSON_CONTAINS_PATH(`document`, 'one', ?) FROM `items`"
			if d.Name() == "postgres" {
				want = `SELECT jsonb_path_query_first(CAST("document" AS JSONB), CAST($1 AS JSONPATH)), (jsonb_path_query_first(CAST("document" AS JSONB), CAST($2 AS JSONPATH)) #>> '{}'), jsonb_set(CAST("document" AS JSONB), string_to_array(regexp_replace($3, '^\$\.?', ''), '.')::text[], CAST($4 AS JSONB), true), (CAST("document" AS JSONB) @> CAST($5 AS JSONB)), jsonb_path_exists(CAST("document" AS JSONB), CAST($6 AS JSONPATH)) FROM "items"`
			}
			assertBuild(t, sql, args, err, want, []any{"$.customer.name", "$.customer.name", "$.customer.name", "new", `{"active":true}`, "$.customer"})
		})
	}
	for _, tc := range []struct {
		expr orm.Expr
		want error
	}{
		{orm.JSONExtract("document", ""), orm.ErrInvalidExpression},
		{orm.JSONSet("document", "", 1), orm.ErrInvalidExpression},
		{orm.JSONContains(orm.Expr{}, "{}"), orm.ErrInvalidIdentifier},
	} {
		sql, args, err := orm.New(mysql.Dialect{}).Table("items").SelectExpr(tc.expr).BuildSelect()
		assertNoSQL(t, sql, args, err, tc.want)
	}
}

func TestPatternExtensions(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("items").Where(
				orm.ILike("name", "%foo%"),
				orm.NotILike("code", "x%"),
				orm.Regexp("name", "^foo"),
				orm.NotRegexp("code", "bar$"),
			)
			sql, args, err := q.BuildSelect()
			want := "SELECT * FROM `items` WHERE (`name` LIKE ? AND `code` NOT LIKE ? AND `name` REGEXP ? AND `code` NOT REGEXP ?)"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "items" WHERE ("name" ILIKE $1 AND "code" NOT ILIKE $2 AND "name" ~ $3 AND "code" !~ $4)`
			}
			assertBuild(t, sql, args, err, want, []any{"%foo%", "x%", "^foo", "bar$"})
		})
	}
}
