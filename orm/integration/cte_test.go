package integration_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkCTE(t *testing.T, b *orm.Query, orders *orm.Query) {
	t.Helper()
	paid := orders.Select("id").Where(orm.Eq("state", special))
	query := b.With("paid_orders", paid).Table("paid_orders").Select("id").Where(orm.Eq("id", 10))
	var id int
	f.one(t, query, &id)
	if id != 10 {
		t.Fatalf("CTE returned id %d, want 10", id)
	}
}
