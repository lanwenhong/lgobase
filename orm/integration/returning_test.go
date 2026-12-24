package integration_test

import (
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkReturning(t *testing.T, d orm.Dialect, b *orm.Query) {
	if _, err := f.tx.ExecContext(f.ctx, "CREATE TEMPORARY TABLE orm_returning (id INTEGER PRIMARY KEY, note VARCHAR(64))"); err != nil {
		t.Fatal(err)
	}
	table := b.Table("orm_returning")
	query, args, err := table.Returning("id", "note").BuildInsert(map[string]any{"id": 1, "note": special})
	if d.Name() == "mysql" {
		if !errors.Is(err, orm.ErrUnsupportedClause) || query != "" || args != nil {
			t.Fatalf("want MySQL RETURNING rejection, got %q %#v %v", query, args, err)
		}
		return
	}
	rows, err := f.tx.QueryContext(f.ctx, query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("RETURNING returned no row")
	}
	var id int
	var note string
	if err := rows.Scan(&id, &note); err != nil {
		t.Fatal(err)
	}
	if id != 1 || note != special || rows.Next() {
		t.Fatalf("unexpected RETURNING row %d %q", id, note)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
