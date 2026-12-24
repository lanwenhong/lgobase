# ORM 执行层设计

## 目标

执行层负责把已经构建好的 SQL 和绑定参数交给 `database/sql`。链式
`orm.Query` 继续只描述 SQL，不保存连接、事务或结果集状态。这样同一个
Query 可以安全地重复构建、复用和并发派生。

第一阶段接入连接生命周期、结构化执行入口和基础结果封装。结构体映射按
B09/B10 分批实现，事务保存点等扩展按 B11 分批实现。

## 核心对象

### `orm.DB`

`orm.DB` 持有一个 `*sqlx.DB`、一个方言和连接所有权标记。SQLX 仍然使用
标准 `*sql.DB` 作为底层连接池，并提供额外的扫描辅助能力。

- `Open(ctx, Config)` 创建并拥有连接池。初始化调用 `sql.Open` 后立即
  `PingContext`，连接失败时关闭刚创建的池并返回错误。
- `WrapSQLDB(db, dialect)` 接收调用方已有的 `*sql.DB`。包装对象不拥有
  连接，`Close` 不关闭外部池。外部调用方负责池的关闭和生命周期。
- `WrapSQLX(db, dialect)` 接收调用方已有的 `*sqlx.DB`，同样不拥有连接。
- `DB()` 返回底层池，供现有连接管理和监控接入。返回值只用于配置和
  生命周期管理，执行方法仍由 ORM 统一封装。
- `SQLX()` 返回底层 SQLX 池，供需要 SQLX 扩展能力的集成代码使用。
- `Dialect()` 返回构建和执行匹配的方言。
- `Close()` 只关闭 `Open` 创建的池。重复调用安全，外部池包装对象的
  `Close()` 返回 nil。

配置包含驱动名、DSN、方言和连接池参数。驱动名只允许 `mysql`、`pgx`、
`postgres` 三种受控值，其中 `pgx` 和 `postgres` 均要求 PostgreSQL 方言。
MySQL 驱动要求 MySQL 方言。构建器不自动导入驱动，应用程序或 integration
包继续通过 blank import 注册驱动。

```go
type Config struct {
    Driver          string
    DSN             string
    Dialect         orm.Dialect
    Logger          orm.TraceLogger
    MaxOpenConns    int
    MaxIdleConns    int
    ConnMaxLifetime time.Duration
    ConnMaxIdleTime time.Duration
    PrepareStmt     bool
    PrepareCacheSize int
}

db, err := orm.Open(ctx, orm.Config{
    Driver:  "mysql",
    DSN:     os.Getenv("ORM_MYSQL_DSN"),
    Dialect: mysql.Dialect{},
})
if err != nil { /* handle initialization failure */ }
defer db.Close()
```

## 失败和资源规则

1. 配置缺失、驱动与方言不匹配、无效连接池参数或 `PingContext` 失败时，
   `Open` 返回错误，不返回可用的半初始化对象。
2. `Close` 不会回滚事务，也不强行关闭调用方传入的外部池。事务生命周期
   由事务对象和调用方负责。
3. `Open`、`Ping` 和后续执行方法都接受 `context.Context`。取消或超时原样
   返回，不能吞掉原始错误。
4. DSN 只传给驱动，不进入 SQL Builder、SQL 日志或普通错误文本。日志层
   后续默认只记录 SQL 模板和参数数量，不记录参数内容。
5. 执行方法先调用对应的 `Build*`，构建失败时不调用驱动。SQL 和参数始终
   作为独立参数传给 `database/sql`，不做字符串拼接。

## 执行接口

B08 使用同一个底层执行抽象接入 `*sql.DB` 和 `*sql.Tx`：

```go
type SQLExecutor interface {
    QueryContext(context.Context, string, ...any) (*sql.Rows, error)
    QueryRowContext(context.Context, string, ...any) *sql.Row
    ExecContext(context.Context, string, ...any) (sql.Result, error)
}
```

