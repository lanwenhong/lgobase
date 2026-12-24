package orm

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

type migrationUserModel struct {
	ID    int64  `lorm:"column:id;primaryKey;autoIncrement"`
	Email string `lorm:"column:email;uniqueIndex:uidx_migration_email"`
	Name  string `lorm:"column:name;index:idx_migration_name"`
}

func (migrationUserModel) TableName() string { return "orm_migration_users" }

func TestPreviewMigrationForBothDialects(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    Dialect
		want []string
	}{
		{name: "mysql", d: mysql.Dialect{}, want: []string{"CREATE TABLE IF NOT EXISTS `orm_migration_users`", "BIGINT AUTO_INCREMENT", "CONSTRAINT `uidx_migration_email` UNIQUE", "CREATE INDEX `idx_migration_name`"}},
		{name: "postgres", d: postgres.Dialect{}, want: []string{"CREATE TABLE IF NOT EXISTS \"orm_migration_users\"", "BIGSERIAL", "CONSTRAINT \"uidx_migration_email\" UNIQUE", "CREATE INDEX IF NOT EXISTS \"idx_migration_name\""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := &DB{dialect: tc.d}
			plan, err := db.PreviewMigration(&migrationUserModel{})
			if err != nil {
				t.Fatal(err)
			}
			text := ""
			for _, statement := range plan.Statements {
				text += statement.SQL + "\n"
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Fatalf("SQL %q missing %q", text, want)
				}
			}
		})
	}
}

func TestMigrationPlanPreviewAndSafety(t *testing.T) {
	for _, d := range []Dialect{mysql.Dialect{}, postgres.Dialect{}} {
		db := &DB{dialect: d}
		plan, err := db.PreviewMigration(&migrationUserModel{})
		if err != nil {
			t.Fatal(err)
		}
		if plan.Destructive || len(plan.Statements) != 2 {
			t.Fatalf("plan = %#v", plan)
		}
		joined := make([]string, 0, len(plan.Statements))
		for _, statement := range plan.Statements {
			joined = append(joined, statement.SQL)
		}
		text := strings.Join(joined, "\n")
		if !strings.Contains(text, "orm_migration_users") || !strings.Contains(text, "uidx_migration_email") || !strings.Contains(text, "idx_migration_name") {
			t.Fatalf("migration SQL = %s", text)
		}
	}
	plan := &MigrationPlan{Statements: []MigrationStatement{{SQL: "DROP TABLE x", Destructive: true, Reason: "drop"}}, Destructive: true}
	sqlDB, err := sql.Open("mysql", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	db := &DB{pool: sqlx.NewDb(sqlDB, "mysql"), dialect: mysql.Dialect{}}
	if err := db.ApplyMigrationContext(context.Background(), plan); !errors.Is(err, ErrDestructiveMigration) {
		t.Fatalf("destructive migration error = %v", err)
	}
}
