package mariadb

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func TestMariaDBCoreRenderingAndCapabilities(t *testing.T) {
	q := orm.New(Dialect{}).Table("users").Select("id", "name").Where(orm.Eq("name", "O'Reilly"))
	sqlText, args, err := q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if sqlText != "SELECT `id`, `name` FROM `users` WHERE `name` = ?" {
		t.Fatalf("SQL = %q", sqlText)
	}
	if len(args) != 1 || args[0] != "O'Reilly" {
		t.Fatalf("args = %#v", args)
	}
	insert, _, err := orm.New(Dialect{}).Table("users").Returning("id").BuildInsert(map[string]any{"name": "x"})
	if err != nil || insert != "INSERT INTO `users` (`name`) VALUES (?) RETURNING `id`" {
		t.Fatalf("insert returning = %q, %v", insert, err)
	}
	deleteSQL, _, err := orm.New(Dialect{}).Table("users").Where(orm.Eq("id", 1)).Returning("id").BuildDelete()
	if err != nil || deleteSQL != "DELETE FROM `users` WHERE `id` = ? RETURNING `id`" {
		t.Fatalf("delete returning = %q, %v", deleteSQL, err)
	}
	if _, _, err := orm.New(Dialect{}).Table("users").Where(orm.Eq("id", 1)).Returning("id").BuildUpdate(map[string]any{"name": "x"}); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("update returning error = %v", err)
	}
	replace, replaceArgs, err := orm.New(Dialect{}).Table("users").Returning("id", "name").BuildReplace(map[string]any{"id": 1, "name": "x"})
	if err != nil || replace != "REPLACE INTO `users` (`id`, `name`) VALUES (?, ?) RETURNING `id`, `name`" || len(replaceArgs) != 2 {
		t.Fatalf("replace returning = %q, %#v, %v", replace, replaceArgs, err)
	}
	if _, _, err := orm.New(mysql.Dialect{}).Table("users").BuildReplace(map[string]any{"id": 1}); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("mysql replace error = %v", err)
	}
}

func TestMariaDBUpsertAndLocking(t *testing.T) {
	upsert := orm.New(Dialect{}).Table("users").OnAnyConflict().DoUpdate(map[string]any{"name": orm.Incoming("name")})
	sqlText, _, err := upsert.BuildInsert(map[string]any{"id": 1, "name": "x"})
	if err != nil {
		t.Fatal(err)
	}
	want := "INSERT INTO `users` (`id`, `name`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `name` = VALUES(`name`)"
	if sqlText != want {
		t.Fatalf("upsert SQL = %q, want %q", sqlText, want)
	}
	lockSQL, _, err := orm.New(Dialect{}).Table("users").ForShare().BuildSelect()
	if err != nil || lockSQL != "SELECT * FROM `users` LOCK IN SHARE MODE" {
		t.Fatalf("share lock = %q, %v", lockSQL, err)
	}
	if _, _, err := orm.New(Dialect{}).Table("users").ForShare().NoWait().BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("shared NOWAIT error = %v", err)
	}
}

func TestMariaDBFetchPagination(t *testing.T) {
	sqlText, args, err := orm.New(Dialect{}).Table("users").Select("id").
		OrderBy("id", orm.Asc).Offset(2).Fetch(3).WithTies().BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT `id` FROM `users` ORDER BY `id` ASC OFFSET ? ROWS FETCH NEXT ? ROWS WITH TIES"
	if sqlText != want || len(args) != 2 || args[0] != 2 || args[1] != 3 {
		t.Fatalf("FETCH SQL=%q args=%#v, want %q", sqlText, args, want)
	}
	if _, _, err := orm.New(Dialect{}).Table("users").Fetch(3).WithTies().BuildSelect(); !errors.Is(err, orm.ErrInvalidPagination) {
		t.Fatalf("WITH TIES without ORDER BY error=%v", err)
	}
	if _, _, err := orm.New(Dialect{ServerVersion: "10.5.25"}).Table("users").OrderBy("id", orm.Asc).Fetch(3).BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("old FETCH version error=%v", err)
	}
}

func TestMariaDBVersionAndUnsupportedCapabilities(t *testing.T) {
	if err := (Dialect{ServerVersion: "10.2.44"}).ValidateIntersectExcept(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("old set operation version = %v", err)
	}
	if err := (Dialect{ServerVersion: "10.3.39"}).ValidateIntersectExcept(); err != nil {
		t.Fatal(err)
	}
	if err := (Dialect{ServerVersion: "8.0.36"}).ValidateIntersectExcept(); !errors.Is(err, orm.ErrInvalidDialect) {
		t.Fatalf("MySQL version accepted as MariaDB = %v", err)
	}
	if err := (Dialect{}).ValidateLateral(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("lateral error = %v", err)
	}
}

func TestMariaDBReturningRestrictions(t *testing.T) {
	joined := orm.New(Dialect{}).
		Table("users").
		DeleteUsing("accounts", "a", orm.Eq("users.id", orm.Col("a.user_id"))).
		Where(orm.Eq("users.id", 1)).
		Returning("id")
	if sqlText, args, err := joined.BuildDelete(); !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
		t.Fatalf("joined DELETE RETURNING = %q, %#v, %v", sqlText, args, err)
	}

	aggregate := orm.New(Dialect{}).Table("users").ReturningExpr(orm.Sum("id"))
	if sqlText, args, err := aggregate.BuildInsert(map[string]any{"name": "x"}); !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
		t.Fatalf("aggregate RETURNING = %q, %#v, %v", sqlText, args, err)
	}

	subquery := orm.New(Dialect{}).Table("users").ReturningExpr(
		orm.Scalar(orm.New(Dialect{}).Table("accounts").Select("id")),
	)
	if sqlText, args, err := subquery.BuildInsert(map[string]any{"name": "x"}); err != nil || sqlText != "INSERT INTO `users` (`name`) VALUES (?) RETURNING (SELECT `id` FROM `accounts`)" || len(args) != 1 || args[0] != "x" {
		t.Fatalf("subquery RETURNING = %q, %#v, %v", sqlText, args, err)
	}
}
