# ORM 参数化 SQL 构建

完整的分章节使用手册见 [USER_GUIDE.md](USER_GUIDE.md)。

只生成 SQL 和参数，不打开数据库、不执行 SQL、不依赖 GORM。
构建器不依赖数据库驱动，也不使用 gpool。独立的联测模块用 database/sql 验证生成结果。

## 源码导读

业务代码继续导入 `orm` 和对应的方言包。阅读一条查询时，从 [New](orm.go) 进入 [Query](internal/builder/query.go)，再看 [BuildSelect](internal/builder/select.go) 如何按 SQL 顺序输出各子句。

| 目录 | 职责 |
|---|---|
| [orm](orm.go) | 对外类型、错误值和构造函数。[条件](condition.go)、[表达式](expression.go) 和 [常用函数](function.go) 提供包级快捷写法 |
| [execution](execution.go)、[result](result.go) | 基于 SQLX 的连接池、显式 Context 执行、事务以及 `Rows`/`Row` 结果封装 |
| [internal/builder](internal/builder/) | 不可变查询、条件树、SQL 生成及相应回归测试 |
| [internal/identifier](internal/identifier/) | 校验表名、字段、别名和通配符，按方言逐段引用 |
| [internal/ormerr](internal/ormerr/) | 构建器和方言共用的错误值，调用方使用 `errors.Is(err, orm.Err...)` 判断 |
| [dialect](dialect/) | 方言接口、分页参数和可选校验接口。具体实现见 [mysql](dialect/mysql/)、[postgres](dialect/postgres/) 和 [mariadb](dialect/mariadb/) |
| [integration](integration/) | 独立 Go 模块，使用 MySQL、PostgreSQL 和 MariaDB 驱动执行临时表联测 |
| [examples/sqlbuild](examples/sqlbuild/) | 可运行的双方言示例 |

执行层设计见 [EXECUTION_DESIGN.md](EXECUTION_DESIGN.md)。Query 仍只负责
参数化 SQL 构建，连接、事务和结果集由后续 `orm.DB` 执行层管理。

性能基线见 [PERFORMANCE_BASELINE.md](PERFORMANCE_BASELINE.md) 和
[EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)。本 ORM 与 GORM 的同驱动最终对比见
[PERFORMANCE_GORM_COMPARISON.md](PERFORMANCE_GORM_COMPARISON.md)。

`orm.Open` 创建基于 SQLX 的连接池，`orm.DB()` 返回底层 `*sql.DB`，可以像
GORM 的 `DB()` 一样交给连接池配置。`dbpool` 使用 `USE_LGOORM` 时会把
实例放入 `LgoPools`，旧的 INI 和加密配置格式保持不变。

需要自动复用预编译语句时，在 `orm.Config` 中设置 `PrepareStmt: true`。
缓存按最终参数化 SQL 形状和方言建立 DB 级 LRU，默认容量为
`DefaultPrepareCacheSize`（256），可以用 `PrepareCacheSize` 覆盖。参数值始终
独立绑定，不会进入 SQL 文本或缓存键。事务使用自己的缓存，提交或回滚时关闭其中
的语句。`ResetPreparedCache` 可以清空 DB 级缓存。默认 `PrepareStmt` 为关闭，
因此不会改变现有应用的默认执行基线。显式 `PrepareContext` 返回的 `Prepared`
仍由调用方持有和 `Close`，不进入自动缓存。`PreparedCacheStats` 可读取命中、未命中、
淘汰、当前条目数和容量，计数器在 DB 生命周期内累计。

`dbpool` 连接配置支持显式 `driver = mysql` 或 `driver = postgres`，也接受 `driver = pgx`。
PostgreSQL 默认使用 `pgx` database/sql 驱动。旧配置
没有 `driver` 时默认使用 MySQL。数据库类型由这一配置统一决定，底层不会
通过端口或 DSN 文本猜测。SQLX、GORM 和自有 ORM 会使用同一个驱动选择，
PostgreSQL 还可以配置 `sslmode = disable` 等连接参数。

执行使用显式 Context。`QueryContext` 执行 SELECT 并返回 ORM 的 `*Rows`，
`QueryRowContext` 执行 SELECT 并返回 ORM 的 `*Row`。调用方应在遍历结束后
调用 `Rows.Close`，并检查 `Rows.Err`。`ExecInsertContext`、
`ExecUpdateContext`、`ExecUpdateExprContext`、`ExecDeleteContext` 和
`ExecUpsertContext` 执行对应的结构化写入。普通 API 不接收任意 SQL 文本，
构建失败时不会调用数据库。`BeginTx` 返回的事务对象提供同样的结构化
方法，`QueryInsertContext`、`QueryUpdateContext` 和 `QueryDeleteContext`
用于读取 PostgreSQL `RETURNING` 结果，另有对应的 `QueryRow*Context` 方法
读取单行返回值。写入方法返回 `*Result`，通过 `RowsAffected` 和
`LastInsertId` 读取驱动结果。`LastInsertId` 是否可用由驱动决定。

`DB.PrepareContext` 和 `Tx.PrepareContext` 只准备已经通过 Builder 校验的 SELECT，
返回 `*Prepared`。写入语句使用 `PrepareInsertContext`、`PrepareUpdateContext`、
`PrepareUpdateExprContext`、`PrepareDeleteContext` 和 `PrepareUpsertContext`，这些方法
固定列、SET、条件和冲突形状，只允许执行时替换等数量的绑定参数。`Prepared.ExecContext`
执行不返回结果集的写入，`Prepared.QueryContext` 和 `Prepared.QueryRowContext` 也可用于
读取 PostgreSQL 或 MariaDB 的结构化 `RETURNING` 结果。所有方法可以复用准备阶段的默认
参数，也可以传入数量完全匹配的新参数。动态值始终通过占位符绑定，参数数量错误会在
访问数据库前返回 `ErrInvalidValues`。使用完成后调用 `Prepared.Close`。

事务中的查询和写入都通过同一个 `orm.Tx` 执行。`Commit` 或 `Rollback` 完成后，
继续使用该 Tx 会返回 `sql.ErrTxDone`，连接池仍可创建后续事务。`BeginTx` 接收
操作 Context，空 Context 在打开事务前直接返回配置错误。

`TransactionContext` 用回调管理一次完整事务。回调成功后自动提交，返回错误时
自动回滚，提交和回滚错误会保留在错误链中。回调 panic 时先回滚再继续 panic，
回滚失败会与原 panic 一起保留。

`BeginTx` 直接接收 `database/sql.TxOptions`，隔离级别和 `ReadOnly` 标志由底层
驱动执行。ORM 保留驱动对不支持选项的原始错误。开始事务、事务查询和事务写入
都使用调用方传入的 Context，取消和超时会沿原错误链返回。

`ClassifyError` 将执行失败归类为取消、截止时间超时、死锁、锁等待超时或序列化失败，
并保留原始驱动错误供 `errors.Is`、`errors.As` 使用。`IsDeadlock`、`IsLockTimeout` 和
`IsExecutionCanceled` 提供常用判断。ORM 不会自动重试事务或写入，是否重试由调用方根据
操作幂等性和业务状态决定。

`Tx.SavePointContext`、`RollbackToContext` 和 `ReleaseSavePointContext` 使用
MySQL/PostgreSQL 共用的保存点语法。名称只接受单个安全标识符，不能注入 SQL。
`Tx.TransactionContext` 以自动生成的保存点实现嵌套事务，成功释放保存点，错误或
panic 回滚到保存点并保留外层事务。

执行日志可以通过 `Config.Logger` 接入现有 `logger.MyDBlogger`。日志复用
`SQLLOG`、`SQLSLOWLOG` 和 `SQLERRLOG`，只记录参数化 SQL 模板，不展开绑定
参数。查询日志会在遍历结束或关闭结果集时记录实际行数。`source_db` 表示
业务调用方行号，`source` 表示日志实现内部行号。`QueryRowContext` 会在
`Scan` 或结果错误出现时记录实际结果和错误。未消费的结果集不会提前写入
完成日志，调用方应始终调用 `Close` 并检查 `Err`。

### 插件扩展

通过 `Config.Plugins` 或 `db.Use(ctx, plugin)` 注册受信任插件。插件必须实现唯一的
`Name() string`。实现 `PluginInitializer` 的插件会在连接池打开并 Ping 成功后初始化，
初始化按注册顺序串行执行，失败时插件不会发布到执行路径。`db.Plugins()` 返回当前
注册顺序的名称快照。

实现 `ExecutionPlugin` 可以观察或拒绝参数化执行。`BeforeExecute` 按注册顺序调用，
任意错误会阻止数据库调用。数据库调用完成后 `AfterExecute` 按注册的逆序调用，驱动
错误和所有后置钩子错误使用 `errors.Join` 保留在同一错误链中。查询事件的 `Rows` 在
驱动调用阶段仍为 `-1`，结果集实际行数继续由 `Rows.Close`、`Rows.Err` 和日志生命周期
处理。`QueryRowContext` 的行错误仍遵循 `database/sql` 在 `Scan` 时延迟返回的语义。

`ExecutionEvent` 暴露 `Kind`、参数化 SQL、绑定参数快照、开始时间和受影响行数。插件
可以读取这些字段做审计、指标或限流，但修改 `SQL` 或 `Args` 不会改变实际发送给驱动
的语句。普通链式 API 仍只接受经过校验的结构化输入，插件也不应把外部字符串拼入
事件后重新执行，以保持 SQL 注入防护边界。`ExecutionKindExec`、`ExecutionKindQuery`
和 `ExecutionKindQueryRow` 分别表示写入类执行、结果集查询和单行查询。

`Query.Model` 可以从结构体、指针、切片或数组模型推导默认表名，例如
`db.NewQuery().Model(User{})` 会使用 `users`。显式 `Table("custom_users")`
优先级更高，链式调用顺序不影响这一规则。模型类型和字段元数据都可以通过
`DescribeModel` 获取。

模型实现 `TableName() string` 时，返回值优先于默认表名。覆盖顺序固定为
`Table(...)`、`TableName()`、默认推导。`TableName` 返回的每个标识符组件都会
经过校验。

`ModelMeta.PrimaryKeys` 按结构体字段顺序保存主键和复合主键信息。
`RequirePrimaryKey` 用于需要主键的操作，`PrimaryKeyValues` 会拒绝零值、nil
指针和不匹配的模型类型。没有主键的模型仍可用于只读查询。

模型字段元数据按最终结构体类型并发缓存。每次返回的 `ModelMeta` 都是独立
快照，调用方修改字段切片不会影响后续查询或其他 goroutine。

`ConvertValue` 和 `ModelField.Convert` 提供显式类型转换，覆盖数字、字符串、
字节、布尔值、时间和指针。整数范围、小数截断、无效时间和 nil 到非空类型
都会返回 `ErrInvalidConversion`。金额文本可以转换为 `big.Rat` 保留精确值。
自定义 `Scanner`、`Valuer` 类型通过执行层映射和参数转换支持。

`ModelMeta.DecodeRow` 返回 `FieldUnselected`、`FieldNull`、`FieldZero` 和
`FieldPresent` 四种状态。`InspectModel` 用于检查 Go 模型实例中的 nil 指针和
零值，SQL NULL 不会被转换为普通零值。

