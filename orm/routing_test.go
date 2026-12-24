package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

type routingCall struct{ pool, kind string }

var routingState struct {
	sync.Mutex
	calls []routingCall
}

type routingDriver struct{}

func init() { sql.Register("orm-routing-test", routingDriver{}) }

func (routingDriver) Open(name string) (driver.Conn, error) { return &routingConn{pool: name}, nil }

type routingConn struct{ pool string }

func (c *routingConn) Prepare(query string) (driver.Stmt, error) {
	return routingStmt{conn: c, query: query}, nil
}
func (c *routingConn) Close() error              { return nil }
func (c *routingConn) Begin() (driver.Tx, error) { return routingTx{}, nil }
func (c *routingConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return routingTx{}, nil
}
func (c *routingConn) Ping(context.Context) error { return nil }
func (c *routingConn) record(kind string) {
	routingState.Lock()
	routingState.calls = append(routingState.calls, routingCall{pool: c.pool, kind: kind})
	routingState.Unlock()
}
func (c *routingConn) ExecContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.record("exec")
	return driver.RowsAffected(1), nil
}
func (c *routingConn) QueryContext(ctx context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(c.pool, "fail-") {
		return nil, driver.ErrBadConn
	}
	c.record("query")
	return &routingRows{}, nil
}

var _ driver.ExecerContext = (*routingConn)(nil)
var _ driver.QueryerContext = (*routingConn)(nil)
var _ driver.Pinger = (*routingConn)(nil)

type routingStmt struct {
	conn  *routingConn
	query string
}

func (s routingStmt) Close() error  { return nil }
func (s routingStmt) NumInput() int { return -1 }
func (s routingStmt) Exec([]driver.Value) (driver.Result, error) {
	s.conn.record("exec")
	return driver.RowsAffected(1), nil
}
func (s routingStmt) Query([]driver.Value) (driver.Rows, error) {
	s.conn.record("query")
	return &routingRows{}, nil
}

type routingTx struct{}

func (routingTx) Commit() error   { return nil }
func (routingTx) Rollback() error { return nil }

type routingRows struct{ sent bool }

func (*routingRows) Columns() []string { return []string{"id"} }
func (*routingRows) Close() error      { return nil }
func (r *routingRows) Next(dest []driver.Value) error {
	if r.sent {
		return io.EOF
	}
	r.sent = true
	dest[0] = int64(1)
	return nil
}

