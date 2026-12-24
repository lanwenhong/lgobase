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

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func init() { sql.Register("orm-model-write", modelWriteDriver{}) }

type modelWriteDriver struct{}

func (modelWriteDriver) Open(name string) (driver.Conn, error) {
	return &modelWriteConn{mode: name}, nil
}

type modelWriteConn struct{ mode string }

func (c *modelWriteConn) Prepare(query string) (driver.Stmt, error) {
	return &modelWriteStmt{mode: c.mode, query: query}, nil
}
func (*modelWriteConn) Close() error              { return nil }
func (*modelWriteConn) Begin() (driver.Tx, error) { return modelWriteTx{}, nil }

type modelWriteTx struct{}

func (modelWriteTx) Commit() error   { return nil }
func (modelWriteTx) Rollback() error { return nil }

type modelWriteStmt struct {
	mode  string
	query string
}

func (*modelWriteStmt) Close() error  { return nil }
func (*modelWriteStmt) NumInput() int { return -1 }
func (s *modelWriteStmt) Exec(args []driver.Value) (driver.Result, error) {
	modelWriteRecord(s.query, args)
	return modelWriteResult{id: 42, affected: int64(strings.Count(s.query, "), (")) + 1}, nil
}
func (s *modelWriteStmt) Query(args []driver.Value) (driver.Rows, error) {
	modelWriteRecord(s.query, args)
	return newModelWriteRows(strings.Count(s.query, "), (") + 1), nil
}

type modelWriteResult struct {
	id       int64
	affected int64
}

func (r modelWriteResult) LastInsertId() (int64, error) { return r.id, nil }
func (r modelWriteResult) RowsAffected() (int64, error) { return r.affected, nil }

type modelWriteRows struct {
	count int
	sent  int
}

func newModelWriteRows(count int) *modelWriteRows { return &modelWriteRows{count: count} }

func (*modelWriteRows) Columns() []string { return []string{"id"} }
func (*modelWriteRows) Close() error      { return nil }
func (r *modelWriteRows) Next(dest []driver.Value) error {
	if r.sent >= r.count {
		return io.EOF
	}
	dest[0] = int64(43 + r.sent)
	r.sent++
	return nil
}

type modelWriteCall struct {
	query string
	args  []driver.Value
}

var modelWriteState struct {
	sync.Mutex
	call modelWriteCall
}

func modelWriteReset() {
	modelWriteState.Lock()
	defer modelWriteState.Unlock()
	modelWriteState.call = modelWriteCall{}
}

func modelWriteRecord(query string, args []driver.Value) {
	modelWriteState.Lock()
	defer modelWriteState.Unlock()
	modelWriteState.call = modelWriteCall{query: query, args: append([]driver.Value(nil), args...)}
}

func modelWriteLastCall() modelWriteCall {
	modelWriteState.Lock()
	defer modelWriteState.Unlock()
	return modelWriteCall{query: modelWriteState.call.query, args: append([]driver.Value(nil), modelWriteState.call.args...)}
}

type writeUser struct {
	ID     int64  `lorm:"column:id;primaryKey;autoIncrement"`
	Name   string `lorm:"column:name"`
	Count  int    `lorm:"column:count"`
	Secret string `lorm:"-"`
}