`DB` 和 `Tx` 提供显式 Context 的 `ScanContext`、`FindContext`、`FirstContext`、
`LastContext` 和 `TakeContext`。目标可以是一个结构体、`[]Struct` 或
`[]*Struct`。`FindContext`/`ScanContext` 的空结果保持成功，切片会得到空切片，
结构体多行返回 `ErrInvalidRow`。`FirstContext`、`LastContext` 和 `TakeContext`
限制单行，空结果返回 `sql.ErrNoRows`。First 和 Last 在模型声明主键时分别按
主键升序和降序排列，查询值继续通过 Builder 绑定。

`PreloadContext` 先读取父模型，再按关联字段批量查询并回填 `hasMany`、`hasOne`、`belongsTo` 和 `manyToMany`。关联字段使用 `lorm:"hasMany;foreignKey:user_id;references:id"` 等标签，`foreignKey` 与 `references` 必须显式指定，可写 Go 字段名或数据库列名。多对多使用 `lorm:"manyToMany:user_roles;foreignKey:id;references:id;joinForeignKey:user_id;joinReferences:role_id"`，中间表和连接列都会校验。每个一对一或一对多关联只发起一条批量 IN 查询，多对多发起中间表和目标表两条批量查询，空父集合不会触库，未匹配的一对多得到空切片，未匹配的一对一保持 nil 或零值。

`PreviewMigration` 根据模型元数据生成确定性的建表、主键、唯一约束和索引计划，不执行 SQL。`AutoMigrateContext` 应用同一计划，建表和索引可以重复执行。字段可以使用 `lorm:"index:idx_name"` 或 `lorm:"uniqueIndex:uidx_email"` 声明索引。当前迁移策略只生成安全的 CREATE 操作，不自动删除表、字段或索引。`MigrationStatement.Destructive` 和 `MigrationPlan.Destructive` 用于标记危险变更，默认执行入口会拒绝这类计划。MySQL 索引创建前查询 `information_schema`，PostgreSQL 使用 `CREATE INDEX IF NOT EXISTS`，两库均保持标识符校验和固定类型映射。

`CountContext` 返回查询的总匹配数，忽略最终排序、Limit 和 Offset。DISTINCT、
GROUP BY、HAVING 和集合查询会通过受控派生表计数，保留去重和分组语义。
`PluckContext` 只接受经过标识符校验的单列名称，将结果转换到标量切片，值仍由
`ConvertValue` 和 `sql.Scanner` 规则处理。

`CreateContext` 写入一个结构体模型，默认跳过零值自增字段并在 MySQL 使用
`LastInsertId`、PostgreSQL 使用 `RETURNING` 回填主键。显式选择自增字段时会保留
调用方提供的零值。`UpdateModelContext` 和 `DeleteModelContext` 要求模型声明
非零主键，更新默认包含零值字段并跳过主键，字段选择只允许匹配模型元数据。
它们都会把模型主键作为额外条件加入查询，避免无条件扩大写入范围。

需要乐观锁的模型可以给一个整数版本字段加上 `lorm:"version"`。`UpdateModelOptimisticContext`
会把主键和当前版本同时放进 `WHERE`，在同一条 UPDATE 中将版本加一。更新成功后同步递增
内存模型版本，受影响行数为零时返回 `ErrOptimisticConflict`，模型保持原版本。显式字段选择
仍然有效，版本字段由 ORM 管理，不能作为普通更新字段传入。

`FindInBatchesContext` 按 Limit/Offset 分批查询切片，并在每个非空批次调用回调。
为了保持翻页稳定，调用方应在查询中提供确定性的 `ORDER BY`。`CreateInBatchesContext`
按指定批大小拆分结构体切片，返回累计受影响行数。PostgreSQL 支持批量
`RETURNING` 主键回填，MySQL 的批量自增回填在无法保证连续 ID 时明确拒绝，
批量自增回填可使用 `batchSize == 1`。

实现 `sql.Scanner` 的字段会优先调用 `Scan`，实现 `driver.Valuer` 的写入值会
通过 `ConvertValueForDriver` 处理。Scanner 和 Valuer 的原始错误会保留在返回
错误链中，驱动值会经过 `database/sql` 的合法性校验。

模型字段配置使用 `lorm` 标签，例如 `lorm:"column:user_id;primaryKey"`、
`lorm:"-"` 和 `lorm:"embedded;embeddedPrefix:meta_"`。不会读取 `gorm` 标签。
`DescribeModel` 只解析元数据，不打开连接或执行 SQL。

`lorm:"autoCreateTime"` 和 `lorm:"autoUpdateTime"` 只接受 `time.Time` 或
`*time.Time`。创建时零值时间自动填充 UTC 时间，更新时未显式选择更新时间字段会自动刷新。
显式传入时间并选择该字段时保留调用方值。模型可以实现 `BeforeCreate`、`AfterCreate`、
`BeforeUpdate`、`AfterUpdate`、`BeforeDelete` 和 `AfterDelete`，方法签名均为
`func(context.Context) error`。存在 Hook 时，DB 操作由 ORM 包在事务中，Tx 操作使用保存点，
Hook 错误或 panic 会回滚本次写入，不会自动重试。

软删除字段使用 `lorm:"softDelete"`，类型为 `*time.Time`。通过 `Model` 推导模型的查询会
默认追加删除时间为 NULL 的条件。`Unscoped()` 会同时取消过滤，并让 `DeleteModelContext`
执行物理删除。`RestoreModelContext` 按主键清除删除时间，恢复记录。

动态月分片使用 `MonthlyShardTable(base, at)` 生成单月表名，或使用
`MonthlyShardTables(base, start, end)` 生成半开区间 `[start, end)` 的表名列表。`DB.TableForMonth`
和 `Tx.TableForMonth` 会保留当前方言并返回可继续链式调用的 Query。基础表名必须是经过标识符校验的
固定名称，月份后缀由 ORM 按 UTC `YYYYMM` 生成，外部字符串不会直接进入 SQL。跨月查询应将返回的
Query 通过 `Union` 或 `UnionAll` 组合，最多允许 1200 个月，缺失的物理表错误交给数据库返回。

读写分离使用 `NewRouter(primary, replicas...)` 或 `NewRouterWithConfig(RoutingConfig{...})`。
`Exec*`、模型写入和事务始终走 `Primary`，查询类方法在副本之间轮询。事务从主库开始，事务中的
`Tx` 不会切换连接。默认成功写入后的一秒内读请求回主库，确保常见的写后读场景，可通过
`ReadAfterWrite` 或 `SetReadAfterWrite` 调整窗口，设置为零表示关闭窗口。副本必须使用与主库相同的
MySQL 或 PostgreSQL 方言。路由器仍只接受结构化 Query 和绑定参数，不提供拼接 SQL 的入口。

`internal/builder` 中的 `Query`、`Expr` 和 `Condition` 可以通过子查询相互引用。它们共享同一个包，按职责分文件。

- [query.go](internal/builder/query.go) 保存链式调用的状态，[source.go](internal/builder/source.go) 处理数据源和子查询快照，[join.go](internal/builder/join.go) 处理 JOIN、ON、USING、LATERAL 和 FULL OUTER JOIN，[set.go](internal/builder/set.go) 处理集合查询，[locking.go](internal/builder/locking.go) 处理 SELECT 行锁，[cte.go](internal/builder/cte.go) 处理 CTE，[window.go](internal/builder/window.go) 处理窗口函数和帧，[aggregate.go](internal/builder/aggregate.go) 处理聚合和字符串聚合。
- [source.go](internal/builder/source.go)、[explain.go](internal/builder/explain.go)、[merge.go](internal/builder/merge.go) 处理结构化索引提示、EXPLAIN 和 PostgreSQL MERGE。
- [expression.go](internal/builder/expression.go) 定义列、绑定值和标量子查询，[aggregate.go](internal/builder/aggregate.go) 处理聚合与参数类型，[arithmetic.go](internal/builder/arithmetic.go) 实现四则运算，[case.go](internal/builder/case.go) 处理 CASE 分支，[function.go](internal/builder/function.go) 实现标量函数及类型转换。
- [condition.go](internal/builder/condition.go) 负责逻辑分组，[comparison.go](internal/builder/comparison.go) 处理比较和区间，[membership.go](internal/builder/membership.go) 处理 IN 和 EXISTS。
- [select.go](internal/builder/select.go) 和 [write.go](internal/builder/write.go) 分别生成读写语句，[update_order.go](internal/builder/update_order.go) 处理顺序赋值的列依赖。[upsert.go](internal/builder/upsert.go) 校验冲突范围并生成更新子句。它们与嵌套查询共用 [compiler.go](internal/builder/compiler.go) 的参数绑定、占位符编号和错误处理。

公开类型沿用 `orm.Query`、`orm.Expr` 等名称，采用 Go 类型别名。反射显示定义包的路径。在仓库根目录运行 `go doc -all ./orm/internal/builder.Query` 查看链式方法，运行 `go test ./orm/...` 覆盖主模块内的 ORM 子包。

## 安全回归与双库验证

在仓库根目录运行 [verify.sh](verify.sh)。默认运行竞态测试、go vet、示例和构建器下的全部 Fuzz 目标。每个目标默认跑 2 秒，可通过 `ORM_FUZZTIME` 延长。

```sh
sh orm/verify.sh
ORM_FUZZTIME=30s sh orm/verify.sh
```

联测需要两套独立测试库和创建临时表的权限。使用受信任的连接配置，通过环境变量或 CI 密钥注入，勿将真实凭据写入仓库。以下示例假设本机有专用测试账户和数据库。

```sh
export ORM_MYSQL_DSN='orm_test@tcp(127.0.0.1:3306)/orm_test?charset=utf8mb4'
export ORM_POSTGRES_DSN='host=127.0.0.1 port=5432 dbname=orm_test user=orm_test sslmode=disable'
export ORM_MARIADB_DSN='orm_test:password@tcp(127.0.0.1:3307)/orm_test?charset=utf8mb4&parseTime=true'
export ORM_MYSQL_DSN_80='...'
export ORM_MYSQL_DSN_84='...'
export ORM_POSTGRES_DSN_14='...'
export ORM_POSTGRES_DSN_16='...'
sh orm/verify.sh --db
```

`--db` 在上述回归后进入独立的 `orm/integration` 模块。缺任一连接配置或连接失败都会报错。已配置两库时，可用 `(cd orm/integration && go test -mod=readonly -race -count=1 -v ./...)` 单独复跑联测。普通 `go test ./orm/...` 不会进入嵌套模块。

版本矩阵使用 `TestDatabaseVersionMatrix`，连接稳定性使用 `TestConnectionStability`，详细记录见 [VERSION_MATRIX.md](VERSION_MATRIX.md)。矩阵测试会执行 `SELECT VERSION()`，把真实版本传给对应方言，再检查集合运算和 MariaDB system-time 的版本门槛。稳定性测试会检查重复查询、结果集关闭、取消查询和连接池归还。MySQL 8.0、8.4，PostgreSQL 14、16，以及 MariaDB 10.6、11.4、11.8 可分别通过 `ORM_MYSQL_DSN_80`、`ORM_MYSQL_DSN_84`、`ORM_POSTGRES_DSN_14`、`ORM_POSTGRES_DSN_16`、`ORM_MARIADB_DSN_106`、`ORM_MARIADB_DSN_114` 和 `ORM_MARIADB_DSN_118` 加入同一次运行。未配置的可选目标会跳过，已配置目标的连接或兼容性错误会使测试失败。

