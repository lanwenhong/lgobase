package builder_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestUnionBranchAndResultClauses(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			a := db.Table("nov").As("n").SelectExpr(orm.Col("n.id").As("tid"), orm.Col("n.amount")).
				Where(orm.Eq("n.status", 1)).OrderBy("n.id", orm.Desc).Limit(10)
			b := db.Table("dec").Select("id", "amount").Where(orm.Gt("amount", 100)).
				OrderBy("id", orm.Desc).Limit(20).Offset(1)
			q := a.UnionAll(b).OrderBy("amount", orm.Desc).OrderBy("tid", orm.Asc).Limit(5).Offset(3)
			want := "(SELECT `n`.`id` AS `tid`, `n`.`amount` FROM `nov` AS `n` WHERE `n`.`status` = ? ORDER BY `n`.`id` DESC LIMIT ?) " +
				"UNION ALL (SELECT `id`, `amount` FROM `dec` WHERE `amount` > ? ORDER BY `id` DESC LIMIT ? OFFSET ?) " +
				"ORDER BY `amount` DESC, `tid` ASC LIMIT ? OFFSET ?"
			if d.Name() == "postgres" {
				want = `(SELECT "n"."id" AS "tid", "n"."amount" FROM "nov" AS "n" WHERE "n"."status" = $1 ORDER BY "n"."id" DESC LIMIT $2) ` +
					`UNION ALL (SELECT "id", "amount" FROM "dec" WHERE "amount" > $3 ORDER BY "id" DESC LIMIT $4 OFFSET $5) ` +
					`ORDER BY "amount" DESC, "tid" ASC LIMIT $6 OFFSET $7`
			}
			assertSQL(t, q, want, []any{1, 10, 100, 20, 1, 5, 3})
		})
	}
}

func TestUnionGrouping(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	a, b, c := db.Table("a").Select("id"), db.Table("b").Select("id"), db.Table("c").Select("id")
	assertSQL(t, a.Union(b).UnionAll(c), `SELECT "id" FROM "a" UNION SELECT "id" FROM "b" UNION ALL SELECT "id" FROM "c"`, nil)
	assertSQL(t, a.Union(b.UnionAll(c)), `SELECT "id" FROM "a" UNION (SELECT "id" FROM "b" UNION ALL SELECT "id" FROM "c")`, nil)
	assertSQL(t, a.UnionAll(b).Limit(3).Union(c.Offset(0)).OrderBy("id", orm.Asc).Limit(0),
		`(SELECT "id" FROM "a" UNION ALL SELECT "id" FROM "b" LIMIT $1) UNION (SELECT "id" FROM "c" OFFSET $2) ORDER BY "id" ASC LIMIT $3`, []any{3, 0, 0})
	assertSQL(t, db.Table("a").UnionAll(db.Table("b").Select("b.*")).OrderBy("id", orm.Desc),
		`SELECT * FROM "a" UNION ALL SELECT "b".* FROM "b" ORDER BY "id" DESC`, nil)
	assertSQL(t, a.Union(b).UnionAll(c).Offset(3), `SELECT "id" FROM "a" UNION SELECT "id" FROM "b" UNION ALL SELECT "id" FROM "c" OFFSET $1`, []any{3})
}

