package builder_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildInsertSelect(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			dst := b.Table("app.archive")
			columns := []string{"tag", "item_id"}
			ids := b.Table("batch").Select("id").Where(orm.Eq("region", "east"))
			left := b.Table("items").SelectExpr(orm.Val("new"), orm.Col("id")).
				Where(orm.In("batch_id", ids)).OrderBy("id", orm.Desc).Limit(3)
			right := b.Table("history").SelectExpr(orm.Val("old"), orm.Col("id")).Where(orm.Gt("id", 10))
			src := left.UnionAll(right).OrderBy("id", orm.Asc).Limit(2).Offset(1)
			header := "INSERT INTO `app`.`archive` (`tag`, `item_id`) "
			body := "(SELECT ?, `id` FROM `items` WHERE `batch_id` IN (SELECT `id` FROM `batch` WHERE `region` = ?) ORDER BY `id` DESC LIMIT ?) " +
				"UNION ALL SELECT ?, `id` FROM `history` WHERE `id` > ? ORDER BY `id` ASC LIMIT ? OFFSET ?"
			if d.Name() == "postgres" {
				header = `INSERT INTO "app"."archive" ("tag", "item_id") `
				body = `(SELECT $1, "id" FROM "items" WHERE "batch_id" IN (SELECT "id" FROM "batch" WHERE "region" = $2) ORDER BY "id" DESC LIMIT $3) ` +
					`UNION ALL SELECT $4, "id" FROM "history" WHERE "id" > $5 ORDER BY "id" ASC LIMIT $6 OFFSET $7`
			}
			params := []any{"new", "east", 3, "old", 10, 2, 1}
			for range 2 {
				sql, args, err := dst.BuildInsertSelect(columns, src)
				assertBuild(t, sql, args, err, header+body, params)
				assertSQL(t, src, body, params)
				if !slices.Equal(columns, []string{"tag", "item_id"}) {
					t.Fatalf("target columns mutated: %v", columns)
				}
			}
			want := "SELECT * FROM `items` WHERE 1 = 0"
			if d.Name() == "postgres" {
				want = `SELECT * FROM "items" WHERE 1 = 0`
			}
			sql, args, err := dst.BuildInsertSelect(columns, b.Table("items").Where(orm.In("id", nil)))
			assertBuild(t, sql, args, err, header+want, nil)
		})
	}
}

func TestInsertSelectErrors(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			dst := b.Table("archive")
			items := b.Table("items")
			src := items.Select("id").Where(orm.Eq("batch", 42))
			wide := items.Select("id", "note")
			foreign := orm.New(colonDialect{}).Table("other").Select("id")
			one := []string{"id"}
			for _, tc := range []struct {
				name   string
				target *orm.Query
				cols   []string
				source *orm.Query
				want   error
			}{
				{"empty", dst, nil, src, orm.ErrInvalidValues},
				{"repeat", dst, []string{"id", "note", "id"}, items, orm.ErrInvalidValues},
				{"qualified", dst, []string{"a.id"}, src, orm.ErrInvalidIdentifier},
				{"star", dst, []string{"*"}, src, orm.ErrInvalidIdentifier},
				{"fragment", dst, []string{"id) SELECT 1 --"}, src, orm.ErrInvalidIdentifier},
				{"table", b.Table("archive; --"), one, src, orm.ErrInvalidIdentifier},
				{"no table", b, one, src, orm.ErrMissingTable},
				{"where", dst.Where(orm.Eq("id", 7)), one, src, orm.ErrUnsupportedClause},
				{"projection", dst.Select("id"), one, src, orm.ErrUnsupportedClause},
				{"set target", dst.Union(src), one, src, orm.ErrUnsupportedClause},
				{"nil", dst, one, nil, orm.ErrInvalidSubquery},
				{"no source table", dst, one, b, orm.ErrMissingTable},
				{"wide", dst, one, wide, orm.ErrInvalidSubquery},
				{"narrow", dst, []string{"id", "note"}, src, orm.ErrInvalidSubquery},
				{"mixed width", dst, one, items.UnionAll(wide), orm.ErrInvalidSubquery},
				{"set mismatch", dst, one, src.Union(wide), orm.ErrInvalidSubquery},
				{"branch", dst, one, src.Union(items.Select("id; --")), orm.ErrInvalidIdentifier},
				{"unfinished join", dst, one, src.Join("users", "u"), orm.ErrInvalidCondition},
				{"empty not in", dst, one, src.Where(orm.NotIn("id", nil)), orm.ErrInvalidCondition},
				{"negated empty in", dst, one, src.Where(orm.Not(orm.In("id", nil))), orm.ErrInvalidCondition},
				{"foreign", dst, one, foreign, orm.ErrInvalidDialect},
				{"nested foreign", dst, one, src.UnionAll(src.Where(orm.In("id", foreign))), orm.ErrInvalidDialect},
			} {
				t.Run(tc.name, func(t *testing.T) {
					sql, args, err := tc.target.BuildInsertSelect(tc.cols, tc.source)
					assertNoSQL(t, sql, args, err, tc.want)
				})
			}
			sql, args, err := dst.BuildInsertSelect([]string{"id", "ID"}, wide)
			if d.Name() == "postgres" {
				assertBuild(t, sql, args, err, `INSERT INTO "archive" ("id", "ID") SELECT "id", "note" FROM "items"`, nil)
				sql, args, err = dst.BuildInsertSelect([]string{strings.Repeat("a", 64)}, src)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
			} else {
				assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
				old := orm.New(mysql.Dialect{ServerVersion: "8.0.30"}).Table("archive")
				for _, set := range []*orm.Query{src.Intersect(src), src.ExceptAll(src)} {
					sql, args, err = old.BuildInsertSelect(one, set)
					assertNoSQL(t, sql, args, err, orm.ErrUnsupportedClause)
				}
			}
		})
	}
}

func FuzzInsertSelectBindings(f *testing.F) {
	f.Add("copy", "paid")
	f.Add("' ; -- ? $1 /*", "\" /* ? */ ; $99")
	f.Fuzz(func(t *testing.T, label, state string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			b := orm.New(d)
			src := b.Table("orders").SelectExpr(orm.Val(label), orm.Col("id")).Where(orm.Eq("state", state))
			sql, args, err := b.Table("archive").BuildInsertSelect([]string{"tag", "id"}, src)
			want := "INSERT INTO `archive` (`tag`, `id`) SELECT ?, `id` FROM `orders` WHERE `state` = ?"
			if d.Name() == "postgres" {
				want = `INSERT INTO "archive" ("tag", "id") SELECT $1, "id" FROM "orders" WHERE "state" = $2`
			}
			assertBuild(t, sql, args, err, want, []any{label, state})
		}
	})
}