两库使用相同数据，分别将 SQL 和参数传给驱动。联测只在当前连接的临时表上操作，结束时回滚事务并关闭连接。用例核对特殊字符原样读写、分页、NULL、显式与内联 ON、分组聚合、派生表、相关子查询、INSERT SELECT 的列顺序与重复行数、Upsert 的唯一键冲突、写入行数和未命中行的内容。数据库行为以实际运行的版本为准，短时模糊测试不能排除所有输入风险。

## 快速示例

```go
import (
    "github.com/lanwenhong/lgobase/orm"
    "github.com/lanwenhong/lgobase/orm/dialect/mysql"
)

builder := orm.New(mysql.Dialect{})
query := builder.Table("users").
    Select("id", "name").
    Where(orm.Eq("status", 1)).
    OrderBy("id", orm.Desc).
    Limit(20)

sqlText, args, err := query.BuildSelect()
// sqlText: SELECT `id`, `name` FROM `users` WHERE `status` = ? ORDER BY `id` DESC LIMIT ?
// args: []any{1, 20}
```

在仓库根目录运行：

```sh
go run ./orm/examples/sqlbuild
go test -race ./orm/...
```

`examples/sqlbuild` 输出 MySQL、PostgreSQL 两种方言的查询、批量插入、更新、删除
以及四则运算、CASE 分支、常用函数、复合键匹配、区间筛选、整组取反、JOIN ON、JOIN USING、聚合、子查询、跨月 UNION ALL、交集、差集和无条件删除保护示例。`example_test.go` 的四个示例由 go test 自动校验输出。

## API 和语义

