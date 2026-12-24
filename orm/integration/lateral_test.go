package integration_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkAdvancedJoins(t *testing.T, d orm.Dialect, users, orders *orm.Query) {
	t.Helper()
	u := users.As("u")
	sub := orders.Select("id", "uid").Where(orm.Eq("uid", orm.Col("u.id"))).OrderBy("id", orm.Asc).Limit(1)
	query := u.LeftJoinLateral(sub, "o").On(orm.Eq("o.uid", orm.Col("u.id"))).
		SelectExpr(orm.Col("u.id"), orm.Col("o.id")).Where(orm.Eq("u.id", 1))
	var uid, oid int
	f.one(t, query, &uid, &oid)
	if uid != 1 || oid != 10 {
		t.Fatalf("LATERAL result = (%d, %d), want (1, 10)", uid, oid)
	}

	full := u.FullOuterJoin(orders, "o", orm.Eq("u.id", orm.Col("o.uid")))
	if d.Name() == "mysql" {
		if sql, args, err := full.BuildSelect(); !errors.Is(err, orm.ErrUnsupportedClause) || sql != "" || args != nil {
			t.Fatalf("want MySQL FULL OUTER JOIN rejection, got %q %#v %v", sql, args, err)
		}
		return
	}
	f.count(t, full, 5)
}
