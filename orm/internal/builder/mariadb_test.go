package builder_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestMariaDBBuilderCompatibilitySurface(t *testing.T) {
	d := mariadb.Dialect{ServerVersion: "10.11.8-MariaDB"}
	q := orm.New(d).Table("orders").Select("customer_id").
		Where(orm.Eq("note", "x' OR 1=1 --")).
		GroupBy("customer_id").OrderBy("customer_id", orm.Asc).Limit(5).Offset(2)
	sqlText, args, err := q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT `customer_id` FROM `orders` WHERE `note` = ? GROUP BY `customer_id` ORDER BY `customer_id` ASC LIMIT ? OFFSET ?"
	if sqlText != want {
		t.Fatalf("SQL = %q, want %q", sqlText, want)
	}
	if len(args) != 3 || args[0] != "x' OR 1=1 --" || args[1] != 5 || args[2] != 2 {
		t.Fatalf("args = %#v", args)
	}

	setSQL, _, err := orm.New(d).Table("a").Select("id").Intersect(orm.New(d).Table("b").Select("id")).BuildSelect()
	if err != nil || setSQL != "SELECT `id` FROM `a` INTERSECT SELECT `id` FROM `b`" {
		t.Fatalf("INTERSECT = %q, %v", setSQL, err)
	}
	if _, _, err := orm.New(mariadb.Dialect{ServerVersion: "10.2.44"}).Table("a").Select("id").Intersect(orm.New(mariadb.Dialect{ServerVersion: "10.2.44"}).Table("b").Select("id")).BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) {
		t.Fatalf("old INTERSECT error = %v", err)
	}

	explain, _, err := orm.New(d).Table("orders").BuildExplain(orm.ExplainFormatJSON)
	if err != nil || explain != "EXPLAIN FORMAT=JSON SELECT * FROM `orders`" {
		t.Fatalf("EXPLAIN = %q, %v", explain, err)
	}
	lock, _, err := orm.New(d).Table("orders").ForShare().BuildSelect()
	if err != nil || lock != "SELECT * FROM `orders` LOCK IN SHARE MODE" {
		t.Fatalf("share lock = %q, %v", lock, err)
	}
}

func TestMariaDBBuilderRejectsUnsupportedFeaturesWithoutSQL(t *testing.T) {
	d := mariadb.Dialect{}
	cases := []struct {
		name  string
		build func() (string, []any, error)
	}{
		{"lateral", func() (string, []any, error) {
			return orm.New(d).Table("orders").JoinLateral(orm.New(d).Table("items").Select("id"), "i", orm.RawCondition("1 = 1")).BuildSelect()
		}},
		{"full outer join", func() (string, []any, error) {
			return orm.New(d).Table("orders").FullOuterJoin("items", "i", orm.Eq("orders.id", orm.Col("i.order_id"))).BuildSelect()
		}},
		{"optimizer hint", func() (string, []any, error) {
			return orm.New(d).Table("orders").MaxExecutionTime(100).BuildSelect()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sqlText, args, err := tc.build()
			if !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
				t.Fatalf("result = %q, %#v, %v", sqlText, args, err)
			}
		})
	}
}

func TestMariaDBSystemVersionedQueries(t *testing.T) {
	d := mariadb.Dialect{ServerVersion: "10.11.8-MariaDB"}
	cases := []struct {
		name string
		q    *orm.Query
		want string
		args []any
	}{
		{
			name: "as of",
			q:    orm.New(d).Table("orders").ForSystemTimeAsOf("2026-01-02 03:04:05").Select("id"),
			want: "SELECT `id` FROM `orders` FOR SYSTEM_TIME AS OF ?",
			args: []any{"2026-01-02 03:04:05"},
		},
		{
			name: "between",
			q:    orm.New(d).Table("orders").ForSystemTimeBetween("2026-01-01", "2026-02-01").Select("id"),
			want: "SELECT `id` FROM `orders` FOR SYSTEM_TIME BETWEEN ? AND ?",
			args: []any{"2026-01-01", "2026-02-01"},
		},
		{
			name: "from to",
			q:    orm.New(d).Table("orders").ForSystemTimeFromTo("2026-01-01", "2026-02-01").Select("id"),
			want: "SELECT `id` FROM `orders` FOR SYSTEM_TIME FROM ? TO ?",
			args: []any{"2026-01-01", "2026-02-01"},
		},
		{
			name: "all",
			q:    orm.New(d).Table("orders").ForSystemTimeAll().Select("id"),
			want: "SELECT `id` FROM `orders` FOR SYSTEM_TIME ALL",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, args, err := tc.q.BuildSelect()
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("SQL = %q, want %q", got, tc.want)
			}
			if len(args) != len(tc.args) {
				t.Fatalf("args = %#v, want %#v", args, tc.args)
			}
			for i := range args {
				if args[i] != tc.args[i] {
					t.Fatalf("args = %#v, want %#v", args, tc.args)
				}
			}
		})
	}

	// Temporal values are ordinary bound values, including hostile-looking text.
	q := orm.New(d).Table("orders").ForSystemTimeAsOf("2026-01-01' OR 1=1; --").Select("id")
	got, args, err := q.BuildSelect()
	if err != nil || got != "SELECT `id` FROM `orders` FOR SYSTEM_TIME AS OF ?" || len(args) != 1 || args[0] != "2026-01-01' OR 1=1; --" {
		t.Fatalf("bound temporal value = %q, %#v, %v", got, args, err)
	}

	for _, tc := range []struct {
		name string
		q    *orm.Query
	}{
		{"mysql", orm.New(mysql.Dialect{}).Table("orders").ForSystemTimeAll()},
		{"postgres", orm.New(postgres.Dialect{}).Table("orders").ForSystemTimeAll()},
		{"old mariadb", orm.New(mariadb.Dialect{ServerVersion: "10.2.44"}).Table("orders").ForSystemTimeAll()},
		{"write", orm.New(d).Table("orders").ForSystemTimeAll().Where(orm.Eq("id", 1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sqlText string
			var args []any
			var err error
			if tc.name == "write" {
				sqlText, args, err = tc.q.BuildDelete()
			} else {
				sqlText, args, err = tc.q.BuildSelect()
			}
			if !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
				t.Fatalf("result = %q, %#v, %v", sqlText, args, err)
			}
		})
	}

	derived := orm.New(d).FromSub(orm.New(d).Table("orders").Select("id"), "o").ForSystemTimeAll()
	if sqlText, args, err := derived.BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) || sqlText != "" || args != nil {
		t.Fatalf("derived system-time = %q, %#v, %v", sqlText, args, err)
	}
}