- `New(dialect)`：创建 SQL 构建器，不创建连接；必须显式指定方言。
- `Table("users")` / `Table("app.users")`：表名或带库/schema 的表名。
- `As("u")`：SELECT 的表别名，通过 `Select("u.id")` 等引用。关联 UPDATE/DELETE 也可用它指定目标别名。
- `Select("id", "name")`：设置字段；默认 `*`，重复调用替换旧字段。
- `Distinct()`：启用 SELECT DISTINCT。
- `Where(...)`：多个参数和多次调用均以 AND 组合；通过 `And`、`Or` 显式分组。
- `Scopes(scopes...)`：按顺序应用可复用的 `Scope`。作用域通过普通 Query 方法返回新查询，不修改父查询。`WhereScope(...)` 可把公共 WHERE 条件包装成作用域。
- `Raw(template, args...)` / `RawExpr(...)`：显式受控 SQL 表达式模板。`?`、`:name` 和 `@name` 位置只能接收绑定值；`Ident(...)` 用于安全引用动态标识符。
- `RawCondition(template, args...)`：显式受控 WHERE、ON 或 HAVING 条件模板。
- `Upper`、`Lower`、`Trim`、`Length`、`Replace`、`Left`、`Right`：跨 MySQL/PostgreSQL 的字符串表达式。
- `CurrentDate`、`CurrentTime`、`CurrentTimestamp`、`DateAdd`、`DateSub`：日期时间表达式，日期单位只能使用 `DateYear` 到 `DateSecond` 的固定枚举。
- `JSONExtract`、`JSONExtractText`、`JSONSet`、`JSONContains`、`JSONExists`：JSON 查询和更新，路径与 JSON 文档值继续绑定。
- `ILike`、`NotILike`、`Regexp`、`NotRegexp`：方言适配的大小写无关匹配和正则条件。
- 条件支持 `Eq`、`Ne`、`Gt`、`Gte`、`Lt`、`Lte`、`Between`、`NotBetween`、`Like`、`NotLike`、`In`、`NotIn`、`Tuple(...).In`、`Tuple(...).NotIn`、`IsNull`、`IsNotNull`。用 `Not` 对整个条件组取反。
- `OrderBy("id", orm.Desc)`：追加排序；方向只能是 `orm.Asc` 或 `orm.Desc`。
- `UseIndex(...)`、`ForceIndex(...)`、`IgnoreIndex(...)`：为 MySQL 的 FROM 表生成结构化索引提示。PostgreSQL 明确返回 `ErrUnsupportedClause`，索引名经过标识符校验。
- `MaxExecutionTime(milliseconds)`：生成 MySQL 固定的 `MAX_EXECUTION_TIME` 优化器提示。时间只能是非负整数，PostgreSQL 明确返回 `ErrUnsupportedClause`，不接受注释文本或任意 hint 字符串。
- `OrderByNulls` / `OrderByExprNulls`：指定 `NullsFirst` 或 `NullsLast`。PostgreSQL 使用原生语法，MySQL 使用 `IS NULL` 排序模拟。
- `Limit(n)` / `Offset(n)`：设置非负分页值，重复调用替换；`Limit(0)` 明确选取零行。
- `ForUpdate()` / `ForShare()`：为 SELECT 增加行锁。`NoWait()` 和 `SkipLocked()` 分别追加立即失败或跳过已锁行的选项，二者互斥且必须先选择锁强度。
- `With(name, source, columns...)`：在语句前添加普通 CTE。`WithRecursive` 生成 `WITH RECURSIVE`，递归源可以通过 `Table(name)` 引用自身，列名列表可选。
- `FromLateral(sub, alias)`：把派生查询作为 `LATERAL` 数据源。`JoinLateral`、`LeftJoinLateral`、`RightJoinLateral` 和 `CrossJoinLateral` 提供对应连接写法。
- `FullOuterJoin(table, alias, on...)` / `FullJoin(...)`：生成 PostgreSQL `FULL OUTER JOIN`。MySQL 构建阶段返回 `ErrUnsupportedClause`。
- `PartitionBy(...)` / `PartitionByExpr(...)`：创建可复用窗口定义，继续调用 `OrderBy`、`RowsBetween` 或 `RangeBetween`。`RowNumber`、`Rank`、`DenseRank`、`Lag` 和 `Lead` 通过 `Over(window...)` 应用窗口，`Over()` 生成空窗口。
- `StringAgg(value, delimiter)`：生成字符串聚合，可继续调用 `Distinct()` 和 `OrderBy(...)`。PostgreSQL 使用 `STRING_AGG` 并绑定分隔符，MySQL 使用 `GROUP_CONCAT`，在 MySQL 必须将分隔符作为安全字符串字面量输出，因为 `SEPARATOR` 语法不接受占位符。
- `GroupByRollup(...)` / `GroupByRollupExpr(...)`：生成层级汇总分组。PostgreSQL 使用 `ROLLUP(...)`，MySQL 使用 `WITH ROLLUP`。
- `DistinctOn(...)` / `DistinctOnExpr(...)`：生成 PostgreSQL `DISTINCT ON`，MySQL 构建时返回不支持错误。
- `GroupByGroupingSets(...)` / `GroupByGroupingSetsExpr(...)`、`GroupByCube(...)` / `GroupByCubeExpr(...)`：生成 PostgreSQL `GROUPING SETS` 和 `CUBE`。
- `aggregate.Filter(condition)`：生成 PostgreSQL 聚合 `FILTER (WHERE ...)`，MySQL 构建时返回不支持错误。
- `BuildSelect()`：返回 SELECT SQL、参数、错误。
- `NewRouter` / `NewRouterWithConfig`：创建主库与只读副本路由，写入固定主库，读取轮询副本并支持写后读一致性窗口。
- `PreloadContext(ctx, query, dest, associations...)`：按 `lorm` 关联标签批量回填一对一、一对多、反向关联和多对多关系。
- `BuildExplain(options...)`：为 SELECT 生成 EXPLAIN。选项使用 `ExplainAnalyze`、`ExplainVerbose`、`ExplainCosts`、`ExplainFormatText` 和 `ExplainFormatJSON` 固定枚举，方言不支持时返回错误。
- `BuildInsert(rows ...map[string]any)`：单行或批量插入；每行列集合必须一致。
- `orm.Default()`：在 INSERT、UPDATE 和 Upsert 中生成数据库 `DEFAULT`。空 map 插入一行，省略列由数据库决定；`nil` 写入 SQL NULL，`0`、`false` 和空串仍是绑定值。
- `BuildInsertSelect(columns []string, source *Query)` 按目标列顺序写入 SELECT 或集合结果。
- `BuildReplace(rows ...map[string]any)` / `BuildReplaceSelect(...)`：MariaDB 专用 `REPLACE`，保留删除后插入语义，可配合 `Returning(...)`。MySQL 和 PostgreSQL 构建时返回 `ErrUnsupportedClause`。
- `OnConflict("id")` 或 `OnAnyConflict()` 明确[冲突范围](#upsert)，再指定处理方式并调用 `BuildInsert` 或 `BuildInsertSelect`。
- `BuildUpdate(map[string]any)`：更新明确给出的列，保留 0、false、空字符串及 nil。
- `BuildUpdateExpr(map[string]any)` 支持表达式、标量子查询和绑定值混合赋值。
- `OrderByWrite(...)` / `LimitWrite(...)`：为 MySQL 单表 UPDATE/DELETE 添加结构化排序和绑定的 LIMIT。它们与 SELECT 的 `OrderBy`、`Limit` 分开，关联写入、PostgreSQL 和缺少 WHERE 的写入仍受原有校验保护。
- `UpdateFrom(table, alias, on...)` / `JoinUpdate(...)`：添加关联更新源。PostgreSQL 生成 `UPDATE ... FROM`，MySQL 生成 `UPDATE ... INNER JOIN ... ON ... SET`。
- `BuildDelete()`：物理删除，不自动实现软删除。
- `DeleteUsing(table, alias, on...)` / `JoinDelete(...)`：添加关联删除源。PostgreSQL 生成 `DELETE ... USING`，MySQL 生成多表 `DELETE target FROM ... INNER JOIN ... ON ...`。
- `Returning("id", "created_at")` 或 `ReturningExpr(...)`：为写入语句附加结构化 `RETURNING`。PostgreSQL 支持写入语句，MariaDB 支持单表 INSERT/DELETE/REPLACE。MariaDB 的 UPDATE、关联 DELETE 和聚合返回投影明确返回 `ErrUnsupportedClause`，标量子查询遵循 `Scalar` 的单列约束。MySQL 构建时返回 `ErrUnsupportedClause`。执行层提供对应的 Query 方法读取返回结果集。
- `Fetch(n)` / `WithTies()`：MariaDB 生成标准 `OFFSET ... ROWS FETCH ... ROWS ONLY/WITH TIES`，要求 `WITH TIES` 同时有 `ORDER BY`。MariaDB 10.6 以下、MySQL 和 PostgreSQL 返回 `ErrUnsupportedClause`。
- `ForSystemTimeAsOf(value)`、`ForSystemTimeBetween(from, to)`、`ForSystemTimeFromTo(from, to)`、`ForSystemTimeAll()`：MariaDB system-versioned table 的结构化时间限定。时间值始终绑定为参数，生成 `FOR SYSTEM_TIME ...`。仅允许 SELECT 的基础表源，MariaDB 10.3 以下、MySQL、PostgreSQL、派生表和所有写入语句返回 `ErrUnsupportedClause`。
- `NewMerge(dialect).Into(...).Using(...).On(...).WhenMatchedUpdate(...).WhenMatchedDelete().WhenNotMatchedInsert(...)`：构建结构化 PostgreSQL MERGE。目标表、源表或源查询、别名、列和动作表达式均需经过校验。PostgreSQL 15 及以上支持执行，配置了 `ServerVersion` 的 PostgreSQL 14 会在构建阶段返回 `ErrUnsupportedClause`，MySQL 和 MariaDB 明确拒绝。

所有 Build 方法均返回 `(string, []any, error)`。构建错误时 SQL 为空、参数为 nil，
不暴露可误执行的半成品。链式调用的参数错误延迟到 Build 返回，前面的错误不会被
后续合法调用覆盖；修正时从错误发生之前的 Query 重新派生。

行锁只允许出现在普通 SELECT。集合查询、`DISTINCT`、`GROUP BY`、`HAVING` 和当前层聚合投影拒绝加锁，写入语句也不会携带锁子句。锁选项由方言实现生成，调用方不能注入 SQL 片段。MySQL 和 PostgreSQL 当前都生成 `FOR UPDATE`、`FOR SHARE`、`NOWAIT` 和 `SKIP LOCKED` 语法。双库锁竞争联测覆盖两条连接、NOWAIT 冲突、SKIP LOCKED 跳过，以及提交和回滚后的锁释放。

CTE 名称和列名只能是经过校验的标识符，CTE 源查询会先于主查询绑定参数。多个 CTE 按添加顺序输出，集合查询会把两侧 CTE 提升到同一个 `WITH` 列表。CTE 也可以用于 INSERT、UPDATE 和 DELETE，递归语义与列数、类型检查交给数据库执行。

窗口分区和排序只接受结构化列或表达式，帧边界由 `UnboundedPreceding`、`Preceding`、`CurrentRow`、`Following` 和 `UnboundedFollowing` 生成。窗口函数不能进入 WHERE、HAVING、GROUP BY、写入赋值或行锁查询，所有偏移量仍通过参数绑定，非法帧和方向返回空 SQL 与 nil 参数。

LATERAL 只能接收带别名的派生查询，相关列继续使用 `Col("alias.column")`。`FULL OUTER JOIN` 由方言能力校验，连接条件、USING 列名、别名和子查询参数仍沿用普通 JOIN 的安全规则。

关联写入只接受带 ON 的 INNER 关联源，不能使用 USING、CROSS JOIN 或 LATERAL。PostgreSQL 把连接条件并入 WHERE，MySQL 将连接条件保留在 JOIN ON 中。SET、关联源和 WHERE 中的值都按最终 SQL 文本顺序绑定。UPDATE/DELETE 仍必须显式提供 WHERE，除非调用 `AllowGlobalWrite()`。关联源、表名、别名和连接条件均经过结构化校验，不能注入原始 SQL。

`StringAgg` 跳过 NULL 聚合值，分隔符和表达式值仍由数据库按实际类型处理。PostgreSQL 的分隔符继续绑定，MySQL 的 `SEPARATOR` 使用方言安全字面量转义，拒绝 NUL 和非字符串值。聚合内排序、去重和分隔符语法由方言生成，排序方向和列名不会直接拼接调用方字符串。

## 绑定值和四则运算

例如，订单金额扣除手续费后再加 5，筛出净额至少为 15 的订单。将别名加在 SELECT 的表达式副本上，WHERE 仍可复用原表达式。

```go
net := orm.Col("amount").Sub(orm.Col("fee")).Add(5)
payouts := builder.Table("orders").
    SelectExpr(orm.Col("id"), net.As("net"), orm.Val("CNY").As("currency")).
    Where(net.Gte(15)).
    OrderBy("net", orm.Desc)
sqlText, args, err := payouts.BuildSelect()
// PostgreSQL:
// SELECT "id", (("amount" - "fee") + $1) AS "net", $2 AS "currency"
// FROM "orders" WHERE (("amount" - "fee") + $3) >= $4 ORDER BY "net" DESC
// args: []any{5, "CNY", 5, 15}
```

`Add`、`Sub`、`Mul`、`Div` 对当前表达式和右侧操作数执行加、减、乘、除。每一步都加括号，按调用顺序组合。下面用 `a`、`b` 和 `c` 表示三个列引用。

| 调用 | 计算顺序 |
|---|---|
| `a.Add(b).Mul(c)` | `(a + b) * c` |
| `a.Add(b.Mul(c))` | `a + (b * c)` |
| `a.Sub(b.Sub(c))` | `a - (b - c)` |
| `a.Div(b.Div(c))` | `a / (b / c)` |
| `orm.Val(100).Sub(a)` | `100 - a`，100 通过占位符绑定 |

- 普通值一律绑定。比如 `a.Sub("fee")` 绑定字符串，引用字段要用 `a.Sub(orm.Col("fee"))`。右侧传入 `*orm.Query` 等同于传 `orm.Scalar(q)`，必须明确选择一列，由调用方保证最多返回一行。
- `orm.Val(nil)` 生成绑定 NULL 的占位符。判断空值用 `IsNull()` 或 `Eq(nil)`。每次实际输出表达式时都按 SQL 顺序重新绑定，MySQL 使用 `?`，PostgreSQL 连续编号。
- 表达式可以用于 `SelectExpr`、`OrderByExpr` 和条件。别名只用于最终投影。含当前层聚合的算术表达式可用于 HAVING，例如 `orm.Sum("amount").Sub(orm.Sum("fee")).Gt(100)`。WHERE 与 ON 禁止本层聚合。
- 聚合函数既接受列名，也接受表达式。`BuildInsert` 和 `BuildUpdate` 只接受数据。用 `BuildUpdateExpr` 在 SET 中使用表达式。更新和删除的 WHERE 可以使用算术表达式。

**数据库类型和除法**　构建器按原样生成 SQL 运算，不替调用方转换数值类型或改写零除数。用整数列 6 除以整数 4，MySQL 9.6 返回 1.5，PostgreSQL 19 返回 1。SELECT 中除以零，实测 MySQL 返回 NULL，PostgreSQL 返回错误 `22012`。金额计算请明确列类型、精度和零除数处理方式。

在 PostgreSQL 中，如果驱动没有提供参数类型，`orm.Val(7).Add(3)` 生成的 `($1 + $2)` 可能因两端类型未知而报 `42725`。让驱动明确参数类型，或将纯常量运算在 Go 中算好后再绑定。列与参数运算通常可以从列推断类型。

## CASE 条件表达式

用 `orm.Case()` 按条件判断，或用 `orm.Case(表达式)` 按值匹配。两种写法都按顺序选择第一个命中的分支。下面的已付款订单若金额达到 100，两个条件都成立，结果为 `large`。

```go
paid := orm.Eq("status", "paid")
grade := orm.Case().
    When(orm.And(paid, orm.Gte("amount", 100))).Then("large").
    When(paid).Then("regular").
    Else("other").End()

state := orm.Case(orm.Col("status")).
    When("paid").Then("done").
    When("void").Then("cancelled").
    Else("open").End()

q := builder.Table("orders").
    SelectExpr(orm.Col("id"), grade.As("grade"), state.As("state")).
    OrderBy("id", orm.Asc)
```

按条件判断时，`When` 接收 `orm.Condition`，可用 `And`、`Or`、`Not` 组合，不接受 SQL 字符串。按值匹配时，`When("paid")` 绑定字符串并用等号比较。判断 NULL 请用 `orm.Case().When(orm.IsNull("status"))`，简单 CASE 中的 `When(nil)` 不会匹配 NULL。

```go
// 未付款的订单返回 NULL。净额先扣手续费，再按金额决定是否加 5。
net := orm.Col("amount").Sub(orm.Col("fee"))
adjusted := orm.Case().When(orm.Gte("amount", 100)).Then(net.Add(5)).Else(net).End()
payout := orm.Case().When(paid).Then(adjusted).End()
```

- `Then` 和 `Else` 接受普通值、表达式或单列标量子查询。嵌套 CASE 先调用 `End()`。字符串和 `nil` 都按 SQL 出现顺序绑定，省略 ELSE 时不生成占位符，未命中返回 NULL。
- 至少需要一对 `When` 和 `Then`，最后可以有一个 `Else`。调用顺序错误时，Build 返回 `ErrInvalidCondition`、空 SQL 和 nil 参数。构建过程可复用，追加分支不会修改原对象。
- `End()` 返回 `orm.Expr`，可用于投影、算术、条件和排序。只给最终投影起别名。只要当前查询层的任一分支或判断含聚合，整个 CASE 就不能用于 WHERE 或 ON。可直接使用 `orm.Sum(adjusted)` 汇总每笔订单的计算结果。
- 各分支结果应选用数据库能统一的类型。PostgreSQL 在所有结果都是未知类型的占位符时可能推断为文本，例如 `Then(1).Else(0)`。需要数值计算时，请由驱动指定数值类型，或在分支中使用有明确数值类型的列或表达式。

## 常用 SQL 函数

六个函数都返回 `orm.Expr`。可以直接调用，也可以用表达式作为第一个参数进行链式调用。下面的查询给空订单号提供默认值，并按两位小数展示金额绝对值。

```go
label := orm.Col("trade_id").Cast(orm.CastText).NullIf("").Coalesce("unknown")
amount := orm.Cast(orm.Col("amount"), orm.CastDecimal, 18, 4).Abs().Round(2)
q := builder.Table("orders").SelectExpr(
    orm.Concat("order-", label).As("label"),
    amount.As("amount_abs"),
)
```

| 调用 | 行为 |
|---|---|
| `orm.Coalesce(orm.Sum("fee"), 0)` | 至少一个参数，取第一个非 NULL 值。所有参数都为 NULL 时返回 NULL |
| `orm.NullIf(orm.Col("qty"), 0)` | 两个参数相等时返回 NULL，否则返回第一个值。可用于除数 |
| `orm.Cast(value, orm.CastInt64)` | 将值、列、表达式或单列标量子查询转换为指定类型 |
| `orm.Concat("order-", orm.Col("id"))` | 至少一个参数，任一参数为 NULL 时返回 NULL |
| `orm.Round(amount, 2)` | 省略位数时取整，负数表示向小数点左侧舍入。位数按有符号 32 位整数校验并绑定 |
| `orm.Abs(orm.Col("balance"))` | 取绝对值，NULL 返回 NULL |

### 类型转换与方言差异

| 目标 | MySQL | PostgreSQL |
|---|---|---|
| `orm.CastText` | CHAR | TEXT |
| `orm.CastInt64` | SIGNED | BIGINT |
| `orm.CastDate` | DATE | DATE |
| `orm.CastDateTime` | DATETIME(6) | TIMESTAMP(6) 无时区 |
| `orm.CastDecimal, p, s` | DECIMAL(p, s) | DECIMAL(p, s) |

- `CastDecimal` 必须传入总位数 `p` 和小数位数 `s`。`p` 为 1～65，`s` 为 0～30 且不能超过 `p`。只有这两个校验过的整数作为类型规格写入 SQL，其他目标不接受规格参数。类型名仅限上表，非法目标、参数个数或范围错误返回 `ErrInvalidExpression`。
- MySQL 使用原生 `CONCAT`。PostgreSQL 原生 `concat` 会跳过 NULL，构建器将各项转为 TEXT 并用 `||` 连接。若希望跳过空值，可写 `orm.Concat("id=", orm.Col("code").Cast(orm.CastText).Coalesce(""))`。非文本的显示格式可能因库而异。
- PostgreSQL 的 `ROUND` 先将输入转成 NUMERIC，支持带位数的浮点输入。MySQL 的近似数与精确数可能采用不同的舍入规则。金额请用精确十进制列或显式 `CastDecimal`。例如 `orm.Cast("-12.345", orm.CastDecimal, 12, 3).Round(2)` 在两库都得到 -12.35。
- `COALESCE` 和 `NULLIF` 的参数应有兼容类型。纯绑定值可能被 PostgreSQL 推断为文本，需要数值时显式转换。MySQL 的 `SUM` 及其算术结果可能以带小数位的 DECIMAL 返回，Go 直接扫描到 int 会失败。仅在业务确认结果是整数时使用 `.Cast(orm.CastInt64)`。非法日期、数字字符串、溢出以及比较规则仍由数据库和会话设置决定。
- 函数名由构建器提供。字符串和 nil 走参数绑定，列名用 `orm.Col`。内部表达式不接受别名或通配符。当前层的聚合可放入函数用于 SELECT、HAVING 和排序，不能藏在 WHERE 或 ON 中。`BuildUpdateExpr` 支持标量函数赋值。
- 自定义方言可实现 [dialect.FunctionDialect](dialect/function.go) 声明类型名、拼接及舍入语法。缺少该接口时，Cast、Concat 和 Round 明确返回 `ErrUnsupportedClause`。

## 条件聚合与表达式分组

`Count`、`CountDistinct`、`Sum`、`Avg`、`Min`、`Max` 同时接受列名和 `orm.Expr`，也可以在表达式上链式调用。`orm.Sum("amount")` 保持原有语义，`orm.Sum(orm.Col("amount").Sub(orm.Col("fee")))` 按行计算后再求和。聚合入口的字符串只表示列名，绑定常量用 `orm.Val(value)`。函数已改用泛型，直接调用无需指定类型。单独保存函数时写 `sum := orm.Sum[string]` 或 `sum := orm.Sum[orm.Expr]`。

### 按商户汇总成功交易

```go
paid := orm.Eq("status", "paid")
amount := orm.Col("amount")
fee := orm.Col("fee").Coalesce(0)
paidValue := func(e orm.Expr) orm.Expr {
    return orm.Case().When(paid).Then(e).End()
}
q := builder.Table("orders").SelectExpr(
    orm.Col("merchant_id"),
    orm.Sum(paidValue(amount)).Coalesce(0).As("gross"),
    paidValue(fee).Sum().Coalesce(0).As("fees"),
    paidValue(amount.Sub(fee)).Sum().Coalesce(0).As("net"),
    paidValue(orm.Col("buyer_id")).CountDistinct().As("buyers"),
).GroupBy("merchant_id")
```

省略 ELSE 时未命中返回 NULL，COUNT、SUM 和 AVG 都会忽略这些行。上例将缺失手续费按 0 处理，保留没有成功交易的商户，并将空金额汇总显示为 0。若要统计成功笔数，可用 `orm.Count(paidValue(orm.Col("id")))`，前提是 id 非空。给 COUNT 的 CASE 加 `Else(0)` 会把失败行也算进去。

### 按计算结果分组

```go
bucket := orm.Case().When(orm.Gte("amount", 100)).Then("large").Else("small").End()
q := builder.Table("orders").
    SelectExpr(orm.Col("merchant_id"), bucket.As("bucket"), orm.Count("*").As("n")).
    GroupBy("merchant_id").GroupByExpr(bucket).
    OrderByExpr(bucket, orm.Asc)
```

- `GroupBy` 与 `GroupByExpr` 可以混用，按调用顺序追加。给投影起别名时，分组和排序仍传原始表达式。上例输出 `GROUP BY` 商户列和第 2 个投影，排序为 `ORDER BY 2 ASC`，只绑定一次 CASE 的参数。
- 同一个带参数的计算结果用于 SELECT 和分组时，**复用同一个 Expr 变量**。重新构造的表达式会单独绑定，PostgreSQL 和启用 ONLY_FULL_GROUP_BY 的 MySQL 可能认为两次表达式不同。构建器从最终投影列表计算序号，前面有通配符导致位置未知时返回 `ErrUnsupportedClause`。未投影的分组表达式在 GROUP BY 位置展开。需要在外层过滤计算结果时可用 `FromSub`。
- 禁止同层嵌套聚合，以及在 WHERE、ON 或 GROUP BY 中使用本层聚合。标量子查询用 `orm.Scalar(q)` 显式引入，内部聚合属于独立查询层。分组和聚合参数拒绝别名、非法列名及 SQL 片段。
- 对仅由绑定值决定结果类型的表达式，PostgreSQL 下 SUM、AVG 会补充 NUMERIC 转换，直接绑定的 COUNT 参数转为 TEXT。MIN、MAX 对基础 Go 数值和字符串分别处理，避免把数字 10 排在 2 前面或把字符串按数值比较。混合类型、自定义类型和金额精度请用 `Cast` 明确指定，文本排序规则取决于数据库。

## JOIN、分组和聚合

下面的查询按用户汇总已付款订单，筛选总金额至少为 100 的用户。把订单状态放在
`ON` 里，先限定参与连接的订单，再用 `HAVING` 过滤汇总结果。

```go
total := orm.Sum("o.amount")
query := builder.Table("users").As("u").
    Join("orders", "o").
    On(
        orm.Eq("o.user_id", orm.Col("u.id")),
        orm.Eq("o.status", "paid"),
    ).
    SelectExpr(orm.Col("u.id"), orm.Count("o.id").As("n"), total.As("total")).
    Where(orm.Eq("u.active", true)).
    GroupBy("u.id").
    Having(total.Gte(100)).
    OrderByExpr(total, orm.Desc).
    Limit(20)

sqlText, args, err := query.BuildSelect()
// args 为 []any{"paid", true, 100, 20}
```

- `Join` 和 `InnerJoin` 都生成 INNER JOIN。另有 `LeftJoin`、`RightJoin`、`CrossJoin`。
  前两个参数是表名或子查询、别名。普通表无需别名时传 `""`，派生表必须提供别名。
  除 `CrossJoin` 外，每个 JOIN 在构建或作为子查询使用前都必须指定 ON 或 USING，缺少条件会返回 `ErrInvalidCondition`。
- `On` 只作用于最近一次 JOIN。可以把条件直接传给 JOIN，也可以单独调用 `On`，两者可以混用。
  多个条件和多次调用都按 AND 组合，OR 分组用 `orm.Or`。空的 `On()` 会报错。
  没有 JOIN 或最近一次是 `CrossJoin` 时，调用 `On` 或 `Using` 都会返回 `ErrUnsupportedClause`。
- `orm.Eq("o.user_id", orm.Col("u.id"))` 比较两列。直接传字符串 `"u.id"` 会把它当普通值绑定。
  使用 LEFT JOIN 时，筛选右表的条件放在 ON 和 WHERE 中可能返回不同的结果。
- `SelectExpr(...orm.Expr)` 与 `Select(...string)` 共用字段列表，后一次调用替换前一次。
  `Col`、`Val`、`Count`、`CountDistinct`、`Sum`、`Avg`、`Min`、`Max` 和 `Scalar` 返回表达式。
  `Count("*")` 统计行数，`Count("o.id")` 统计该列非空的行数。只有普通 COUNT 允许裸 `*`。
- `expr.As("total")` 只用于 SELECT 输出列。排序可用 `OrderBy("total", orm.Desc)` 或
  `OrderByExpr(total, orm.Desc)`。在 HAVING 中复用不带别名的聚合表达式，兼容 PostgreSQL。
- 多次 `GroupBy` 追加列，多次 `Having` 用 AND 合并。无 GROUP BY 时也可过滤整体聚合。
  WHERE 和 ON 禁止直接使用本层聚合。字段是否存在、分组与非聚合字段是否匹配由数据库检查。

下面四种写法生成相同的连接条件和绑定参数。

```go
base := builder.Table("users").As("u")
match := orm.Eq("o.user_id", orm.Col("u.id"))
paid := orm.Eq("o.status", "paid")

q1 := base.LeftJoin("orders", "o", match, paid)
q2 := base.LeftJoin("orders", "o").On(match, paid)
q3 := base.LeftJoin("orders", "o").On(match).On(paid)
q4 := base.LeftJoin("orders", "o", match).On(paid)
```

### JOIN USING 同名列连接

订单表和支付表都有 `merchant_id` 和 `order_id` 时，可以用 `Using` 同时比较两列。这样即使不同商户的订单号相同，也不会关联到其他商户的支付记录。

```go
query := builder.Table("orders").As("o").
    LeftJoin("payments", "p").
    Using("merchant_id", "order_id").
    Select("merchant_id", "order_id", "p.amount").
    Where(orm.Eq("o.status", "paid"))
// PostgreSQL:
// SELECT "merchant_id", "order_id", "p"."amount" FROM "orders" AS "o"
// LEFT JOIN "payments" AS "p" USING ("merchant_id", "order_id")
// WHERE "o"."status" = $1
// args: []any{"paid"}
```

- `Using` 只作用于最近一次 `Join`、`InnerJoin`、`LeftJoin` 或 `RightJoin`。连续调用 `Using("merchant_id").Using("order_id")` 与一次传入两列等效。空列表和重复列返回 `ErrInvalidCondition`。
- 列名必须是单个标识符。构建器校验每个名称并按方言引用，拒绝 `o.id`、`*`、逗号拼接的列名和 SQL 片段。USING 不占用参数位置。两侧是否存在同名列由数据库检查。
- 不同 JOIN 可以各自选用 ON 或 USING。同一个 JOIN 混用两者会返回 `ErrUnsupportedClause`，包括内联 ON 条件。列名不同或需要增加其他连接条件时，用 `On` 写出全部条件。
- 匹配规则是各列分别用等号比较，再用 AND 组合。两侧的 NULL 不会相互匹配。使用 `SELECT *` 时，USING 列只输出一次，ON 则保留两侧各自的列。外连接可用不带表名前缀的列名读取合并后的键。

## 集合查询

### 并集

`q1.Union(q2)` 按投影后的整行去重，`q1.UnionAll(q2)` 保留所有行。两者都返回新的
`*orm.Query`，不修改原查询。分支只接收查询对象，运算符由构建器生成。下面以跨月交易为例，
假设 `trade_id` 在各月表之间也唯一，时间相同时用它稳定排序。

```go
month := func(table string) *orm.Query {
    return builder.Table(table).Select("trade_id", "created_at", "amount").
        Where(orm.Eq("merchant_id", 42))
}
nov := month("record_202611")
dec := month("record_202612")
all := nov.UnionAll(dec)

page := all.OrderBy("created_at", orm.Desc).
    OrderBy("trade_id", orm.Desc).Limit(20).Offset(40)
sqlText, args, err := page.BuildSelect()
// args 为 []any{42, 42, 20, 40}

// 从未分页的集合派生汇总，避免只统计当前页。
summary := builder.FromSub(all, "r").SelectExpr(
    orm.Count("*").As("cnt"), orm.Sum("r.amount").As("total"),
)
```

### 交集与差集

设同一行在左查询出现 m 次，在右查询出现 n 次。数据库按投影后的整行比较，按交易号对账时两个分支应只选择交易号。

| 方法 | 该行在结果中的次数 | m = 3、n = 2 |
|---|---|---|
| `a.Intersect(b)` | 两边都存在时为 1，否则为 0 | 1 |
| `a.IntersectAll(b)` | min(m, n) | 2 |
| `a.Except(b)` | 仅左边存在时为 1，否则为 0 | 0 |
| `a.ExceptAll(b)` | max(m − n, 0) | 1 |

```go
// 版本来自部署配置。PostgreSQL 改用 orm.New(postgres.Dialect{})。
db := orm.New(mysql.Dialect{ServerVersion: "8.0.31"})
paid := db.Table("payments").Select("trade_id").Where(orm.Eq("batch_id", 42), orm.Eq("status", "paid"))
settled := db.Table("settlements").Select("trade_id").Where(orm.Eq("batch_id", 42))

matched := paid.Intersect(settled)       // 两边都有的交易号
missing := paid.Except(settled)          // 已支付但本批次完全没有的交易号
unmatched := paid.ExceptAll(settled)     // 逐条抵扣，保留支付侧多出的记录
sqlText, args, err := unmatched.OrderBy("trade_id", orm.Asc).BuildSelect()
```

差集有方向。要找结算侧多出的记录，交换左右两边，例如 `settled.ExceptAll(paid)`。
两侧都应先按业务要求限定到同一对账范围。

**MySQL 版本。** [MySQL 8.0.31](https://dev.mysql.com/doc/relnotes/mysql/8.0/en/news-8-0-31.html)
开始支持这四个运算。构建器不连接服务器，也不探测版本。`mysql.Dialect{}` 默认按 8.0.31
及以上生成。部署到旧库时请显式设置 `ServerVersion`，格式为 `主版本.次版本.补丁版本`，
可附加 `-commercial` 等构建后缀。低于 8.0.31 时 Build 返回 `ErrUnsupportedClause`，
格式错误或标明 MariaDB 时返回 `ErrInvalidDialect`。这项校验不限制原有 UNION 和 UNION ALL。
集合以左侧查询的方言为目标，嵌入子查询时还会核对最外层的目标版本。
自定义方言可以通过可选的 `ValidateIntersectExcept() error` 声明限制。

### 混合运算与括号

两库的 INTERSECT 优先级高于 UNION 和 EXCEPT。链式调用按调用顺序组合，
编译器在需要时补括号，右侧嵌套也保留为一组。下表用 A、B、C 代表各自的 SELECT。

| 调用 | 等价 SQL |
|---|---|
| `a.UnionAll(b).Intersect(c)` | `(A UNION ALL B) INTERSECT C` |
| `a.UnionAll(b.Intersect(c))` | `A UNION ALL (B INTERSECT C)` |
| `a.Except(b).Except(c)` | `A EXCEPT B EXCEPT C` |
| `a.Except(b.Except(c))` | `A EXCEPT (B EXCEPT C)` |

### 子句作用范围

- 在合并前给分支设置的排序、分页只影响该分支，编译时自动加括号。合并后调用的
  `OrderBy`、`Limit`、`Offset` 作用于当前集合。要保证最终行序，必须给集合本身排序。
- `a.Union(b).UnionAll(c)` 按从左到右的顺序组合。要先合并右侧，写
  `a.Union(b.UnionAll(c))`。混合去重与保留重复行时，括号会改变结果。
- 整体排序使用第一个 SELECT 的输出列名或别名，按原拼写传入，不能带表名前缀。计算列先
  `As` 再按别名排序。若要过滤、分组、连接或按计算表达式排序，先用 `builder.FromSub(all, "r")`。
  在集合上直接写 `Where`、`Select`、`Join` 或执行写入构建会报 `ErrUnsupportedClause`。
- 可将集合作为 `BuildInsertSelect` 的来源，也可传给 `FromSub`、`Join`、`Exists`、`NotExists`、`In`、`NotIn`、`Scalar` 或比较条件。
  IN 和 NOT IN 要求每个分支明确选择与左侧相同数量的列。标量子查询要求每个分支选择一列，调用方还须确保结果至多一行。

### 方言与校验

- 所有分支的方言名称必须一致。各分支、嵌套查询及整体分页共享同一份绑定参数，PG 占位符连续编号。
  任意分支出错时，整个 Build 返回空 SQL、nil 参数和错误。
- 已知列数的分支必须等宽，否则返回 `ErrInvalidSubquery`。默认 `*`、显式 `*` 或 `t.*`
  的实际展开列数由数据库检查。其他已知分支之间仍会校验列数。列按位置对应，类型兼容性由数据库判断。
- MySQL 限制 IN、NOT IN 内的集合分页，任一分支或整个集合带 LIMIT 或 OFFSET 都会报错。
  对不引用外层表的查询，可使用下面的派生表写法，把分页放在派生表里。

```go
ids := nov.Select("trade_id").UnionAll(dec.Select("trade_id")).
    OrderBy("trade_id", orm.Desc).Limit(10)
recent := builder.FromSub(ids, "s").Select("s.trade_id")
q := builder.Table("refunds").Where(orm.In("trade_id", recent))
```

## 子查询

以每个用户的已付款订单为例，按需要选择子查询的位置。

```go
users := builder.Table("users").As("u")
paid := builder.Table("orders").Where(orm.Eq("status", "paid"))
byUser := paid.Where(orm.Eq("user_id", orm.Col("u.id")))

// 关联子查询。也可以用 NotExists 查找没有付款记录的用户。
withOrders := users.Where(orm.Exists(byUser))

// 单列集合，以及把单列、至多一行的查询作为比较值。
ids := paid.Select("user_id")
buyers := users.Where(orm.In("u.id", ids))
aboveAvg := paid.Where(orm.Gt("amount", paid.SelectExpr(orm.Avg("amount"))))

// 标量子查询作为输出列。
counts := users.SelectExpr(orm.Col("u.id"),
    orm.Scalar(byUser.SelectExpr(orm.Count("*"))).As("order_count"))

// 派生表可以作为 FROM 或 JOIN 的数据源。
totals := paid.SelectExpr(orm.Col("user_id"), orm.Sum("amount").As("total")).
    GroupBy("user_id")
large := builder.FromSub(totals, "t").Where(orm.Gte("t.total", 100))
report := users.LeftJoin(totals, "t", orm.Eq("u.id", orm.Col("t.user_id"))).
    Select("u.id", "t.total")
```

上述查询都用 `BuildSelect()` 生成 SQL 和参数。嵌套查询必须与外层的 `Dialect.Name()` 一致。
由外层方言统一生成 SQL，按最终 SQL 的出现顺序绑定参数，包含各层分页参数。
单列 `In`、`NotIn` 和标量子查询必须明确选择一列。多列 `Tuple(...).In`、`Tuple(...).NotIn` 需按同一顺序选择等量列。两种写法都不能使用默认或显式通配符。
标量子查询的行数由调用方保证。`Exists`、`NotExists` 不限制列数。
`NotIn` 也接受非空切片和数组，空列表返回 `ErrInvalidCondition`，防止意外匹配全部记录。
子查询可用于 UPDATE、DELETE 的 WHERE，具体数据库对读写同一张表等情况另有限制。

## MySQL 与 PostgreSQL 兼容性

### 构建时校验

下面两种 MySQL 组合会在 Build 时返回空 SQL、nil 参数和可用
`errors.Is(err, orm.ErrUnsupportedClause)` 判断的错误。PostgreSQL 允许这两种写法。

- `In` 或 `NotIn` 的直接子查询带 `Limit` 或 `Offset`，包括 0。MySQL 在只有 OFFSET 时也需要 LIMIT。
  这条限制不影响外层分页、标量子查询、EXISTS 或派生表中的分页。
- `Select("id", "*")` 和 `SelectExpr(orm.Col("id"), orm.Col("*"))` 中的裸 `*` 不在首位。
  MySQL 可使用 `Select("*")`、`Select("*", "id")` 或 `Table("orders").As("o").Select("id", "o.*")`。
  `Count("*")` 不受影响。构建器不会自动调整列顺序。

要查金额最高的 10 笔订单涉及的用户，可以先在派生表内排序和分页，再把单列结果交给 IN。
该写法适用于两种方言，示例中的子查询不引用外层表。

```go
top := builder.Table("orders").Select("user_id").
    OrderBy("amount", orm.Desc).OrderBy("id", orm.Desc).Limit(10)
ids := builder.FromSub(top, "s").Select("s.user_id")
sqlText, args, err := builder.Table("users").Where(orm.In("id", ids)).BuildSelect()
```

### 由调用方明确语义

以下情况需要了解表结构、执行计划或业务中的空值含义，构建器保留调用方写出的条件。

**MySQL 同表读写。** 例如 `DELETE FROM orders WHERE id IN (SELECT id FROM orders WHERE status = 0)`
可能报 1093。只按状态删除时，直接使用 `Where(orm.Eq("status", 0)).BuildDelete()`。
若业务要求每批按 id 删除至多 20 条，可把 LIMIT 放在内部派生表中阻止合并。
仅给子查询加一层别名不能确保物化。

```go
orders := builder.Table("orders")
candidates := orders.Select("id").Where(orm.Eq("status", 0)).
    OrderBy("id", orm.Asc).Limit(20)
batch := builder.FromSub(candidates, "batch").Select("batch.id")
sqlText, args, err := orders.Where(orm.In("id", batch)).BuildDelete()
```

**PostgreSQL 的 HAVING。** `Having(orm.Gt("total", 10))` 中的 total 指输入列。
如果只有输出别名，PG 会报列不存在。如果表中也有同名列，则可能过滤了错误的列。
两库都可复用未带别名的聚合表达式。

```go
total := orm.Sum("amount")
q := builder.Table("orders").SelectExpr(orm.Col("user_id"), total.As("total")).
    GroupBy("user_id").Having(total.Gt(10))
```

**NOT IN 含 NULL。** `orm.NotIn("id", []any{1, nil})` 保留 nil。对其他 id，比较结果是 UNKNOWN，
WHERE 不会选中这些行。若业务希望忽略右侧 NULL，可在子查询内用 `IsNotNull` 筛掉它。
对于普通切片，先按业务规则处理 nil，处理后为空时仍需明确决定是否继续，空 NotIn 会报错。

```go
ids := builder.Table("orders").Select("user_id").Where(orm.IsNotNull("user_id"))
q := builder.Table("users").Where(orm.NotIn("id", ids))
```

参考 [MySQL 子查询限制](https://dev.mysql.com/doc/refman/8.4/en/subquery-restrictions.html)、
[MySQL SELECT](https://dev.mysql.com/doc/refman/8.4/en/select.html) 和
[PostgreSQL SELECT](https://www.postgresql.org/docs/current/sql-select.html)。

## 条件分组和参数

```go
query := builder.Table("users").Where(
    orm.Eq("status", 1),
    orm.Or(orm.Gte("age", 18), orm.Eq("role", "admin")),
)
// WHERE (`status` = ? AND (`age` >= ? OR `role` = ?))
// args: []any{1, 18, "admin"}
```

例如，筛选金额在 100 到 500 之间的正式订单，排除已取消或已退款的订单。

```go
orders := builder.Table("orders").Where(
    orm.Between("amount", 100, 500),
    orm.NotLike("trade_id", "test%"),
    orm.Not(orm.Or(orm.Eq("status", "cancelled"), orm.Eq("status", "refunded"))),
)
// WHERE (`amount` BETWEEN ? AND ? AND `trade_id` NOT LIKE ? AND NOT (`status` = ? OR `status` = ?))
// args: []any{100, 500, "test%", "cancelled", "refunded"}
```

- `On`、`Where` 和 `Having` 复用同一套条件。聚合条件写在 `Having` 中，例如 `Having(orm.Sum("amount").NotBetween(100, 500))`。
- `Between` 包含两个端点，`NotBetween` 排除整个闭区间。上下界按传入顺序生成，普通值使用占位符，也可以传 `orm.Col` 或单列、至多一行的标量子查询。
  写入前请校验区间顺序，例如 `NotBetween("amount", 500, 100)` 会命中所有非 NULL 金额。
- `Not(a, b)` 生成 `NOT (a AND b)`，`Not(orm.Or(a, b))` 生成 `NOT (a OR b)`。空的 `Not()` 会报错。
- `Like` 和 `NotLike` 绑定整个模式，保留 `%` 和 `_` 的通配符含义。列值为 NULL 时，区间比较和模式匹配的结果为 UNKNOWN，取反后仍为 UNKNOWN。需要匹配空值时可用 `orm.Or` 显式加入 `orm.IsNull`。

`Eq("deleted_at", nil)` 和 `Ne("deleted_at", nil)` 分别生成 IS NULL / IS NOT NULL；
其他比较操作传 nil 会报错。这里特指直接的 nil；类型化的 nil 指针等值保持原样绑定，
如需测试 NULL，建议显式使用 IsNull/IsNotNull。

`In` 接受 slice/array；空集合（含 nil）生成 `1 = 0`，避免无效的 IN () 和条件丢失。
列表内部的 nil 保留普通 SQL IN 的 NULL 语义，不隐式补充 OR IS NULL。
为避免意外全表写入，空 `NotIn` 和 `Not(In("id", nil))` 都会报错。若空 IN 使整组条件恒假，对该组取反也会报错。

每次构建都从头收集参数，PG 占位符从 `$1` 连续编号，更新字段的参数在 WHERE 参数之前。
map 字段按名称排序，保证 SQL 和参数顺序稳定。大整数保持原始 Go 类型，不经过 float64。
参数不在构建阶段执行 driver.Valuer 转换，最终类型支持与转换属于未来数据库执行层。

### 多字段 IN 与 NOT IN

商户号和订单号共同确定一笔订单时，用 `Tuple` 按行匹配。下例只匹配 `(A, 1)` 和 `(B, 2)`。将两列分别写成两个 IN 再用 AND 组合，还会查出 `(A, 2)` 和 `(B, 1)`。

```go
key := orm.Tuple("merchant_id", "order_id")
rows := [][]any{{"A", 1}, {"B", 2}}
orders := builder.Table("orders")
sqlText, args, err := orders.Where(key.In(rows)).BuildSelect()
// MySQL: SELECT * FROM `orders` WHERE (`merchant_id`, `order_id`) IN ((?, ?), (?, ?))
// PG:    SELECT * FROM "orders" WHERE ("merchant_id", "order_id") IN (($1, $2), ($3, $4))
// args: []any{"A", 1, "B", 2}

refunded := builder.Table("refunds").Select("merchant_id", "order_id").
    Where(orm.Eq("status", "success"))
pending := orders.Where(key.NotIn(refunded))
```

- `Tuple` 至少包含两列。列名逐段校验，可以写 `o.merchant_id`，不能写通配符或 SQL 片段。单列继续用 `orm.In` 或 `orm.Col("id").In`。
- 行列表和每一行都可使用切片或数组，例如 `[][]any`、`[][2]int`。每行必须与列数相同。整行缺失或行宽不符返回 `ErrInvalidCondition`，不会跳过坏行。列名、行列表和每行的容器均在构造时复制。
- 单元格按行从左到右绑定，不能把表达式、条件或子查询当成单元格传入。整个右侧可以是等宽子查询或集合查询，沿用两种方言的分页校验。
- `key.In(nil)` 或空列表生成 `1 = 0`。空列表的 `key.NotIn` 和 `orm.Not(key.In(nil))` 都会报错。可在 `On`、`Where`、`Having` 以及更新、删除的 WHERE 中使用。
- 单元格中的 `nil` 绑定为 NULL，遵循 SQL 的三值逻辑。以 `NOT IN (('A', NULL))` 为例，`('B', 1)` 第一列已确定不同，可以返回。对 `('A', 1)`，比较结果是 UNKNOWN，取反后仍为 UNKNOWN，WHERE 会过滤这行。

## INSERT SELECT

`BuildInsertSelect` 生成一条 `INSERT INTO … SELECT`。下面将指定商户的已支付订单归档，来源的 `id` 写入目标的 `order_id`。

```go
paid := builder.Table("orders").Select("id", "amount").
    Where(orm.Eq("merchant_id", 42), orm.Eq("status", "paid"))
sqlText, args, err := builder.Table("order_archive").
    BuildInsertSelect([]string{"order_id", "amount"}, paid)
// args 为 []any{42, "paid"}
```

也可以复用[跨月查询](#并集)中的 `all`，一次写入两个月的记录。

```go
sqlText, args, err := builder.Table("record_archive").BuildInsertSelect(
    []string{"trade_id", "created_at", "amount"}, all,
)
```

- 目标列按传入顺序与查询结果逐列对应，不按名称匹配。空列表和重复列返回 `ErrInvalidValues`。每列必须是单个合法标识符，不接受表前缀、通配符或 SQL 片段。MySQL 按大小写不敏感检查重复列。PostgreSQL 区分大小写，名称上限为 63 字节。
- 列数可以确定时，不匹配返回 `ErrInvalidSubquery`。即使某个集合分支使用 `*`，仍会检查其他分支的已知列数。默认或显式 `*`、`t.*` 的实际宽度和类型兼容性由数据库检查。建议显式列出来源字段，避免表结构变化造成错位。
- 将过滤、JOIN、分组、排序和分页写在来源查询上。**来源不加过滤时会写入全部查询结果**。空 IN 匹配零行，空 NOT IN 及空 IN 取反会报错。写入保留查询本身的重复行语义，不额外去重，也不自动处理唯一键冲突。
- 来源和目标必须使用同名方言。目标版本也要支持所用集合运算，MySQL 的交集与差集需要 8.0.31 及以上。所有分支和子查询按 SQL 顺序绑定数据，MySQL 使用 `?`，PostgreSQL 从 `$1` 连续编号。任一构建错误均返回空 SQL 和 nil 参数。

## Upsert

以商户日报为例，表上有唯一键 `(merchant_id, trade_date)`，且没有其他可能命中的唯一键。第一次写入新增日报，收到迟到的交易后，重跑同一天的统计，用新结果覆盖笔数和金额。

```go
builder := orm.New(dialect) // mysql.Dialect{} 或 postgres.Dialect{}
daily := builder.Table("merchant_daily_report")
conflict := daily.OnConflict("merchant_id", "trade_date")
if dialect.Name() == "mysql" {
    conflict = daily.OnAnyConflict()
}
report := conflict.DoUpdate(map[string]any{
    "trade_count":  orm.Incoming("trade_count"),
    "total_amount": orm.Incoming("total_amount"),
})

summary := builder.Table("trade_record").SelectExpr(
    orm.Col("merchant_id"), orm.Cast("2026-12-14", orm.CastDate),
    orm.Count("*"), orm.Sum("amount"),
).Where(
    orm.Eq("status", "SUCCESS"),
    orm.Gte("created_at", "2026-12-14"),
    orm.Lt("created_at", "2026-12-15"),
).GroupBy("merchant_id")
sqlText, args, err := report.BuildInsertSelect(
    []string{"merchant_id", "trade_date", "trade_count", "total_amount"}, summary,
)
```

重复执行相同汇总时，已有日报的笔数和金额保持不变。若某商户的所有交易都被撤销，来源查询可能不再返回该商户，Upsert 不会自动清空旧日报。需要清零的业务应让查询显式返回零值行。

同一策略也能接收单行或多行数据。

```go
sqlText, args, err := report.BuildInsert(
    map[string]any{"merchant_id": 42, "trade_date": "2026-12-14", "trade_count": 2, "total_amount": 300},
    map[string]any{"merchant_id": 43, "trade_date": "2026-12-14", "trade_count": 1, "total_amount": 200},
)
```

### 冲突范围与动作

| 调用 | PostgreSQL | MySQL |
|---|---|---|
| `OnConflict("id").DoUpdate(changes)` | `ON CONFLICT ("id") DO UPDATE SET …` | 拒绝指定冲突列 |
| `OnAnyConflict().DoUpdate(changes)` | 拒绝缺少冲突目标的更新 | `ON DUPLICATE KEY UPDATE …` |
| `OnConflict("id").DoNothing()` | 只跳过指定键的冲突 | 不支持 |
| `OnAnyConflict().DoNothing()` | 跳过任意可处理的唯一键冲突 | 不支持 |
| `OnAnyConflict().KeepExisting("id")` | 请用 `DoNothing()` | 用目标表的原值给 id 自赋值，可能触发 UPDATE 触发器 |

- 不支持的组合返回 `ErrUnsupportedClause`。空的 `OnConflict()` 会报错，避免空切片意外扩大冲突范围。数据库负责核对实际唯一索引。建议冲突键列声明为 NOT NULL。
- MySQL 任一主键或唯一索引都可能命中已有行。例如主键是 id，email 也唯一，写入新 id 和已存在的 email 可能更新另一条记录。PostgreSQL 指定 id 时会对这次 email 冲突报 `23505`。如果业务要求只更新指定键，不能直接在有多个唯一键的 MySQL 表上改用 `OnAnyConflict()`。
- MySQL 的 `KeepExisting` 需选可写列。保留旧值仍可能执行更新触发器。构建器不会使用 `INSERT IGNORE`，以免把其他数据错误降为警告。
- 同一批多次命中同一行时，MySQL 可能连续更新该行，PostgreSQL 的 DO UPDATE 会报 `21000`。跨库写入前先按业务键去重。默认驱动配置下，MySQL 的插入、实际更新、值未变分别计 1、2、0 行，开启 `clientFoundRows` 会改变未变行的计数。PostgreSQL 插入和执行更新各计 1 行，跳过计 0 行。

### 新值与安全校验

- `DoUpdate` 只更新显式列。赋值可以是绑定数据（含零值和 nil），或指向本次 INSERT 所列字段的 `orm.Incoming("列名")`。普通字符串始终绑定，更新 map 按列名排序，参数接在所有插入行或来源查询之后。暂不接收任意表达式、子查询或原始 SQL 作为冲突赋值。
- `orm.Default()` 生成 `DEFAULT` 关键字，使用该值时由数据库重新计算列默认值。它与省略列、`nil`、零值和普通字符串保持独立语义。
- 冲突列、更新列和新值引用只接受单个合法标识符。空更新、重复列、未知新值引用及来源错误均返回空 SQL、nil 参数和错误。构建器保留冲突列列表与赋值 map 的副本，调用方仍须自行同步可变参数对象。
- PostgreSQL 使用 `EXCLUDED`。MySQL 的新值引用和 SELECT Upsert 使用行别名或带列名的派生表，构建器要求 MySQL 8.0.19 及以上，避免已弃用的 `VALUES(col)`。旧库请配置 `ServerVersion`。若 UNION 某列全是绑定参数，PostgreSQL 可能按文本推断，对数字或日期使用 `orm.Cast` 明确类型。
- 自定义方言须实现 `dialect.UpsertDialect` 声明语法，未声明则拒绝构建 Upsert。

## 表达式更新

`BuildUpdateExpr` 在同一条 UPDATE 中计算新值。下面的例子假设 `user_id` 唯一，扣减额为正数，并且金额使用相同单位。

```go
debit := 30
account := builder.Table("account").Where(orm.Eq("user_id", 42))
sqlText, args, err := account.Where(orm.Gte("balance", debit)).
    BuildUpdateExpr(map[string]any{
        "balance": orm.Col("balance").Sub(debit),
    })
// MySQL  UPDATE `account` SET `balance` = (`balance` - ?) WHERE (`user_id` = ? AND `balance` >= ?)
// PG     UPDATE "account" SET "balance" = ("balance" - $1) WHERE ("user_id" = $2 AND "balance" >= $3)
// args   []any{30, 42, 30}
```

扣减和余额检查在同一条语句内完成。调用方应先检查 err，分别传入 SQL 和参数，再核对受影响行数。余额不足或记录不存在时都可能是 0 行。构建器不验证业务金额，也不执行 SQL。

### 列赋值与子查询

```go
// 增加余额，同时保存变更前的余额。
sqlText, args, err = account.BuildUpdateExpr(map[string]any{
    "previous": orm.Col("balance"),
    "balance":  orm.Col("balance").Add(10),
    "note":     "balance + 10", // 作为普通字符串绑定
})

// 使用关联子查询汇总已付款订单。
total := builder.Table("orders").As("o").
    SelectExpr(orm.Sum("o.amount").Coalesce(0)).
    Where(orm.Eq("o.user_id", orm.Col("account.user_id")), orm.Eq("o.status", "paid"))
sqlText, args, err = account.BuildUpdateExpr(map[string]any{
    "paid_total": orm.Scalar(total),
})
```

- 目标列必须是单个合法标识符。值可以是 `orm.Expr`、`*orm.Query` 或普通数据。字符串始终绑定，保留 `0`、`false`、空串和 `nil`。`BuildUpdate` 和 `BuildInsert` 仍拒绝表达式及查询对象。
- 传入 `*orm.Query` 等同于 `orm.Scalar(q)`。必须明确选择一列，并由调用方保证至多一行。空结果产生 NULL，多行在执行时报错（MySQL 1242，PostgreSQL 21000）。MySQL 从写入目标表读取仍可能触发同表限制。聚合只能出现在子查询层，SET 右侧禁止输出别名、通配符和本层聚合。
- SET 参数先于 WHERE，包含子查询及 CASE 分支的参数。默认按目标列名排序。PostgreSQL 同时计算新值。MySQL 单表 UPDATE 按顺序赋值，构建器会把读取旧值的赋值提前，如先写 `previous`，再写 `balance`。循环依赖（如两列互换）在 MySQL 返回 `ErrUnsupportedClause`，PostgreSQL 可直接构建。
- 构建器没有表结构信息。MySQL 多列赋值中，子查询里未限定的同名列可能被视作外层引用。用 `orm.Col("o.amount")` 等限定名区分内外层，避免误判循环依赖。
- 表达式更新沿用下方写入保护。空 IN 不命中，非法过滤条件、空 NOT IN、跨方言子查询等错误均返回空 SQL、nil 参数和错误。

## 写入保护

UPDATE/DELETE 必须有 WHERE。确需无条件写入时显式派生：

```go
sqlText, args, err := builder.Table("users").AllowGlobalWrite().BuildDelete()
```

这是“必须有条件”的基础保护，不证明条件一定只匹配少量记录；业务仍需限制操作范围。
INSERT 的目标表不允许 WHERE。所有写操作的目标暂不支持派生表、集合查询、普通 JOIN、GROUP BY、HAVING、SELECT 字段、Distinct、排序或分页。关联 UPDATE/DELETE 仅通过 `UpdateFrom`、`DeleteUsing` 进入方言支持的关联写法，表别名只在这两类写入中开放。
这些组合返回 `ErrUnsupportedClause`，不会静默忽略。空写入 map、批量列不一致均报错。

## 查询复用

链式方法返回新 Query，不修改父查询。字段列表、排序列表、条件分组和 IN 的元素容器
由构建器独立管理，可以从同一个父查询并发派生和构建。

```go
base := builder.Table("users").Where(orm.Eq("status", 1))
adults := base.Where(orm.Gte("age", 18))
children := base.Where(orm.Lt("age", 18))
```

### Scopes 和公共条件

`Scope` 是接收 `*orm.Query` 并返回 `*orm.Query` 的函数。它适合放置租户、可见性、状态等公共过滤条件。作用域按传入顺序执行，每次都返回新的 Query，因此同一个作用域可以安全地用于多个查询。

```go
tenant := func(q *orm.Query) *orm.Query {
    return q.Where(orm.Eq("tenant_id", 42))
}
active := orm.WhereScope(orm.Eq("active", true))

base := orm.New(mysql.Dialect{}).Table("orders")
pending := base.Scopes(tenant, active).Where(orm.Eq("state", "pending"))
paid := base.Scopes(tenant, active).Where(orm.Eq("state", "paid"))
```

`Scopes` 不会改变 `base`，`pending` 和 `paid` 也不会互相携带条件。作用域中的普通数据仍然通过参数绑定，条件、标识符和子查询继续沿用构建器的校验规则。nil 作用域或返回 nil 的作用域会在 Build 阶段返回 `ErrInvalidValues`，不会产生部分 SQL。

构建器不会深拷贝任意参数对象。指针、[]byte、嵌套可变对象和自定义 driver.Valuer
仍由调用方管理；构建和后续执行期间不能无同步地修改它们。自定义 Dialect 也必须支持并发。

## 方言扩展与当前边界

`orm.Dialect` 接口负责单个标识符引用、占位符、SELECT 分页输出。接口定义在
[`dialect/dialect.go`](dialect/dialect.go)。`dialect/mysql`、`dialect/postgres` 是独立适配包，核心包不反向导入它们。
自定义方言可按需实现 `ValidateInPagination(orm.Pagination) error`（IN/NOT IN 子查询及其集合分支）和
`ValidateSelectWildcard(index int) error`（裸通配符，从 0 开始计数），不实现则保持原有行为。
SELECT 条件、字段映射描述和基本 CRUD 结构共用。新增 SQL 方言无需更改链式 API。

MySQL 使用反引号和 `?`，PG 使用双引号和 `$n`。仅 Offset 时，MySQL 输出其要求的
最大 LIMIT 常量，PG 直接输出 OFFSET。包内单元测试验证 SQL 和参数，无需连接真实数据库。
其他数据库的分页、基本写法或能力不同时，可扩展编译接口；不承诺所有高级 SQL 通用。

标识符组件限 ASCII 字母或下划线开头，后接字母、数字、下划线；支持点分限定名，
各段分别引用。`*`、`u.*` 仅用于 SELECT。表/字段/排序不接受 SQL 片段、函数或内嵌别名，
也不接受已经加引号的名称。值通过条件、`orm.Val` 或写入 map 作为参数传递。

### Raw、受控模板和命名参数

普通 `Select`、`Where`、表名、列名和写入 map 不接受原始 SQL。需要数据库特有函数或暂未封装的表达式时，使用显式 `Raw` 或 `RawCondition`。模板文本由应用程序代码提供，不能把用户输入拼进模板。模板中的值必须通过 `?`、`:name` 或 `@name` 占位符传入，构建器会按 SQL 文本顺序绑定。命名值可以使用 `orm.Named`，也兼容 `database/sql.Named`。

```go
query := orm.New(postgres.Dialect{}).Table("orders").
    SelectExpr(orm.Raw("LOWER(?)", "PAID")).
    Where(orm.RawCondition("tenant_id = :tenant AND state = @state",
        orm.Named("tenant", 42), sql.Named("state", "paid")))
```

动态标识符必须使用 `orm.Ident`，它会按当前方言引用并校验每个组件。标识符不会占用绑定参数位置。

```go
query = query.OrderByExpr(orm.Raw("?", orm.Ident("created_at")), orm.Desc)
```

Raw 模板拒绝多语句分隔符、SQL 注释、未闭合引号、方言专用 `$1` 占位符、缺失或多余参数。Raw 是显式可信边界，模板本身仍由调用方负责保持语义正确；构建器只允许结构化的动态值和标识符进入模板，不把普通字符串直接拼入 SQL。

### NULL 排序、DISTINCT ON 和高级分组

`OrderByNulls` 为排序显式指定 NULL 位置。PostgreSQL 生成 `NULLS FIRST/LAST`，MySQL 生成等价的 `(列 IS NULL)` 前置排序，并继续引用结构化表达式和绑定参数。

`DistinctOn`、`FILTER`、`GROUPING SETS` 和 `CUBE` 是 PostgreSQL 能力。MySQL 不会静默改写这些语义，而是在 Build 阶段返回 `ErrUnsupportedClause`。GROUPING SETS 可以传入空集合表示总计行，普通 GROUP BY、ROLLUP、GROUPING SETS 和 CUBE 不能混合使用。

### JSON、日期时间和字符串扩展

JSON 路径始终是绑定值，不能把路径片段直接拼接进 SQL。MySQL 使用 `JSON_EXTRACT`、`JSON_SET`、`JSON_CONTAINS` 和 `JSON_CONTAINS_PATH`，PostgreSQL 使用 `jsonb_path_query_first`、`jsonb_set`、`@>` 和 `jsonb_path_exists`。PostgreSQL 侧会将输入文档转换为 JSONB，传入的替换值和包含候选值应是数据库可解析的 JSON 文本。

```go
q := orm.New(postgres.Dialect{}).Table("items")
q = q.SelectExpr(
    orm.JSONExtractText(orm.Col("document"), "$.customer.name"),
    orm.Col("title").Upper(),
).Where(orm.ILike("title", "%go%"))
```

`DateAdd` 和 `DateSub` 的单位使用固定枚举，数量仍然绑定。MySQL 生成 `DATE_ADD`/`DATE_SUB`，PostgreSQL 生成带 `INTERVAL` 的加减表达式。`CurrentDate`、`CurrentTime` 和 `CurrentTimestamp` 是数据库函数，不占用参数位置。字符串函数的值、替换文本和长度参数都沿用普通绑定规则。

内置方言还会处理以下差异。

- PostgreSQL 按标准构建的 63 字节上限逐段检查名称，超长返回 `ErrInvalidIdentifier`，防止服务器静默截断。点分路径的总长度可以更长。
- MySQL 的列名不区分大小写。INSERT 和 UPDATE 同时指定 `note` 和 `NOTE` 时返回 `ErrInvalidValues`，避免重复赋值。PostgreSQL 保留带引号的大小写差异。
- 当前 MySQL 方言针对 Oracle MySQL 设计。MariaDB 使用独立方言，保留 MySQL 协议驱动并单独处理 `RETURNING`、Upsert、集合运算、分页和锁语法。dbpool 配置使用 `driver = mariadb` 或 `dialect = mariadb`，连接仍通过 `go-sql-driver/mysql` 建立。MariaDB 版本必须是 `10.x`、`11.x` 或更高的 MariaDB 版本格式，MySQL 版本号返回 `ErrInvalidDialect`。
- 两种方言把空 IN 简化为 `1 = 0` 前仍检查左侧表达式和嵌套查询。非法分支导致整条语句返回空 SQL、nil 参数和错误。被简化掉的合法表达式不占参数位置。

自定义方言可选实现 `ValidateIdentifier(string) error` 和 `ValidateWriteColumns([]string) error`，分别检查单个名称和已排序的写入列集合。单表 UPDATE 顺序赋值的方言可实现 `dialect.SequentialUpdateDialect`，通过 `UpdateColumnKey` 指定列名比较规则。

名称合法不代表获得业务授权，动态字段仍应由业务做允许列表控制。

Count/Pluck、结构体写入、批量自动拆分、Context 取消、保存点、关联加载和迁移均已完成，
对应入口使用显式 Context API。模型读取保持 Query 纯描述，连接、执行和日志副作用集中
在执行层。当前后续工作主要是扩大版本矩阵和故障注入范围，以及按基准结果安排性能优化。
