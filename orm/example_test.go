package orm_test

import (
	"fmt"

	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/orm/dialect/mysql"
	"github.com/lanwenhong/lgobase/orm/dialect/postgres"
)

func ExampleQuery_BuildSelect() {
	query := orm.New(mysql.Dialect{}).Table("users").
		Select("id", "name").
		Where(orm.Eq("status", 1), orm.Or(orm.Gte("age", 18), orm.Eq("role", "admin"))).
		OrderBy("id", orm.Desc).Limit(20)
	sql, args, err := query.BuildSelect()
	if err != nil {
		panic(err)
	}
	fmt.Println(sql)
	fmt.Println(args)
	// Output:
	// SELECT `id`, `name` FROM `users` WHERE (`status` = ? AND (`age` >= ? OR `role` = ?)) ORDER BY `id` DESC LIMIT ?
	// [1 18 admin 20]
}

func ExampleQuery_BuildInsert() {
	sql, args, err := orm.New(postgres.Dialect{}).Table("users").BuildInsert(
		map[string]any{"name": "Alice", "id": 1},
		map[string]any{"id": 2, "name": "Bob"})
	if err != nil {
		panic(err)
	}
	fmt.Println(sql)
	fmt.Println(args)
	// Output:
	// INSERT INTO "users" ("id", "name") VALUES ($1, $2), ($3, $4)
	// [1 Alice 2 Bob]
}

func ExampleQuery_BuildUpdate() {
	sql, args, err := orm.New(mysql.Dialect{}).Table("users").
		Where(orm.Eq("id", 100)).
		BuildUpdate(map[string]any{"enabled": false, "count": 0})
	if err != nil {
		panic(err)
	}
	fmt.Println(sql)
	fmt.Println(args)
	// Output:
	// UPDATE `users` SET `count` = ?, `enabled` = ? WHERE `id` = ?
	// [0 false 100]
}

func ExampleQuery_BuildDelete() {
	sql, args, err := orm.New(postgres.Dialect{}).Table("users").
		Where(orm.In("id", []int64{10, 20})).BuildDelete()
	if err != nil {
		panic(err)
	}
	fmt.Println(sql)
	fmt.Println(args)
	// Output:
	// DELETE FROM "users" WHERE "id" IN ($1, $2)
	// [10 20]
}
