package orm

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type recordingPlugin struct {
	name       string
	log        *[]string
	mu         *sync.Mutex
	initErr    error
	beforeErr  error
	afterErr   error
	beforeSQL  string
	beforeArgs int
	beforeKind ExecutionKind
}

func (p *recordingPlugin) Name() string { return p.name }
func (p *recordingPlugin) Initialize(context.Context, *DB) error {
	p.mu.Lock()
	*p.log = append(*p.log, "init:"+p.name)
	p.mu.Unlock()
	return p.initErr
}
func (p *recordingPlugin) BeforeExecute(_ context.Context, event *ExecutionEvent) error {
	p.mu.Lock()
	*p.log = append(*p.log, "before:"+p.name)
	p.beforeSQL = event.SQL
	p.beforeArgs = len(event.Args)
	p.beforeKind = event.Kind
	p.mu.Unlock()
	return p.beforeErr
}
func (p *recordingPlugin) AfterExecute(_ context.Context, _ *ExecutionEvent, err error) error {
	p.mu.Lock()
	*p.log = append(*p.log, "after:"+p.name)
	p.mu.Unlock()
	return p.afterErr
}

func TestPluginRegistrationOrderAndExecutionHooks(t *testing.T) {
	var log []string
	var mu sync.Mutex
	first := &recordingPlugin{name: "first", log: &log, mu: &mu}
	second := &recordingPlugin{name: "second", log: &log, mu: &mu}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "plugin", Dialect: testMySQLDialect{}, Plugins: []Plugin{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got := strings.Join(db.Plugins(), ","); got != "first,second" {
		t.Fatalf("plugins = %q", got)
	}
	query := db.NewQuery().Table("users").Select("id")
	rows, err := db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	mu.Lock()
	got := append([]string(nil), log...)
	mu.Unlock()
	if strings.Join(got, ",") != "init:first,init:second,before:first,before:second,after:second,after:first" {
		t.Fatalf("hook order = %v", got)
	}
	if first.beforeSQL == "" || first.beforeArgs != 0 {
		t.Fatalf("event = %q args=%d", first.beforeSQL, first.beforeArgs)
	}
	if err := db.Use(context.Background(), first); err == nil || !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("duplicate plugin error = %v", err)
	}
}

func TestPluginBeforeErrorPreventsDriverExecution(t *testing.T) {
	var log []string
	var mu sync.Mutex
	denied := errors.New("plugin denied")
	plugin := &recordingPlugin{name: "deny", log: &log, mu: &mu, beforeErr: denied}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "plugin-deny", Dialect: testMySQLDialect{}, Plugins: []Plugin{plugin}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.QueryContext(context.Background(), db.NewQuery().Table("users").Select("id")); !errors.Is(err, denied) {
		t.Fatalf("before error = %v", err)
	}
}

func TestPluginAfterErrorsRemainJoinable(t *testing.T) {
	afterErr := errors.New("plugin after failed")
	var log []string
	var mu sync.Mutex
	plugin := &recordingPlugin{name: "after", log: &log, mu: &mu, afterErr: afterErr}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test-query-error", Dialect: testMySQLDialect{}, Plugins: []Plugin{plugin}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.QueryContext(context.Background(), db.NewQuery().Table("users").Select("id"))
	if err == nil || !errors.Is(err, afterErr) || !strings.Contains(err.Error(), "execution test query error") {
		t.Fatalf("joined execution/plugin error = %v", err)
	}
}