func TestUnionSubqueries(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	id := func(table string, status int) *orm.Query {
		return db.Table(table).Select("id").Where(orm.Eq("status", status))
	}
	ids := id("a", 1).Union(id("b", 2))
	const pair = `SELECT "id" FROM "a" WHERE "status" = $1 UNION SELECT "id" FROM "b" WHERE "status" = $2`
	assertSQL(t, db.FromSub(ids, "s").SelectExpr(orm.Count("*")).Where(orm.Gt("s.id", 5)),
		`SELECT COUNT(*) FROM (`+pair+`) AS "s" WHERE "s"."id" > $3`, []any{1, 2, 5})
	base := db.Table("u")
	assertSQL(t, base.Join(ids, "s").On(orm.Eq("u.id", orm.Col("s.id")), orm.Gt("s.id", 5)),
		`SELECT * FROM "u" INNER JOIN (`+pair+`) AS "s" ON ("u"."id" = "s"."id" AND "s"."id" > $3)`, []any{1, 2, 5})
	assertSQL(t, base.Where(orm.In("id", ids.Limit(4)), orm.Exists(ids)),
		`SELECT * FROM "u" WHERE ("id" IN (`+pair+` LIMIT $3) AND EXISTS (SELECT "id" FROM "a" WHERE "status" = $4 UNION SELECT "id" FROM "b" WHERE "status" = $5))`, []any{1, 2, 4, 1, 2})
	assertSQL(t, base.SelectExpr(orm.Scalar(ids.OrderBy("id", orm.Asc).Limit(1)).As("first_id")),
		`SELECT (`+pair+` ORDER BY "id" ASC LIMIT $3) AS "first_id" FROM "u"`, []any{1, 2, 1})
	sql, args, err := base.Where(orm.In("id", ids)).BuildUpdate(map[string]any{"active": true})
	assertBuild(t, sql, args, err, `UPDATE "u" SET "active" = $1 WHERE "id" IN (SELECT "id" FROM "a" WHERE "status" = $2 UNION SELECT "id" FROM "b" WHERE "status" = $3)`, []any{true, 1, 2})
}

func TestUnionMySQLInPagination(t *testing.T) {
	db := orm.New(mysql.Dialect{})
	a, b := db.Table("a").Select("id"), db.Table("b").Select("id")
	for _, bad := range []*orm.Query{
		a.Limit(0).Union(b), a.UnionAll(b.Offset(2)), a.Union(b).Limit(1),
		a.Union(b.UnionAll(a.Limit(1))), a.UnionAll(b).Offset(0).Union(a),
	} {
		for _, c := range []orm.Condition{orm.In("id", bad), orm.NotIn("id", bad)} {
			sql, args, err := db.Table("u").Where(c).BuildSelect()
			assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
		}
	}
	ids := db.FromSub(a.Limit(1).UnionAll(b).Limit(2), "s").Select("s.id")
	assertSQL(t, db.Table("u").Where(orm.In("id", ids)),
		"SELECT * FROM `u` WHERE `id` IN (SELECT `s`.`id` FROM ((SELECT `id` FROM `a` LIMIT ?) UNION ALL SELECT `id` FROM `b` LIMIT ?) AS `s`)", []any{1, 2})
}

func TestUnionValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			a, b := db.Table("a").Select("id"), db.Table("b").Select("other")
			set := a.UnionAll(b)
			wide := a.Select("id", "amount")
			star := db.Table("c")
			foreign := orm.New(colonDialect{}).Table("f").Select("id")
			for _, tc := range []struct {
				name string
				q    *orm.Query
				want error
			}{
				{"nil right", a.Union(nil), orm.ErrInvalidSubquery},
				{"nil left", (*orm.Query)(nil).UnionAll(a), orm.ErrInvalidDialect},
				{"missing table", a.Union(db), orm.ErrMissingTable},
				{"invalid left", a.Limit(-1).Union(b), orm.ErrInvalidPagination},
				{"missing ON", a.Union(b.LeftJoin("orders", "o")), orm.ErrInvalidCondition},
				{"dialect", a.Union(foreign), orm.ErrInvalidDialect},
				{"nested dialect", a.Where(orm.Eq("x", 1)).Union(b.Where(orm.Exists(foreign))), orm.ErrInvalidDialect},
				{"columns", a.UnionAll(wide), orm.ErrInvalidSubquery},
				{"nested columns", a.Union(star).Union(wide), orm.ErrInvalidSubquery},
				{"right columns", wide.Union(star.UnionAll(a)), orm.ErrInvalidSubquery},
				{"scalar width", a.SelectExpr(orm.Scalar(wide.Union(wide))), orm.ErrInvalidSubquery},
				{"wildcard IN", a.Where(orm.In("id", a.Union(star))), orm.ErrInvalidSubquery},
				{"where", set.Where(orm.Eq("id", 1)), orm.ErrUnsupportedClause},
				{"projection", set.Select("x"), orm.ErrUnsupportedClause},
				{"group", set.GroupBy("id"), orm.ErrUnsupportedClause},
				{"join", set.CrossJoin("c", ""), orm.ErrUnsupportedClause},
				{"derived", set.FromSub(a, "s"), orm.ErrUnsupportedClause},
				{"invalid branch", set.Where(orm.Eq("id", 1)).Union(a), orm.ErrUnsupportedClause},
				{"table fragment", a.Union(b.Table("b; --")), orm.ErrInvalidIdentifier},
				{"alias fragment", a.UnionAll(b.As("x) --")), orm.ErrInvalidIdentifier},
				{"invalid column", a.Union(b.Select("id, x")), orm.ErrInvalidIdentifier},
				{"order fragment", set.OrderBy("id DESC", orm.Desc), orm.ErrInvalidIdentifier},
				{"order direction", set.OrderBy("id", orm.Direction("ASC;--")), orm.ErrInvalidDirection},
				{"qualified order", set.OrderBy("a.id", orm.Desc), orm.ErrUnsupportedClause},
				{"aggregate order", set.OrderByExpr(orm.Sum("amount"), orm.Desc), orm.ErrUnsupportedClause},
				{"right output", set.OrderBy("other", orm.Asc), orm.ErrInvalidIdentifier},
				{"hidden output", a.SelectExpr(orm.Col("id").As("uid")).Union(b).OrderBy("id", orm.Desc), orm.ErrInvalidIdentifier},
			} {
				t.Run(tc.name, func(t *testing.T) { s, args, err := tc.q.BuildSelect(); assertNoSQL(t, s, args, err, tc.want) })
			}
			s, args, err := set.BuildInsert(map[string]any{"id": 1})
			assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
			s, args, err = set.BuildUpdate(map[string]any{"id": 1})
			assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
			s, args, err = set.AllowGlobalWrite().BuildDelete()
			assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
		})
	}
}

func TestUnionSnapshotsAndConcurrency(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	a, b := db.Table("a").Select("id"), db.Table("b").Select("id")
	q := a.UnionAll(b)
	*a = *db.Table("changed")
	*b = *db.Table("changed")
	const want = `SELECT "id" FROM "a" UNION ALL SELECT "id" FROM "b"`
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, args, err := q.OrderBy("id", orm.Desc).Limit(i).BuildSelect()
			if s != want+` ORDER BY "id" DESC LIMIT $1` || !reflect.DeepEqual(args, []any{i}) || err != nil {
				t.Errorf("%s %#v %v", s, args, err)
			}
		}()
	}
	wg.Wait()
	assertSQL(t, q, want, nil)
}

func FuzzUnionBoundValues(f *testing.F) {
	for _, seed := range []string{"plain", "' -- ? $1", "/* ? */", "中文\x00", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, v string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			db := orm.New(d)
			branch := func(table string) *orm.Query { return db.Table(table).Select("id").Where(orm.Eq("name", v)) }
			q := branch("a").UnionAll(branch("b")).Limit(5)
			want := "SELECT `id` FROM `a` WHERE `name` = ? UNION ALL SELECT `id` FROM `b` WHERE `name` = ? LIMIT ?"
			if d.Name() == "postgres" {
				want = `SELECT "id" FROM "a" WHERE "name" = $1 UNION ALL SELECT "id" FROM "b" WHERE "name" = $2 LIMIT $3`
			}
			assertSQL(t, q, want, []any{v, v, 5})
		}
	})
}

func BenchmarkUnionAllBuild(b *testing.B) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		b.Run(d.Name(), func(b *testing.B) {
			db := orm.New(d)
			month := func(table string) *orm.Query {
				return db.Table(table).Select("trade_id", "amount").Where(orm.Eq("merchant_id", 42))
			}
			q := month("nov").UnionAll(month("dec")).OrderBy("trade_id", orm.Desc).Limit(20).Offset(40)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, _, err := q.BuildSelect(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
