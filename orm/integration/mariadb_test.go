package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
)

// TestMariaDBCompatibility runs when ORM_MARIADB_DSN points at an isolated
// MariaDB database. It is skipped locally when MariaDB is not installed, while
// keeping a real-server regression entry point for the compatibility matrix.
func TestMariaDBCompatibility(t *testing.T) {
	dsn := os.Getenv("ORM_MARIADB_DSN")
	if dsn == "" {
		t.Skip("set ORM_MARIADB_DSN to run the MariaDB compatibility test")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			t.Error(err)
		}
	}()

	var version string
	if err := tx.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		t.Fatal(err)
	}
	t.Logf("MariaDB server %s", version)
	if _, err := tx.ExecContext(ctx, "CREATE TEMPORARY TABLE orm_mariadb_users (id INTEGER PRIMARY KEY, name VARCHAR(128), score INTEGER)"); err != nil {
		t.Fatal(err)
	}

	d := mariadb.Dialect{ServerVersion: version}
	users := orm.New(d).Table("orm_mariadb_users")
	insert := users.Returning("id", "name")
	insertSQL, insertArgs, err := insert.BuildInsert(map[string]any{"id": 1, "name": "安全值", "score": 7})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tx.QueryContext(ctx, insertSQL, insertArgs...)
	if err != nil {
		t.Fatalf("insert returning %s: %v", insertSQL, err)
	}
	var id int
	var name string
	if !rows.Next() || rows.Scan(&id, &name) != nil || id != 1 || name != "安全值" {
		t.Fatalf("unexpected INSERT RETURNING row id=%d name=%q err=%v", id, name, rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	replaceSQL, replaceArgs, err := users.Returning("id", "name").BuildReplace(map[string]any{"id": 1, "name": "替换值", "score": 9})
	if err != nil {
		t.Fatal(err)
	}
	rows, err = tx.QueryContext(ctx, replaceSQL, replaceArgs...)
	if err != nil {
		t.Fatalf("replace returning %s: %v", replaceSQL, err)
	}
	if !rows.Next() || rows.Scan(&id, &name) != nil || id != 1 || name != "替换值" {
		t.Fatalf("unexpected REPLACE RETURNING row id=%d name=%q err=%v", id, name, rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	replaceSelectSQL, replaceSelectArgs, err := users.Returning("id").BuildReplaceSelect(
		[]string{"id", "name", "score"},
		users.Select("id", "name", "score").Where(orm.Eq("id", 1)),
	)
	if err != nil {
		t.Fatal(err)
	}
	rows, err = tx.QueryContext(ctx, replaceSelectSQL, replaceSelectArgs...)
	if err != nil {
		t.Fatalf("replace select returning %s: %v", replaceSelectSQL, err)
	}
	if !rows.Next() || rows.Scan(&id) != nil || id != 1 {
		t.Fatalf("unexpected REPLACE SELECT RETURNING id=%d err=%v", id, rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	upsert := users.OnAnyConflict().DoUpdate(map[string]any{"name": orm.Incoming("name")})
	upsertSQL, upsertArgs, err := upsert.BuildInsert(map[string]any{"id": 1, "name": "更新值", "score": 8})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, upsertSQL, upsertArgs...); err != nil {
		t.Fatalf("upsert %s: %v", upsertSQL, err)
	}

	deleteSQL, deleteArgs, err := users.Where(orm.Eq("id", 1)).Returning("id").BuildDelete()
	if err != nil {
		t.Fatal(err)
	}
	rows, err = tx.QueryContext(ctx, deleteSQL, deleteArgs...)
	if err != nil {
		t.Fatalf("delete returning %s: %v", deleteSQL, err)
	}
	if !rows.Next() || rows.Scan(&id) != nil || id != 1 {
		t.Fatalf("unexpected DELETE RETURNING row id=%d err=%v", id, rows.Err())
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := tx.ExecContext(ctx, "INSERT INTO orm_mariadb_users (id, name, score) VALUES (2, 'two', 2), (3, 'three', 3)"); err != nil {
		t.Fatal(err)
	}
	left := users.Select("id").Where(orm.Gt("id", 1))
	right := users.Select("id").Where(orm.Eq("id", 2))
	setSQL, setArgs, err := left.Intersect(right).BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	var setID int
	if err := tx.QueryRowContext(ctx, setSQL, setArgs...).Scan(&setID); err != nil || setID != 2 {
		t.Fatalf("INTERSECT result id=%d err=%v SQL=%s", setID, err, setSQL)
	}

	pageSQL, pageArgs, err := users.Select("id").OrderBy("id", orm.Asc).Limit(1).Offset(1).BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, pageSQL, pageArgs...).Scan(&setID); err != nil || setID != 3 {
		t.Fatalf("pagination result id=%d err=%v SQL=%s", setID, err, pageSQL)
	}

	fetchSQL, fetchArgs, err := users.Select("id").OrderBy("id", orm.Asc).Offset(1).Fetch(1).BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, fetchSQL, fetchArgs...).Scan(&setID); err != nil || setID != 3 {
		t.Fatalf("FETCH result id=%d err=%v SQL=%s", setID, err, fetchSQL)
	}

	lockSQL, lockArgs, err := users.Where(orm.Eq("id", 2)).ForShare().BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, lockSQL, lockArgs...).Scan(&setID, new(string), new(int)); err != nil || setID != 2 {
		t.Fatalf("shared lock result id=%d err=%v SQL=%s", setID, err, lockSQL)
	}
}

func TestMariaDBSystemVersionedTable(t *testing.T) {
	dsn := os.Getenv("ORM_MARIADB_DSN")
	if dsn == "" {
		t.Skip("set ORM_MARIADB_DSN to run the MariaDB system-versioned test")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	const table = "orm_mariadb_system_history"
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
	_, err = db.ExecContext(ctx, "CREATE TABLE "+table+" (id INT PRIMARY KEY, name VARCHAR(128), valid_from TIMESTAMP(6) GENERATED ALWAYS AS ROW START, valid_to TIMESTAMP(6) GENERATED ALWAYS AS ROW END, PERIOD FOR SYSTEM_TIME(valid_from, valid_to)) WITH SYSTEM VERSIONING")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (id, name) VALUES (?, ?)", 1, "版本安全值"); err != nil {
		t.Fatal(err)
	}

	d := mariadb.Dialect{ServerVersion: "13.1.2-MariaDB"}
	q := orm.New(d).Table(table).ForSystemTimeAll().Select("id", "name")
	sqlText, args, err := q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	var id int
	var name string
	if err := db.QueryRowContext(ctx, sqlText, args...).Scan(&id, &name); err != nil {
		t.Fatalf("system-time all %s: %v", sqlText, err)
	}
	if id != 1 || name != "版本安全值" {
		t.Fatalf("system-time row = %d, %q", id, name)
	}

	// A future bound timestamp must still see the current row. The value is
	// passed as a parameter, so quote and comment characters cannot alter SQL.
	asOf := time.Now().UTC().Add(24 * time.Hour)
	q = orm.New(d).Table(table).ForSystemTimeAsOf(asOf).Select("id")
	sqlText, args, err = q.BuildSelect()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, sqlText, args...).Scan(&id); err != nil {
		t.Fatalf("system-time as-of %s: %v", sqlText, err)
	}
	if id != 1 {
		t.Fatalf("system-time as-of id = %d", id)
	}
}
