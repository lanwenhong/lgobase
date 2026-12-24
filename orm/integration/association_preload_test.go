package integration_test

import (
	"context"
	"testing"

	"github.com/lanwenhong/lgobase/orm"
)

type preloadUser struct {
	ID      int64           `lorm:"column:id;primaryKey"`
	Name    string          `lorm:"column:name"`
	Orders  []preloadOrder  `lorm:"hasMany;foreignKey:user_id;references:id"`
	Profile *preloadProfile `lorm:"hasOne;foreignKey:user_id;references:id"`
	Roles   []preloadRole   `lorm:"manyToMany:user_roles;foreignKey:id;references:id;joinForeignKey:user_id;joinReferences:role_id"`
}

func (preloadUser) TableName() string { return "orm_b14_users" }

type preloadOrder struct {
	ID     int64        `lorm:"column:id;primaryKey"`
	UserID int64        `lorm:"column:user_id"`
	Amount int64        `lorm:"column:amount"`
	User   *preloadUser `lorm:"belongsTo;foreignKey:user_id;references:id"`
}

func (preloadOrder) TableName() string { return "orm_b14_orders" }

type preloadProfile struct {
	ID     int64  `lorm:"column:id;primaryKey"`
	UserID int64  `lorm:"column:user_id"`
	Bio    string `lorm:"column:bio"`
}

func (preloadProfile) TableName() string { return "orm_b14_profiles" }

type preloadRole struct {
	ID   int64  `lorm:"column:id;primaryKey"`
	Name string `lorm:"column:name"`
}

func (preloadRole) TableName() string { return "orm_b14_roles" }

func TestDualDatabasePreloadHasManyAndHasOne(t *testing.T) {
	forEachIntegrationDatabase(t, func(ctx context.Context, db *orm.DB, tc integrationDatabase) {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		tables := []string{"user_roles", "orm_b14_roles", "orm_b14_orders", "orm_b14_profiles", "orm_b14_users"}
		for _, table := range tables {
			_, _ = sqlDB.ExecContext(ctx, "DROP TABLE IF EXISTS "+table)
		}
		userDDL := "CREATE TABLE orm_b14_users (id BIGINT PRIMARY KEY, name VARCHAR(64) NOT NULL)"
		orderDDL := "CREATE TABLE orm_b14_orders (id BIGINT PRIMARY KEY, user_id BIGINT NOT NULL, amount BIGINT NOT NULL)"
		profileDDL := "CREATE TABLE orm_b14_profiles (id BIGINT PRIMARY KEY, user_id BIGINT NOT NULL, bio VARCHAR(128) NOT NULL)"
		roleDDL := "CREATE TABLE orm_b14_roles (id BIGINT PRIMARY KEY, name VARCHAR(64) NOT NULL)"
		joinDDL := "CREATE TABLE user_roles (user_id BIGINT NOT NULL, role_id BIGINT NOT NULL)"
		for _, ddl := range []string{userDDL, orderDDL, profileDDL, roleDDL, joinDDL} {
			if _, err := sqlDB.ExecContext(ctx, ddl); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() {
			for _, table := range tables {
				_, _ = sqlDB.ExecContext(context.Background(), "DROP TABLE IF EXISTS "+table)
			}
		})
		if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_users (id, name) VALUES (?, ?), (?, ?)", int64(1), "alice", int64(2), "bob"); err != nil && tc.name == "postgres" {
			// PostgreSQL uses numbered placeholders through the ORM. The raw
			// setup below handles its syntax separately.
			if _, err = sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_users (id, name) VALUES ($1, $2), ($3, $4)", int64(1), "alice", int64(2), "bob"); err != nil {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if tc.name == "postgres" {
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_orders (id, user_id, amount) VALUES ($1, $2, $3), ($4, $5, $6)", int64(11), int64(1), int64(10), int64(12), int64(1), int64(20)); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_profiles (id, user_id, bio) VALUES ($1, $2, $3)", int64(21), int64(1), "alice bio"); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_orders (id, user_id, amount) VALUES (?, ?, ?), (?, ?, ?)", int64(11), int64(1), int64(10), int64(12), int64(1), int64(20)); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_profiles (id, user_id, bio) VALUES (?, ?, ?)", int64(21), int64(1), "alice bio"); err != nil {
				t.Fatal(err)
			}
		}
		if tc.name == "postgres" {
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_roles (id, name) VALUES ($1, $2), ($3, $4)", int64(31), "admin", int64(32), "viewer"); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2), ($3, $4), ($5, $6), ($7, $8)", int64(1), int64(31), int64(1), int64(31), int64(1), int64(32), int64(2), int64(32)); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO orm_b14_roles (id, name) VALUES (?, ?), (?, ?)", int64(31), "admin", int64(32), "viewer"); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlDB.ExecContext(ctx, "INSERT INTO user_roles (user_id, role_id) VALUES (?, ?), (?, ?), (?, ?), (?, ?)", int64(1), int64(31), int64(1), int64(31), int64(1), int64(32), int64(2), int64(32)); err != nil {
				t.Fatal(err)
			}
		}

		var users []preloadUser
		query := db.NewQuery().Table("orm_b14_users").OrderBy("id", orm.Asc)
		if err := db.PreloadContext(ctx, query, &users, "Orders", "Profile", "Roles"); err != nil {
			t.Fatal(err)
		}
		if len(users) != 2 {
			t.Fatalf("users = %#v", users)
		}
		if users[0].ID != 1 || len(users[0].Orders) != 2 || users[0].Orders[0].Amount != 10 || users[0].Orders[1].Amount != 20 {
			t.Fatalf("alice preload = %#v", users[0])
		}
		if users[0].Profile == nil || users[0].Profile.Bio != "alice bio" {
			t.Fatalf("alice profile = %#v", users[0].Profile)
		}
		if len(users[0].Roles) != 2 || users[0].Roles[0].Name != "admin" || users[0].Roles[1].Name != "viewer" || len(users[1].Roles) != 1 || users[1].Roles[0].Name != "viewer" {
			t.Fatalf("role preload = %#v", users)
		}
		if len(users[1].Orders) != 0 || users[1].Profile != nil {
			t.Fatalf("bob empty associations = %#v", users[1])
		}

		var orders []preloadOrder
		orderQuery := db.NewQuery().Table("orm_b14_orders").OrderBy("id", orm.Asc)
		if err := db.PreloadContext(ctx, orderQuery, &orders, "User"); err != nil {
			t.Fatal(err)
		}
		if len(orders) != 2 || orders[0].User == nil || orders[0].User.ID != 1 || orders[1].User.Name != "alice" {
			t.Fatalf("belongsTo preload = %#v", orders)
		}
	})
}
