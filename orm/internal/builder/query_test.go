package builder_test

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestBuildSelect(t *testing.T) {
	my := orm.New(mysql.Dialect{})
	pg := orm.New(postgres.Dialect{})
	tests := []struct {
		name  string
		query *orm.Query
		sql   string
		args  []any
	}{
		{"default columns", my.Table("users"), "SELECT * FROM `users`", nil},
		{"qualified identifiers", my.Table("app.users").As("u").Select("u.id", "u.*"), "SELECT `u`.`id`, `u`.* FROM `app`.`users` AS `u`", nil},
		{"reserved identifier", pg.Table("order").Select("select"), `SELECT "select" FROM "order"`, nil},
		{"select replacement", my.Table("users").Select("id").Select("name"), "SELECT `name` FROM `users`", nil},
		{"distinct", my.Table("users").Select("role").Distinct(), "SELECT DISTINCT `role` FROM `users`", nil},
		{"mysql paging", my.Table("users").Select("id", "name").Where(orm.Eq("status", 1)).OrderBy("id", orm.Desc).Limit(20).Offset(40), "SELECT `id`, `name` FROM `users` WHERE `status` = ? ORDER BY `id` DESC LIMIT ? OFFSET ?", []any{1, 20, 40}},
		{"postgres paging", pg.Table("users").Select("id").Where(orm.Eq("status", 1)).OrderBy("id", orm.Asc).Limit(20).Offset(40), `SELECT "id" FROM "users" WHERE "status" = $1 ORDER BY "id" ASC LIMIT $2 OFFSET $3`, []any{1, 20, 40}},
		{"zero limit", my.Table("users").Limit(0), "SELECT * FROM `users` LIMIT ?", []any{0}},
		{"zero offset", pg.Table("users").Offset(0), `SELECT * FROM "users" OFFSET $1`, []any{0}},
		{"mysql offset only", my.Table("users").Offset(5), "SELECT * FROM `users` LIMIT 18446744073709551615 OFFSET ?", []any{5}},
		{"postgres offset only", pg.Table("users").Offset(5), `SELECT * FROM "users" OFFSET $1`, []any{5}},
		{"paging replacement", my.Table("users").Limit(10).Limit(2).Offset(8).Offset(1), "SELECT * FROM `users` LIMIT ? OFFSET ?", []any{2, 1}},
		{"multiple orderings", my.Table("users").OrderBy("name", orm.Asc).OrderBy("id", orm.Desc), "SELECT * FROM `users` ORDER BY `name` ASC, `id` DESC", nil},
		{"nested conditions", pg.Table("users").Where(orm.Eq("status", 1), orm.Or(orm.Gte("age", 18), orm.Eq("role", "admin"))), `SELECT * FROM "users" WHERE ("status" = $1 AND ("age" >= $2 OR "role" = $3))`, []any{1, 18, "admin"}},
		{"successive where", my.Table("users").Where(orm.Eq("status", 1)).Where(orm.Lt("age", 18)), "SELECT * FROM `users` WHERE (`status` = ? AND `age` < ?)", []any{1, 18}},
		{"null comparison", pg.Table("users").Where(orm.Eq("deleted_at", nil), orm.Ne("name", nil)), `SELECT * FROM "users" WHERE ("deleted_at" IS NULL AND "name" IS NOT NULL)`, nil},
		{"in list", pg.Table("users").Where(orm.In("id", []int64{10, 20})).Limit(1), `SELECT * FROM "users" WHERE "id" IN ($1, $2) LIMIT $3`, []any{int64(10), int64(20), 1}},
		{"in array", my.Table("users").Where(orm.In("id", [2]int{1, 2})), "SELECT * FROM `users` WHERE `id` IN (?, ?)", []any{1, 2}},
		{"empty in", my.Table("users").Where(orm.In("id", []int{})), "SELECT * FROM `users` WHERE 1 = 0", nil},
		{"nil in", my.Table("users").Where(orm.In("id", nil)), "SELECT * FROM `users` WHERE 1 = 0", nil},
		{"in with null", pg.Table("users").Where(orm.In("id", []any{1, nil})), `SELECT * FROM "users" WHERE "id" IN ($1, $2)`, []any{1, nil}},
		{"large number", my.Table("users").Where(orm.Eq("id", uint64(18446744073709551615))), "SELECT * FROM `users` WHERE `id` = ?", []any{uint64(18446744073709551615)}},
		{"parameter is not sql", my.Table("users").Where(orm.Eq("name", "x' OR 1=1; -- ? $1")), "SELECT * FROM `users` WHERE `name` = ?", []any{"x' OR 1=1; -- ? $1"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertSQL(t, test.query, test.sql, test.args)
		})
	}
}

