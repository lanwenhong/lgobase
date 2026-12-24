package integration_test

import (
	"database/sql"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkFunctions(t *testing.T, d orm.Dialect, b, users *orm.Query) {
	first := users.Where(orm.Eq("id", 1))
	t.Run("nulls", func(t *testing.T) {
		// Pin the native difference that the portable Concat expression normalizes.
		var native sql.NullString
		if err := f.tx.QueryRowContext(f.ctx, "SELECT CONCAT('left', NULL, 'right')").Scan(&native); err != nil {
			t.Fatal(err)
		}
		if d.Name() == "mysql" && native.Valid || d.Name() == "postgres" && (!native.Valid || native.String != "leftright") {
			t.Fatalf("unexpected native CONCAT: %+v", native)
		}
		// A NULL column and a bound nil must both propagate through concatenation.
		var nulls [7]sql.NullString
		f.one(t, first.SelectExpr(
			orm.Coalesce(nil, orm.Col("score")), orm.NullIf(orm.Col("id"), 1),
			orm.Concat("left", orm.Col("score"), "right"), orm.Concat("left", nil, "right"),
			orm.Abs(orm.Col("score")), orm.Round(nil, 2), orm.Cast(nil, orm.CastInt64)),
			&nulls[0], &nulls[1], &nulls[2], &nulls[3], &nulls[4], &nulls[5], &nulls[6])
		for i, v := range nulls {
			if v.Valid {
				t.Errorf("projection %d: expected NULL, got %q", i, v.String)
			}
		}
		var label, text string
		var n int
		f.one(t, first.SelectExpr(
			orm.Concat("id=", orm.Col("id"), ":", orm.Col("score").Cast(orm.CastText).Coalesce(special)),
			orm.Coalesce(orm.NullIf(orm.Col("note"), special), "fallback"), orm.NullIf(orm.Col("id"), nil)),
			&label, &text, &n)
		if label != "id=1:"+special || text != "fallback" || n != 1 {
			t.Fatalf("null handling: %q %q %d", label, text, n)
		}
	})
	t.Run("decimal", func(t *testing.T) {
		price := orm.Cast("-12.345", orm.CastDecimal, 12, 3)
		var positive, negative, whole, tens, unscaled float64
		f.one(t, first.SelectExpr(price.Abs().Round(2), price.Round(2), orm.Round(price), orm.Round(orm.Col("id").Add(154), -1), orm.Abs(-3)),
			&positive, &negative, &whole, &tens, &unscaled)
		if positive != 12.35 || negative != -12.35 || whole != -12 || tens != 160 || unscaled != 3 {
			t.Fatalf("round/abs: %g %g %g %g %g", positive, negative, whole, tens, unscaled)
		}
	})
	t.Run("cast", func(t *testing.T) {
		var n int64
		var text string
		var dateMatch, timeMatch int
		date := orm.Cast("2024-02-29", orm.CastDate)
		stamp := orm.Cast("2024-02-29 12:34:56.123456", orm.CastDateTime)
		// Compare in SQL to avoid depending on the driver's time scan format.
		f.one(t, first.SelectExpr(
			orm.Cast("9007199254740993", orm.CastInt64), orm.Cast(orm.Col("note"), orm.CastText),
			orm.Case().When(stamp.Cast(orm.CastDate).Eq(date)).Then(1).Else(0).End(),
			orm.Case().When(stamp.Gt(orm.Cast("2024-02-29 12:34:56.123455", orm.CastDateTime))).Then(1).Else(0).End()),
			&n, &text, &dateMatch, &timeMatch)
		if n != 9007199254740993 || text != special || dateMatch != 1 || timeMatch != 1 {
			t.Fatalf("cast: %d %q %d %d", n, text, dateMatch, timeMatch)
		}
	})
	t.Run("composition", func(t *testing.T) {
		amount := orm.Coalesce(orm.Sum("amount"), 0)
		sub := b.Table("orm_p0_orders").SelectExpr(amount).Where(orm.Eq("state", special)).Having(amount.Gt(10))
		var result float64
		var integer int64
		value := orm.Abs(sub).Add(1)
		// MySQL cannot reopen the same temporary table twice in one statement.
		q := users.
			Where(orm.Col("note").NullIf("").Coalesce("missing").Eq(special)).
			OrderByExpr(orm.Coalesce(orm.Col("score"), 0), orm.Asc)
		f.one(t, q.SelectExpr(value), &result)
		f.one(t, q.SelectExpr(value.Cast(orm.CastInt64)), &integer)
		if result != 13 || integer != 13 {
			t.Fatalf("expected 13, got %g and %d", result, integer)
		}
		f.one(t, b.Table("orm_p0_orders").SelectExpr(amount).Where(orm.Eq("id", -1)), &result)
		if result != 0 {
			t.Fatalf("expected zero for empty aggregate, got %g", result)
		}
	})
}
