package orm

import (
	"context"
	"errors"
	"testing"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

type optimisticVersionedUser struct {
	ID      int64  `lorm:"column:id;primaryKey"`
	Name    string `lorm:"column:name"`
	Balance int    `lorm:"column:balance"`
	Version int64  `lorm:"column:version;version"`
}

type optimisticExecutor struct {
	dialect   Dialect
	affected  int64
	query     string
	arguments []any
}

func (e *optimisticExecutor) NewQuery() *Query { return New(e.dialect) }
func (e *optimisticExecutor) Dialect() Dialect { return e.dialect }
func (e *optimisticExecutor) execContext(_ context.Context, build func() (string, []any, error)) (*Result, error) {
	query, arguments, err := build()
	if err != nil {
		return nil, err
	}
	e.query = query
	e.arguments = arguments
	affected := e.affected
	return &Result{rowsAffected: &affected}, nil
}
func (e *optimisticExecutor) queryContext(context.Context, func() (string, []any, error)) (*Rows, error) {
	panic("queryContext is not used by optimistic update")
}

func TestUpdateModelOptimisticContextBindsVersionAndAdvancesModel(t *testing.T) {
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 1}
	user := &optimisticVersionedUser{ID: 7, Name: "alice", Balance: 0, Version: 4}
	result, err := updateModelOptimisticContext(context.Background(), executor, nil, user, nil)
	if err != nil {
		t.Fatal(err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		t.Fatalf("rows affected = %d, err %v", affected, err)
	}
	if user.Version != 5 {
		t.Fatalf("version after update = %d", user.Version)
	}
	if executor.query != "UPDATE `optimistic_versioned_users` SET `balance` = ?, `name` = ?, `version` = (`version` + ?) WHERE (`id` = ? AND `version` = ?)" {
		t.Fatalf("query = %s", executor.query)
	}
	if len(executor.arguments) != 5 || executor.arguments[0] != int64(0) || executor.arguments[1] != "alice" || executor.arguments[2] != 1 || executor.arguments[3] != int64(7) || executor.arguments[4] != int64(4) {
		t.Fatalf("arguments = %#v", executor.arguments)
	}
}

func TestUpdateModelOptimisticContextReturnsConflictAndKeepsVersion(t *testing.T) {
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 0}
	user := &optimisticVersionedUser{ID: 7, Name: "alice", Balance: 20, Version: 4}
	if _, err := updateModelOptimisticContext(context.Background(), executor, nil, user, nil); !errors.Is(err, ErrOptimisticConflict) {
		t.Fatalf("conflict error = %v", err)
	}
	if user.Version != 4 {
		t.Fatalf("version changed after conflict = %d", user.Version)
	}
}

func TestUpdateModelOptimisticContextRequiresVersionTag(t *testing.T) {
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 1}
	model := struct {
		ID   int64  `lorm:"column:id;primaryKey"`
		Name string `lorm:"column:name"`
	}{ID: 1, Name: "missing"}
	if _, err := updateModelOptimisticContext(context.Background(), executor, nil, &model, nil); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("missing version error = %v", err)
	}
}
