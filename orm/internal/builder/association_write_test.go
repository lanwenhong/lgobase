package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestAssociationUpdate(t *testing.T) {
	for _, d := range []orm.Dialect{postgres.Dialect{}, mysql.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("users").As("u").
				UpdateFrom("orders", "o", orm.Eq("o.uid", orm.Col("u.id"))).
				Where(orm.Eq("u.id", 7))
			sql, args, err := q.BuildUpdate(map[string]any{"status": "paid"})
			want := `UPDATE "users" AS "u" SET "status" = $1 FROM "orders" AS "o" WHERE ("o"."uid" = "u"."id" AND "u"."id" = $2)`
			if d.Name() == "mysql" {
				want = "UPDATE `users` AS `u` INNER JOIN `orders` AS `o` ON `o`.`uid` = `u`.`id` SET `u`.`status` = ? WHERE `u`.`id` = ?"
			}
			assertBuild(t, sql, args, err, want, []any{"paid", 7})
		})
	}
}

func TestAssociationDelete(t *testing.T) {
	for _, d := range []orm.Dialect{postgres.Dialect{}, mysql.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("users").As("u").
				DeleteUsing("orders", "o", orm.Eq("o.uid", orm.Col("u.id"))).
				Where(orm.Eq("u.id", 7))
			sql, args, err := q.BuildDelete()
			want := `DELETE FROM "users" AS "u" USING "orders" AS "o" WHERE ("o"."uid" = "u"."id" AND "u"."id" = $1)`
			if d.Name() == "mysql" {
				want = "DELETE `u` FROM `users` AS `u` INNER JOIN `orders` AS `o` ON `o`.`uid` = `u`.`id` WHERE `u`.`id` = ?"
			}
			assertBuild(t, sql, args, err, want, []any{7})
		})
	}
}

func TestAssociationBindingOrderAndMultipleSources(t *testing.T) {
	pg := orm.New(postgres.Dialect{}).Table("users").As("u").
		UpdateFrom("orders", "o", orm.And(orm.Eq("o.state", "paid"), orm.Eq("o.uid", orm.Col("u.id")))).
		UpdateFrom("regions", "r", orm.Eq("r.id", orm.Col("u.region_id"))).
		Where(orm.Eq("u.kind", "customer"))
	sql, args, err := pg.BuildUpdate(map[string]any{"status": "ready"})
	assertBuild(t, sql, args, err, `UPDATE "users" AS "u" SET "status" = $1 FROM "orders" AS "o", "regions" AS "r" WHERE (("o"."state" = $2 AND "o"."uid" = "u"."id") AND "r"."id" = "u"."region_id" AND "u"."kind" = $3)`, []any{"ready", "paid", "customer"})

	my := orm.New(mysql.Dialect{}).Table("users").
		UpdateFrom("orders", "o", orm.Eq("o.state", "paid")).
		Where(orm.Eq("users.kind", "customer"))
	sql, args, err = my.BuildUpdate(map[string]any{"status": "ready"})
	assertBuild(t, sql, args, err, "UPDATE `users` INNER JOIN `orders` AS `o` ON `o`.`state` = ? SET `status` = ? WHERE `users`.`kind` = ?", []any{"paid", "ready", "customer"})

	del := orm.New(postgres.Dialect{}).Table("users").As("u").
		DeleteUsing("orders", "o", orm.Eq("o.state", "paid")).
		Where(orm.Eq("u.kind", "customer"))
	sql, args, err = del.BuildDelete()
	assertBuild(t, sql, args, err, `DELETE FROM "users" AS "u" USING "orders" AS "o" WHERE ("o"."state" = $1 AND "u"."kind" = $2)`, []any{"paid", "customer"})
}

func TestAssociationSubquerySource(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	sub := db.Table("orders").Select("uid").Where(orm.Eq("state", "paid"))
	q := db.Table("users").As("u").UpdateFrom(sub, "o", orm.Eq("o.uid", orm.Col("u.id"))).Where(orm.Eq("u.id", 7))
	sql, args, err := q.BuildUpdate(map[string]any{"status": "paid"})
	assertBuild(t, sql, args, err, `UPDATE "users" AS "u" SET "status" = $1 FROM (SELECT "uid" FROM "orders" WHERE "state" = $2) AS "o" WHERE ("o"."uid" = "u"."id" AND "u"."id" = $3)`, []any{"paid", "paid", 7})
}

func TestAssociationWriteSafetyAndImmutability(t *testing.T) {
	db := orm.New(postgres.Dialect{})
	base := db.Table("users").As("u")
	joined := base.UpdateFrom("orders", "o", orm.Eq("o.uid", orm.Col("u.id")))
	if _, _, err := joined.BuildUpdate(map[string]any{"status": "paid"}); err != orm.ErrMissingWhere {
		t.Fatalf("missing WHERE: %v", err)
	}
	if _, _, err := joined.AllowGlobalWrite().BuildUpdate(map[string]any{"status": "paid"}); err != nil {
		t.Fatalf("allow global write: %v", err)
	}
	if _, _, err := db.Table("users").BuildUpdate(map[string]any{"status": "paid"}); err != orm.ErrMissingWhere {
		t.Fatalf("parent changed: %v", err)
	}
	if _, _, err := base.UpdateFrom("orders", "o").Where(orm.Eq("u.id", 1)).BuildUpdate(map[string]any{"status": "paid"}); err == nil {
		t.Fatal("missing association ON was accepted")
	}
	if _, _, err := base.UpdateFrom("orders", "o", orm.Eq("o.uid", orm.Col("u.id"))).BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("joined write SELECT: %v", err)
	}
	if _, _, err := base.DeleteUsing("orders", "o", orm.Eq("o.uid", orm.Col("u.id"))).Where(orm.Eq("u.id", 1)).BuildUpdate(map[string]any{"status": "paid"}); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("mixed update: %v", err)
	}
	if _, _, err := base.UpdateFrom("orders", "o", orm.Eq("o.uid", orm.Col("u.id"))).Where(orm.Eq("u.id", 1)).BuildDelete(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("mixed delete: %v", err)
	}
}