`PrepareStmt` 为 `true` 时，执行层按方言和最终参数化 SQL 文本复用自动
预编译语句。默认关闭，`PrepareCacheSize` 为零时使用 256 条的 DB 级 LRU。
缓存键不包含参数值，动态值仍作为独立参数交给 `database/sql`。事务不共享
DB 缓存，提交或回滚会关闭事务语句。显式 `PrepareContext` API 由调用方管理，
不接入自动缓存。`DB.ResetPreparedCache` 关闭并清空已有缓存语句，随后仍可
继续建立新的缓存项。`DB.PreparedCacheStats` 提供累计命中、未命中、淘汰和当前容量
快照，便于接入指标系统。

`TraceLogger` 对齐 GORM 数据库日志接口中的 `Trace` 方法。现有
`logger.MyDBlogger` 可以直接传入，ORM 会复用 `SQLLOG`、`SQLSLOWLOG` 和
`SQLERRLOG` 的格式。执行层只把带占位符的 SQL 模板交给日志回调，绑定参数
不会展开到日志内容中。写入日志的 `rows` 来自 `RowsAffected`，查询结果在
遍历结束或 `Rows.Close()` 时记录实际读取行数。`Row` 则在 `Scan` 或读取
错误出现时记录单行结果和错误，避免在真正消费结果前误报成功。ORM 会把
业务调用方行号写入 `source_db`，日志实现自身的文件行号继续由 `source` 保留。

`orm.DB` 和 `orm.Tx` 提供 `QueryContext`、`ExecInsertContext`、`ExecInsertSelectContext`、
`ExecUpdateContext`、`ExecUpdateExprContext`、`ExecDeleteContext` 和
`ExecUpsertContext`，以及对应的 `QueryInsertContext`、`QueryUpdateContext`、
`QueryDeleteContext` 等 `RETURNING` 查询方法。查询方法返回 ORM 的 `*Rows`，
单行方法 `QueryRowContext` 及对应的 `QueryRowInsertContext`、
`QueryRowUpdateContext`、`QueryRowUpdateExprContext`、`QueryRowDeleteContext`、
`QueryRowUpsertContext` 返回 ORM 的 `*Row`。内部把
`SQLExecutor` 传给统一的编译和执行函数。事务对象实现同样的方法，避免
为 DB 和 Tx 复制两套 SQL 逻辑。

结构化写入方法返回 ORM 的 `*Result`。它提供 `RowsAffected` 和
`LastInsertId`，同时实现 `sql.Result`，方便逐步迁移现有调用方。驱动不支持
`LastInsertId` 时保留驱动错误，调用方不能假设 MySQL 和 PostgreSQL 都支持
这个能力。

所有公开执行方法显式接收 `context.Context`：

```go
rows, err := db.QueryContext(ctx, query)
defer rows.Close()
for rows.Next() {
    // rows.Scan(&value, ...)
}
if err := rows.Err(); err != nil { /* handle iteration failure */ }

row, err := db.QueryRowContext(ctx, query)
if err == nil {
    err = row.Scan(&value)
}
result, err := db.ExecUpdateContext(ctx, query, values)
tx, err := db.BeginTx(ctx, opts)
defer tx.Rollback()
```

本 ORM 不把请求 Context 保存到 `orm.DB`，也不把 `WithContext` 作为核心
执行入口。连接池是并发共享对象，Context 属于一次操作，显式参数更容易
检查取消、超时和调用链路，也不会把已经取消的 Context 误用于后续请求。

普通 API 不接收任意 SQL 文本的 `ExecContext`，避免绕过 Builder 的标识符
校验、参数绑定和 UPDATE/DELETE 写入保护。

## 与现有 `dbpool` 的关系

新的 `orm.DB` 不直接依赖 `dbpool` 或 GORM，内部基于 SQLX 维护自己的连接
池。现有 `dbpool` 可以继续管理旧业务连接，也可以通过 `USE_LGOORM` 创建
`LgoPools`，或者把已有的 `*sql.DB`、`*sqlx.DB` 通过适配方法接入。这样
不会改变现有连接池配置，也不会让 Builder 依赖旧的 MySQL 专用初始化。

