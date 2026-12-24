package integration_test

import (
	"context"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

const softDeleteTable = "orm_b13_soft_delete_users"

type softDeleteIntegrationUser struct {
	ID        int64      `lorm:"column:id;primaryKey"`
	Name      string     `lorm:"column:name"`
	DeletedAt *time.Time `lorm:"column:deleted_at;softDelete"`
}

func (softDeleteIntegrationUser) TableName() string { return softDeleteTable }

func TestDualDatabaseSoftDeleteRestoreAndUnscoped(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareSoftDeleteTable(t, ctx, db, tc)
		first := &softDeleteIntegrationUser{ID: 1, Name: "first"}
		second := &softDeleteIntegrationUser{ID: 2, Name: "second"}
		if _, err := db.CreateContext(ctx, first); err != nil {
			t.Fatal(err)
		}
		if _, err := db.CreateContext(ctx, second); err != nil {
			t.Fatal(err)
		}

		if _, err := db.DeleteModelContext(ctx, nil, first); err != nil {
			t.Fatal(err)
		}
		if first.DeletedAt == nil || first.DeletedAt.IsZero() {
			t.Fatalf("soft-delete timestamp = %v", first.DeletedAt)
		}
		active, err := db.CountContext(ctx, db.Model(&softDeleteIntegrationUser{}))
		if err != nil || active != 1 {
			t.Fatalf("active count = %d, err %v", active, err)
		}
		all, err := db.CountContext(ctx, db.Model(&softDeleteIntegrationUser{}).Unscoped())
		if err != nil || all != 2 {
			t.Fatalf("unscoped count = %d, err %v", all, err)
		}

		var hidden softDeleteIntegrationUser
		if err := db.FirstContext(ctx, db.Model(&hidden).Where(orm.Eq("id", 1)), &hidden); err == nil {
			t.Fatal("soft-deleted row was returned by the default query")
		}
		if err := db.FirstContext(ctx, db.Model(&hidden).Unscoped().Where(orm.Eq("id", 1)), &hidden); err != nil {
			t.Fatal(err)
		}
		if hidden.DeletedAt == nil {
			t.Fatal("unscoped query did not return deleted timestamp")
		}

		if _, err := db.RestoreModelContext(ctx, nil, &hidden); err != nil {
			t.Fatal(err)
		}
		active, err = db.CountContext(ctx, db.Model(&softDeleteIntegrationUser{}))
		if err != nil || active != 2 {
			t.Fatalf("active count after restore = %d, err %v", active, err)
		}
		if hidden.DeletedAt != nil {
			t.Fatalf("restore did not clear timestamp: %v", hidden.DeletedAt)
		}

		if _, err := db.DeleteModelContext(ctx, db.Model(second).Unscoped(), second); err != nil {
			t.Fatal(err)
		}
		all, err = db.CountContext(ctx, db.Model(&softDeleteIntegrationUser{}).Unscoped())
		if err != nil || all != 1 {
			t.Fatalf("unscoped count after physical delete = %d, err %v", all, err)
		}
	})
}

func prepareSoftDeleteTable(t *testing.T, ctx context.Context, db *orm.DB, _ integrationDatabase) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+softDeleteTable); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+softDeleteTable+" (id BIGINT PRIMARY KEY, name VARCHAR(128) NOT NULL, deleted_at TIMESTAMP NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+softDeleteTable)
	})
}
