package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

var extendedOps = []struct {
	keyword string
	apply   func(*orm.Query, *orm.Query) *orm.Query
}{
	{"INTERSECT", (*orm.Query).Intersect},
	{"INTERSECT ALL", (*orm.Query).IntersectAll},
	{"EXCEPT", (*orm.Query).Except},
	{"EXCEPT ALL", (*orm.Query).ExceptAll},
}

func TestSetOperationGrouping(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	a, b, c := db.Table("a").Select("id"), db.Table("b").Select("id"), db.Table("c").Select("id")
	for _, tc := range []struct {
		name string
		q    *orm.Query
		sql  string
	}{
		{"union before intersection", a.UnionAll(b).Intersect(c),
			`(SELECT "id" FROM "a" UNION ALL SELECT "id" FROM "b") INTERSECT SELECT "id" FROM "c"`},
		{"except before intersection", a.Except(b).IntersectAll(c),
			`(SELECT "id" FROM "a" EXCEPT SELECT "id" FROM "b") INTERSECT ALL SELECT "id" FROM "c"`},
		{"intersection before except", a.IntersectAll(b).Except(c),
			`SELECT "id" FROM "a" INTERSECT ALL SELECT "id" FROM "b" EXCEPT SELECT "id" FROM "c"`},
		{"right subtraction", a.ExceptAll(b.Except(c)),
			`SELECT "id" FROM "a" EXCEPT ALL (SELECT "id" FROM "b" EXCEPT SELECT "id" FROM "c")`},
		{"right union", a.Intersect(b.UnionAll(c)),
			`SELECT "id" FROM "a" INTERSECT (SELECT "id" FROM "b" UNION ALL SELECT "id" FROM "c")`},
		{"left associative", a.ExceptAll(b).Union(c),
			`SELECT "id" FROM "a" EXCEPT ALL SELECT "id" FROM "b" UNION SELECT "id" FROM "c"`},
	} {
		t.Run(tc.name, func(t *testing.T) { assertSQL(t, tc.q, tc.sql, nil) })
	}
}

func TestSetOperationSubqueriesAndPagination(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{ServerVersion: "8.0.31"}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			db := orm.New(d)
			left := db.Table("a").SelectExpr(orm.Col("id").As("k")).Where(orm.Eq("x", 1))
			right := db.Table("b").Select("id").Where(orm.Eq("x", 2))
			other := db.Table("c").Select("id").Where(orm.Eq("x", 3))
			q := left.ExceptAll(right).OrderBy("k", orm.Asc).Limit(5).
				IntersectAll(other.Offset(1)).OrderBy("k", orm.Desc).Limit(2)
			count := db.FromSub(q, "s").SelectExpr(orm.Count("*")).Where(orm.Gt("s.k", 10))
			want := "SELECT COUNT(*) FROM ((SELECT `id` AS `k` FROM `a` WHERE `x` = ? EXCEPT ALL SELECT `id` FROM `b` WHERE `x` = ? ORDER BY `k` ASC LIMIT ?) " +
				"INTERSECT ALL (SELECT `id` FROM `c` WHERE `x` = ? LIMIT 18446744073709551615 OFFSET ?) ORDER BY `k` DESC LIMIT ?) AS `s` WHERE `s`.`k` > ?"
			if d.Name() == "postgres" {
				want = `SELECT COUNT(*) FROM ((SELECT "id" AS "k" FROM "a" WHERE "x" = $1 EXCEPT ALL SELECT "id" FROM "b" WHERE "x" = $2 ORDER BY "k" ASC LIMIT $3) ` +
					`INTERSECT ALL (SELECT "id" FROM "c" WHERE "x" = $4 OFFSET $5) ORDER BY "k" DESC LIMIT $6) AS "s" WHERE "s"."k" > $7`
			}
			assertSQL(t, count, want, []any{1, 2, 5, 3, 1, 2, 10})
			in := db.Table("users").Where(orm.In("id", left.Intersect(right.Limit(1))))
			if d.Name() == "mysql" {
				s, args, err := in.BuildSelect()
				assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
			} else {
				assertSQL(t, in, `SELECT * FROM "users" WHERE "id" IN (SELECT "id" AS "k" FROM "a" WHERE "x" = $1 INTERSECT (SELECT "id" FROM "b" WHERE "x" = $2 LIMIT $3))`, []any{1, 2, 1})
			}
		})
	}
}

