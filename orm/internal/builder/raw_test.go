package builder_test

import (
	stdsql "database/sql"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestRawExpressionAndCondition(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("items").
				SelectExpr(orm.Raw("LOWER(?)", "Name"), orm.Raw("COALESCE(:fallback, ?)", orm.Named("fallback", "unknown"), 3)).
				Where(orm.RawCondition("score > ? AND state = :state", 10, orm.Named("state", "paid")))
			sql, args, err := q.BuildSelect()
			want := "SELECT LOWER(?), COALESCE(?, ?) FROM `items` WHERE score > ? AND state = ?"
			if d.Name() == "postgres" {
				want = `SELECT LOWER($1), COALESCE($2, $3) FROM "items" WHERE score > $4 AND state = $5`
			}
			assertBuild(t, sql, args, err, want, []any{"Name", "unknown", 3, 10, "paid"})
		})
	}
}

func TestRawNamedAndIdentifierBinding(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	q := db.Table("items").
		SelectExpr(orm.Raw("COALESCE(:value, :value)", orm.Named("value", "x"))).
		OrderByExpr(orm.Raw("?", orm.Ident("created_at")), orm.Desc)
	sql, args, err := q.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT COALESCE($1, $2) FROM "items" ORDER BY "created_at" DESC`, []any{"x", "x"})

	q = db.Table("items").SelectExpr(orm.Raw("COUNT(?)", orm.Ident("items.*")))
	sql, args, err = q.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT COUNT("items".*) FROM "items"`, nil)

	q = db.Table("items").Where(orm.RawCondition("tenant_id = :tenant AND status = ?", orm.Named("tenant", 7), "ready"))
	sql, args, err = q.BuildSelect()
	assertBuild(t, sql, args, err, `SELECT * FROM "items" WHERE tenant_id = $1 AND status = $2`, []any{7, "ready"})

	q = db.Table("items").Where(orm.RawCondition("tenant_id = @tenant", stdsql.Named("tenant", 8)))
	sqlText, args, err := q.BuildSelect()
	assertBuild(t, sqlText, args, err, `SELECT * FROM "items" WHERE tenant_id = $1`, []any{8})

	q = db.Table("items").SelectExpr(orm.Raw("CASE WHEN '?' = '?' AND value::text = :value THEN ? END", orm.Named("value", "x"), 1))
	sqlText, args, err = q.BuildSelect()
	assertBuild(t, sqlText, args, err, `SELECT CASE WHEN '?' = '?' AND value::text = $1 THEN $2 END FROM "items"`, []any{"x", 1})

	q = db.Table("items").SelectExpr(orm.Raw("COALESCE($$?; :ignored$$, :value)", orm.Named("value", "x")))
	sqlText, args, err = q.BuildSelect()
	assertBuild(t, sqlText, args, err, `SELECT COALESCE($$?; :ignored$$, $1) FROM "items"`, []any{"x"})
}

func TestRawTemplateValidation(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	valid := db.Table("items").Where(orm.Eq("id", 1))
	cases := []struct {
		name string
		q    *orm.Query
		want error
	}{
		{"semicolon", db.Table("items").SelectExpr(orm.Raw("x; DROP TABLE users")), orm.ErrInvalidExpression},
		{"line comment", db.Table("items").SelectExpr(orm.Raw("x -- comment")), orm.ErrInvalidExpression},
		{"block comment", db.Table("items").SelectExpr(orm.Raw("x /* comment */")), orm.ErrInvalidExpression},
		{"unclosed quote", db.Table("items").SelectExpr(orm.Raw("'x")), orm.ErrInvalidExpression},
		{"dialect bind", db.Table("items").SelectExpr(orm.Raw("x = $1", 1)), orm.ErrInvalidExpression},
		{"missing positional", db.Table("items").SelectExpr(orm.Raw("x = ?")), orm.ErrInvalidValues},
		{"extra positional", db.Table("items").SelectExpr(orm.Raw("x", 1)), orm.ErrInvalidValues},
		{"missing named", db.Table("items").SelectExpr(orm.Raw("x = :id")), orm.ErrInvalidValues},
		{"unused named", db.Table("items").SelectExpr(orm.Raw("x = ?", orm.Named("id", 1))), orm.ErrInvalidValues},
		{"duplicate named", db.Table("items").SelectExpr(orm.Raw("x = :id", orm.Named("id", 1), orm.Named("id", 2))), orm.ErrInvalidValues},
		{"invalid named", db.Table("items").SelectExpr(orm.Raw("x = :bad-name", orm.Named("bad-name", 1))), orm.ErrInvalidIdentifier},
		{"invalid identifier", db.Table("items").SelectExpr(orm.Raw("ORDER BY ?", orm.Ident("x;--"))), orm.ErrInvalidIdentifier},
		{"raw as ordinary value", valid.Where(orm.Eq("other", orm.Named("x", 1))), orm.ErrInvalidValues},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sql, args, err := tc.q.BuildSelect()
			assertNoSQL(t, sql, args, err, tc.want)
		})
	}
}

func TestRawDoesNotRelaxOrdinaryWriteValues(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	q := db.Table("items").Where(orm.Eq("id", 1))
	sql, args, err := q.BuildUpdate(map[string]any{"note": orm.Raw("CURRENT_TIMESTAMP")})
	assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
	sql, args, err = q.BuildUpdateExpr(map[string]any{"note": orm.Raw("LOWER(?)", "X")})
	assertBuild(t, sql, args, err, `UPDATE "items" SET "note" = LOWER($1) WHERE "id" = $2`, []any{"X", 1})
	if _, _, err := db.Table("items").Select("bad;--").BuildSelect(); !errors.Is(err, orm.ErrInvalidIdentifier) {
		t.Fatalf("ordinary Select accepted raw identifier: %v", err)
	}
}
