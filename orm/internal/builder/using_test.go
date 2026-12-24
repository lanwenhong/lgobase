package builder_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestJoinUsing(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			base := db.Table("orders").As("o")
			pending := base.Join("payments", "p")
			cols := []string{"merchant_id", "order_id"}
			joined := pending.Using(cols...)
			cols[0] = "changed"
			want := "SELECT * FROM `orders` AS `o` INNER JOIN `payments` AS `p` USING (`merchant_id`, `order_id`)"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "orders" AS "o" INNER JOIN "payments" AS "p" USING ("merchant_id", "order_id")`
			}
			assertSQL(t, joined, want, nil)
			assertSQL(t, base.InnerJoin("payments", "p").Using("merchant_id").Using("order_id"), want, nil)
			sql, args, err := pending.BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrInvalidCondition)
			assertSQL(t, joined, want, nil)
		})
	}
}

func TestUsingPerJoinAndSubquery(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	sub := db.Table("payments").Select("order_id", "amount").Where(orm.Eq("status", "paid"))
	joined := db.Table("orders").As("o").Select("order_id", "p.amount").
		LeftJoin(sub, "p").Using("order_id").
		RightJoin("shops", "s").On(orm.Eq("s.id", orm.Col("o.shop_id")), orm.Eq("s.active", true)).
		Join("regions", "r").Using("region_id").
		Where(orm.Gt("p.amount", 0))
	assertSQL(t, db.FromSub(joined, "t").Limit(5),
		`SELECT * FROM (SELECT "order_id", "p"."amount" FROM "orders" AS "o" LEFT JOIN (SELECT "order_id", "amount" FROM "payments" WHERE "status" = $1) AS "p" USING ("order_id") `+
			`RIGHT JOIN "shops" AS "s" ON ("s"."id" = "o"."shop_id" AND "s"."active" = $2) INNER JOIN "regions" AS "r" USING ("region_id") WHERE "p"."amount" > $3) AS "t" LIMIT $4`,
		[]any{"paid", true, 0, 5})
	assertSQL(t, db.Table("a").RightJoin("b", "").Using("order"), `SELECT * FROM "a" RIGHT JOIN "b" USING ("order")`, nil)
}

func TestUsingValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			base := db.Table("orders").Where(orm.Eq("status", 1))
			pending := base.Join("payments", "p")
			on := orm.Eq("orders.id", orm.Col("p.id"))
			using := pending.Using("id")
			sql, args, err := using.BuildUpdate(map[string]any{"paid": true})
			assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			sql, args, err = using.BuildDelete()
			assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
			for _, tc := range []struct {
				name string
				q    *orm.Query
				want error
			}{
				{"no join", base.Using("id"), orm.ErrUnsupportedClause},
				{"cross join", using.CrossJoin("shops", "s").Using("id"), orm.ErrUnsupportedClause},
				{"inline then using", base.LeftJoin("payments", "p", on).Using("id"), orm.ErrUnsupportedClause},
				{"on then using", pending.On(on).Using("id"), orm.ErrUnsupportedClause},
				{"using then on", using.On(on), orm.ErrUnsupportedClause},
				{"empty", pending.Using(), orm.ErrInvalidCondition},
				{"empty after valid", using.Using(), orm.ErrInvalidCondition},
				{"duplicate", pending.Using("a", "a"), orm.ErrInvalidCondition},
				{"repeated duplicate", using.Using("b", "id"), orm.ErrInvalidCondition},
				{"earlier missing", pending.LeftJoin("items", "i").Using("id"), orm.ErrInvalidCondition},
				{"empty name", pending.Using(""), orm.ErrInvalidIdentifier},
				{"qualified", pending.Using("p.id"), orm.ErrInvalidIdentifier},
				{"wildcard", pending.Using("*"), orm.ErrInvalidIdentifier},
				{"combined names", pending.Using("id, name"), orm.ErrInvalidIdentifier},
				{"fragment", pending.Using("id", "key) OR 1=1 --").Using("valid"), orm.ErrInvalidIdentifier},
				{"derived failure", db.FromSub(using.Using("x;--"), "u"), orm.ErrInvalidIdentifier},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := tc.q.BuildSelect()
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = tc.q.BuildUpdate(map[string]any{"paid": true})
					assertNoSQL(t, sql, args, err, tc.want)
					sql, args, err = tc.q.BuildDelete()
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
		})
	}
}

func TestConcurrentUsingBranches(t *testing.T) {
	pending := orm.New(postgres.Dialect{}).Table("a").Join("b", "")
	base := pending.Using("id")
	const prefix = `SELECT * FROM "a" INNER JOIN "b" `
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			col := fmt.Sprintf("key_%d", i)
			sql, args, err := base.Using(col).BuildSelect()
			if err != nil || sql != prefix+`USING ("id", "`+col+`")` || args != nil {
				t.Errorf("branch %d: %s %v %v", i, sql, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, base, prefix+`USING ("id")`, nil)
	assertSQL(t, pending.On(orm.Eq("a.id", orm.Col("b.id"))), prefix+`ON "a"."id" = "b"."id"`, nil)
}

func FuzzUsingBindings(f *testing.F) {
	for _, s := range []string{"", "a' -- ? $1", "/* */ 中文\x00", "x) OR 1=1 --"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			db := orm.New(d)
			paid := db.Table("payments").Select("id").Where(orm.Eq("memo", v))
			q := db.Table("orders").LeftJoin(paid, "p").Using("id").Where(orm.Eq("name", v)).Limit(5)
			want := "SELECT * FROM `orders` LEFT JOIN (SELECT `id` FROM `payments` WHERE `memo` = ?) AS `p` USING (`id`) WHERE `name` = ? LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "orders" LEFT JOIN (SELECT "id" FROM "payments" WHERE "memo" = $1) AS "p" USING ("id") WHERE "name" = $2 LIMIT $3`
			}
			assertSQL(t, q, want, []any{v, v, 5})
			sql, args, err := q.Using("id;" + v).BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
		}
	})
}
