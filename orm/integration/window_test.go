package integration_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkWindow(t *testing.T, b *orm.Query, orders *orm.Query) {
	t.Helper()
	w := orm.PartitionBy("uid").OrderBy("amount", orm.Desc)
	query := orders.SelectExpr(orm.RowNumber().Over(w).As("rn"), orm.Col("id")).
		Where(orm.Eq("uid", 1)).OrderBy("amount", orm.Desc).Limit(1)
	var rn, id int
	f.one(t, query, &rn, &id)
	if rn != 1 || id != 12 {
		t.Fatalf("ROW_NUMBER result = (%d, %d), want (1, 12)", rn, id)
	}
}