func newModelWriteDB(t *testing.T, mode string, dialect Dialect) *DB {
	t.Helper()
	modelWriteReset()
	sqlDB, err := sql.Open("orm-model-write", mode)
	if err != nil {
		t.Fatal(err)
	}
	db, err := WrapSQLDB(sqlDB, dialect)
	if err != nil {
		_ = sqlDB.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestCreateContextBackfillsAutoIncrementForMySQLAndPostgres(t *testing.T) {
	myDB := newModelWriteDB(t, "mysql", mysql.Dialect{})
	user := &writeUser{Name: "alice", Count: 0}
	if _, err := myDB.CreateContext(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if user.ID != 42 {
		t.Fatalf("mysql generated id = %d", user.ID)
	}
	call := modelWriteLastCall()
	if call.query != "INSERT INTO `write_users` (`count`, `name`) VALUES (?, ?)" || len(call.args) != 2 || call.args[0] != int64(0) || call.args[1] != "alice" {
		t.Fatalf("mysql insert = %#v", call)
	}

	pgDB := newModelWriteDB(t, "postgres", postgres.Dialect{})
	pgUser := &writeUser{Name: "bob"}
	pgResult, err := pgDB.CreateContext(context.Background(), pgUser)
	if err != nil {
		t.Fatal(err)
	}
	if pgUser.ID != 43 {
		t.Fatalf("postgres generated id = %d", pgUser.ID)
	}
	if affected, err := pgResult.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("postgres rows affected = %d, err %v", affected, err)
	}
	call = modelWriteLastCall()
	if call.query != `INSERT INTO "write_users" ("count", "name") VALUES ($1, $2) RETURNING "id"` {
		t.Fatalf("postgres insert = %#v", call)
	}
}

func TestCreateContextExplicitlyIncludesZeroAutoIncrement(t *testing.T) {
	db := newModelWriteDB(t, "mysql", mysql.Dialect{})
	user := &writeUser{Name: "explicit"}
	if _, err := db.CreateContext(context.Background(), user, "id", "name"); err != nil {
		t.Fatal(err)
	}
	if user.ID != 0 {
		t.Fatalf("explicit zero id was changed to %d", user.ID)
	}
	call := modelWriteLastCall()
	if call.query != "INSERT INTO `write_users` (`id`, `name`) VALUES (?, ?)" || call.args[0] != int64(0) {
		t.Fatalf("explicit insert = %#v", call)
	}
}

func TestUpdateAndDeleteModelContextRequirePrimaryKeyAndBindZeroValues(t *testing.T) {
	db := newModelWriteDB(t, "mysql", mysql.Dialect{})
	user := writeUser{ID: 7, Name: "", Count: 0}
	if _, err := db.UpdateModelContext(context.Background(), nil, &user); err != nil {
		t.Fatal(err)
	}
	call := modelWriteLastCall()
	if call.query != "UPDATE `write_users` SET `count` = ?, `name` = ? WHERE `id` = ?" || len(call.args) != 3 || call.args[0] != int64(0) || call.args[1] != "" || call.args[2] != int64(7) {
		t.Fatalf("update = %#v", call)
	}

	modelWriteReset()
	if _, err := db.DeleteModelContext(context.Background(), nil, &user); err != nil {
		t.Fatal(err)
	}
	call = modelWriteLastCall()
	if call.query != "DELETE FROM `write_users` WHERE `id` = ?" || len(call.args) != 1 || call.args[0] != int64(7) {
		t.Fatalf("delete = %#v", call)
	}

	modelWriteReset()
	missing := writeUser{Name: "missing"}
	if _, err := db.UpdateModelContext(context.Background(), nil, &missing); !errors.Is(err, ErrMissingKeyValue) {
		t.Fatalf("missing update key = %v", err)
	}
	if call := modelWriteLastCall(); call.query != "" {
		t.Fatalf("missing key touched driver: %#v", call)
	}
	if _, err := db.DeleteModelContext(context.Background(), nil, &missing); !errors.Is(err, ErrMissingKeyValue) {
		t.Fatalf("missing delete key = %v", err)
	}
}

func TestModelWriteSelectionAndInjectionRejection(t *testing.T) {
	db := newModelWriteDB(t, "mysql", mysql.Dialect{})
	user := writeUser{ID: 9, Name: "alice", Count: 3}
	if _, err := db.UpdateModelContext(context.Background(), nil, &user, "name"); err != nil {
		t.Fatal(err)
	}
	call := modelWriteLastCall()
	if call.query != "UPDATE `write_users` SET `name` = ? WHERE `id` = ?" || call.args[0] != "alice" || call.args[1] != int64(9) {
		t.Fatalf("selected update = %#v", call)
	}

	modelWriteReset()
	if _, err := db.UpdateModelContext(context.Background(), nil, &user, "id"); !errors.Is(err, ErrInvalidValues) {
		t.Fatalf("primary key selection error = %v", err)
	}
	if call := modelWriteLastCall(); call.query != "" {
		t.Fatalf("primary key selection touched driver: %#v", call)
	}
	if _, err := db.CreateContext(context.Background(), &user, "name; DROP TABLE users"); !errors.Is(err, ErrInvalidValues) {
		t.Fatalf("unsafe selection error = %v", err)
	}
	if call := modelWriteLastCall(); call.query != "" {
		t.Fatalf("unsafe selection touched driver: %#v", call)
	}
}

func TestCreateInBatchesContextSplitsChunksAndReturnsAffectedRows(t *testing.T) {
	db := newModelWriteDB(t, "mysql", mysql.Dialect{})
	users := []writeUser{{ID: 1, Name: "a"}, {ID: 2, Name: "b"}, {ID: 3, Name: "c"}}
	affected, err := db.CreateInBatchesContext(context.Background(), &users, 2, "id", "name")
	if err != nil || affected != 3 {
		t.Fatalf("batch affected = %d, err %v", affected, err)
	}
	call := modelWriteLastCall()
	if call.query != "INSERT INTO `write_users` (`id`, `name`) VALUES (?, ?)" || len(call.args) != 2 || call.args[0] != int64(3) || call.args[1] != "c" {
		t.Fatalf("last batch insert = %#v", call)
	}

	modelWriteReset()
	autoUsers := []writeUser{{Name: "a"}, {Name: "b"}}
	if _, err := db.CreateInBatchesContext(context.Background(), &autoUsers, 2); !errors.Is(err, ErrUnsupportedClause) {
		t.Fatalf("mysql batch auto key error = %v", err)
	}
	if call := modelWriteLastCall(); call.query != "" {
		t.Fatalf("unsupported batch auto key touched driver: %#v", call)
	}
}

func TestCreateInBatchesContextUsesPostgresReturningForAutoKeys(t *testing.T) {
	db := newModelWriteDB(t, "postgres", postgres.Dialect{})
	users := []*writeUser{{Name: "a"}, {Name: "b"}}
	affected, err := db.CreateInBatchesContext(context.Background(), &users, 2)
	if err != nil || affected != 2 || users[0].ID != 43 || users[1].ID != 44 {
		t.Fatalf("postgres batch users = %#v, affected %d, err %v", users, affected, err)
	}
	call := modelWriteLastCall()
	if call.query != `INSERT INTO "write_users" ("count", "name") VALUES ($1, $2), ($3, $4) RETURNING "id"` {
		t.Fatalf("postgres batch insert = %#v", call)
	}
}
