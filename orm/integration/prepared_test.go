package integration_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mariadb"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func TestPreparedSelectDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
		{name: "mariadb", driver: "mysql", env: "ORM_MARIADB_DSN", d: mariadb.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run prepared statement integration", tc.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{
				Driver:       tc.driver,
				DSN:          dsn,
				Dialect:      tc.d,
				MaxOpenConns: 1,
				MaxIdleConns: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			const table = "orm_prepared_api"
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(256), score INTEGER)"); err != nil {
				t.Fatal(err)
			}
			base := db.NewQuery().Table(table)
			if _, err := db.ExecInsertContext(ctx, base, map[string]any{"id": 1, "note": "safe"}); err != nil {
				t.Fatal(err)
			}

			query := base.Select("id", "note").Where(orm.Eq("note", "safe"))
			prepared, err := db.PrepareContext(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			if prepared.SQL() == "" {
				t.Fatal("prepared SQL is empty")
			}
			defer prepared.Close()

			row, err := prepared.QueryRowContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var id int
			var note string
			if err := row.Scan(&id, &note); err != nil || id != 1 || note != "safe" {
				t.Fatalf("default prepared arguments returned id=%d note=%q err=%v", id, note, err)
			}

			malicious := "safe' OR 1=1 /*"
			row, err = prepared.QueryRowContext(ctx, malicious)
			if err != nil {
				t.Fatal(err)
			}
			if err := row.Scan(&id, &note); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("bound malicious value scan error = %v", err)
			}
			if _, err := prepared.QueryRowContext(ctx, 1, 2); !errors.Is(err, orm.ErrInvalidValues) {
				t.Fatalf("argument count error = %v", err)
			}

			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			txPrepared, err := tx.PrepareContext(ctx, query)
			if err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err := txPrepared.Close(); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPreparedWriteDualDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		driver string
		env    string
		d      orm.Dialect
	}{
		{name: "mysql", driver: "mysql", env: "ORM_MYSQL_DSN", d: mysql.Dialect{}},
		{name: "postgres", driver: "postgres", env: "ORM_POSTGRES_DSN", d: postgres.Dialect{}},
		{name: "mariadb", driver: "mysql", env: "ORM_MARIADB_DSN", d: mariadb.Dialect{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dsn := os.Getenv(tc.env)
			if dsn == "" {
				t.Skipf("set %s to run prepared write integration", tc.env)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			db, err := orm.Open(ctx, orm.Config{Driver: tc.driver, DSN: dsn, Dialect: tc.d, MaxOpenConns: 1, MaxIdleConns: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			const table = "orm_prepared_write_api"
			if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
				t.Fatal(err)
			}
			defer sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			if _, err := sqlDB.ExecContext(ctx, "CREATE TABLE "+table+" (id INTEGER PRIMARY KEY, note VARCHAR(256), score INTEGER)"); err != nil {
				t.Fatal(err)
			}

			base := db.NewQuery().Table(table)
			if _, err := db.ExecInsertContext(ctx, base, map[string]any{"id": 1, "note": "one", "score": 1}, map[string]any{"id": 2, "note": "two", "score": 2}); err != nil {
				t.Fatal(err)
			}

			insert, err := db.PrepareInsertContext(ctx, base, map[string]any{"id": 3, "note": "initial"})
			if err != nil {
				t.Fatal(err)
			}
			defer insert.Close()
			if insert.SQL() == "" {
				t.Fatal("prepared INSERT SQL is empty")
			}
			if _, err := insert.ExecContext(ctx, 3, "inserted"); err != nil {
				t.Fatal(err)
			}
			if _, err := insert.ExecContext(ctx, "bad count"); !errors.Is(err, orm.ErrInvalidValues) {
				t.Fatalf("INSERT argument count error = %v", err)
			}
			var note string
			if err := readPreparedNote(ctx, sqlDB, tc.name, table, 3, &note); err != nil {
				t.Fatal(err)
			}
			if note != "inserted" {
				t.Fatalf("prepared INSERT note = %q", note)
			}

			update, err := db.PrepareUpdateContext(ctx, base.Where(orm.Eq("id", 3)), map[string]any{"note": "updated"})
			if err != nil {
				t.Fatal(err)
			}
			defer update.Close()
			if _, err := update.ExecContext(ctx, "safe' OR 1=1 /*", 3); err != nil {
				t.Fatal(err)
			}
			if _, err := update.ExecContext(ctx, 3); !errors.Is(err, orm.ErrInvalidValues) {
				t.Fatalf("UPDATE argument count error = %v", err)
			}
			if err := readPreparedNote(ctx, sqlDB, tc.name, table, 3, &note); err != nil {
				t.Fatal(err)
			}
			if note != "safe' OR 1=1 /*" {
				t.Fatalf("malicious UPDATE value was not bound: %q", note)
			}

			exprUpdate, err := db.PrepareUpdateExprContext(ctx, base.Where(orm.Eq("id", 2)), map[string]any{"score": orm.Col("score").Add(10)})
			if err != nil {
				t.Fatal(err)
			}
			defer exprUpdate.Close()
			if _, err := exprUpdate.ExecContext(ctx, 10, 2); err != nil {
				t.Fatal(err)
			}
			var score int
			if err := readPreparedScore(ctx, sqlDB, tc.name, table, 2, &score); err != nil {
				t.Fatal(err)
			}
			if score != 12 {
				t.Fatalf("prepared expression UPDATE score = %d", score)
			}

			deleteStmt, err := db.PrepareDeleteContext(ctx, base.Where(orm.Eq("id", 3)))
			if err != nil {
				t.Fatal(err)
			}
			defer deleteStmt.Close()
			if _, err := deleteStmt.ExecContext(ctx, 3); err != nil {
				t.Fatal(err)
			}
			if _, err := deleteStmt.ExecContext(ctx, 3); err != nil {
				t.Fatal(err)
			}

			var upsert orm.Upsert
			if tc.name == "postgres" {
				upsert = base.OnConflict("id").DoUpdate(map[string]any{"note": orm.Incoming("note")})
			} else {
				upsert = base.OnAnyConflict().DoUpdate(map[string]any{"note": orm.Incoming("note")})
			}
			upsertStmt, err := db.PrepareUpsertContext(ctx, upsert, map[string]any{"id": 1, "note": "upserted"})
			if err != nil {
				t.Fatal(err)
			}
			defer upsertStmt.Close()
			if _, err := upsertStmt.ExecContext(ctx, 1, "upserted"); err != nil {
				t.Fatal(err)
			}
			if err := readPreparedNote(ctx, sqlDB, tc.name, table, 1, &note); err != nil {
				t.Fatal(err)
			}
			if note != "upserted" {
				t.Fatalf("prepared UPSERT note = %q", note)
			}

			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			txStmt, err := tx.PrepareInsertContext(ctx, base, map[string]any{"id": 4, "note": "tx"})
			if err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if _, err := txStmt.ExecContext(ctx, 4, "transaction"); err != nil {
				txStmt.Close()
				tx.Rollback()
				t.Fatal(err)
			}
			if err := txStmt.Close(); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := readPreparedNote(ctx, sqlDB, tc.name, table, 4, &note); err != nil {
				t.Fatal(err)
			}
			if note != "transaction" {
				t.Fatalf("transaction prepared INSERT note = %q", note)
			}

			returningStmt, err := db.PrepareInsertContext(ctx, base.Returning("id", "note"), map[string]any{"id": 5, "note": "returned"})
			if tc.name == "mysql" {
				if !errors.Is(err, orm.ErrUnsupportedClause) {
					t.Fatalf("MySQL prepared INSERT RETURNING error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer returningStmt.Close()
			rows, err := returningStmt.QueryContext(ctx, 5, "returned")
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var id int
			if !rows.Next() || rows.Scan(&id, &note) != nil || id != 5 || note != "returned" {
				t.Fatalf("prepared INSERT RETURNING row id=%d note=%q err=%v", id, note, rows.Err())
			}
		})
	}
}

func readPreparedNote(ctx context.Context, db *sql.DB, name, table string, id int, dest *string) error {
	query := "SELECT note FROM " + table + " WHERE id = ?"
	if name == "postgres" {
		query = "SELECT note FROM " + table + " WHERE id = $1"
	}
	return db.QueryRowContext(ctx, query, id).Scan(dest)
}

func readPreparedScore(ctx context.Context, db *sql.DB, name, table string, id int, dest *int) error {
	query := "SELECT score FROM " + table + " WHERE id = ?"
	if name == "postgres" {
		query = "SELECT score FROM " + table + " WHERE id = $1"
	}
	return db.QueryRowContext(ctx, query, id).Scan(dest)
}
