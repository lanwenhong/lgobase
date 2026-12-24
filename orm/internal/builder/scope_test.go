package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestScopesAreReusableAndOrdered(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			base := orm.New(d).Table("orders")
			paid := func(q *orm.Query) *orm.Query {
				return q.Where(orm.Eq("state", "paid"))
			}
			merchant := orm.WhereScope(orm.Eq("merchant_id", 42))
			first := base.Scopes(paid, merchant).Where(orm.Gt("amount", 10))
			second := base.Scopes(paid, merchant).Where(orm.Lt("amount", 5))
			wantFirst := "SELECT * FROM `orders` WHERE ((`state` = ? AND `merchant_id` = ?) AND `amount` > ?)"
			wantSecond := "SELECT * FROM `orders` WHERE ((`state` = ? AND `merchant_id` = ?) AND `amount` < ?)"
			if d.Name() == "postgres" {
				wantFirst = `SELECT * FROM "orders" WHERE (("state" = $1 AND "merchant_id" = $2) AND "amount" > $3)`
				wantSecond = `SELECT * FROM "orders" WHERE (("state" = $1 AND "merchant_id" = $2) AND "amount" < $3)`
			}
			sql, args, err := first.BuildSelect()
			assertBuild(t, sql, args, err, wantFirst, []any{"paid", 42, 10})
			sql, args, err = second.BuildSelect()
			assertBuild(t, sql, args, err, wantSecond, []any{"paid", 42, 5})
			// The parent remains unscoped and can be reused independently.
			sql, args, err = base.BuildSelect()
			want := "SELECT * FROM `orders`"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "orders"`
			}
			assertBuild(t, sql, args, err, want, nil)
		})
	}
}

func TestScopesApplyToWritesAndExpressions(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	byTenant := func(q *orm.Query) *orm.Query {
		return q.Where(orm.Eq("tenant_id", 9))
	}
	q := db.Table("items").Scopes(byTenant).Where(orm.Eq("id", 3))
	sql, args, err := q.BuildUpdate(map[string]any{"note": "changed"})
	assertBuild(t, sql, args, err, `UPDATE "items" SET "note" = $1 WHERE ("tenant_id" = $2 AND "id" = $3)`, []any{"changed", 9, 3})
	sql, args, err = q.BuildDelete()
	assertBuild(t, sql, args, err, `DELETE FROM "items" WHERE ("tenant_id" = $1 AND "id" = $2)`, []any{9, 3})

	value := "paid"
	s := orm.WhereScope(orm.Eq("state", value))
	value = "changed-after-scope"
	sql, args, err = db.Table("orders").Scopes(s).BuildSelect()
	assertBuild(t, sql, args, err, `SELECT * FROM "orders" WHERE "state" = $1`, []any{"paid"})
}

func TestScopesNilAndErrorHandling(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	base := db.Table("items")
	for _, scope := range []orm.Scope{nil, func(*orm.Query) *orm.Query { return nil }} {
		sql, args, err := base.Scopes(scope).BuildSelect()
		assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
	}
	bad := db.Table("items").Where(orm.Eq("id;--", 1))
	called := false
	result := bad.Scopes(func(q *orm.Query) *orm.Query {
		called = true
		return db.Table("other")
	})
	if !called {
		t.Fatal("scope was not applied")
	}
	sql, args, err := result.BuildSelect()
	if !errors.Is(err, orm.ErrInvalidIdentifier) || sql != "" || args != nil {
		t.Fatalf("scope replaced the first error: sql=%q args=%#v err=%v", sql, args, err)
	}

	var order []string
	result = base.Scopes(
		func(q *orm.Query) *orm.Query { order = append(order, "first"); return q },
		func(q *orm.Query) *orm.Query { order = append(order, "second"); return q },
	)
	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("scope order: %#v", order)
	}
	if _, _, err := result.BuildSelect(); err != nil {
		t.Fatal(err)
	}
}
