package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

type migrationIntegrationModel struct {
	ID    int64  `lorm:"column:id;primaryKey;autoIncrement"`
	Email string `lorm:"column:email;uniqueIndex:uidx_b14_email"`
	Name  string `lorm:"column:name;index:idx_b14_name"`
}

func (migrationIntegrationModel) TableName() string { return "orm_b14_migration_users" }

func TestDualDatabaseMigrationPreviewAndApply(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, _ integrationDatabase) {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS orm_b14_migration_users")
		t.Cleanup(func() { _, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS orm_b14_migration_users") })

		plan, err := db.PreviewMigration(&migrationIntegrationModel{})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Destructive || len(plan.Statements) != 2 {
			t.Fatalf("migration plan = %#v", plan)
		}
		joined := ""
		for _, statement := range plan.Statements {
			joined += statement.SQL + "\n"
		}
		if !strings.Contains(joined, "uidx_b14_email") || !strings.Contains(joined, "idx_b14_name") {
			t.Fatalf("migration SQL = %s", joined)
		}
		if err := db.AutoMigrateContext(ctx, &migrationIntegrationModel{}); err != nil {
			t.Fatal(err)
		}
		if err := db.AutoMigrateContext(ctx, &migrationIntegrationModel{}); err != nil {
			t.Fatal(err)
		}
		query := db.NewQuery().Table("orm_b14_migration_users")
		if _, err := db.ExecInsertContext(ctx, query, map[string]any{"id": int64(1), "email": "alice@example.com", "name": "alice"}); err != nil {
			t.Fatal(err)
		}
		row, err := db.QueryRowContext(ctx, query.Select("name").Where(orm.Eq("id", int64(1))))
		if err != nil {
			t.Fatal(err)
		}
		var name string
		if err := row.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if name != "alice" {
			t.Fatalf("migrated row = %q", name)
		}
	})
}