推荐的融合方式是复用同一个底层池，而不是在 `dbpool` 和 ORM 之间再开一
个连接池：

```go
dbpool.Add(ctx, "orders", token, dbpool.USE_LGOORM)
queryDB := dbpool.LgoPools["orders"]
```

如果连接由 GORM 或 SQLX 初始化，也可以通过 `DB()` 或 SQLX 的 `DB` 字段
取出底层池再包装。包装方法不取得所有权，因此关闭由 `dbpool`、GORM 或
SQLX 负责。

现有 `dbpool.Add` 的连接池参数格式和旧 INI 的 MySQL 默认行为保持兼容。
`USE_GORM` 的 MySQL 行为不修改，`USE_LGOORM` 继续写入 `LgoPools`。
PostgreSQL 通过显式 `driver`/`dialect` 入口选择，不把旧 MySQL 配置静默解释成
PostgreSQL。当前
`dbpool` 已将 INI 的 `driver`、`host`、`port`、`user`、`pswd`、`dtbs`、
`sslmode` 和 `charset` 统一解析为 `DatabaseConfig`。缺少 `driver` 时默认
使用 MySQL，`postgres`、`postgresql` 和 `pgx` 映射到 PostgreSQL。dbpool 的
PostgreSQL 默认 database/sql 驱动为 `pgx`，同时保留 ORM `Config.Driver` 显式传入
`postgres` 的兼容能力。DSN、SQLX 驱动、GORM 方言和自有 ORM 方言都从同一个配置
对象选择，避免底层各自猜测数据库类型。

```ini
[orders_mysql]
driver = mysql
host = 127.0.0.1
port = 3306
user = root
pswd =
dtbs = orders

[orders_pg]
driver = postgres
host = 127.0.0.1
port = 5432
user = orm_test
pswd = orm_test
dtbs = orders
sslmode = disable
```

## 使用方式和 GORM 的边界

连接池生命周期可以和 GORM 一样由 `dbpool` 统一管理，链式调用语义保持
本 ORM 的安全模型：

```go
q := orm.New(mysql.Dialect{}).
    Table("orders").
    Where(orm.Eq("state", "paid"))
rows, err := queryDB.QueryContext(ctx, q)
```

执行层推荐使用 `queryDB.NewQuery()`，它会使用连接配置中的方言。直接调用
`orm.New(...)` 仍然允许调用方显式选择方言，执行层不会偷偷改写这个 Query，
因此跨数据库使用时应保证 Query 方言与 DB 配置一致。

`queryDB.NewQuery()` 是方言固定的便捷入口，但 Query 仍不保存连接或事务
状态。GORM 的 `Model(...).Find(...)`、结构体映射和关联
加载属于 B09/B10，不能在 B07 中混入 Builder。

## 分批实现

- B07.2.1 实现 `Config`、`DB`、`Open`、`WrapSQLDB`、`WrapSQLX`、`DB`、
  `SQLX`、`Dialect`、
  `Ping` 和 `Close`。
- B07.2.2 增加外部池和连接池参数测试。
- B07.2.3 增加驱动与方言匹配测试，并在 integration 中验证两库连接。
- B07.2.4 已实现 QueryContext 和结构化写入执行入口。
- B11.4 增加 BeginTx、Commit、Rollback 及 DB/Tx 共用的事务执行方法。
- B08.2.5 已实现 `Rows`、`Row`、`Result`、`QueryRowContext` 及 DB/Tx 结果集
  关闭、迭代错误、单行扫描和 RowsAffected/LastInsertId 测试。双库联测已
  覆盖取消、INSERT/UPDATE/DELETE RETURNING 和 MySQL 能力拒绝。连接失败、
  超时及唯一键冲突的原始错误传播已覆盖，驱动错误码继续保留。
- B08.2.9 已接入兼容现有 `MyDBlogger` 的 `TraceLogger`，保留 SQLLOG、
  SQLSLOWLOG、SQLERRLOG 的格式，并保证日志只包含参数化 SQL 模板。
