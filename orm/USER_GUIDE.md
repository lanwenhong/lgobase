# lgobase ORM 使用手册

本手册面向使用 `orm` 完成业务查询和数据库操作的 Go 开发者。示例全部使用结构化
Query、绑定参数和显式 Context。示例中的表名、字段名和数据库账号都应替换为测试环境
或业务环境的安全配置。

## 目录

1. [定位和支持范围](#1-定位和支持范围)
2. [安装和驱动](#2-安装和驱动)
3. [打开数据库连接](#3-打开数据库连接)
4. [只构建 SQL](#4-只构建-sql)
5. [基础查询](#5-基础查询)
6. [条件、表达式和安全](#6-条件表达式和安全)
7. [JOIN](#7-join)
8. [GROUP BY、聚合和 HAVING](#8-group-by聚合和-having)
9. [子查询、EXISTS 和集合查询](#9-子查询exists-和集合查询)
10. [CTE、窗口函数和高级查询](#10-cte窗口函数和高级查询)
11. [INSERT、UPDATE、DELETE 和 Upsert](#11-insertupdatedelete-和-upsert)
12. [结构体模型和 `lorm` 标签](#12-结构体模型和-lorm-标签)
13. [结构体读写和批量操作](#13-结构体读写和批量操作)
14. [事务、保存点和锁](#14-事务保存点和锁)
15. [预加载、软删除和迁移](#15-预加载软删除和迁移)
16. [读写分离](#16-读写分离)
17. [Prepared Statement](#17-prepared-statement)
18. [日志、插件和错误处理](#18-日志插件和错误处理)
19. [dbpool 配置](#19-dbpool-配置)
20. [MySQL、PostgreSQL 和 MariaDB 差异](#20-mysqlpostgresql-和-mariadb-差异)
21. [测试和发布检查](#21-测试和发布检查)

## 1. 定位和支持范围

lgobase ORM 分成两个层次。

- Query Builder 负责生成 SQL 和绑定参数，不打开数据库连接。
- 执行层 `orm.DB`、`orm.Tx` 和 `orm.Router` 负责连接池、Context、事务、结果集和结构体映射。

支持的数据库方言包括：

| 数据库 | 方言 | database/sql 驱动建议 |
|---|---|---|
| MySQL 8.x | `mysql.Dialect` | `go-sql-driver/mysql` |
| PostgreSQL 14/16 | `postgres.Dialect` | `pgx/v5/stdlib` |
| MariaDB 10.6/11.4/11.8 | `mariadb.Dialect` | `go-sql-driver/mysql` |

所有用户数据都通过占位符绑定。表名、列名、别名、排序方向和运算符经过标识符或枚举
校验。ORM 不提供把普通字符串直接拼进 SQL 的执行入口。

## 2. 安装和驱动

```sh
go get github.com/lanwenhong/lgobase/orm
go get github.com/go-sql-driver/mysql
go get github.com/jackc/pgx/v5
```

应用程序需要通过匿名导入注册 `database/sql` 驱动。

```go
import (
    _ "github.com/go-sql-driver/mysql"
    _ "github.com/jackc/pgx/v5/stdlib"
)
```

PostgreSQL 的 `Config.Driver` 使用 `pgx`。不要用端口号或 DSN 文本推测数据库类型。

## 3. 打开数据库连接

生产环境统一从加密 `db.ini` 读取连接信息，再继续使用旧的 URL token。应用不需要把
DSN、密码或数据库地址放入环境变量。

```go
ctx := context.Background()
pool, err := dbpool.DbpoolNewFromFile(ctx, "/etc/myapp/db.ini")
if err != nil {
    return err
}

// token 的配置节名称来自 db.ini，格式保持旧 dbpool 约定。
if err := pool.Add(ctx, "orders", "qfconf://orders_primary?maxopen=100&maxidle=50", dbpool.USE_LGOORM); err != nil {
    return err
}
db := pool.LgoPools["orders"]
defer db.Close()
```

`DbpoolNewFromFile` 同时支持明文 INI 和历史 `FFFFFFFF` AES-CBC 加密文件。解密只在内存中
进行，之后由 `ParseDatabaseConfig` 根据 INI 中的 `driver` 选择 MySQL、PostgreSQL 或
MariaDB 方言。PostgreSQL 配置 `driver = postgres` 或 `driver = pgx`，MariaDB 配置
`driver = mariadb`。

如果应用需要绕过 dbpool 直接创建 ORM，也应先从同一个 `db.ini` 配置节生成 ORM 配置，
不要手工拼接包含密码的 DSN。

```go
fileConfig, err := dbenc.Load(ctx, "/etc/myapp/db.ini")
if err != nil {
    return err
}
databaseConfig, err := dbpool.ParseDatabaseConfig(fileConfig.DbConfReadGroup("orders_primary"))
if err != nil {
    return err
}
dsn, err := databaseConfig.DSN()
if err != nil {
    return err
}
db, err := orm.Open(ctx, databaseConfig.ORMConfig(dsn, 20, 10))
if err != nil {
    return err
}
defer db.Close()
```

连接池会在 `Open` 中执行 `PingContext`。不要把解密后的 DSN 写入源码、日志或错误消息。

### 复用已有 `*sql.DB`

```go
ormConfig := databaseConfig.ORMConfig(dsn, 20, 10)
sqlDB, err := sql.Open(databaseConfig.SQLDriver(), dsn)
if err != nil {
    return err
}
defer sqlDB.Close()

db, err := orm.WrapSQLDB(sqlDB, ormConfig.Dialect)
if err != nil {
    return err
}
```

`WrapSQLDB` 不拥有外部连接池，关闭 ORM 不会关闭调用方持有的 `*sql.DB`。

## 4. 只构建 SQL

只想检查 SQL 时使用 `orm.New`。这个过程不会访问数据库。

```go
q := orm.New(mysql.Dialect{}).
    Table("users").
    Select("id", "name").
    Where(orm.Eq("status", 1)).
    OrderBy("id", orm.Desc).
    Limit(20)

sqlText, args, err := q.BuildSelect()
if err != nil {
    return err
}
```

Query 是不可变链式对象。每个链式方法返回派生 Query，原对象可以安全地作为模板复用。

## 5. 基础查询

```go
query := db.NewQuery().
    Table("users").
    Select("id", "name", "email").
    Where(
        orm.Eq("status", "active"),
        orm.Gte("created_at", startTime),
    ).
    OrderBy("created_at", orm.Desc).
    Limit(50).
    Offset(100)

rows, err := db.QueryContext(ctx, query)
if err != nil {
    return err
}
defer rows.Close()

for rows.Next() {
    var id int64
    var name, email string
    if err := rows.Scan(&id, &name, &email); err != nil {
        return err
    }
}
return rows.Err()
```

单行查询使用 `QueryRowContext`。错误会延迟到 `Scan`，与 `database/sql` 行为一致。

```go
row, err := db.QueryRowContext(ctx,
    db.NewQuery().Table("users").Select("id", "name").Where(orm.Eq("id", userID)),
)
if err != nil {
    return err
}
var id int64
var name string
if err := row.Scan(&id, &name); err != nil {
    if errors.Is(err, sql.ErrNoRows) {
        return ErrUserNotFound
    }
    return err
}
```

## 6. 条件、表达式和安全

### 常用条件

```go
query := db.NewQuery().Table("orders").Where(
    orm.And(
        orm.Eq("user_id", userID),
        orm.Or(
            orm.Eq("state", "paid"),
            orm.Eq("state", "pending"),
        ),
        orm.IsNotNull("paid_at"),
    ),
)
```

可用条件包括 `Eq`、`Ne`、`Gt`、`Gte`、`Lt`、`Lte`、`Like`、`In`、`NotIn`、`Between`、
`IsNull`、`IsNotNull`、`Exists`、`NotExists`、`And`、`Or` 和 `Not`。

### 表达式和绑定值

列引用使用 `Col`，普通数据使用 `Val`。两者语义不同。

```go
query := db.NewQuery().
    Table("accounts").
    SelectExpr(
        orm.Col("balance").Add(orm.Val(100)).As("new_balance"),
        orm.Coalesce(orm.Col("nickname"), orm.Val("anonymous")).As("display_name"),
    )
```

`orm.Raw` 和 `orm.RawCondition` 只接受受控模板，动态值必须作为参数传入。

```go
query := db.NewQuery().Table("events").Where(
    orm.RawCondition("created_at >= ? AND tenant_id = ?", startTime, tenantID),
)
```

不要把请求参数拼进模板。正确写法是 `orm.Eq("name", userInput)`，而不是把 `userInput`
拼接进 `RawCondition` 的 SQL 字符串。动态表名、列名和排序字段应从受控白名单中选择。

## 7. JOIN

### 隐式 ON 写法

```go
query := db.NewQuery().
    Table("users").As("u").
    Select("u.id", "u.name", "o.amount").
    LeftJoin("orders", "o", orm.Eq("u.id", orm.Col("o.user_id"))).
    Where(orm.Eq("u.status", "active"))
```

### 显式 ON 写法

显式写法更接近 SQL 的层级关系。`On` 作用于最近添加的 JOIN。

```go
query := db.NewQuery().
    Table("users").As("u").
    Select("u.id", "o.id").
    LeftJoin("orders", "o").
    On(
        orm.Eq("u.id", orm.Col("o.user_id")),
        orm.Eq("o.deleted_at", nil),
    )
```

### USING 写法

```go
query := db.NewQuery().
    Table("users").As("u").
    InnerJoin("profiles", "p").
    Using("user_id")
```

`ON` 和 `USING` 不能同时用于同一个 JOIN。`CROSS JOIN` 不需要连接条件。

## 8. GROUP BY、聚合和 HAVING

```go
query := db.NewQuery().
    Table("orders").
    SelectExpr(
        orm.Col("user_id"),
        orm.Count("id").As("order_count"),
        orm.Sum("amount").As("total_amount"),
        orm.Avg("amount").As("average_amount"),
    ).
    Where(orm.Gte("created_at", startTime)).
    GroupBy("user_id").
    Having(orm.Sum("amount").Gt(0)).
    OrderByExpr(orm.Sum("amount"), orm.Desc)
```

支持 `COUNT`、`COUNT DISTINCT`、`SUM`、`AVG`、`MIN`、`MAX`、`STRING_AGG`，以及 `ROLLUP`、
`GROUPING SETS` 和 `CUBE`。数据库不支持某项能力时，Builder 返回 `ErrUnsupportedClause`。

```go
query := db.NewQuery().
    Table("sales").
    Select("region", "product").
    SelectExpr(orm.Sum("amount").As("total")).
    GroupByRollup("region", "product")
```

## 9. 子查询、EXISTS 和集合查询

### 标量子查询

```go
latestPayment := db.NewQuery().
    Table("payments").
    Select("paid_at").
    Where(orm.Eq("payments.order_id", orm.Col("orders.id"))).
    OrderBy("paid_at", orm.Desc).
    Limit(1)

query := db.NewQuery().
    Table("orders").
    Select("id").
    SelectExpr(orm.Scalar(latestPayment).As("latest_paid_at"))
```

### EXISTS

```go
paidOrders := db.NewQuery().
    Table("payments").
    SelectExpr(orm.Val(1)).
    Where(
        orm.Eq("payments.order_id", orm.Col("orders.id")),
        orm.Eq("payments.state", "paid"),
    )

query := db.NewQuery().
    Table("orders").
    Select("id", "amount").
    Where(orm.Exists(paidOrders))
```

### 集合查询

```go
active := db.NewQuery().Table("users").Select("id").Where(orm.Eq("status", "active"))
trial := db.NewQuery().Table("users").Select("id").Where(orm.Eq("status", "trial"))
query := active.UnionAll(trial).OrderBy("id", orm.Asc)
```

支持 `Union`、`UnionAll`、`Intersect`、`IntersectAll`、`Except` 和 `ExceptAll`。各分支必须
有相同的投影宽度和兼容的数据类型。整体排序和分页应放在集合查询之后。

## 10. CTE、窗口函数和高级查询

### CTE

```go
totals := db.NewQuery().
    Table("orders").
    Select("user_id").
    SelectExpr(orm.Sum("amount").As("total")).
    GroupBy("user_id")

query := db.NewQuery().
    With("user_totals", totals, "user_id", "total").
    Table("user_totals").
    Select("user_id", "total").
    Where(orm.Gt("total", 1000))
```

递归查询使用 `WithRecursive`。递归项的列数量必须与 CTE 列声明一致。

### 窗口函数

```go
window := orm.PartitionBy("user_id").OrderBy("created_at", orm.Desc)
query := db.NewQuery().
    Table("orders").
    SelectExpr(
        orm.Col("id"),
        orm.Col("user_id"),
        orm.RowNumber().Over(window).As("row_number"),
        orm.Sum("amount").Over(window).As("running_total"),
    )
```

窗口表达式只能放在 SELECT 投影或允许窗口函数的位置，不能直接用于 WHERE 或 GROUP BY。

### EXPLAIN

`BuildExplain` 只构建执行计划语句，不会访问数据库。参数仍然保持绑定状态。

```go
explainSQL, explainArgs, err := db.NewQuery().
    Table("orders").
    Select("id", "amount").
    Where(orm.Gte("amount", minAmount)).
    BuildExplain(orm.ExplainAnalyze, orm.ExplainFormatJSON)
if err != nil {
    return err
}
_ = explainSQL
_ = explainArgs
```

## 11. INSERT、UPDATE、DELETE 和 Upsert

### INSERT

```go
insert := db.NewQuery().Table("users")
result, err := db.ExecInsertContext(ctx, insert,
    map[string]any{"name": "alice", "status": "active"},
)
if err != nil {
    return err
}
affected, err := result.RowsAffected()
```

### INSERT SELECT

```go
source := db.NewQuery().
    Table("staging_users").
    Select("name", "status").
    Where(orm.Eq("batch_id", batchID))
target := db.NewQuery().Table("users")
_, err := db.ExecInsertSelectContext(ctx, target, []string{"name", "status"}, source)
```

### UPDATE、DELETE 和表达式更新

```go
update := db.NewQuery().Table("users").Where(orm.Eq("id", userID))
_, err := db.ExecUpdateContext(ctx, update, map[string]any{"status": "disabled"})

deleteQuery := db.NewQuery().Table("users").Where(orm.Eq("id", userID))
_, err = db.ExecDeleteContext(ctx, deleteQuery)

accountQuery := db.NewQuery().Table("accounts").Where(orm.Eq("id", accountID))
_, err = db.ExecUpdateExprContext(ctx, accountQuery, map[string]any{
    "balance": orm.Col("balance").Add(orm.Val(delta)),
})
```

无条件 UPDATE 和 DELETE 默认被拒绝。确实需要全表操作时，显式调用 `AllowGlobalWrite`，
并在业务代码中增加额外保护。

### Upsert

PostgreSQL 用冲突列作为目标。MySQL 和 MariaDB 不能指定冲突列，使用
`OnAnyConflict` 让方言选择任意唯一键。

```go
// PostgreSQL
base := db.NewQuery().Table("users")
upsert := base.OnConflict("email").DoUpdate(map[string]any{
    "name":   orm.Incoming("name"),
    "status": "active",
})
_, err := db.ExecUpsertContext(ctx, upsert,
    map[string]any{"email": email, "name": name, "status": "active"},
)
```

```go
// MySQL 或 MariaDB
base := db.NewQuery().Table("users")
upsert := base.OnAnyConflict().DoUpdate(map[string]any{
    "name":   orm.Incoming("name"),
    "status": "active",
})
_, err := db.ExecUpsertContext(ctx, upsert,
    map[string]any{"email": email, "name": name, "status": "active"},
)
```

如果业务需要 PostgreSQL 的 `DO NOTHING`，使用 `OnConflict("email").DoNothing()`。
MySQL 没有等价的 `DO NOTHING`，MariaDB 也应根据唯一键和业务语义选择更新或跳过策略。

### RETURNING

```go
query := db.NewQuery().Table("users").Returning("id", "created_at")
row, err := db.QueryRowInsertContext(ctx, query, map[string]any{"name": name})
if err != nil {
    return err
}
if err := row.Scan(&id, &createdAt); err != nil {
    return err
}
```

MySQL 不支持本 ORM 的 `RETURNING` 写法。PostgreSQL 支持完整 DML RETURNING。MariaDB 按操作
分别支持 INSERT、DELETE 和 REPLACE RETURNING，具体以方言能力检查为准。

## 12. 结构体模型和 `lorm` 标签

```go
type User struct {
    ID        int64      `lorm:"column:id;primaryKey;autoIncrement"`
    Email     string     `lorm:"column:email;uniqueIndex:uidx_users_email"`
    Name      string     `lorm:"column:name"`
    Status    string     `lorm:"column:status"`
    Version   int64      `lorm:"column:version;version"`
    CreatedAt time.Time  `lorm:"column:created_at;autoCreateTime"`
    UpdatedAt *time.Time `lorm:"column:updated_at;autoUpdateTime"`
    DeletedAt *time.Time `lorm:"column:deleted_at;softDelete"`
    Internal  string     `lorm:"-"`
}
```

常用标签包括 `column`、`primaryKey`、`autoIncrement`、`version`、`autoCreateTime`、
`autoUpdateTime`、`softDelete`、`index`、`uniqueIndex`、`embedded`、`embeddedPrefix` 和 `-`。
ORM 使用 `lorm` 标签，不读取 `gorm` 标签。

显式表名优先级为 `Table(...)`、`TableName()`、默认推导。默认推导会把 `User` 映射为
`users`，也支持结构体、指针、切片和数组模型。

## 13. 结构体读写和批量操作

```go
var users []User
query := db.Model(User{}).
    Select("id", "email", "name", "status").
    Where(orm.Eq("status", "active"))
if err := db.FindContext(ctx, query, &users); err != nil {
    return err
}
```

单行读取使用 `FirstContext`、`LastContext` 或 `TakeContext`。空结果返回 `sql.ErrNoRows`。

```go
var user User
err := db.FirstContext(ctx, db.Model(User{}).Where(orm.Eq("id", userID)), &user)
```

### Create、Update、Delete

```go
user := &User{Email: email, Name: name, Status: "active"}
if _, err := db.CreateContext(ctx, user); err != nil {
    return err
}
updateQuery := db.Model(User{}).Where(orm.Eq("id", user.ID))
if _, err := db.UpdateModelContext(ctx, updateQuery, user); err != nil {
    return err
}
deleteQuery := db.Model(User{}).Where(orm.Eq("id", user.ID))
if _, err := db.DeleteModelContext(ctx, deleteQuery, user); err != nil {
    return err
}
```

### 乐观锁

给版本字段加上 `version` 标签后，使用乐观更新接口。版本条件和自增会放在同一条
UPDATE 中，受影响行数为零时返回 `ErrOptimisticConflict`。

```go
type Account struct {
    ID      int64 `lorm:"column:id;primaryKey;autoIncrement"`
    Balance int64 `lorm:"column:balance"`
    Version int64 `lorm:"column:version;version"`
}

account := &Account{ID: accountID, Balance: newBalance, Version: currentVersion}
_, err := db.UpdateModelOptimisticContext(
    ctx,
    db.Model(Account{}),
    account,
    "balance",
)
if errors.Is(err, orm.ErrOptimisticConflict) {
    return ErrConcurrentUpdate
}
if err != nil {
    return err
}
```

### Count、Pluck 和批量操作

```go
count, err := db.CountContext(ctx, db.Model(User{}).Where(orm.Eq("status", "active")))
var emails []string
err = db.PluckContext(ctx, db.Model(User{}), "email", &emails)
```

```go
var batch []User
query := db.Model(User{}).OrderBy("id", orm.Asc)
err := db.FindInBatchesContext(ctx, query, &batch, 500, func(batchNumber int, rows any) error {
    return consumeUsers(batchNumber, *(rows.(*[]User)))
})
```

批量查询应提供稳定的 `ORDER BY`。批量写入使用 `CreateInBatchesContext`，PostgreSQL 支持
批量 RETURNING 主键回填，MySQL 无法保证多行自增 ID 连续时会明确拒绝。

## 14. 事务、保存点和锁

### 回调事务

```go
err := db.TransactionContext(ctx, func(tx *orm.Tx) error {
    if _, err := tx.ExecUpdateContext(ctx,
        tx.Model(Account{}).Where(orm.Eq("id", accountID)),
        map[string]any{"balance": newBalance},
    ); err != nil {
        return err
    }
    _, err := tx.CreateContext(ctx, &Ledger{AccountID: accountID, Amount: amount})
    return err
})
```

回调返回错误会回滚，成功会提交，panic 会先回滚再继续抛出。

### 手动事务和保存点

```go
tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
if err != nil {
    return err
}
defer tx.Rollback()

if err := tx.SavePointContext(ctx, "before_ledger"); err != nil {
    return err
}
// 执行局部操作
if err := tx.RollbackToContext(ctx, "before_ledger"); err != nil {
    return err
}
return tx.Commit()
```

提交或回滚后的 Tx 会返回 `sql.ErrTxDone`。取消和超时 Context 会贯穿事务开始、查询和写入。
查询可以使用方言支持的 `FOR UPDATE`、`NOWAIT` 和 `SKIP LOCKED`。锁冲突、死锁、超时和取消
可以通过 `ClassifyError`、`IsDeadlock`、`IsLockTimeout` 和 `IsExecutionCanceled` 判断。
ORM 不自动重放事务或写入，重试策略应由业务根据幂等性决定。

```go
locked := tx.Model(Account{}).
    Where(orm.Eq("id", accountID)).
    ForUpdate().
    NoWait()
if err := tx.FirstContext(ctx, locked, &account); err != nil {
    return err
}
```

## 15. 预加载、软删除和迁移

### Preload

```go
type User struct {
    ID     int64   `lorm:"primaryKey"`
    Orders []Order `lorm:"hasMany;foreignKey:user_id;references:id"`
    Roles  []Role  `lorm:"manyToMany:user_roles;foreignKey:id;references:id;joinForeignKey:user_id;joinReferences:role_id"`
}
var users []User
if err := db.PreloadContext(ctx, db.Model(User{}), &users, "Orders"); err != nil {
    return err
}
```

支持 `hasMany`、`hasOne`、`belongsTo` 和 `manyToMany`。父集合为空时不会触发关联查询。

### 软删除和迁移

```go
db.FindContext(ctx, db.Model(User{}), &users)              // 默认过滤 deleted_at
db.FindContext(ctx, db.Model(User{}).Unscoped(), &users)   // 包含已删除记录
db.RestoreModelContext(ctx, db.Model(User{}), &user)      // 按主键恢复
```

```go
plan, err := db.PreviewMigration(User{}, Order{})
if err != nil {
    return err
}
for _, statement := range plan.Statements {
    log.Printf("migration %s destructive=%v", statement.SQL, statement.Destructive)
}
if err := db.AutoMigrateContext(ctx, User{}, Order{}); err != nil {
    return err
}
```

### 月度分表

分表名由 ORM 根据固定基础表名和 UTC 月份生成，日期不会直接拼接到 SQL。跨月查询时先
生成经过校验的表名，再组合成集合查询。

```go
shard, err := db.TableForMonth("orders", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC))
if err != nil {
    return err
}
query := shard.Select("id", "amount").Where(orm.Eq("user_id", userID))
rows, err := db.QueryContext(ctx, query)
```

需要一段月份范围时使用 `orm.MonthlyShardTables`。它限制最大月份数量，避免请求参数
导致无界的表名扩展。

迁移默认只生成安全的建表、主键和索引操作，不自动删除表、字段或缩减字段。生产环境建议
先保存迁移预览，再由发布流程执行。

## 16. 读写分离

```go
primary, err := orm.Open(ctx, primaryConfig)
if err != nil {
    return err
}
replica1, err := orm.Open(ctx, replicaConfig1)
if err != nil {
    return err
}
replica2, err := orm.Open(ctx, replicaConfig2)
if err != nil {
    return err
}
router, err := orm.NewRouterWithConfig(orm.RoutingConfig{
    Primary:        primary,
    Replicas:       []*orm.DB{replica1, replica2},
    ReadAfterWrite: time.Second,
    ReplicaRecoveryInterval: 5 * time.Second,
})
if err != nil {
    return err
}
defer router.Close()
```

写入和事务固定走主库。普通读取在健康副本之间轮询。成功写入后的一秒内读取默认回主库，
用于缓解复制延迟造成的写后读不一致。副本出现连接拒绝、连接断开、网络超时、驱动坏连接
或数据库连接类错误时会暂时摘除，当前没有健康副本时读请求回退主库。ORM 不会因为 SQL
语法错误、约束错误、锁冲突或调用方取消而摘除副本。摘除的副本会在恢复间隔到期后的下一次
读请求中触发 Ping 探活，探活成功后重新加入轮询。没有读请求时不会为每个副本启动后台探活
协程。可以使用 `SetReadAfterWrite` 调整写后读窗口，设置为零表示关闭窗口。主库和副本必须
使用相同方言。

会触发摘除的连接故障包括 `driver.ErrBadConn`、`sql.ErrConnDone`、网络连接错误，以及
MySQL/MariaDB 错误号 1053、2002、2003、2006、2013、2055 和 PostgreSQL `08xxx` 连接类 SQLSTATE。

## 17. Prepared Statement

### 显式 Prepared

显式 Prepared 从具体的 `*orm.DB` 或 `*orm.Tx` 获取。使用读写路由时，先通过
`router.Primary()` 取得主库，再调用 `PrepareContext`。Prepared 绑定到获取它的
连接池，之后不会随着 Router 的副本轮询而切换连接。因此写入、需要固定连接的重复
读取，以及对一致性有明确要求的读取，都应从主库获取。普通读取仍直接调用
`router.QueryContext`，由 Router 负责副本轮询和故障摘除。

```go
router := pool.LgoRouters["orders"]
primary := router.Primary()

query := primary.NewQuery().
    Table("users").
    Select("id", "name").
    Where(orm.Eq("status", "active"))

prepared, err := primary.PrepareContext(ctx, query)
if err != nil {
    return err
}
defer prepared.Close()

// 不传参数时，使用准备阶段绑定的默认值 "active"。
rows, err := prepared.QueryContext(ctx)
if err != nil {
    return err
}
defer rows.Close()

// 也可以传入同样数量的新参数，SQL 结构保持不变。
rows, err = prepared.QueryContext(ctx, "pending")
if err != nil {
    return err
}
defer rows.Close()
```

`prepared.SQL()` 可以查看已经校验并提交给驱动的参数化 SQL 模板。准备阶段固定表名、
字段、条件结构和占位符数量，执行阶段只能替换绑定值。参数数量不匹配会在访问数据库
前返回 `ErrInvalidValues`。绑定值始终单独交给驱动，不能通过值参数改变 SQL 结构。

写入使用对应的结构化方法，仍然从主库获取。下面的例子准备一个固定列形状的 INSERT，
后续执行时只替换绑定值。

```go
insert := primary.NewQuery().Table("users")
prepared, err := primary.PrepareInsertContext(ctx, insert,
    map[string]any{"name": "alice", "status": "active"},
)
if err != nil {
    return err
}
defer prepared.Close()

result, err := prepared.ExecContext(ctx,
    "bob", "pending", // 顺序与准备阶段生成的占位符一致
)
if err != nil {
    return err
}
_ = result
```

`PrepareUpdateContext`、`PrepareUpdateExprContext`、`PrepareDeleteContext` 和
`PrepareUpsertContext` 的获取方式相同。它们都会在准备阶段固定列、SET、条件或冲突
形状，执行时只接受同样数量的绑定参数。

事务中的 Prepared 必须从事务对象获取，使准备和执行使用同一个事务连接。

```go
tx, err := primary.BeginTx(ctx, nil)
if err != nil {
    return err
}
defer tx.Rollback()

prepared, err := tx.PrepareContext(ctx,
    tx.NewQuery().Table("users").Select("id").Where(orm.Eq("status", "active")),
)
if err != nil {
    return err
}
defer prepared.Close()

rows, err := prepared.QueryContext(ctx)
if err != nil {
    return err
}
defer rows.Close()

return tx.Commit()
```

事务提交或回滚后，事务上的 Prepared 不应继续使用。应用完成显式 Prepared 的使用后，
应始终调用 `Close` 释放底层语句。

### 自动 Prepared 缓存

```go
preparedConfig := databaseConfig.ORMConfig(dsn, 20, 10)
preparedConfig.PrepareStmt = true
preparedConfig.PrepareCacheSize = 256
db, err := orm.Open(ctx, preparedConfig)
if err != nil {
    return err
}
defer db.Close()
```

通过 dbpool 创建时，把 `prepare_stmt = true` 和 `prepare_cache_size = 256` 写在对应的
`db.ini` 配置节中即可，不需要额外的环境变量。

自动缓存按方言和参数化 SQL 形状建立有界 LRU。参数值不会进入缓存键。事务缓存独立于 DB
缓存，提交、回滚、Reset 和 Close 都会释放语句。

Router 没有额外的全局 Prepared 缓存。Router 选择主库或某个健康副本后，会直接使用该
`*orm.DB` 的自动缓存。主库和每个副本各自维护独立的 LRU，同一条 SQL 可能在多个物理连接
池中分别准备一次。要让读写路由的所有物理连接都使用自动 Prepared，必须在主库和每个副本
对应的 `db.ini` 配置节中分别设置 `prepare_stmt = true`。只在 Router 配置节设置不会
开启缓存。可以通过 `router.Primary().PreparedCacheStats()` 和
`router.Replicas()[i].PreparedCacheStats()` 分别查看各连接池的命中情况。

```go
stats := db.PreparedCacheStats()
log.Printf("prepared hit=%d miss=%d evictions=%d size=%d capacity=%d",
    stats.Hits, stats.Misses, stats.Evictions, stats.Size, stats.Capacity)
_ = db.ResetPreparedCache()
```

## 18. 日志、插件和错误处理

`Config.Logger` 可以接入现有 `logger.MyDBlogger`。ORM 日志记录参数化 SQL 模板和耗时，
默认不展开绑定参数。结果集日志会在关闭或遍历结束时记录实际行数。

插件实现 `Plugin` 并提供唯一的 `Name`。执行插件实现 `ExecutionPlugin`，可以在 SQL 执行前
拒绝操作，在执行后记录指标或审计事件。插件收到的 SQL 和参数是快照，修改事件不会改变
实际发送给驱动的 SQL。

```go
if errors.Is(err, orm.ErrInvalidIdentifier) {
    // 请求中的表名或字段名不在允许范围内
}
if errors.Is(err, orm.ErrMissingWhere) {
    // 写操作缺少条件
}
if orm.IsDeadlock(err) {
    // 根据业务幂等性决定是否重试
}
```

优先使用 `errors.Is` 和 `errors.As` 保留驱动原始错误。ORM 不自动重试非幂等写入。

## 19. dbpool 配置

dbpool 可以继续使用原有 INI 配置，并通过 `USE_LGOORM` 选择本 ORM。单库配置保留原来的
`pswd` 和 `dtbs` 键。示例中的密码值由部署模板或密钥注入流程替换，不能把真实密码提交到
仓库。`driver` 缺省时仍按 MySQL 处理，新增数据库类型时应显式写出 `driver`，dbpool 不根据
端口或 DSN 文本猜测。

```ini
[orders_primary]
driver = mysql
host = 127.0.0.1
port = 3306
user = orm_app
pswd = replace-at-deploy
dtbs = orders
charset = utf8mb4
prepare_stmt = true
prepare_cache_size = 256

[orders_replica_01]
driver = mysql
host = 127.0.0.2
port = 3306
user = orm_read
pswd = replace-at-deploy
dtbs = orders
prepare_stmt = true
prepare_cache_size = 256
# 复制本节为 orders_replica_02、orders_replica_03，并分别填写各自地址

[orders_router]
kind = readwrite
primary = orders_primary
replicas = orders_replica_01,orders_replica_02,orders_replica_03
read_after_write = 1s
replica_recovery_interval = 5s
maxopen = 100
maxidle = 50
```

`replicas` 可以配置多个副本，使用英文逗号分隔。每个名称都必须对应一个独立的 INI
配置节，例如 `orders_replica_01`、`orders_replica_02` 和 `orders_replica_03`。dbpool
按配置顺序在副本之间轮询查询，副本名称不能重复，也不能与 `primary` 相同。写入和事务
始终使用 `primary`，成功写入后的 `read_after_write` 时间窗口内查询也会回到主库。
`replica_recovery_interval` 控制摘除副本的下一次探活间隔，省略时使用 5 秒。

应用启动时让 dbpool 建立路由。推荐继续使用 URL token，路由 token 指向逻辑路由段，
路由段只引用物理连接段，不重复保存账号和密码。

```go
pool, err := dbpool.DbpoolNewFromFile(ctx, "/etc/myapp/db.ini")
if err != nil {
    return err
}
if err := pool.AddRouter(ctx, "orders", "qfconf://orders_router?maxopen=100&maxidle=50"); err != nil {
    return err
}
router := pool.LgoRouters["orders"]
```

为兼容已有代码，第三个参数也可以直接写 `orders_router` 配置节名。使用 token 时，
`maxopen` 和 `maxidle` 会覆盖路由段中的同名值。单库连接仍使用
`qfconf://orders_primary?maxopen=100&maxidle=50` 调用 `pool.Add`。

`DbpoolNewFromFile` 同时兼容明文 INI 和历史 `FFFFFFFF` AES-CBC 加密文件。解密只在内存中
进行，旧程序也可以继续使用 `dbenc.DbConfNew` 加 `dbpool.DbpoolNew`。URL token 格式保持
不变。

只需要单库时，使用 `qfconf://orders_primary?maxopen=100&maxidle=50` 形式的 token 调用
`pool.Add(ctx, "orders", token, dbpool.USE_LGOORM)`。

PostgreSQL 应设置 `driver = postgres` 或 `driver = pgx`，并配置 `sslmode` 等连接参数。
MariaDB 使用 `driver = mariadb`。它仍通过 MySQL wire protocol 驱动连接，但 ORM 会选择
MariaDB 方言。`prepare_stmt` 和 `prepare_cache_size` 只影响 `USE_LGOORM`。

## 20. MySQL、PostgreSQL 和 MariaDB 差异

| 能力 | MySQL | PostgreSQL | MariaDB |
|---|---|---|---|
| 占位符 | `?` | `$1`、`$2` | `?` |
| 标识符引用 | 反引号 | 双引号 | 反引号 |
| DML RETURNING | 不支持 | 支持 | 按操作支持 |
| `DISTINCT ON` | 不支持 | 支持 | 不支持 |
| `FILTER` 聚合 | 不支持 | 支持 | 不支持 |
| `FULL OUTER JOIN` | 不支持 | 支持 | 不支持 |
| `LATERAL` | 版本相关 | 支持 | 当前明确拒绝 |
| PostgreSQL `MERGE` | 不适用 | 15+ | 不适用 |

方言能力不足时返回 `ErrUnsupportedClause`。ORM 不静默替换成可能改变语义的 SQL。
MariaDB Oracle mode 和 `CYCLE ... RESTRICT` 当前不在支持范围内。

## 21. 测试和发布检查

仓库级默认测试不访问外部服务。

```sh
go test ./...
go test -race ./...
go vet ./...
```

ORM 真实数据库矩阵位于 `orm/integration`，测试环境需要提供对应的测试连接配置。生产连接不走环境变量，
统一读取加密 `db.ini` 和 URL token。七版本矩阵、prepared、
高级 SQL、长时稳定性和连接故障恢复的记录见 [VERSION_MATRIX.md](VERSION_MATRIX.md)、
[EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) 和 [PRODUCTION_READINESS.md](PRODUCTION_READINESS.md)。

发布前至少确认目标数据库版本、驱动、连接池容量、日志脱敏、监控告警、网络中断恢复和回滚
方案。不要把生产密码、完整 DSN 或生产数据写入测试代码和文档。
