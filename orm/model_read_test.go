package orm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

func init() { sql.Register("orm-model-read", modelReadDriver{}) }

type modelReadDriver struct{}

func (modelReadDriver) Open(name string) (driver.Conn, error) {
	return &modelReadConn{mode: name}, nil
}

type modelReadConn struct{ mode string }

func (c *modelReadConn) Prepare(query string) (driver.Stmt, error) {
	return &modelReadStmt{mode: c.mode, query: query}, nil
}
func (*modelReadConn) Close() error              { return nil }
func (*modelReadConn) Begin() (driver.Tx, error) { return modelReadTx{}, nil }

type modelReadTx struct{}

func (modelReadTx) Commit() error   { return nil }
func (modelReadTx) Rollback() error { return nil }

type modelReadStmt struct {
	mode  string
	query string
}

func (*modelReadStmt) Close() error  { return nil }
func (*modelReadStmt) NumInput() int { return -1 }
func (*modelReadStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(1), nil
}
func (s *modelReadStmt) Query(args []driver.Value) (driver.Rows, error) {
	modelReadRecord(s.query, args)
	return newModelReadRowsForQuery(s.mode, args), nil
}

type modelReadCall struct {
	query string
	args  []driver.Value
}

var modelReadState struct {
	sync.Mutex
	call  modelReadCall
	calls int
}

func modelReadRecord(query string, args []driver.Value) {
	modelReadState.Lock()
	defer modelReadState.Unlock()
	modelReadState.call = modelReadCall{query: query, args: append([]driver.Value(nil), args...)}
	modelReadState.calls++
}

func modelReadReset() {
	modelReadState.Lock()
	defer modelReadState.Unlock()
	modelReadState.call = modelReadCall{}
	modelReadState.calls = 0
}

func modelReadCallCount() int {
	modelReadState.Lock()
	defer modelReadState.Unlock()
	return modelReadState.calls
}

func modelReadLastCall() modelReadCall {
	modelReadState.Lock()
	defer modelReadState.Unlock()
	return modelReadCall{query: modelReadState.call.query, args: append([]driver.Value(nil), modelReadState.call.args...)}
}

type modelReadRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func newModelReadRows(mode string) *modelReadRows {
	switch mode {
	case "empty":
		return &modelReadRows{columns: []string{"id", "name", "nickname"}}
	case "null-pointer":
		return &modelReadRows{
			columns: []string{"id", "name", "nickname"},
			values:  [][]driver.Value{{int64(1), "alice", nil}},
		}
	case "null-name":
		return &modelReadRows{
			columns: []string{"id", "name", "nickname"},
			values:  [][]driver.Value{{int64(1), nil, "alice"}},
		}
	case "scanner-null":
		return &modelReadRows{columns: []string{"id", "status"}, values: [][]driver.Value{{int64(1), nil}}}
	case "embedded":
		return &modelReadRows{
			columns: []string{"id", "created_at"},
			values:  [][]driver.Value{{int64(1), time.Date(2026, 12, 21, 10, 20, 30, 0, time.UTC)}},
		}
	case "single":
		return &modelReadRows{
			columns: []string{"id", "name", "nickname"},
			values:  [][]driver.Value{{int64(1), "alice", "ally"}},
		}
	case "count":
		return &modelReadRows{columns: []string{"count"}, values: [][]driver.Value{{int64(2)}}}
	case "pluck":
		return &modelReadRows{columns: []string{"name"}, values: [][]driver.Value{{"alice"}, {"bob"}}}
	case "pluck-int":
		return &modelReadRows{columns: []string{"id"}, values: [][]driver.Value{{int64(1)}, {int64(2)}}}
	case "pluck-null":
		return &modelReadRows{columns: []string{"name"}, values: [][]driver.Value{{"alice"}, {nil}}}
	default:
		return &modelReadRows{
			columns: []string{"id", "name", "nickname"},
			values: [][]driver.Value{
				{int64(1), "alice", "ally"},
				{int64(2), "bob", nil},
			},
		}
	}
}

