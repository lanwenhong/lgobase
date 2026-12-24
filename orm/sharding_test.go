package orm

import (
	"errors"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func TestMonthlyShardTableUsesUTCMonthAndValidatesBase(t *testing.T) {
	name, err := MonthlyShardTable("app.orders", time.Date(2025, 12, 31, 23, 30, 0, 0, time.FixedZone("west", -8*60*60)))
	if err != nil || name != "app.orders_202601" {
		t.Fatalf("table = %q, err %v", name, err)
	}
	if _, err := MonthlyShardTable("orders; DROP TABLE users", time.Now()); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("unsafe base error = %v", err)
	}
}

func TestMonthlyShardTablesReturnsHalfOpenBoundedRange(t *testing.T) {
	tables, err := MonthlyShardTables("orders", time.Date(2024, 11, 15, 0, 0, 0, 0, time.UTC), time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"orders_202411", "orders_202412", "orders_202501"}
	if len(tables) != len(want) {
		t.Fatalf("tables = %v", tables)
	}
	for i := range want {
		if tables[i] != want[i] {
			t.Fatalf("tables = %v, want %v", tables, want)
		}
	}
	if _, err := MonthlyShardTables("orders", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 1, 31, 0, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalidValues) {
		t.Fatalf("same month error = %v", err)
	}
}

func TestTableForMonthBuildsValidatedQuery(t *testing.T) {
	db := &DB{dialect: mysql.Dialect{}}
	query, err := db.TableForMonth("orders", time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	sqlText, args, err := query.Select("id").BuildSelect()
	if err != nil || sqlText != "SELECT `id` FROM `orders_202603`" || args != nil {
		t.Fatalf("query = %q %#v, err %v", sqlText, args, err)
	}
}
