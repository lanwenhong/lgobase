package builder_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestDefaultValues(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			dst := b.Table("items")
			rows := []map[string]any{
				{"id": 1, "name": "bound", "count": orm.Default()},
				{"id": 2, "name": nil, "count": 0},
			}
			sql, args, err := dst.BuildInsert(rows...)
			want := "INSERT INTO `items` (`count`, `id`, `name`) VALUES (DEFAULT, ?, ?), (?, ?, ?)"
			if d.Name() == "postgres" {
				want = `INSERT INTO "items" ("count", "id", "name") VALUES (DEFAULT, $1, $2), ($3, $4, $5)`
			}
			assertBuild(t, sql, args, err, want, []any{1, "bound", 0, 2, nil})
			sql, args, err = dst.BuildInsert(map[string]any{"id": 3, "name": "omitted"})
			want = "INSERT INTO `items` (`id`, `name`) VALUES (?, ?)"
			if d.Name() == "postgres" {
				want = `INSERT INTO "items" ("id", "name") VALUES ($1, $2)`
			}
			assertBuild(t, sql, args, err, want, []any{3, "omitted"})
			sql, args, err = dst.Where(orm.Eq("id", 1)).BuildUpdate(map[string]any{"name": orm.Default(), "count": 0, "note": nil})
			want = "UPDATE `items` SET `count` = ?, `name` = DEFAULT, `note` = ? WHERE `id` = ?"
			if d.Name() == "postgres" {
				want = `UPDATE "items" SET "count" = $1, "name" = DEFAULT, "note" = $2 WHERE "id" = $3`
			}
			assertBuild(t, sql, args, err, want, []any{0, nil, 1})
			sql, args, err = dst.Where(orm.Eq("id", 1)).BuildUpdateExpr(map[string]any{"name": orm.Default()})
			want = "UPDATE `items` SET `name` = DEFAULT WHERE `id` = ?"
			if d.Name() == "postgres" {
				want = `UPDATE "items" SET "name" = DEFAULT WHERE "id" = $1`
			}
			assertBuild(t, sql, args, err, want, []any{1})
			up := dst.OnConflict("id").DoUpdate(map[string]any{"name": orm.Default()})
			if d.Name() == "mysql" {
				up = dst.OnAnyConflict().DoUpdate(map[string]any{"name": orm.Default()})
			}
			sql, args, err = up.BuildInsert(map[string]any{"id": 1, "name": "x"})
			want = "INSERT INTO `items` (`id`, `name`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `name` = DEFAULT"
			if d.Name() == "postgres" {
				want = `INSERT INTO "items" ("id", "name") VALUES ($1, $2) ON CONFLICT ("id") DO UPDATE SET "name" = DEFAULT`
			}
			assertBuild(t, sql, args, err, want, []any{1, "x"})
			sql, args, err = dst.BuildInsert(map[string]any{})
			if d.Name() == "mysql" {
				assertBuild(t, sql, args, err, "INSERT INTO `items` () VALUES ()", nil)
			} else {
				assertBuild(t, sql, args, err, `INSERT INTO "items" DEFAULT VALUES`, nil)
			}
		})
	}
}
