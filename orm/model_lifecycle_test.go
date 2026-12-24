package orm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

type lifecycleTestUser struct {
	ID        int64     `lorm:"column:id;primaryKey"`
	Name      string    `lorm:"column:name"`
	CreatedAt time.Time `lorm:"column:created_at;autoCreateTime"`
	UpdatedAt time.Time `lorm:"column:updated_at;autoUpdateTime"`
	Events    *[]string `lorm:"-"`
	HookError error     `lorm:"-"`
}

func (lifecycleTestUser) TableName() string { return "lifecycle_test_users" }

func (m *lifecycleTestUser) BeforeCreate(context.Context) error {
	*m.Events = append(*m.Events, "before_create")
	return nil
}

func (m *lifecycleTestUser) AfterCreate(context.Context) error {
	*m.Events = append(*m.Events, "after_create")
	return m.HookError
}

func (m *lifecycleTestUser) BeforeUpdate(context.Context) error {
	*m.Events = append(*m.Events, "before_update")
	return nil
}

func (m *lifecycleTestUser) AfterUpdate(context.Context) error {
	*m.Events = append(*m.Events, "after_update")
	return m.HookError
}

func TestModelLifecycleHooksAndTimestamps(t *testing.T) {
	events := []string{}
	user := &lifecycleTestUser{ID: 1, Name: "alice", Events: &events}
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 1}
	if _, err := runCreateLifecycle(context.Background(), executor, user, nil); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0] != "before_create" || events[1] != "after_create" {
		t.Fatalf("hook order = %v", events)
	}
	if user.CreatedAt.IsZero() || user.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not populated: created=%v updated=%v", user.CreatedAt, user.UpdatedAt)
	}

	previous := user.UpdatedAt
	time.Sleep(time.Millisecond)
	if _, err := runUpdateLifecycle(context.Background(), executor, nil, user, nil); err != nil {
		t.Fatal(err)
	}
	if user.UpdatedAt.IsZero() || !user.UpdatedAt.After(previous) {
		t.Fatalf("updated timestamp did not advance: previous=%v current=%v", previous, user.UpdatedAt)
	}
	if events[len(events)-2] != "before_update" || events[len(events)-1] != "after_update" {
		t.Fatalf("update hook order = %v", events)
	}
}

func TestModelLifecycleExplicitTimestampIsPreserved(t *testing.T) {
	events := []string{}
	created := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
	user := &lifecycleTestUser{ID: 1, Name: "alice", CreatedAt: created, UpdatedAt: updated, Events: &events}
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 1}
	if _, err := runCreateLifecycle(context.Background(), executor, user, nil); err != nil {
		t.Fatal(err)
	}
	if !user.CreatedAt.Equal(created) || !user.UpdatedAt.Equal(updated) {
		t.Fatalf("explicit create timestamps changed: created=%v updated=%v", user.CreatedAt, user.UpdatedAt)
	}
	if _, err := runUpdateLifecycle(context.Background(), executor, nil, user, []string{"name", "updated_at"}); err != nil {
		t.Fatal(err)
	}
	if !user.UpdatedAt.Equal(updated) {
		t.Fatalf("explicit update timestamp changed: %v", user.UpdatedAt)
	}
}

func TestModelLifecycleHookFailureStopsWrite(t *testing.T) {
	events := []string{}
	user := &lifecycleTestUser{ID: 1, Name: "alice", Events: &events}
	// A separate model makes the failing hook explicit without weakening the
	// normal lifecycle model used by the other tests.
	failing := &lifecycleFailingUser{lifecycleTestUser: *user}
	executor := &optimisticExecutor{dialect: mysql.Dialect{}, affected: 1}
	if _, err := runCreateLifecycle(context.Background(), executor, failing, nil); !errors.Is(err, errLifecycleHook) {
		t.Fatalf("hook error = %v", err)
	}
	if executor.query != "" {
		t.Fatalf("failed before hook still executed SQL: %s", executor.query)
	}
}

var errLifecycleHook = errors.New("lifecycle hook failed")

type lifecycleFailingUser struct{ lifecycleTestUser }

func (*lifecycleFailingUser) BeforeCreate(context.Context) error { return errLifecycleHook }
