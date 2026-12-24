package integration_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

type integrationPlugin struct {
	mu     sync.Mutex
	init   int
	kinds  []orm.ExecutionKind
	after  []error
	texts  []string
}

func (p *integrationPlugin) Name() string { return "integration-trace" }

func (p *integrationPlugin) Initialize(context.Context, *orm.DB) error {
	p.mu.Lock()
	p.init++
	p.mu.Unlock()
	return nil
}

func (p *integrationPlugin) BeforeExecute(_ context.Context, event *orm.ExecutionEvent) error {
	p.mu.Lock()
	p.kinds = append(p.kinds, event.Kind)
	p.texts = append(p.texts, event.SQL)
	p.mu.Unlock()
	return nil
}

func (p *integrationPlugin) AfterExecute(_ context.Context, _ *orm.ExecutionEvent, err error) error {
	p.mu.Lock()
	p.after = append(p.after, err)
	p.mu.Unlock()
	return nil
}

func TestPluginHooksDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run the plugin integration test", tc.env)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			plugin := new(integrationPlugin)
			db, err := orm.Open(ctx, orm.Config{
				Driver: tc.driver, DSN: dsn, Dialect: tc.d, Plugins: []orm.Plugin{plugin},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "CREATE TEMPORARY TABLE orm_plugin_users (id INTEGER PRIMARY KEY, note VARCHAR(128))"); err != nil {
				t.Fatal(err)
			}
			q := db.NewQuery().Table("orm_plugin_users")
			if _, err := db.ExecInsertContext(ctx, q, map[string]any{"id": 1, "note": "before"}); err != nil {
				t.Fatal(err)
			}
			rows, err := db.QueryContext(ctx, q.Select("id", "note"))
			if err != nil {
				t.Fatal(err)
			}
			if err := rows.Close(); err != nil {
				t.Fatal(err)
			}
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := tx.SavePointContext(ctx, "plugin_sp"); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecUpdateContext(ctx, q.Where(orm.Eq("id", 1)), map[string]any{"note": "after"}); err != nil {
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}

			plugin.mu.Lock()
			init, kinds, after, texts := plugin.init, append([]orm.ExecutionKind(nil), plugin.kinds...), append([]error(nil), plugin.after...), append([]string(nil), plugin.texts...)
			plugin.mu.Unlock()
			if init != 1 {
				t.Fatalf("initializer calls = %d", init)
			}
			if len(kinds) != 4 || kinds[0] != orm.ExecutionKindExec || kinds[1] != orm.ExecutionKindQuery || kinds[2] != orm.ExecutionKindExec || kinds[3] != orm.ExecutionKindExec {
				t.Fatalf("execution kinds = %v", kinds)
			}
			if len(after) != len(kinds) {
				t.Fatalf("after hook count = %d, before count = %d", len(after), len(kinds))
			}
			for i, hookErr := range after {
				if hookErr != nil {
					t.Fatalf("after hook %d error = %v", i, hookErr)
				}
			}
			for _, text := range texts {
				if text == "" {
					t.Fatal("plugin received empty SQL")
				}
			}
		})
	}
}
