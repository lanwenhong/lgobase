package builder_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func FuzzIdentifierComponent(f *testing.F) {
	for _, s := range []string{"", "a", "_t9", "order", "a.b", "0a", "a`", "a\"", "a;--", "a\x00", "a /* ? */", "中文", strings.Repeat("x", 63), strings.Repeat("x", 64)} {
		f.Add(s)
	}
	component := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	f.Fuzz(func(t *testing.T, name string) {
		for _, tc := range []struct {
			d     orm.Dialect
			quote string
			max   int
		}{
			{mysql.Dialect{}, "`", 0}, {postgres.Dialect{}, `"`, 63},
		} {
			// Aliases must be a single component, even when qualified names are valid elsewhere.
			q := orm.New(tc.d).Table("items").As(name)
			if !component.MatchString(name) || tc.max != 0 && len(name) > tc.max {
				sql, args, err := q.BuildSelect()
				assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
				continue
			}
			assertSQL(t, q, "SELECT * FROM "+tc.quote+"items"+tc.quote+" AS "+tc.quote+name+tc.quote, nil)
		}
	})
}

func TestPostgresIdentifierTruncation(t *testing.T) {
	b := orm.New(postgres.Dialect{})
	name := strings.Repeat("a", 63)
	long := name + "b"
	quoted := `"` + name + `"`
	assertSQL(t, b.Table(name+"."+name).Select(name+".*"), "SELECT "+quoted+".* FROM "+quoted+"."+quoted, nil)
	my := orm.New(mysql.Dialect{}).Table(long)
	assertSQL(t, my, "SELECT * FROM `"+long+"`", nil)
	q := b.Table("items")
	for _, bad := range []*orm.Query{
		b.Table("app." + long), q.Select("items." + long), q.SelectExpr(orm.Count("*").As(long)),
		q.Join("other", "o").Using(long), q.OrderBy(long, orm.Asc),
		q.Where(orm.Exists(b.Table(long))), q.GroupBy(long),
		q.Where(orm.In(long, nil)), q.Where(orm.Tuple("id", long).In(nil)),
	} {
		sql, args, err := bad.BuildSelect()
		assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
	}
	assertWriteRejected(t, b.Table(long).Where(orm.Eq("id", 1)), orm.ErrInvalidIdentifier)
	assertWriteRejected(t, q.Where(orm.Eq(long, 1)), orm.ErrInvalidIdentifier)
	row := map[string]any{long: 1}
	sql, args, err := q.BuildInsert(row)
	assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
	sql, args, err = q.Where(orm.Eq("id", 1)).BuildUpdate(row)
	assertNoSQL(t, sql, args, err, orm.ErrInvalidIdentifier)
}
