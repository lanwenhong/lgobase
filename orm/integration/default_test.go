package integration_test

import (
	"database/sql"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

func (f fixture) checkDefault(t *testing.T, d orm.Dialect, b *orm.Query) {
	if _, err := f.tx.ExecContext(f.ctx, "CREATE TEMPORARY TABLE orm_defaults (id INTEGER PRIMARY KEY DEFAULT 10, marker INTEGER DEFAULT 7, note VARCHAR(64) DEFAULT 'server')"); err != nil {
		t.Fatal(err)
	}
	table := b.Table("orm_defaults")
	f.affected(t, 1, func() (string, []any, error) { return table.BuildInsert(map[string]any{}) })
	var id, marker int
	var note string
	f.one(t, table.Select("id", "marker", "note"), &id, &marker, &note)
	if id != 10 || marker != 7 || note != "server" {
		t.Fatalf("default row = %d, %d, %q", id, marker, note)
	}
	f.affected(t, 1, func() (string, []any, error) {
		return table.BuildInsert(map[string]any{"id": 11, "marker": orm.Default(), "note": nil})
	})
	var nullNote sql.NullString
	f.one(t, table.Where(orm.Eq("id", 11)).Select("marker", "note"), &marker, &nullNote)
	if marker != 7 || nullNote.Valid {
		t.Fatalf("default and NULL = %d, %v", marker, nullNote)
	}
	f.affected(t, 1, func() (string, []any, error) {
		return table.Where(orm.Eq("id", 11)).BuildUpdate(map[string]any{"marker": 0, "note": orm.Default()})
	})
	f.one(t, table.Where(orm.Eq("id", 11)).Select("marker", "note"), &marker, &note)
	if marker != 0 || note != "server" {
		t.Fatalf("zero and DEFAULT = %d, %q", marker, note)
	}
	up := table.OnConflict("id").DoUpdate(map[string]any{"marker": orm.Default()})
	if d.Name() == "mysql" {
		up = table.OnAnyConflict().DoUpdate(map[string]any{"marker": orm.Default()})
	}
	wantAffected := int64(1)
	if d.Name() == "mysql" {
		wantAffected = 2
	}
	f.affected(t, wantAffected, func() (string, []any, error) {
		return up.BuildInsert(map[string]any{"id": 11, "marker": 42, "note": "bound"})
	})
	f.one(t, table.Where(orm.Eq("id", 11)).Select("marker", "note"), &marker, &note)
	if marker != 7 || note != "server" {
		t.Fatalf("upsert DEFAULT = %d, %q", marker, note)
	}
}
