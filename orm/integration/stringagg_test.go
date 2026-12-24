package integration_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkStringAggRollup(t *testing.T, orders *orm.Query) {
	t.Helper()
	q := orders.SelectExpr(orm.Col("uid"), orm.StringAgg("state", ",").OrderBy("state", orm.Asc).As("states")).
		Where(orm.Eq("state", special)).GroupBy("uid").OrderBy("uid", orm.Asc).Limit(1)
	var uid int
	var states string
	f.one(t, q, &uid, &states)
	if uid != 1 || states != special+","+special {
		t.Fatalf("STRING_AGG result = (%d, %q)", uid, states)
	}

	rollup := orders.SelectExpr(orm.Col("uid"), orm.Col("state"), orm.Count("*")).GroupByRollup("uid", "state")
	sql, args, err := rollup.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := f.tx.QueryContext(f.ctx, sql, args...)
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		values := make([]any, 3)
		pointers := make([]any, len(values))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count < 5 {
		t.Fatalf("ROLLUP returned %d rows, want at least 5", count)
	}
}