func newRoutingDB(t *testing.T, name string) *DB {
	t.Helper()
	sqlDB, err := sql.Open("orm-routing-test", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &DB{pool: sqlx.NewDb(sqlDB, "mysql"), dialect: mysql.Dialect{}}
}
func resetRoutingCalls() {
	routingState.Lock()
	routingState.calls = nil
	routingState.Unlock()
}
func routingCalls() []routingCall {
	routingState.Lock()
	defer routingState.Unlock()
	return append([]routingCall(nil), routingState.calls...)
}
func routingRead(t *testing.T, r *Router, q *Query) {
	t.Helper()
	rows, err := r.QueryContext(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal("expected routing row")
	}
	var id int64
	if err := rows.Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRouterRoundRobinWritesAndStickyReads(t *testing.T) {
	primary := newRoutingDB(t, "primary")
	replicaA := newRoutingDB(t, "replica-a")
	replicaB := newRoutingDB(t, "replica-b")
	q := primary.NewQuery().Table("users").Select("id")

	resetRoutingCalls()
	router, err := NewRouterWithConfig(RoutingConfig{Primary: primary, Replicas: []*DB{replicaA, replicaB}, ReadAfterWrite: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	routingRead(t, router, q)
	routingRead(t, router, q)
	calls := routingCalls()
	if len(calls) != 2 || calls[0].pool != "replica-a" || calls[1].pool != "replica-b" {
		t.Fatalf("round-robin calls = %#v", calls)
	}

	resetRoutingCalls()
	if _, err := router.ExecUpdateContext(context.Background(), primary.NewQuery().Table("users").Where(Eq("id", 1)), map[string]any{"id": 2}); err != nil {
		t.Fatal(err)
	}
	routingRead(t, router, q)
	calls = routingCalls()
	if len(calls) != 2 || calls[0].pool != "primary" || calls[1].pool != "primary" {
		t.Fatalf("write and sticky read calls = %#v", calls)
	}

	resetRoutingCalls()
	noSticky, err := NewRouterWithConfig(RoutingConfig{Primary: primary, Replicas: []*DB{replicaA}, ReadAfterWrite: 0})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noSticky.ExecUpdateContext(context.Background(), primary.NewQuery().Table("users").Where(Eq("id", 1)), map[string]any{"id": 3}); err != nil {
		t.Fatal(err)
	}
	routingRead(t, noSticky, q)
	calls = routingCalls()
	if len(calls) != 2 || calls[0].pool != "primary" || calls[1].pool != "replica-a" {
		t.Fatalf("non-sticky calls = %#v", calls)
	}
}

func TestRouterTransactionStaysOnPrimary(t *testing.T) {
	primary := newRoutingDB(t, "primary")
	replica := newRoutingDB(t, "replica")
	router, err := NewRouterWithConfig(RoutingConfig{Primary: primary, Replicas: []*DB{replica}, ReadAfterWrite: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	resetRoutingCalls()
	tx, err := router.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tx.QueryContext(context.Background(), primary.NewQuery().Table("users").Select("id"))
	if err != nil {
		t.Fatal(err)
	}
	_ = rows.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	calls := routingCalls()
	if len(calls) != 1 || calls[0].pool != "primary" {
		t.Fatalf("transaction calls = %#v", calls)
	}
	resetRoutingCalls()
	routingRead(t, router, primary.NewQuery().Table("users").Select("id"))
	calls = routingCalls()
	if len(calls) != 1 || calls[0].pool != "primary" {
		t.Fatalf("post-commit consistency calls = %#v", calls)
	}
}

func TestRouterValidationAndBuildErrorsDoNotTouchPools(t *testing.T) {
	primary := newRoutingDB(t, "primary")
	replica := newRoutingDB(t, "replica")
	if _, err := NewRouterWithConfig(RoutingConfig{Primary: primary, Replicas: []*DB{primary}}); err == nil {
		t.Fatal("duplicate pool accepted")
	}
	if _, err := NewRouterWithConfig(RoutingConfig{Primary: primary, ReadAfterWrite: -time.Second}); err == nil {
		t.Fatal("negative consistency window accepted")
	}
	router, err := NewRouterWithConfig(RoutingConfig{Primary: primary, Replicas: []*DB{replica}, ReadAfterWrite: 0})
	if err != nil {
		t.Fatal(err)
	}
	resetRoutingCalls()
	if _, err := router.QueryContext(context.Background(), New(mysql.Dialect{}).Select("id")); err == nil {
		t.Fatal("invalid query unexpectedly succeeded")
	}
	if calls := routingCalls(); len(calls) != 0 {
		t.Fatalf("build error touched pools: %#v", calls)
	}
}

func TestRouterReplicaEjectionAndLazyRecovery(t *testing.T) {
	primary := newRoutingDB(t, "primary")
	replica := newRoutingDB(t, "replica")
	router, err := NewRouterWithConfig(RoutingConfig{
		Primary:                 primary,
		Replicas:                []*DB{replica},
		ReadAfterWrite:          0,
		ReplicaRecoveryInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	router.replicas[0].markFailure(router.recoveryInterval)

	db, selected, err := router.readDB(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if db != primary || selected != nil {
		t.Fatalf("unhealthy replica was selected: db=%p selected=%v", db, selected != nil)
	}
	if health := router.ReplicaHealth(); len(health) != 1 || health[0].Healthy {
		t.Fatalf("replica health after ejection = %#v", health)
	}

	time.Sleep(20 * time.Millisecond)
	db, selected, err = router.readDB(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if db != replica || selected == nil {
		t.Fatalf("healthy replica was not recovered: db=%p selected=%v", db, selected != nil)
	}
	if health := router.ReplicaHealth(); len(health) != 1 || !health[0].Healthy || !health[0].NextProbeAt.IsZero() {
		t.Fatalf("replica health after recovery = %#v", health)
	}
}

func TestRouterEjectsReplicaAfterConnectivityFailureAndFallsBack(t *testing.T) {
	primary := newRoutingDB(t, "primary")
	replica := newRoutingDB(t, "fail-replica")
	router, err := NewRouterWithConfig(RoutingConfig{
		Primary:                 primary,
		Replicas:                []*DB{replica},
		ReadAfterWrite:          0,
		ReplicaRecoveryInterval: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	query := primary.NewQuery().Table("users").Select("id")
	if _, err := router.QueryContext(context.Background(), query); !errors.Is(err, driver.ErrBadConn) {
		t.Fatalf("first replica failure = %v, want driver.ErrBadConn", err)
	}
	health := router.ReplicaHealth()
	if len(health) != 1 || health[0].Healthy {
		t.Fatalf("replica was not ejected after connectivity failure: %#v", health)
	}
	rows, err := router.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatalf("fallback primary query failed: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("fallback primary returned no row")
	}
	if calls := routingCalls(); len(calls) == 0 || calls[len(calls)-1].pool != "primary" {
		t.Fatalf("fallback did not use primary: %#v", calls)
	}
}
