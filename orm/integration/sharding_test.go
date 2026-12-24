package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

const shardingBaseTable = "orm_b13_orders"

func TestDualDatabaseMonthlyShardsAndCrossMonthQuery(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, _ integrationDatabase) {
		tables, err := orm.MonthlyShardTables(shardingBaseTable,
			time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range tables {
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id BIGINT PRIMARY KEY, amount INTEGER NOT NULL)"); err != nil {
				t.Fatal(err)
			}
			table := table
			t.Cleanup(func() {
				_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			})
		}

		jan, err := db.TableForMonth(shardingBaseTable, time.Date(2025, 1, 31, 23, 59, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		feb, err := db.TableForMonth(shardingBaseTable, time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, jan, map[string]any{"id": 1, "amount": 10}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecInsertContext(ctx, feb, map[string]any{"id": 2, "amount": 20}); err != nil {
			t.Fatal(err)
		}

		combined := jan.Select("id", "amount").UnionAll(feb.Select("id", "amount"))
		rows, err := db.QueryContext(ctx, combined)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		ids := make([]int64, 0, 2)
		for rows.Next() {
			var id, amount int64
			if err := rows.Scan(&id, &amount); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
			t.Fatalf("cross-month ids = %v", ids)
		}

		missing, err := db.TableForMonth(shardingBaseTable, time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.QueryContext(ctx, missing.Select("id")); err == nil {
			t.Fatal("missing shard unexpectedly succeeded")
		}
		if _, err := orm.MonthlyShardTable("orders;DROP", time.Now()); !errors.Is(err, orm.ErrInvalidIdentifier) {
			t.Fatalf("unsafe shard base error = %v", err)
		}
	})
}