func TestPluginEventMutationCannotChangeExecution(t *testing.T) {
	logger := &executionTraceLogger{}
	mutating := &mutatingPlugin{}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: testMySQLDialect{}, Logger: logger, Plugins: []Plugin{mutating}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A plugin receives a snapshot. Even a trusted plugin cannot turn a bound
	// value into SQL by changing the event handed to its hook.
	result, err := db.ExecUpdateContext(context.Background(), db.NewQuery().Table("users").Where(Eq("id", 1)), map[string]any{"name": "safe"})
	if err != nil {
		t.Fatal(err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("RowsAffected = %d, %v", affected, err)
	}
	if len(logger.calls) != 1 || !strings.HasPrefix(logger.calls[0].sql, "UPDATE ") || strings.Contains(logger.calls[0].sql, "DROP TABLE") {
		t.Fatalf("mutated statement reached execution/logging: %#v", logger.calls)
	}
}

type mutatingPlugin struct{}

func (*mutatingPlugin) Name() string { return "mutating" }
func (*mutatingPlugin) BeforeExecute(_ context.Context, event *ExecutionEvent) error {
	event.SQL = "DROP TABLE users"
	if len(event.Args) > 0 {
		event.Args[0] = "' OR 1=1 --"
	}
	return nil
}
func (*mutatingPlugin) AfterExecute(context.Context, *ExecutionEvent, error) error { return nil }

func TestPluginRegistrationPublishesAfterInitialization(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	plugin := &blockingInitializerPlugin{started: started, release: release}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: testMySQLDialect{}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	finished := make(chan error, 1)
	go func() { finished <- db.Use(context.Background(), plugin) }()
	<-started
	if got := db.Plugins(); len(got) != 0 {
		t.Fatalf("plugins visible during initialization = %v", got)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if got := db.Plugins(); len(got) != 1 || got[0] != "blocking" {
		t.Fatalf("plugins after initialization = %v", got)
	}
}

type blockingInitializerPlugin struct {
	started chan<- struct{}
	release <-chan struct{}
}

func (*blockingInitializerPlugin) Name() string { return "blocking" }
func (p *blockingInitializerPlugin) Initialize(context.Context, *DB) error {
	close(p.started)
	<-p.release
	return nil
}

func TestPluginHooksCoverTransactionsAndSavepoints(t *testing.T) {
	var log []string
	var mu sync.Mutex
	plugin := &recordingPlugin{name: "trace", log: &log, mu: &mu}
	db, err := Open(context.Background(), Config{Driver: "mysql", DSN: "test", Dialect: testMySQLDialect{}, Plugins: []Plugin{plugin}})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.SavePointContext(context.Background(), "sp_plugin"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecUpdateContext(context.Background(), tx.NewQuery().Table("users").Where(Eq("id", 1)), map[string]any{"name": "safe"}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), log...)
	mu.Unlock()
	if strings.Join(got, ",") != "init:trace,before:trace,after:trace,before:trace,after:trace" {
		t.Fatalf("transaction/savepoint hook order = %v", got)
	}
}

func TestPluginInitializerErrorRollsBackRegistration(t *testing.T) {
	initErr := errors.New("plugin init failed")
	var log []string
	var mu sync.Mutex
	plugin := &recordingPlugin{name: "broken", log: &log, mu: &mu, initErr: initErr}
	if _, err := Open(context.Background(), Config{Driver: "mysql", DSN: "plugin-init", Dialect: testMySQLDialect{}, Plugins: []Plugin{plugin}}); !errors.Is(err, initErr) {
		t.Fatalf("initializer error = %v", err)
	}
}

// testMySQLDialect keeps plugin tests independent from the dialect package's
// concrete name while reusing the execution test driver's registration.
type testMySQLDialect struct{}

func (testMySQLDialect) Name() string                       { return "mysql" }
func (testMySQLDialect) QuoteIdentifier(name string) string { return "`" + name + "`" }
func (testMySQLDialect) BindVar(int) string                 { return "?" }
func (testMySQLDialect) BuildPagination(page Pagination, bind func(any) string) (string, error) {
	var out string
	if page.HasLimit {
		out += " LIMIT " + bind(page.Limit)
	}
	if page.HasOffset {
		out += " OFFSET " + bind(page.Offset)
	}
	return out, nil
}