func TestSetOperationMySQLVersion(t *testing.T) {
	for _, tc := range []struct {
		version string
		want    error
	}{
		{"", nil}, {"8.0.31", nil}, {"8.0.31-commercial", nil}, {"8.0.100", nil}, {"8.4.0", nil}, {"9.0.0", nil},
		{"5.7.44", orm.ErrUnsupportedClause}, {"8.0.9", orm.ErrUnsupportedClause}, {"8.0.30", orm.ErrUnsupportedClause},
		{"8.0", orm.ErrInvalidDialect}, {"8.0.xyz", orm.ErrInvalidDialect}, {"10.11.2-MariaDB", orm.ErrInvalidDialect},
	} {
		t.Run(tc.version, func(t *testing.T) {
			db := orm.New(mysql.Dialect{ServerVersion: tc.version})
			a, b := db.Table("a"), db.Table("b")
			assertSQL(t, a.UnionAll(b), "SELECT * FROM `a` UNION ALL SELECT * FROM `b`", nil)
			for _, op := range extendedOps {
				q := op.apply(a, b)
				if tc.want == nil {
					assertSQL(t, q, "SELECT * FROM `a` "+op.keyword+" SELECT * FROM `b`", nil)
					continue
				}
				s, args, err := q.BuildSelect()
				assertNoSQL(t, s, args, err, tc.want)
			}
		})
	}
	// An operand built for a newer server cannot enable unsupported syntax
	// in an older outer query, even after other arguments have been bound.
	old := orm.New(mysql.Dialect{ServerVersion: "8.0.30"})
	modern := orm.New(mysql.Dialect{})
	pair := modern.Table("a").Intersect(modern.Table("b"))
	for _, q := range []*orm.Query{
		old.Table("c").Where(orm.Eq("x", 1)).UnionAll(pair),
		old.FromSub(pair, "s"),
		old.Table("c").Where(orm.Eq("x", 1), orm.Exists(pair)),
		modern.FromSub(old.Table("a").Except(old.Table("b")), "s"),
	} {
		s, args, err := q.BuildSelect()
		assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
	}
}

func TestSetOperationValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		db := orm.New(d)
		a := db.Table("a").Select("id")
		b := db.Table("b").Select("id")
		foreign := orm.New(colonDialect{}).Table("c").Select("id")
		for _, op := range extendedOps {
			t.Run(d.Name()+"/"+op.keyword, func(t *testing.T) {
				pair := op.apply(a, b)
				for _, tc := range []struct {
					q    *orm.Query
					want error
				}{
					{op.apply(a, nil), orm.ErrInvalidSubquery},
					{op.apply(a, b.Select("id", "x")), orm.ErrInvalidSubquery},
					{op.apply(a, foreign), orm.ErrInvalidDialect},
					{op.apply(a, b.Table("b;--")), orm.ErrInvalidIdentifier},
					{op.apply(a.Select("id, x"), b), orm.ErrInvalidIdentifier},
					{op.apply(a, b.As("bad alias")), orm.ErrInvalidIdentifier},
					{pair.OrderBy("id DESC", orm.Asc), orm.ErrInvalidIdentifier},
					{pair.OrderBy("id", orm.Direction("DESC --")), orm.ErrInvalidDirection},
					{pair.Where(orm.Eq("id", 1)), orm.ErrUnsupportedClause},
				} {
					s, args, err := tc.q.BuildSelect()
					assertNoSQL(t, s, args, err, tc.want)
				}
				s, args, err := pair.BuildDelete()
				assertNoSQL(t, s, args, err, orm.ErrUnsupportedClause)
			})
		}
	}
}

func FuzzSetOperationBindings(f *testing.F) {
	for _, s := range []string{"normal", "' /* ? */ -- $1", "中文\x00", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, value string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			db := orm.New(d)
			a := db.Table("a").Select("id").Where(orm.Eq("memo", value))
			b := db.Table("b").Select("id").Where(orm.Eq("memo", "fixed"))
			for _, op := range extendedOps {
				want := "SELECT `id` FROM `a` WHERE `memo` = ? " + op.keyword + " SELECT `id` FROM `b` WHERE `memo` = ? LIMIT ?"
				if d.Name() == "postgres" {
					want = `SELECT "id" FROM "a" WHERE "memo" = $1 ` + op.keyword + ` SELECT "id" FROM "b" WHERE "memo" = $2 LIMIT $3`
				}
				assertSQL(t, op.apply(a, b).Limit(2), want, []any{value, "fixed", 2})
			}
		}
	})
}
