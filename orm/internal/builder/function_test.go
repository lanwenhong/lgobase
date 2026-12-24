package builder_test

import (
	"strconv"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestFunctionComposition(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			sub := b.Table("rates").SelectExpr(orm.Max("rate")).Where(orm.Eq("region", "east"))
			inputs := []any{orm.Col("price"), sub, 0}
			price := orm.Coalesce(inputs...)
			inputs[0] = "changed"
			*sub = *b.Table("changed")
			net := price.Sub(1).Abs().Round(2)
			q := b.Table("items").SelectExpr(net.As("net")).
				Where(orm.NullIf(orm.Col("state"), "").Coalesce("new").Eq("paid")).
				OrderByExpr(orm.Round(orm.Col("tax")), orm.Desc).Limit(8)
			want := "SELECT ROUND(ABS((COALESCE(`price`, (SELECT MAX(`rate`) FROM `rates` WHERE `region` = ?), ?) - ?)), ?) AS `net` " +
				"FROM `items` WHERE COALESCE(NULLIF(`state`, ?), ?) = ? ORDER BY ROUND(`tax`) DESC LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT ROUND(CAST(ABS((COALESCE("price", (SELECT MAX("rate") FROM "rates" WHERE "region" = $1), $2) - $3)) AS NUMERIC), $4) AS "net" ` +
					`FROM "items" WHERE COALESCE(NULLIF("state", $5), $6) = $7 ORDER BY ROUND(CAST("tax" AS NUMERIC)) DESC LIMIT $8`
			}
			for range 2 {
				assertSQL(t, q, want, []any{"east", 0, 1, 2, "", "new", "paid", 8})
			}

			sum := orm.Sum("fee").Coalesce(0)
			agg := b.Table("items").SelectExpr(sum.As("fees")).Having(sum.Gte(5))
			want = "SELECT COALESCE(SUM(`fee`), ?) AS `fees` FROM `items` HAVING COALESCE(SUM(`fee`), ?) >= ?"
			if d.Name() == "postgres" {
				want = `SELECT COALESCE(SUM("fee"), $1) AS "fees" FROM "items" HAVING COALESCE(SUM("fee"), $2) >= $3`
			}
			assertSQL(t, agg, want, []any{0, 0, 5})
			sql, args, err := b.Table("items").Where(orm.Abs(orm.Col("amount")).Gt(3)).BuildUpdate(map[string]any{"active": true})
			want = "UPDATE `items` SET `active` = ? WHERE ABS(`amount`) > ?"
			if d.Name() == "postgres" {
				want = `UPDATE "items" SET "active" = $1 WHERE ABS("amount") > $2`
			}
			assertBuild(t, sql, args, err, want, []any{true, 3})
		})
	}
}

func TestFunctionTypes(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		q := orm.New(d).Table("t").SelectExpr(
			orm.Cast("1", orm.CastInt64), orm.Val(nil).Cast(orm.CastText),
			orm.Cast(nil, orm.CastDate), orm.Cast(nil, orm.CastDateTime),
			orm.Cast(0, orm.CastDecimal, 1, 0), orm.Cast(1, orm.CastDecimal, 65, 30),
			orm.Coalesce(nil), orm.Concat("a"), orm.Round(17, -1))
		want := "SELECT CAST(? AS SIGNED), CAST(? AS CHAR), CAST(? AS DATE), CAST(? AS DATETIME(6)), " +
			"CAST(? AS DECIMAL(1, 0)), CAST(? AS DECIMAL(65, 30)), COALESCE(?), CONCAT(?), ROUND(?, ?) FROM `t`"
		if d.Name() == "postgres" {
			want = `SELECT CAST($1 AS BIGINT), CAST($2 AS TEXT), CAST($3 AS DATE), CAST($4 AS TIMESTAMP(6)), ` +
				`CAST($5 AS DECIMAL(1, 0)), CAST($6 AS DECIMAL(65, 30)), COALESCE($7), (CAST($8 AS TEXT)), ROUND(CAST($9 AS NUMERIC), $10) FROM "t"`
		}
		assertSQL(t, q, want, []any{"1", nil, nil, nil, 0, 1, nil, "a", 17, -1})
	}
}

func TestFunctionValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("t")
			invalid := []orm.Expr{
				orm.Coalesce(), orm.Concat(), orm.Round(1, 2, 3), orm.Cast(0, ""),
				orm.Cast("v", "text); --"), orm.Cast(0, orm.CastText, 1),
				orm.Cast(0, orm.CastDecimal), orm.Cast(0, orm.CastDecimal, 5),
				orm.Cast(0, orm.CastDecimal, 1, 0, 0), orm.Cast(0, orm.CastDecimal, 0, 0),
				orm.Cast(0, orm.CastDecimal, 66, 1), orm.Cast(0, orm.CastDecimal, 32, 31),
				orm.Cast(0, orm.CastDecimal, 2, -1), orm.Cast(0, orm.CastDecimal, 1, 2),
			}
			if strconv.IntSize == 64 {
				n := int64(1) << 31
				invalid = append(invalid, orm.Round(1, int(n)), orm.Round(1, int(-n-1)))
			}
			for i, e := range invalid {
				t.Run(strconv.Itoa(i), func(t *testing.T) {
					sql, args, err := q.SelectExpr(orm.Val(1), orm.Abs(e)).Select("id").BuildSelect()
					assertNoSQL(t, sql, args, err, orm.ErrInvalidExpression)
					assertWriteRejected(t, q.Where(orm.Eq("id", 1), e.IsNull()), orm.ErrInvalidExpression)
				})
			}
			// A function cannot turn a write-map value into executable SQL.
			row := map[string]any{"label": orm.Concat("order-", orm.Col("id"))}
			sql, args, err := q.BuildInsert(row)
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			sql, args, err = q.Where(orm.Eq("id", 1)).BuildUpdate(row)
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)

			foreign := orm.New(colonDialect{}).Table("other").Select("id")
			branch := q.SelectExpr(orm.Val("first")).UnionAll(q.SelectExpr(orm.Coalesce("fallback", foreign)))
			sql, args, err = branch.BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrInvalidDialect)
			for _, tc := range []struct {
				e    orm.Expr
				want error
			}{
				{orm.Abs(orm.Col("x;--")), orm.ErrInvalidIdentifier},
				{orm.Concat(orm.Col("*")), orm.ErrInvalidIdentifier},
				{orm.Round(orm.Val(1).As("n")), orm.ErrInvalidIdentifier},
				{orm.Cast(orm.Expr{}, orm.CastDate), orm.ErrInvalidIdentifier},
				{orm.NullIf("ok", orm.Condition{}), orm.ErrInvalidValues},
				{orm.Coalesce(1, orm.Case()), orm.ErrInvalidValues},
				{orm.Coalesce(1, q.Select("x", "y")), orm.ErrInvalidSubquery},
				{orm.Concat("ok", foreign), orm.ErrInvalidDialect},
			} {
				sql, args, err := q.SelectExpr(orm.Val(1), tc.e).BuildSelect()
				assertNoSQL(t, sql, args, err, tc.want)
				assertWriteRejected(t, q.Where(tc.e.IsNull()), tc.want)
			}
			total := orm.Sum("price")
			for _, agg := range []orm.Expr{orm.Coalesce(0, total), orm.NullIf(1, total),
				orm.Concat("n", total), total.Cast(orm.CastInt64), orm.Round(total, 1), orm.Abs(total)} {
				for _, bad := range []*orm.Query{q.Where(agg.Gt(0)), q.Join("u", "").On(agg.IsNull())} {
					sql, args, err := bad.BuildSelect()
					assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
				}
			}
		})
	}
}

// Embedding the minimal interface does not opt a third-party dialect into
// MySQL or PostgreSQL syntax.
type basicDialect struct{ orm.Dialect }

func TestFunctionDialect(t *testing.T) {
	q := orm.New(basicDialect{mysql.Dialect{}}).Table("t")
	assertSQL(t, q.SelectExpr(orm.Abs(orm.Coalesce(1, 2))), "SELECT ABS(COALESCE(?, ?)) FROM `t`", []any{1, 2})
	for _, e := range []orm.Expr{orm.Cast("1", orm.CastText), orm.Concat("v", "w"), orm.Round(2)} {
		sql, args, err := q.SelectExpr(orm.Val(1), e).BuildSelect()
		assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
	}
}

func FuzzFunctionBindings(f *testing.F) {
	for _, s := range []string{"", "name", "中文", "'\"`; -- ? $1 /* */", "\x00", "text", "decimal(5,2)"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			b := orm.New(d).Table("t")
			text := orm.Val(s).NullIf("").Coalesce("none").Concat(":", orm.Col("id"))
			number := orm.Cast(s, orm.CastDecimal, 10, 3).Abs().Round(2)
			want := "SELECT CONCAT(COALESCE(NULLIF(?, ?), ?), ?, `id`), ROUND(ABS(CAST(? AS DECIMAL(10, 3))), ?) FROM `t`"
			if d.Name() == "postgres" {
				want = `SELECT (CAST(COALESCE(NULLIF($1, $2), $3) AS TEXT) || CAST($4 AS TEXT) || CAST("id" AS TEXT)), ROUND(CAST(ABS(CAST($5 AS DECIMAL(10, 3))) AS NUMERIC), $6) FROM "t"`
			}
			assertSQL(t, b.SelectExpr(text, number), want, []any{s, "", "none", ":", s, 2})
			switch orm.CastType(s) {
			case orm.CastText, orm.CastInt64, orm.CastDate, orm.CastDateTime:
			default:
				sql, args, err := b.SelectExpr(orm.Cast("v", orm.CastType(s))).BuildSelect()
				assertNoSQL(t, sql, args, err, orm.ErrInvalidExpression)
			}
		}
	})
}
