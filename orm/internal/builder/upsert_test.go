package builder_test

import (
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func upsertTarget(d orm.Dialect, q *orm.Query) orm.ConflictTarget {
	if d.Name() == "mysql" {
		return q.OnAnyConflict()
	}
	return q.OnConflict("id")
}

func TestUpsert(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			b := orm.New(d)
			dst := b.Table("app.report")
			keys := []string{"uid", "day"}
			target := dst.OnConflict(keys...)
			if d.Name() == "mysql" {
				target = dst.OnAnyConflict()
			}
			changes := map[string]any{"amount": orm.Incoming("amount"), "flag": false, "note": "EXCLUDED.note"}
			up := target.DoUpdate(changes)
			keys[0] = "changed"
			changes["amount"] = 42
			delete(changes, "note")
			a := map[string]any{"uid": 1, "day": 14, "amount": 0}
			c := map[string]any{"amount": nil, "uid": 2, "day": 14}
			want := "INSERT INTO `app`.`report` (`amount`, `day`, `uid`) VALUES (?, ?, ?), (?, ?, ?) AS `_orm_new` ON DUPLICATE KEY UPDATE `amount` = `_orm_new`.`amount`, `flag` = ?, `note` = ?"
			if d.Name() == "postgres" {
				want = `INSERT INTO "app"."report" ("amount", "day", "uid") VALUES ($1, $2, $3), ($4, $5, $6) ON CONFLICT ("uid", "day") DO UPDATE SET "amount" = EXCLUDED."amount", "flag" = $7, "note" = $8`
			}
			for range 2 {
				sql, args, err := up.BuildInsert(a, c)
				assertBuild(t, sql, args, err, want, []any{0, 14, 1, nil, 14, 2, false, "EXCLUDED.note"})
			}
			ids := b.Table("users").Select("id").Where(orm.Eq("region", "east"))
			src := b.Table("orders").SelectExpr(orm.Col("user_id"), orm.Val(14), orm.Sum("value")).
				Where(orm.In("user_id", ids)).GroupBy("user_id").Limit(3)
			sql, args, err := up.BuildInsertSelect([]string{"uid", "day", "amount"}, src)
			want = "INSERT INTO `app`.`report` (`uid`, `day`, `amount`) SELECT * FROM (SELECT `user_id`, ?, SUM(`value`) FROM `orders` WHERE `user_id` IN (SELECT `id` FROM `users` WHERE `region` = ?) GROUP BY `user_id` LIMIT ?) AS `_orm_new` (`uid`, `day`, `amount`) ON DUPLICATE KEY UPDATE `amount` = `_orm_new`.`amount`, `flag` = ?, `note` = ?"
			if d.Name() == "postgres" {
				want = `INSERT INTO "app"."report" ("uid", "day", "amount") SELECT "user_id", $1, SUM("value") FROM "orders" WHERE "user_id" IN (SELECT "id" FROM "users" WHERE "region" = $2) GROUP BY "user_id" LIMIT $3 ON CONFLICT ("uid", "day") DO UPDATE SET "amount" = EXCLUDED."amount", "flag" = $4, "note" = $5`
			}
			assertBuild(t, sql, args, err, want, []any{14, "east", 3, false, "EXCLUDED.note"})
			sql, args, err = dst.BuildInsert(a)
			want = "INSERT INTO `app`.`report` (`amount`, `day`, `uid`) VALUES (?, ?, ?)"
			if d.Name() == "postgres" {
				want = `INSERT INTO "app"."report" ("amount", "day", "uid") VALUES ($1, $2, $3)`
			}
			assertBuild(t, sql, args, err, want, []any{0, 14, 1})
		})
	}
}

func TestUpsertDialectRules(t *testing.T) {
	row := map[string]any{"id": 1}
	pg := orm.New(postgres.Dialect{}).Table("excluded")
	my := orm.New(mysql.Dialect{ServerVersion: "8.0.19"}).Table("app._orm_new")
	sql, args, err := pg.OnConflict("id").DoUpdate(map[string]any{"copy": orm.Incoming("id")}).BuildInsert(row)
	assertBuild(t, sql, args, err, `INSERT INTO "excluded" AS "_orm_target" ("id") VALUES ($1) ON CONFLICT ("id") DO UPDATE SET "copy" = EXCLUDED."id"`, []any{1})
	sql, args, err = my.OnAnyConflict().DoUpdate(map[string]any{"copy": orm.Incoming("ID")}).BuildInsert(row)
	assertBuild(t, sql, args, err, "INSERT INTO `app`.`_orm_new` (`id`) VALUES (?) AS `_orm_new_row` ON DUPLICATE KEY UPDATE `copy` = `_orm_new_row`.`ID`", []any{1})
	sql, args, err = my.OnAnyConflict().KeepExisting("id").BuildInsert(row)
	assertBuild(t, sql, args, err, "INSERT INTO `app`.`_orm_new` (`id`) VALUES (?) ON DUPLICATE KEY UPDATE `id` = `_orm_new`.`id`", []any{1})
	pg = pg.Table("items")
	sql, args, err = pg.OnAnyConflict().DoNothing().BuildInsert(row)
	assertBuild(t, sql, args, err, `INSERT INTO "items" ("id") VALUES ($1) ON CONFLICT DO NOTHING`, []any{1})
	sql, args, err = pg.OnConflict("id").DoNothing().BuildInsert(row)
	assertBuild(t, sql, args, err, `INSERT INTO "items" ("id") VALUES ($1) ON CONFLICT ("id") DO NOTHING`, []any{1})
	old := orm.New(mysql.Dialect{ServerVersion: "8.0.18"}).Table("items")
	sql, args, err = old.OnAnyConflict().DoUpdate(map[string]any{"n": 0}).BuildInsert(row)
	assertBuild(t, sql, args, err, "INSERT INTO `items` (`id`) VALUES (?) ON DUPLICATE KEY UPDATE `n` = ?", []any{1, 0})
	for _, tc := range []struct {
		up   orm.Upsert
		want error
	}{
		{my.OnConflict("id").DoUpdate(row), orm.ErrUnsupportedClause},
		{my.OnAnyConflict().DoNothing(), orm.ErrUnsupportedClause},
		{my.OnAnyConflict().KeepExisting("id; --"), orm.ErrInvalidIdentifier},
		{my.OnAnyConflict().DoUpdate(map[string]any{"n": 1, "N": 2}), orm.ErrInvalidValues},
		{pg.OnAnyConflict().DoUpdate(row), orm.ErrUnsupportedClause},
		{pg.OnAnyConflict().KeepExisting("id"), orm.ErrUnsupportedClause},
		{pg.OnConflict(strings.Repeat("x", 64)).DoNothing(), orm.ErrInvalidIdentifier},
		{pg.OnConflict("id").DoUpdate(map[string]any{"n": orm.Incoming("ID")}), orm.ErrInvalidValues},
		{old.OnAnyConflict().DoUpdate(map[string]any{"n": orm.Incoming("id")}), orm.ErrUnsupportedClause},
		{orm.New(basicDialect{postgres.Dialect{}}).Table("t").OnAnyConflict().DoNothing(), orm.ErrUnsupportedClause},
	} {
		sql, args, err := tc.up.BuildInsert(row)
		assertNoSQL(t, sql, args, err, tc.want)
	}
}

func TestUpsertValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			dst := orm.New(d).Table("items")
			target := upsertTarget(d, dst)
			row := map[string]any{"id": 1}
			for _, tc := range []struct {
				up   orm.Upsert
				want error
			}{
				{dst.OnConflict().DoNothing(), orm.ErrInvalidValues},
				{dst.OnConflict("id", "id").DoNothing(), orm.ErrInvalidValues},
				{dst.OnConflict("id) DO NOTHING --").DoNothing(), orm.ErrInvalidIdentifier},
				{target.DoUpdate(nil), orm.ErrInvalidValues},
				{target.DoUpdate(map[string]any{"bad.name": 1}), orm.ErrInvalidIdentifier},
				{target.DoUpdate(map[string]any{"n": orm.Incoming("a;--")}), orm.ErrInvalidIdentifier},
				{target.DoUpdate(map[string]any{"n": orm.Incoming("unknown")}), orm.ErrInvalidValues},
				{target.DoUpdate(map[string]any{"a": 1, "n": orm.Col("note")}), orm.ErrInvalidValues},
				{target.DoUpdate(map[string]any{"n": dst}), orm.ErrInvalidValues},
				{upsertTarget(d, dst.Where(orm.Eq("id", 1))).DoUpdate(row), orm.ErrUnsupportedClause},
			} {
				sql, args, err := tc.up.BuildInsert(row)
				assertNoSQL(t, sql, args, err, tc.want)
			}
			up := target.DoUpdate(map[string]any{"note": nil})
			for _, rows := range [][]map[string]any{nil, {row, {"other": 2}}, {{"id": orm.Incoming("id")}}} {
				sql, args, err := up.BuildInsert(rows...)
				assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			}
			sql, args, err := dst.BuildInsert(map[string]any{"id": orm.Incoming("id")})
			assertNoSQL(t, sql, args, err, orm.ErrInvalidValues)
			sql, args, err = up.BuildInsertSelect([]string{"id"}, dst.Select("id", "note"))
			assertNoSQL(t, sql, args, err, orm.ErrInvalidSubquery)
			foreign := orm.New(colonDialect{}).Table("other").Select("id")
			src := dst.Select("id").Where(orm.Eq("uid", 7))
			sql, args, err = up.BuildInsertSelect([]string{"id"}, src.UnionAll(src.Where(orm.In("id", foreign))))
			assertNoSQL(t, sql, args, err, orm.ErrInvalidDialect)
			sql, args, err = up.BuildInsertSelect([]string{"id"}, src.Where(orm.NotIn("id", nil)))
			assertNoSQL(t, sql, args, err, orm.ErrInvalidCondition)
		})
	}
}

func FuzzUpsertBindings(f *testing.F) {
	f.Add("normal", "revised")
	f.Add("'; -- $1 ?", "/* ? */ \" $2 ;")
	f.Fuzz(func(t *testing.T, initial, updated string) {
		for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
			q := orm.New(d).Table("items")
			up := upsertTarget(d, q).DoUpdate(map[string]any{"note": updated, "copy": orm.Incoming("note")})
			sql, args, err := up.BuildInsert(map[string]any{"id": 1, "note": initial})
			want := "INSERT INTO `items` (`id`, `note`) VALUES (?, ?) AS `_orm_new` ON DUPLICATE KEY UPDATE `copy` = `_orm_new`.`note`, `note` = ?"
			if d.Name() == "postgres" {
				want = `INSERT INTO "items" ("id", "note") VALUES ($1, $2) ON CONFLICT ("id") DO UPDATE SET "copy" = EXCLUDED."note", "note" = $3`
			}
			assertBuild(t, sql, args, err, want, []any{1, initial, updated})
		}
	})
}
