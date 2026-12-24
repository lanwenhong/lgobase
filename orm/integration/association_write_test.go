package integration_test

import (
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkAssociationWrites(t *testing.T, d orm.Dialect, b *orm.Query) {
	for _, ddl := range []string{
		"CREATE TEMPORARY TABLE orm_assoc_users (id INTEGER PRIMARY KEY, status VARCHAR(32))",
		"CREATE TEMPORARY TABLE orm_assoc_orders (id INTEGER PRIMARY KEY, uid INTEGER, state VARCHAR(32))",
	} {
		if _, err := f.tx.ExecContext(f.ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	users := b.Table("orm_assoc_users")
	orders := b.Table("orm_assoc_orders")
	f.affected(t, 2, func() (string, []any, error) {
		return users.BuildInsert(map[string]any{"id": 1, "status": "old"}, map[string]any{"id": 2, "status": "old"})
	})
	f.affected(t, 2, func() (string, []any, error) {
		return orders.BuildInsert(map[string]any{"id": 1, "uid": 1, "state": "paid"}, map[string]any{"id": 2, "uid": 2, "state": "paid"})
	})
	updated := users.As("u").UpdateFrom(orders, "o", orm.And(orm.Eq("o.uid", orm.Col("u.id")), orm.Eq("o.state", "paid"))).Where(orm.Eq("u.id", 1))
	query, args, err := updated.BuildUpdate(map[string]any{"status": "new"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.tx.ExecContext(f.ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if n, _ := result.RowsAffected(); n != 1 {
		t.Fatalf("association update affected %d rows", n)
	}
	f.count(t, users.Where(orm.Eq("id", 1), orm.Eq("status", "new")), 1)

	deleted := users.As("u").DeleteUsing(orders, "o", orm.Eq("o.uid", orm.Col("u.id"))).Where(orm.Eq("u.id", 2))
	query, args, err = deleted.BuildDelete()
	if err != nil {
		t.Fatal(err)
	}
	result, err = f.tx.ExecContext(f.ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	if n, _ := result.RowsAffected(); n != 1 {
		t.Fatalf("association delete affected %d rows", n)
	}
	f.count(t, users.Where(orm.Eq("id", 2)), 0)
	_ = d
}