func newModelReadRowsForQuery(mode string, args []driver.Value) *modelReadRows {
	rows := newModelReadRows(mode)
	if mode != "multi" || len(args) < 2 {
		return rows
	}
	limit, limitOK := args[len(args)-2].(int64)
	offset, offsetOK := args[len(args)-1].(int64)
	if !limitOK || !offsetOK || limit < 0 || offset < 0 {
		return rows
	}
	if offset >= int64(len(rows.values)) {
		rows.values = nil
		return rows
	}
	end := offset + limit
	if end > int64(len(rows.values)) {
		end = int64(len(rows.values))
	}
	rows.values = rows.values[offset:end]
	return rows
}

func (r *modelReadRows) Columns() []string { return r.columns }
func (*modelReadRows) Close() error        { return nil }
func (r *modelReadRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}

type readUser struct {
	ID       int64  `lorm:"column:id;primaryKey"`
	Name     string `lorm:"column:name"`
	Nickname *string
}

type ReadAudit struct {
	CreatedAt time.Time `lorm:"column:created_at"`
}

type readEmbeddedUser struct {
	ID         int64 `lorm:"column:id;primaryKey"`
	*ReadAudit `lorm:"embedded"`
}

type readScanner struct {
	Value string
	Valid bool
}

func (s *readScanner) Scan(value any) error {
	if value == nil {
		s.Value = ""
		s.Valid = false
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return fmt.Errorf("readScanner wants string, got %T", value)
	}
	s.Value = text
	s.Valid = true
	return nil
}

type readScannerUser struct {
	ID     int64       `lorm:"column:id;primaryKey"`
	Status readScanner `lorm:"column:status"`
}

func newModelReadDB(t *testing.T, mode string) *DB {
	t.Helper()
	sqlDB, err := sql.Open("orm-model-read", mode)
	if err != nil {
		t.Fatal(err)
	}
	db, err := WrapSQLDB(sqlDB, mysql.Dialect{})
	if err != nil {
		sqlDB.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	modelReadReset()
	return db
}

func TestFindContextReadsStructSliceAndBindsValues(t *testing.T) {
	db := newModelReadDB(t, "multi")
	secret := "alice' OR 1=1 --"
	var users []readUser
	if err := db.FindContext(context.Background(), db.Model(readUser{}).Where(Eq("name", secret)), &users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0].ID != 1 || users[0].Nickname == nil || *users[0].Nickname != "ally" || users[1].Nickname != nil {
		t.Fatalf("users = %#v", users)
	}
	call := modelReadLastCall()
	if !strings.Contains(call.query, "WHERE `name` = ?") || strings.Contains(call.query, secret) || len(call.args) != 1 || call.args[0] != secret {
		t.Fatalf("recorded query = %#v", call)
	}
}

func TestFindContextReadsPointerSliceAndEmptyResults(t *testing.T) {
	db := newModelReadDB(t, "multi")
	var users []*readUser
	if err := db.FindContext(context.Background(), nil, &users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0] == nil || users[1] == nil || users[1].ID != 2 {
		t.Fatalf("pointer users = %#v", users)
	}

	emptyDB := newModelReadDB(t, "empty")
	var empty []readUser
	if err := emptyDB.FindContext(context.Background(), nil, &empty); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty result = %#v, err %v", empty, err)
	}
	var one readUser
	if err := emptyDB.FindContext(context.Background(), nil, &one); err != nil {
		t.Fatalf("Find into struct should allow empty result, got %v", err)
	}
}

func TestFirstLastTakeContextApplySingleRowRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mode  modelReadMode
		order string
		want  string
	}{
		{name: "first", mode: modelReadFirst, order: "ORDER BY `id` ASC", want: "alice"},
		{name: "last", mode: modelReadLast, order: "ORDER BY `id` DESC", want: "alice"},
		{name: "take", mode: modelReadTake, order: "", want: "alice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newModelReadDB(t, "single")
			var user readUser
			var err error
			switch tc.mode {
			case modelReadFirst:
				err = db.FirstContext(context.Background(), nil, &user)
			case modelReadLast:
				err = db.LastContext(context.Background(), nil, &user)
			default:
				err = db.TakeContext(context.Background(), nil, &user)
			}
			if err != nil || user.Name != tc.want {
				t.Fatalf("user = %#v, err %v", user, err)
			}
			call := modelReadLastCall()
			if !strings.Contains(call.query, tc.order) || !strings.Contains(call.query, "LIMIT ?") || len(call.args) != 1 || call.args[0] != int64(1) {
				t.Fatalf("single-row query = %#v", call)
			}
		})
	}

	emptyDB := newModelReadDB(t, "empty")
	var user readUser
	if err := emptyDB.TakeContext(context.Background(), nil, &user); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Take empty error = %v", err)
	}
	var users []readUser
	if err := emptyDB.FirstContext(context.Background(), nil, &users); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("First slice error = %v", err)
	}
}

func TestTxModelReadUsesSameContextMapper(t *testing.T) {
	db := newModelReadDB(t, "single")
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var user readUser
	if err := tx.FirstContext(context.Background(), nil, &user); err != nil || user.ID != 1 {
		t.Fatalf("tx first = %#v, err %v", user, err)
	}
}

func TestFindInBatchesContextPaginatesAndInvokesCallback(t *testing.T) {
	db := newModelReadDB(t, "multi")
	var users []readUser
	var ids []int64
	err := db.FindInBatchesContext(context.Background(), nil, &users, 1, func(batch int, dest any) error {
		batchUsers, ok := dest.(*[]readUser)
		if !ok || len(*batchUsers) != 1 || (*batchUsers)[0].ID != int64(batch) {
			t.Fatalf("batch %d destination = %#v", batch, dest)
		}
		ids = append(ids, (*batchUsers)[0].ID)
		return nil
	})
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("batch ids = %#v, err %v", ids, err)
	}
	if modelReadCallCount() != 3 {
		t.Fatalf("batch query count = %d, want data batches plus empty terminator", modelReadCallCount())
	}
	if err := db.FindInBatchesContext(context.Background(), nil, &users, 0, func(int, any) error { return nil }); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("invalid batch size error = %v", err)
	}
}

func TestCountContextIgnoresPaginationAndPreservesGroupedSemantics(t *testing.T) {
	db := newModelReadDB(t, "count")
	query := db.NewQuery().Table("orders").Where(Eq("state", "paid")).OrderBy("id", Desc).Limit(10).Offset(3)
	count, err := db.CountContext(context.Background(), query)
	if err != nil || count != 2 {
		t.Fatalf("count = %d, err %v", count, err)
	}
	call := modelReadLastCall()
	if !strings.Contains(call.query, "SELECT COUNT(*) FROM `orders` WHERE `state` = ?") || strings.Contains(call.query, "LIMIT") || strings.Contains(call.query, "OFFSET") || len(call.args) != 1 || call.args[0] != "paid" {
		t.Fatalf("count query = %#v", call)
	}

	modelReadReset()
	grouped := db.NewQuery().Table("orders").Select("merchant_id").GroupBy("merchant_id").Limit(10)
	if _, err := db.CountContext(context.Background(), grouped); err != nil {
		t.Fatal(err)
	}
	call = modelReadLastCall()
	if !strings.Contains(call.query, "SELECT COUNT(*) FROM (SELECT `merchant_id` FROM `orders` GROUP BY `merchant_id`) AS `lorm_count`") || strings.Contains(call.query, "LIMIT") {
		t.Fatalf("grouped count query = %#v", call)
	}
}

