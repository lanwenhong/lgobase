package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lanwenhong/lgobase/orm"
)

const lifecycleTable = "orm_b13_lifecycle_users"

var (
	errLifecycleCreateAfter = errors.New("after create failed")
	errLifecycleUpdateAfter = errors.New("after update failed")
	errLifecycleDeleteAfter = errors.New("after delete failed")
)

type lifecycleIntegrationUser struct {
	ID              int64     `lorm:"column:id;primaryKey"`
	Name            string    `lorm:"column:name"`
	CreatedAt       time.Time `lorm:"column:created_at;autoCreateTime"`
	UpdatedAt       time.Time `lorm:"column:updated_at;autoUpdateTime"`
	Events          *[]string `lorm:"-"`
	FailAfterCreate bool      `lorm:"-"`
	FailAfterUpdate bool      `lorm:"-"`
	FailAfterDelete bool      `lorm:"-"`
}

func (lifecycleIntegrationUser) TableName() string { return lifecycleTable }

func (m *lifecycleIntegrationUser) appendEvent(event string) {
	if m.Events != nil {
		*m.Events = append(*m.Events, event)
	}
}

func (m *lifecycleIntegrationUser) BeforeCreate(context.Context) error {
	m.appendEvent("before_create")
	return nil
}

func (m *lifecycleIntegrationUser) AfterCreate(context.Context) error {
	m.appendEvent("after_create")
	if m.FailAfterCreate {
		return errLifecycleCreateAfter
	}
	return nil
}

func (m *lifecycleIntegrationUser) BeforeUpdate(context.Context) error {
	m.appendEvent("before_update")
	return nil
}

func (m *lifecycleIntegrationUser) AfterUpdate(context.Context) error {
	m.appendEvent("after_update")
	if m.FailAfterUpdate {
		return errLifecycleUpdateAfter
	}
	return nil
}

func (m *lifecycleIntegrationUser) BeforeDelete(context.Context) error {
	m.appendEvent("before_delete")
	return nil
}

func (m *lifecycleIntegrationUser) AfterDelete(context.Context) error {
	m.appendEvent("after_delete")
	if m.FailAfterDelete {
		return errLifecycleDeleteAfter
	}
	return nil
}