func TestComparisonOperators(t *testing.T) {
	for _, test := range []struct {
		name      string
		condition orm.Condition
		operator  string
		value     any
	}{
		{"eq", orm.Eq("age", 18), "=", 18},
		{"ne", orm.Ne("age", 18), "<>", 18},
		{"gt", orm.Gt("age", 18), ">", 18},
		{"gte", orm.Gte("age", 18), ">=", 18},
		{"lt", orm.Lt("age", 18), "<", 18},
		{"lte", orm.Lte("age", 18), "<=", 18},
		{"like", orm.Like("age", "%18_"), "LIKE", "%18_"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertSQL(t, orm.New(mysql.Dialect{}).Table("users").Where(test.condition),
				"SELECT * FROM `users` WHERE `age` "+test.operator+" ?", []any{test.value})
			assertSQL(t, orm.New(postgres.Dialect{}).Table("users").Where(test.condition),
				`SELECT * FROM "users" WHERE "age" `+test.operator+" $1", []any{test.value})
		})
	}
}

func TestBuildWrites(t *testing.T) {
	t.Run("batch insert sorted columns", func(t *testing.T) {
		q := orm.New(postgres.Dialect{}).Table("users")
		sql, args, err := q.BuildInsert(
			map[string]any{"name": "Alice", "id": 1},
			map[string]any{"id": 2, "name": "Bob"})
		assertBuild(t, sql, args, err, `INSERT INTO "users" ("id", "name") VALUES ($1, $2), ($3, $4)`, []any{1, "Alice", 2, "Bob"})
	})
	t.Run("insert explicit zero and null", func(t *testing.T) {
		sql, args, err := orm.New(mysql.Dialect{}).Table("users").BuildInsert(map[string]any{"active": false, "name": "", "count": 0, "deleted_at": nil})
		assertBuild(t, sql, args, err, "INSERT INTO `users` (`active`, `count`, `deleted_at`, `name`) VALUES (?, ?, ?, ?)", []any{false, 0, nil, ""})
	})
	t.Run("update assignment and predicate parameter sequence", func(t *testing.T) {
		sql, args, err := orm.New(postgres.Dialect{}).Table("users").Where(orm.Eq("id", int64(99))).BuildUpdate(map[string]any{"enabled": false, "count": 0})
		assertBuild(t, sql, args, err, `UPDATE "users" SET "count" = $1, "enabled" = $2 WHERE "id" = $3`, []any{0, false, int64(99)})
	})
	t.Run("delete nested conditions", func(t *testing.T) {
		sql, args, err := orm.New(mysql.Dialect{}).Table("users").Where(orm.Eq("status", 0), orm.IsNull("deleted_at")).BuildDelete()
		assertBuild(t, sql, args, err, "DELETE FROM `users` WHERE (`status` = ? AND `deleted_at` IS NULL)", []any{0})
	})
	t.Run("empty IN safely affects no rows", func(t *testing.T) {
		sql, args, err := orm.New(postgres.Dialect{}).Table("users").Where(orm.In("id", []int{})).BuildUpdate(map[string]any{"enabled": false})
		assertBuild(t, sql, args, err, `UPDATE "users" SET "enabled" = $1 WHERE 1 = 0`, []any{false})
	})
	t.Run("explicit global writes", func(t *testing.T) {
		base := orm.New(mysql.Dialect{}).Table("users")
		sql, args, err := base.AllowGlobalWrite().BuildDelete()
		assertBuild(t, sql, args, err, "DELETE FROM `users`", nil)
		sql, args, err = base.AllowGlobalWrite().BuildUpdate(map[string]any{"enabled": false})
		assertBuild(t, sql, args, err, "UPDATE `users` SET `enabled` = ?", []any{false})
		if _, _, err := base.BuildDelete(); !errors.Is(err, orm.ErrMissingWhere) {
			t.Fatalf("global write permission escaped into parent: %v", err)
		}
	})
	t.Run("stable map ordering on repeated builds", func(t *testing.T) {
		q := orm.New(mysql.Dialect{}).Table("users").Where(orm.Eq("id", 1))
		for range 50 {
			sql, args, err := q.BuildUpdate(map[string]any{"z": nil, "a": "", "b": false})
			assertBuild(t, sql, args, err, "UPDATE `users` SET `a` = ?, `b` = ?, `z` = ? WHERE `id` = ?", []any{"", false, nil, 1})
		}
	})
}

func TestValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) { testValidation(t, d) })
	}
}

func testValidation(t *testing.T, d orm.Dialect) {
	base := orm.New(d).Table("users")
	update := func(q *orm.Query) func() (string, []any, error) {
		return func() (string, []any, error) { return q.BuildUpdate(map[string]any{"active": false}) }
	}
	insert := func(q *orm.Query, rows ...map[string]any) func() (string, []any, error) {
		return func() (string, []any, error) { return q.BuildInsert(rows...) }
	}
	var nilDialect *mysql.Dialect
	var nilQuery *orm.Query
	var zeroQuery orm.Query
	for _, test := range []struct {
		name  string
		build func() (string, []any, error)
		err   error
	}{
		{"nil dialect", orm.New(nil).Table("users").BuildSelect, orm.ErrInvalidDialect},
		{"typed nil dialect", orm.New(nilDialect).Table("users").BuildSelect, orm.ErrInvalidDialect},
		{"nil query", nilQuery.BuildSelect, orm.ErrInvalidDialect},
		{"nil query chain", nilQuery.Table("users").BuildSelect, orm.ErrInvalidDialect},
		{"zero query", zeroQuery.BuildSelect, orm.ErrInvalidDialect},
		{"missing table", orm.New(d).BuildSelect, orm.ErrMissingTable},
		{"empty table", base.Table("").BuildSelect, orm.ErrMissingTable},
		{"invalid table", base.Table("users; DROP TABLE users").BuildSelect, orm.ErrInvalidIdentifier},
		{"quoted table", base.Table("`users`").BuildSelect, orm.ErrInvalidIdentifier},
		{"table whitespace", base.Table("users u").BuildSelect, orm.ErrInvalidIdentifier},
		{"empty name part", base.Table("app..users").BuildSelect, orm.ErrInvalidIdentifier},
		{"star table", base.Table("*").BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid alias", base.As("u;--").BuildSelect, orm.ErrInvalidIdentifier},
		{"empty alias", base.As("").BuildSelect, orm.ErrInvalidIdentifier},
		{"alias path", base.As("app.u").BuildSelect, orm.ErrInvalidIdentifier},
		{"empty select", base.Select().BuildSelect, orm.ErrInvalidIdentifier},
		{"function select", base.Select("COUNT(*)").BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid wildcard", base.Select("*.id").BuildSelect, orm.ErrInvalidIdentifier},
		{"column injection", base.Select("id, (SELECT password FROM users)").BuildSelect, orm.ErrInvalidIdentifier},
		{"order injection", base.OrderBy("id DESC;--", orm.Asc).BuildSelect, orm.ErrInvalidIdentifier},
		{"direction injection", base.OrderBy("id", orm.Direction("DESC;--")).BuildSelect, orm.ErrInvalidDirection},
		{"negative limit", base.Limit(-1).BuildSelect, orm.ErrInvalidPagination},
		{"negative offset", base.Offset(-1).BuildSelect, orm.ErrInvalidPagination},
		{"invalid step stays an error", base.Limit(-1).Limit(1).BuildSelect, orm.ErrInvalidPagination},
		{"invalid table stays an error", base.Table("users;--").Table("users").BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid selection stays an error", base.Select("id;--").Select("id").BuildSelect, orm.ErrInvalidIdentifier},
		{"empty where", base.Where().BuildSelect, orm.ErrInvalidCondition},
		{"zero condition", base.Where(orm.Condition{}).BuildSelect, orm.ErrInvalidCondition},
		{"empty and", base.Where(orm.And()).BuildSelect, orm.ErrInvalidCondition},
		{"empty or", base.Where(orm.Or()).BuildSelect, orm.ErrInvalidCondition},
		{"nested invalid condition", base.Where(orm.Or(orm.Eq("id", 1), orm.In("id", 2))).BuildSelect, orm.ErrInvalidCondition},
		{"null ordered comparison", base.Where(orm.Gt("age", nil)).BuildSelect, orm.ErrInvalidCondition},
		{"invalid not-null identifier", base.Where(orm.IsNotNull("id;--")).BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid where identifier", base.Where(orm.Eq("id OR 1=1", 1)).BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid null identifier", base.Where(orm.IsNull("id;--")).BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid empty in identifier", base.Where(orm.In("id;--", []int{})).BuildSelect, orm.ErrInvalidIdentifier},
		{"invalid populated in identifier", base.Where(orm.In("id;--", []int{1})).BuildSelect, orm.ErrInvalidIdentifier},
		{"delete missing where", base.BuildDelete, orm.ErrMissingWhere},
		{"update missing where", update(base), orm.ErrMissingWhere},
		{"empty insert", insert(base), orm.ErrInvalidValues},
		{"empty insert row", insert(base, nil), nil},
		{"different column names", insert(base, map[string]any{"id": 1}, map[string]any{"name": "Alice"}), orm.ErrInvalidValues},
		{"different column counts", insert(base, map[string]any{"id": 1}, map[string]any{"id": 2, "name": "Bob"}), orm.ErrInvalidValues},
		{"write column injection", insert(base, map[string]any{"id) VALUES (1);--": 1}), orm.ErrInvalidIdentifier},
		{"qualified write column", insert(base, map[string]any{"users.id": 1}), orm.ErrInvalidIdentifier},
		{"where on insert", insert(base.Where(orm.Eq("id", 1)), map[string]any{"id": 1}), orm.ErrUnsupportedClause},
		{"select on write", update(base.Select("id").AllowGlobalWrite()), orm.ErrUnsupportedClause},
		{"alias on write", update(base.As("u").AllowGlobalWrite()), orm.ErrUnsupportedClause},
		{"order on write", update(base.OrderBy("id", orm.Asc).AllowGlobalWrite()), orm.ErrUnsupportedClause},
		{"limit on write", base.Limit(1).AllowGlobalWrite().BuildDelete, orm.ErrUnsupportedClause},
		{"offset on write", base.Offset(1).AllowGlobalWrite().BuildDelete, orm.ErrUnsupportedClause},
		{"distinct on write", base.Distinct().AllowGlobalWrite().BuildDelete, orm.ErrUnsupportedClause},
	} {
		t.Run(test.name, func(t *testing.T) {
			sql, args, err := test.build()
			if test.err == nil {
				if err != nil || sql == "" || args != nil {
					t.Fatalf("want successful default insert; got %q %#v %v", sql, args, err)
				}
				return
			}
			if !errors.Is(err, test.err) || sql != "" || args != nil {
				t.Fatalf("want %v with no partial SQL/args; got %q %#v %v", test.err, sql, args, err)
			}
		})
	}
	t.Run("empty update values", func(t *testing.T) {
		_, _, err := base.Where(orm.Eq("id", 1)).BuildUpdate(nil)
		if !errors.Is(err, orm.ErrInvalidValues) {
			t.Fatal(err)
		}
	})
}

func TestQueryBranchesAndInputContainersAreIndependent(t *testing.T) {
	columns := []string{"id", "name"}
	ids := []int{10, 20}
	conditions := []orm.Condition{orm.In("id", ids), orm.IsNull("deleted_at")}
	base := orm.New(mysql.Dialect{}).Table("users").Select(columns...).Where(conditions...).OrderBy("name", orm.Asc)
	columns[0] = "password"
	ids[0] = 999
	conditions[0] = orm.Eq("id", -1)
	first := base.Where(orm.Eq("status", 1)).OrderBy("id", orm.Desc).Limit(10)
	second := base.Where(orm.Eq("status", 2)).OrderBy("age", orm.Asc).Limit(2)
	assertSQL(t, first, "SELECT `id`, `name` FROM `users` WHERE ((`id` IN (?, ?) AND `deleted_at` IS NULL) AND `status` = ?) ORDER BY `name` ASC, `id` DESC LIMIT ?", []any{10, 20, 1, 10})
	assertSQL(t, second, "SELECT `id`, `name` FROM `users` WHERE ((`id` IN (?, ?) AND `deleted_at` IS NULL) AND `status` = ?) ORDER BY `name` ASC, `age` ASC LIMIT ?", []any{10, 20, 2, 2})
	want := "SELECT `id`, `name` FROM `users` WHERE (`id` IN (?, ?) AND `deleted_at` IS NULL) ORDER BY `name` ASC"
	_, args, err := base.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	args[0] = "changed by caller"
	assertSQL(t, base, want, []any{10, 20})
	// Even chains with spare slice capacity must not share appendable order state.
	base = base.OrderBy("id", orm.Asc).OrderBy("age", orm.Asc)
	a := base.OrderBy("a", orm.Asc)
	b := base.OrderBy("b", orm.Desc)
	as, _, _ := a.BuildSelect()
	bs, _, _ := b.BuildSelect()
	if !strings.HasSuffix(as, ", `a` ASC") || !strings.HasSuffix(bs, ", `b` DESC") {
		t.Fatalf("order branches interfered: %s / %s", as, bs)
	}
}

func TestConcurrentReuseAndCompilation(t *testing.T) {
	base := orm.New(postgres.Dialect{}).Table("users").Select("id").Where(orm.Eq("status", 1)).OrderBy("id", orm.Desc)
	var wg sync.WaitGroup
	for worker := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				sql, args, err := base.Where(orm.Eq("id", worker)).Limit(1).BuildSelect()
				if err != nil || sql != `SELECT "id" FROM "users" WHERE ("status" = $1 AND "id" = $2) ORDER BY "id" DESC LIMIT $3` || !reflect.DeepEqual(args, []any{1, worker, 1}) {
					t.Errorf("worker %d: %s %#v %v", worker, sql, args, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	assertSQL(t, base, `SELECT "id" FROM "users" WHERE "status" = $1 ORDER BY "id" DESC`, []any{1})
}

type failingDialect struct{ mysql.Dialect }

func (failingDialect) BuildPagination(orm.Pagination, func(any) string) (string, error) {
	return "", orm.ErrUnsupportedClause
}

func TestDialectExtension(t *testing.T) {
	assertSQL(t, orm.New(colonDialect{}).Table("users").Where(orm.Eq("id", 1)).Limit(2),
		"SELECT * FROM `users` WHERE `id` = :1 LIMIT :2", []any{1, 2})
	sql, args, err := orm.New(failingDialect{}).Table("users").Where(orm.Eq("id", 1)).BuildSelect()
	if !errors.Is(err, orm.ErrUnsupportedClause) || sql != "" || args != nil {
		t.Fatalf("dialect failure leaked partial SQL: %q %#v %v", sql, args, err)
	}
	for _, dialect := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		if dialect.Name() == "" {
			t.Fatal("missing dialect name")
		}
		for _, page := range []orm.Pagination{{HasLimit: true, Limit: -1}, {HasOffset: true, Offset: -1}} {
			_, err := dialect.BuildPagination(page, func(any) string { t.Fatal("invalid paging must not bind"); return "" })
			if !errors.Is(err, orm.ErrInvalidPagination) {
				t.Fatal(err)
			}
		}
	}
}

func FuzzBoundValuesStayOutOfSQL(f *testing.F) {
	for _, seed := range []string{"Alice", "x' OR 1=1 --", "? $1 \x00", "中文", ""} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		for _, tc := range []struct {
			d    orm.Dialect
			want string
		}{
			{mysql.Dialect{}, "SELECT DISTINCT `u`.`id` FROM `app`.`users` AS `u` WHERE (`u`.`name` = ? AND (`u`.`name` LIKE ? OR `u`.`name` IN (?, ?))) ORDER BY `u`.`id` DESC LIMIT ? OFFSET ?"},
			{postgres.Dialect{}, `SELECT DISTINCT "u"."id" FROM "app"."users" AS "u" WHERE ("u"."name" = $1 AND ("u"."name" LIKE $2 OR "u"."name" IN ($3, $4))) ORDER BY "u"."id" DESC LIMIT $5 OFFSET $6`},
		} {
			q := orm.New(tc.d).Table("app.users").As("u").Select("u.id").Distinct().
				Where(orm.Eq("u.name", value), orm.Or(orm.Like("u.name", value+"%"), orm.In("u.name", []string{"fixed", value}))).
				OrderBy("u.id", orm.Desc).Limit(3).Offset(1)
			assertSQL(t, q, tc.want, []any{value, value + "%", "fixed", value, 3, 1})
		}
	})
}