func TestPluckContextBindsColumnValuesAndSupportsNullPointers(t *testing.T) {
	db := newModelReadDB(t, "pluck")
	var names []string
	if err := db.PluckContext(context.Background(), db.Model(readUser{}).Where(Eq("state", "paid")), "name", &names); err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "alice,bob" {
		t.Fatalf("names = %#v", names)
	}
	call := modelReadLastCall()
	if !strings.Contains(call.query, "SELECT `name` FROM `read_users` WHERE `state` = ?") || len(call.args) != 1 || call.args[0] != "paid" {
		t.Fatalf("pluck query = %#v", call)
	}

	nullDB := newModelReadDB(t, "pluck-null")
	var pointers []*string
	if err := nullDB.PluckContext(context.Background(), nil, "name", &pointers); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil pluck query error = %v", err)
	}
	if err := nullDB.PluckContext(context.Background(), nullDB.Model(readUser{}), "name", &pointers); err != nil || len(pointers) != 2 || pointers[0] == nil || pointers[1] != nil {
		t.Fatalf("nullable pluck = %#v, err %v", pointers, err)
	}
}

func TestPluckContextFastIntPath(t *testing.T) {
	db := newModelReadDB(t, "pluck-int")
	var ids []int
	if err := db.PluckContext(context.Background(), db.Model(readUser{}), "id", &ids); err != nil {
		t.Fatal(err)
	}
	if strings.Join([]string{fmt.Sprint(ids[0]), fmt.Sprint(ids[1])}, ",") != "1,2" {
		t.Fatalf("ids = %#v", ids)
	}
}

func TestCountAndPluckRejectUnsafeInputsBeforeDriver(t *testing.T) {
	db := newModelReadDB(t, "count")
	unsafe := db.NewQuery().Table("orders; DROP TABLE orders")
	if _, err := db.CountContext(context.Background(), unsafe); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("unsafe count error = %v", err)
	}
	if call := modelReadLastCall(); call.query != "" {
		t.Fatalf("unsafe count touched driver: %#v", call)
	}
	var names []string
	if err := db.PluckContext(context.Background(), db.Model(readUser{}), "name; DROP TABLE users", &names); !errors.Is(err, ErrInvalidIdentifier) {
		t.Fatalf("unsafe pluck error = %v", err)
	}
	if call := modelReadLastCall(); call.query != "" {
		t.Fatalf("unsafe pluck touched driver: %#v", call)
	}
}

func TestModelReadHandlesNullScannerAndEmbeddedPointer(t *testing.T) {
	db := newModelReadDB(t, "null-pointer")
	var user readUser
	if err := db.TakeContext(context.Background(), nil, &user); err != nil || user.Nickname != nil {
		t.Fatalf("NULL pointer result = %#v, err %v", user, err)
	}

	nullNameDB := newModelReadDB(t, "null-name")
	if err := nullNameDB.TakeContext(context.Background(), nil, &user); !errors.Is(err, ErrInvalidConversion) {
		t.Fatalf("NULL string error = %v", err)
	}

	scannerDB := newModelReadDB(t, "scanner-null")
	var scanned readScannerUser
	if err := scannerDB.TakeContext(context.Background(), nil, &scanned); err != nil || scanned.Status.Valid {
		t.Fatalf("scanner NULL result = %#v, err %v", scanned, err)
	}

	embeddedDB := newModelReadDB(t, "embedded")
	var embedded readEmbeddedUser
	if err := embeddedDB.TakeContext(context.Background(), nil, &embedded); err != nil || embedded.ReadAudit == nil || embedded.CreatedAt.Year() != 2026 {
		t.Fatalf("embedded result = %#v, err %v", embedded, err)
	}
}

func TestModelReadRejectsInvalidDestinationAndMultipleStructRowsBeforeUnsafeWork(t *testing.T) {
	db := newModelReadDB(t, "multi")
	if err := db.FindContext(context.Background(), nil, nil); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("nil destination error = %v", err)
	}
	if call := modelReadLastCall(); call.query != "" {
		t.Fatalf("invalid destination touched driver: %#v", call)
	}
	var user readUser
	if err := db.FindContext(context.Background(), nil, &user); !errors.Is(err, ErrInvalidRow) {
		t.Fatalf("multiple struct rows error = %v", err)
	}
}
