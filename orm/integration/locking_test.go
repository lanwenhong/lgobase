package integration_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

// B05 checks that both supported databases execute the generated locking
// clauses. Contention, NOWAIT conflicts and lock release belong to B12.
func (f fixture) checkLocking(t *testing.T, orders *orm.Query) {
	t.Helper()
	var id int
	f.one(t, orders.Select("id").OrderBy("id", orm.Asc).Limit(1).ForUpdate(), &id)
	if id != 10 {
		t.Fatalf("FOR UPDATE returned id %d, want 10", id)
	}
	f.one(t, orders.Select("id").OrderBy("id", orm.Asc).Limit(1).ForShare().SkipLocked(), &id)
	if id != 10 {
		t.Fatalf("FOR SHARE SKIP LOCKED returned id %d, want 10", id)
	}
}