func TestDualDatabaseLifecycleHooksTimestampsAndRollback(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		prepareLifecycleTable(t, ctx, db, tc)
		events := []string{}
		user := &lifecycleIntegrationUser{ID: 1, Name: "created", Events: &events}
		if _, err := db.CreateContext(ctx, user); err != nil {
			t.Fatal(err)
		}
		if len(events) != 2 || events[0] != "before_create" || events[1] != "after_create" {
			t.Fatalf("create hooks = %v", events)
		}
		if user.CreatedAt.IsZero() || user.UpdatedAt.IsZero() {
			t.Fatalf("timestamps not populated: %+v", user)
		}

		createdAt := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		updatedAt := time.Date(2021, 2, 3, 4, 5, 6, 0, time.UTC)
		explicit := &lifecycleIntegrationUser{ID: 2, Name: "explicit", CreatedAt: createdAt, UpdatedAt: updatedAt, Events: &events}
		if _, err := db.CreateContext(ctx, explicit); err != nil {
			t.Fatal(err)
		}
		if !explicit.CreatedAt.Equal(createdAt) || !explicit.UpdatedAt.Equal(updatedAt) {
			t.Fatalf("explicit timestamps changed: created=%v updated=%v", explicit.CreatedAt, explicit.UpdatedAt)
		}

		beforeUpdate := user.UpdatedAt
		time.Sleep(time.Millisecond)
		user.Name = "updated"
		if _, err := db.UpdateModelContext(ctx, nil, user); err != nil {
			t.Fatal(err)
		}
		if !user.UpdatedAt.After(beforeUpdate) {
			t.Fatalf("updated timestamp did not advance: before=%v after=%v", beforeUpdate, user.UpdatedAt)
		}
		user.UpdatedAt = updatedAt
		if _, err := db.UpdateModelContext(ctx, nil, user, "name", "updated_at"); err != nil {
			t.Fatal(err)
		}
		if !user.UpdatedAt.Equal(updatedAt) {
			t.Fatalf("explicit update timestamp changed: %v", user.UpdatedAt)
		}

		failedCreate := &lifecycleIntegrationUser{ID: 3, Name: "must rollback", Events: &events, FailAfterCreate: true}
		if _, err := db.CreateContext(ctx, failedCreate); !errors.Is(err, errLifecycleCreateAfter) {
			t.Fatalf("after create error = %v", err)
		}
		count, err := db.CountContext(ctx, db.NewQuery().Table(lifecycleTable))
		if err != nil || count != 2 {
			t.Fatalf("count after create rollback = %d, err %v", count, err)
		}

		failedUpdate := &lifecycleIntegrationUser{ID: 1, Name: "should rollback", CreatedAt: user.CreatedAt, UpdatedAt: user.UpdatedAt, Events: &events, FailAfterUpdate: true}
		if _, err := db.UpdateModelContext(ctx, nil, failedUpdate, "name"); !errors.Is(err, errLifecycleUpdateAfter) {
			t.Fatalf("after update error = %v", err)
		}
		var current lifecycleIntegrationUser
		if err := db.FirstContext(ctx, db.Model(&current).Where(orm.Eq("id", 1)), &current); err != nil {
			t.Fatal(err)
		}
		if current.Name != "updated" {
			t.Fatalf("failed update changed row: %+v", current)
		}

		failedDelete := &lifecycleIntegrationUser{ID: 2, Name: "explicit", Events: &events, FailAfterDelete: true}
		if _, err := db.DeleteModelContext(ctx, nil, failedDelete); !errors.Is(err, errLifecycleDeleteAfter) {
			t.Fatalf("after delete error = %v", err)
		}
		count, err = db.CountContext(ctx, db.NewQuery().Table(lifecycleTable))
		if err != nil || count != 2 {
			t.Fatalf("count after delete rollback = %d, err %v", count, err)
		}

		outer, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		failedNested := &lifecycleIntegrationUser{ID: 4, Name: "nested rollback", Events: &events, FailAfterCreate: true}
		if _, err := outer.CreateContext(ctx, failedNested); !errors.Is(err, errLifecycleCreateAfter) {
			outer.Rollback()
			t.Fatalf("nested after create error = %v", err)
		}
		if _, err := outer.CreateContext(ctx, &lifecycleIntegrationUser{ID: 5, Name: "outer survives", Events: &events}); err != nil {
			outer.Rollback()
			t.Fatal(err)
		}
		if err := outer.Commit(); err != nil {
			t.Fatal(err)
		}
		count, err = db.CountContext(ctx, db.NewQuery().Table(lifecycleTable))
		if err != nil || count != 3 {
			t.Fatalf("count after nested rollback = %d, err %v", count, err)
		}

		batch := []lifecycleIntegrationUser{
			{ID: 6, Name: "batch-1", Events: &events},
			{ID: 7, Name: "batch-2", Events: &events},
		}
		if affected, err := db.CreateInBatchesContext(ctx, &batch, 1); err != nil || affected != 2 {
			t.Fatalf("lifecycle batch affected = %d, err %v", affected, err)
		}
		count, err = db.CountContext(ctx, db.NewQuery().Table(lifecycleTable))
		if err != nil || count != 5 {
			t.Fatalf("count after lifecycle batch = %d, err %v", count, err)
		}
		failedBatch := []lifecycleIntegrationUser{
			{ID: 8, Name: "batch rollback 1", Events: &events},
			{ID: 9, Name: "batch rollback 2", Events: &events, FailAfterCreate: true},
		}
		if _, err := db.CreateInBatchesContext(ctx, &failedBatch, 2); !errors.Is(err, errLifecycleCreateAfter) {
			t.Fatalf("lifecycle batch error = %v", err)
		}
		count, err = db.CountContext(ctx, db.NewQuery().Table(lifecycleTable))
		if err != nil || count != 5 {
			t.Fatalf("count after lifecycle batch rollback = %d, err %v", count, err)
		}
	})
}

func prepareLifecycleTable(t *testing.T, ctx context.Context, db *orm.DB, _ integrationDatabase) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+lifecycleTable); err != nil {
		t.Fatal(err)
	}
	ddl := fmt.Sprintf("CREATE TABLE %s (id BIGINT PRIMARY KEY, name VARCHAR(128) NOT NULL, created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)", lifecycleTable)
	if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+lifecycleTable)
	})
}
