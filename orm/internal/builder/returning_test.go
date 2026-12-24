package builder_test

import (
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
	"testing"
)

func TestReturning(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		t.Run(d.Name(), func(t *testing.T) {
			q := orm.New(d).Table("items")
			tests := []struct {
				name  string
				build func() (string, []any, error)
				want  string
				args  []any
			}{
				{"insert", func() (string, []any, error) {
					return q.Returning("id", "name").BuildInsert(map[string]any{"id": 1, "name": "x"})
				}, `INSERT INTO "items" ("id", "name") VALUES ($1, $2) RETURNING "id", "name"`, []any{1, "x"}},
				{"update", func() (string, []any, error) {
					return q.Where(orm.Eq("id", 1)).Returning("id").BuildUpdate(map[string]any{"name": "y"})
				}, `UPDATE "items" SET "name" = $1 WHERE "id" = $2 RETURNING "id"`, []any{"y", 1}},
				{"delete", func() (string, []any, error) { return q.Where(orm.Eq("id", 1)).Returning("id").BuildDelete() }, `DELETE FROM "items" WHERE "id" = $1 RETURNING "id"`, []any{1}},
			}
			for _, tc := range tests {
				s, a, e := tc.build()
				if d.Name() == "mysql" {
					assertNoSQL(t, s, a, e, orm.ErrUnsupportedClause)
				} else {
					assertBuild(t, s, a, e, tc.want, tc.args)
				}
			}
		})
	}
}
func TestReturningValidation(t *testing.T) {
	for _, d := range []orm.Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		q := orm.New(d).Table("items")
		for _, fn := range []func() (string, []any, error){func() (string, []any, error) { return q.Returning().BuildInsert(map[string]any{"id": 1}) }, func() (string, []any, error) {
			return q.Returning("id; DROP TABLE items").BuildInsert(map[string]any{"id": 1})
		}} {
			s, a, e := fn()
			assertNoSQL(t, s, a, e, orm.ErrInvalidIdentifier)
		}
	}
}
