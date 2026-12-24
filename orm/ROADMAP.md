# lgobase ORM 开发计划与验收清单

**当前进度**　第六阶段 · P0 兼容、稳定性、性能基线与自动 prepared 已完成　｜　**下一项**　进入生产验收清单，补充网络中断演练和发布前检查　｜　**最后核对**　2026-12-15

**B06 · 1.21 NULLS FIRST/LAST 和高级分组已验收**。下一项处理优化器提示、限量写入和 MERGE。

**长期 P0 约束**　所有批次都要兼顾 MySQL 与 PostgreSQL 兼容性和 SQL 安全，持续防止 SQL 注入。设计与编码遵循仓库内 `orm/AGENTS.md`，交付时按下方[双库兼容与安全验收清单](#sql-safety)逐项核对。

## 批次索引

| 阶段 | 批次 | 本批交付 | 开始前需要 |
|---|---|---|---|
| 一 · SQL 构建 | [B01](#b01) | 方言校验、集合查询 | 当前构建器 |
| | [B02](#b02) | 条件补全、多列 IN、JOIN USING | 当前条件树 |
| | [B03](#b03) | 算术、CASE、函数、条件聚合 | 现有 Expr |
| | [B04](#b04) | 表达式写入、INSERT SELECT、Upsert、RETURNING | B01、B03 |
| | [B05](#b05) | 行锁、CTE、窗口函数 | B01、B03 |
| | [B06](#b06) | 高级连接、关联写入、查询复用与扩展 | 按需穿插 |
| 二 · 执行 | [B07](#b07) | DB 初始化、现有连接接入、Context | 基础 SQL 构建 |
| | [B08](#b08) | 执行读写、结果、错误、日志、双库联测 | B07 |
| 三 · 映射 | [B09](#b09) | Model、字段元数据、类型转换 | 可与 B07 并行 |
| | [B10](#b10) | 结果映射、对象读写、批量操作 | B08、B09 |
| 四 · 事务 | [B11](#b11) | 事务生命周期、保存点、回滚 | B07、B08 |
| | [B12](#b12) | 并发锁、超时和冲突验证 | B05 的行锁、B11 |
| 五 · 高级能力 | [B13](#b13) | 模型生命周期、分表与读写路由 | 核心读写和事务可用 |
| | [B14](#b14) | 关联加载、迁移、插件 | 按业务需求 |
| 六 · 性能与验证 | [B15](#b15) | 性能基线、内存与缓存优化 | 构建基线从 B01 开始 |
| | [B16](#b16) | 压测、稳定性和版本兼容 | 核心读写和事务可用 |

**维护方法**　P0 是核心路径，P1 是常用增强，P2 按需求安排。同批优先做 P0，P1、P2 可以顺延。批次表示建议开发顺序，任务编号沿用原规划，便于对照历史讨论。每项验收通过后将 `[ ]` 改成 `[x]`，更新页首进度，并在[批次记录](#history)中留下测试结果和未完成项。

## 已完成基线

以 2026-12-14 的本地 `orm/` 工作区为准。这里的“完成”仅指 SQL 和参数生成。执行数据库操作、结果映射和事务仍在后续阶段。

- [x] 不可变链式 Query、并发派生、查询复用、错误延迟到 Build 返回。
- [x] MySQL 和 PostgreSQL 方言、标识符校验、参数绑定、分页占位符。
- [x] SELECT、DISTINCT、表和字段别名、排序、分页。
- [x] AND、OR、比较、LIKE、NULL、IN、NOT IN、条件分组。
- [x] INNER、LEFT、RIGHT、CROSS JOIN。支持内联连接条件、显式 `On` 和两种写法混用。
- [x] GROUP BY、HAVING、COUNT、COUNT DISTINCT、SUM、AVG、MIN、MAX、聚合排序。
- [x] 标量子查询、相关子查询、EXISTS、NOT EXISTS、IN 子查询、FROM 和 JOIN 派生表。
- [x] 单行和多行 INSERT、UPDATE、物理 DELETE、默认禁止无条件更新和删除。

## 历史 SQL 构建回溯验收

- [x] **P0.1 基础查询与标识符**　双方言覆盖比较、条件组合、分页、非法表名、字段、别名及排序。PG 标识符逐段检查 63 字节上限。
- [x] **P0.2 写入安全**　覆盖批量 INSERT、UPDATE、DELETE 的参数顺序、缺失条件、显式全表授权、空集合及取反。MySQL 拒绝大小写冲突的写入列。
- [x] **P0.3 复杂查询**　显式和内联 ON、分组聚合、HAVING、相关子查询与派生表交叉验证。空 IN 简化前检查左侧嵌套错误，失败不返回部分 SQL。
- [x] **P0.4 可重复验证**　`sh orm/verify.sh` 运行离线回归。注入 `ORM_MYSQL_DSN` 与 `ORM_POSTGRES_DSN` 后加 `--db`，使用独立 Go 测试模块执行两库临时表联测。用法见仓库 `orm/README.md`。

回溯范围为当前构建器。B08 的 ORM 执行层联测和 B16 的多版本矩阵仍按原计划推进。

## 第一阶段 · SQL 构建

<a id="b01"></a>
### B01 · 方言兼容与集合查询

- [x] **1.1a · P0**　MySQL 子查询分页。识别 IN、NOT IN 直接子查询中的 LIMIT，以及仅 Offset 产生的隐式 LIMIT。保留 PG 合法写法，给出 MySQL 派生表写法。
- [x] **1.1b · P0**　MySQL 通配符。覆盖 `SELECT id, *` 的解析问题，保留 `SELECT *` 和限定的 `o.*`。
- [x] **1.1c · P0**　补充 MySQL 同表读写、PG 在 HAVING 引用输出别名、NOT IN 含 NULL 的回归样例和规避方式。需要表结构或执行计划才能判断的情况，避免一律拦截。
- [x] **1.2a · P0**　实现 `Union`、`UnionAll` 和连续组合。分支只接收 Query 对象，集合运算符由构建器生成，各分支的值统一绑定。显式列数不一致或方言不同要报错。含通配符时说明列数校验边界。
- [x] **1.2b · P0**　区分各分支与最终结果的排序、分页。分支保留括号，整体排序引用输出列。验证 MySQL 的参数顺序与 PG 连续编号。
- [x] **1.2c · P0**　让集合结果可用于 FromSub、JOIN、IN、EXISTS 和标量子查询。覆盖重复构建和并发派生。
- [x] **1.11 · P1**　扩展 Intersect、IntersectAll、Except、ExceptAll。混合运算按调用树保留括号。MySQL 从 8.0.31 才支持这两类运算，明确版本判断方式。

**验收样例**　两张月表各有一笔选出后完全相同的记录。Union 应返回一行，UnionAll 应返回两行。再用跨月同时间、不同交易号的数据验证稳定分页，最后套 FromSub 汇总金额，核对是否漏算或重算。去重用例的投影不包含来源月份。

<a id="b02"></a>
### B02 · 条件补全与 JOIN USING

- [x] **1.3a · P0**　Between、NotBetween、NotLike、整组 Not。覆盖边界值、括号和嵌套 AND/OR，在 On、Where、Having 中复用。
- [x] **1.3b · P0**　多字段 IN。校验每行值的个数，覆盖复合键、空集合、NULL 和参数顺序。
- [x] **1.12a · P1**　Join Using。支持多个同名列，禁止同一 JOIN 同时使用 ON 和 USING，禁止 CROSS JOIN 带条件。

**验收样例**　按商户号与订单号的成对列表查询。样例只包含 `(A, 1)` 和 `(B, 2)` 时，不能误查出 `(A, 2)`。

<a id="b03"></a>
### B03 · 可组合表达式

- [x] **1.4 · P0**　绑定值、列引用、加减乘除、嵌套表达式。保留括号和运算优先级，普通字符串继续作为值绑定。
- [x] **1.5 · P0**　Case、When、Then、Else、End。覆盖多分支、没有 ELSE、嵌套条件及分支参数顺序。
- [x] **1.6 · P0**　Coalesce、NullIf、Cast、Concat、Round、Abs。校验参数数量、转换类型及两库 NULL 行为差异。
- [x] **1.15a · P1**　聚合函数接受表达式，支持条件聚合与按表达式分组，保持现有按列名调用方式。

**验收样例**　按商户统计成功交易金额、手续费和净额。覆盖 `SUM(CASE WHEN ... END)`、`COALESCE(SUM(fee), 0)`、`SUM(amount - fee)`。

<a id="b04"></a>
### B04 · 写入增强

- [x] **1.7 · P0**　表达式更新、原子增减、列赋值和标量子查询赋值。SET 参数在 WHERE 之前，保留零值与无条件写入保护。
- [x] **1.8 · P0**　BuildInsertSelect。显式指定目标列，按位置写入普通查询和集合结果，校验可确定的列数。
- [x] **1.9 · P0**　Upsert。区分 MySQL `ON DUPLICATE KEY UPDATE` 和 PG `ON CONFLICT`。覆盖多唯一键、冲突目标、引用新值、批量和查询写入。PG 支持 DoNothing，MySQL 显式使用可能触发更新的 KeepExisting。
- [x] **1.17a · P1**　Default。区分省略列、DEFAULT、NULL 和 Go 零值，覆盖 INSERT、UPDATE、Upsert 和空 map 默认行。
- [x] **1.17b · P1**　Returning。PG 支持指定返回列和结构化表达式，MySQL 构建时明确报错。结果读取保留到 B08 执行层联测。

**验收样例**　构建 `UPDATE account SET balance = balance - ? WHERE user_id = ? AND balance >= ?`。验证扣减额、用户号、余额下限的绑定顺序。并发下余额是否正确留到 B12 验证。

<a id="b05"></a>
### B05 · 行锁、CTE 与窗口函数

- [x] **1.10 · P0**　ForUpdate、ForShare、NoWait、SkipLocked。拒绝互斥选项和锁与集合、分组、聚合或 DISTINCT 的组合。MySQL 和 PostgreSQL 均生成双方言锁语法，执行层的并发行为留到 B12。
- [x] **1.13 · P1**　With、WithRecursive。支持多个 CTE、可选列名、嵌套源查询、集合源和递归组合。校验名称、列名、重复定义、方言和整个查询的参数顺序，支持 SELECT、INSERT、UPDATE、DELETE 前缀。
- [x] **1.14 · P1**　Over、PartitionBy、窗口排序、RowNumber、Rank、DenseRank、Lag、Lead。支持 ROWS/RANGE 帧边界、空窗口、表达式分区、参数化偏移和双库安全校验。

**验收样例**　用 ROW_NUMBER 按商户各取最新三笔流水，同时间记录用交易号稳定排序。行锁在本批验证语法，在 B12 用两条连接验证行为。

<a id="b06"></a>
### B06 · 其余 SQL 扩展

- [x] **1.12b · P1**　LATERAL 与 PG FULL OUTER JOIN。支持 FROM、INNER/LEFT/CROSS JOIN LATERAL，校验相关派生表别名和参数顺序。MySQL 明确拒绝 FULL OUTER JOIN，旧版本 LATERAL 按方言版本报错。
- [x] **1.15b · P1**　字符串聚合、ROLLUP。支持 PostgreSQL `STRING_AGG`、MySQL `GROUP_CONCAT`，覆盖聚合内排序、去重、分隔符、NULL 和双方言 ROLLUP 语法。
- [x] **1.16 · P1**　关联更新与删除。分别处理 MySQL 多表写入和 PG UPDATE FROM、DELETE USING，保留全表保护。
- [x] **1.18 · P1**　Scopes 和公共条件。多个查询复用同一个作用域时互不影响。
- [x] **1.19 · P1**　Raw、受控模板和命名参数。区分可信 SQL 模板、标识符与绑定值，不放宽普通 Select、Where 的校验。
- [x] **1.20 · P2**　JSON 查询与更新、日期时间、字符串扩展、正则与 ILIKE。
- [x] **1.21 · P2**　NULLS FIRST/LAST、PG DISTINCT ON、FILTER、GROUPING SETS、CUBE。
- [x] **1.22 · P2**　结构化索引提示、EXPLAIN、MySQL 单表限量写入、PG MERGE。
- [x] **1.23 · P1**　MariaDB 兼容性基础功能。独立方言、dbpool 映射、INSERT/DELETE/REPLACE RETURNING、`VALUES(column)` Upsert、集合版本门槛、LIMIT/OFFSET、FETCH/WITH TIES、`LOCK IN SHARE MODE`、EXPLAIN、索引提示、system-versioned SELECT 和安全回归已完成。MariaDB 10.6、11.4、11.8 的真实 Docker 服务矩阵已通过。

**阶段验收**　P0 SQL 可以独立构建。保留已有调用方式，并且子查询、集合、表达式共用一套参数编号。方言无法等价实现的操作有明确错误或文档说明。

## 第二阶段 · 数据库执行（P0）

<a id="b07"></a>
### B07 · 连接与执行接口

- [x] **2.1**　定义 DB 初始化与关闭行为。明确构建器和执行器各自的职责。
- [x] **2.2**　支持外部 `*sql.DB`，核对现有 dbpool 的复用方式。外部连接池的生命周期由调用方管理。
- [x] **2.3**　接入 MySQL、PG 驱动，验证方言与驱动匹配、连通性和初始化失败处理。`dbpool` 的 INI 配置通过显式 `driver` 统一选择 SQLX、GORM 和自有 ORM 的驱动与方言，缺省值保持 MySQL。
- [x] **2.4**　封装 QueryContext 和结构化写入执行接口，DB 与 Tx 共用编译规则。
- [x] **2.5**　贯穿 Context 取消与超时，验证执行前和执行中取消都能返回可识别的错误。后续在 B11 · 4.3 统一覆盖事务开始、事务查询和事务写入，并完成 MySQL/PostgreSQL 联测。

<a id="b08"></a>
### B08 · 执行、结果与双库联测

- [x] **2.6**　执行查询、Insert、Update、Delete。确保构建失败不发 SQL，结果集正常关闭并检查迭代错误。
- [x] **2.7**　处理 RowsAffected、LastInsertId 和 RETURNING。`Result` 封装透传驱动能力，MySQL/PostgreSQL 实际联测覆盖 INSERT、UPDATE、DELETE RETURNING，以及 MySQL 的能力拒绝。按驱动能力返回结果，不假设所有驱动都支持 LastInsertId。
- [x] **2.8**　封装并保留原始错误，覆盖唯一键冲突、超时、取消和连接失败。双库联测保留 MySQL 错误码 1062 和 PostgreSQL 错误码 23505 的可识别信息。
- [x] **2.9**　接入 SQL 日志、执行耗时和慢查询阈值。已接入兼容现有 `MyDBlogger` 的 `TraceLogger`、参数化 SQL 模板日志和查询实际行数统计，`QueryRowContext` 会在 `Scan` 或读取错误时记录。单元测试和 MySQL `SLEEP(?)`、PostgreSQL `pg_sleep(?)` 双库联测均通过，默认避免记录敏感参数。
- [x] **2.10**　用独立 MySQL、PG 测试库验证 CRUD、跨月查询、Upsert、结果返回和失败路径。独立双库执行层测试已通过，连接配置和版本由测试环境提供。

**阶段验收**　同一业务样例可在两库运行。核对返回值、受影响行数、取消和异常时的连接归还，外部连接池仍可使用。

**B07 设计基线**　执行层设计记录在 [EXECUTION_DESIGN.md](EXECUTION_DESIGN.md)。`orm.Query` 保持纯 SQL 描述，`orm.DB` 负责连接池生命周期，`Open` 创建并拥有池，`WrapSQLDB` 接收外部池但不拥有它。`dbpool`、GORM 和 ORM 通过同一个 `*sql.DB` 复用连接，不让 Builder 依赖连接池实现。DSN 不进入 Builder 或日志，执行层始终把 SQL 和参数分开交给 `database/sql`。所有执行方法显式接收 `context.Context`，不把 Context 存入连接池对象。

## 第三阶段 · Model 和结构体映射（P0）

<a id="b09"></a>
### B09 · 元数据与类型

- [x] **3.1**　定义 Model 入口，验证显式 Table 和模型推导可以共存。支持结构体、指针、切片和数组，默认使用 snake_case 复数表名，显式 Table 在任意链式顺序中优先。
- [x] **3.2**　解析 `lorm` Struct Tag，处理列名、主键、自增、忽略字段、嵌入字段及非法配置。不会读取 `gorm` 标签，重复列名和不安全标识符返回 `ErrInvalidModel`。
- [x] **3.3**　定义表名、列名与显式覆盖规则，处理重复映射。`Table(...)` 优先于 `TableName()`，`TableName()` 优先于默认推导，所有自定义表名和列名均校验标识符。
- [x] **3.4**　支持主键、复合主键和缺失键值的错误处理。`ModelMeta.PrimaryKeys` 保留声明顺序，`RequirePrimaryKey` 和 `PrimaryKeyValues` 对无主键、零值、nil 指针及类型不匹配返回明确错误。
- [x] **3.5**　缓存反射元数据，验证首次并发加载和不同模型之间的隔离。缓存按最终结构体类型隔离，首次构建使用并发安全的一次性加载流程，返回值为独立快照。
- [x] **3.6**　处理数字、字符串、字节、时间和精度转换，覆盖整数溢出、无效小数截断、字节复制、常用时间格式、指针目标和 `big.Rat` 精确金额文本。转换失败返回 `ErrInvalidConversion`，自定义 `Scanner`、`Valuer` 延后到 3.8。
- [x] **3.7**　区分 NULL、指针、零值和未选择字段。`DecodeRow` 和 `InspectModel` 返回明确状态，typed nil 字节也保留为 NULL。
- [x] **3.8**　支持 `sql.Scanner` 与 `driver.Valuer`，保留自定义类型的读写错误。Scanner 用于读取字段，Valuer 经过 `database/sql` 默认参数转换器并校验驱动值。

<a id="b10"></a>
### B10 · 对象读写与批处理

- [x] **3.9**　Scan、Find、First、Last、Take。显式 Context API 支持结构体、`[]Struct` 和 `[]*Struct`，Find/Scan 空结果保持成功，单结构体多行返回 `ErrInvalidRow`，First/Last/Take 按约定限制单行并在空结果返回 `sql.ErrNoRows`。First/Last 有主键时按主键排序，所有值继续参数绑定。
- [x] **3.10**　Count、Pluck。新增显式 Context API。Count 忽略最终分页和排序，对 DISTINCT、GROUP BY、HAVING、集合查询使用派生表保留总数语义。Pluck 只接受安全列名，支持标量切片、指针切片、NULL 和 Scanner 转换，非法输入不触库。
- [x] **3.11**　结构体插入、更新、删除。新增 `CreateContext`、`UpdateModelContext` 和 `DeleteModelContext`。验证 MySQL `LastInsertId`、PostgreSQL `RETURNING` 主键回填，显式零值、字段选择、零值更新、非零主键条件和全表写保护。
- [x] **3.12**　批量查询、批量写入与自动拆批。新增 `FindInBatchesContext` 和 `CreateInBatchesContext`，支持批大小校验、稳定翻页约定、末批不足、部分失败累计行数、MySQL 多行自增回填拒绝和 PostgreSQL 批量 `RETURNING` 回填。

**阶段验收**　同一个模型可在两库完成写入、回读、更新和删除。加入 NULL、零金额、复合主键、空结果和自定义类型的往返测试。

## 第四阶段 · 事务与并发控制（P0）

<a id="b11"></a>
### B11 · 事务生命周期

- [x] **4.1**　Begin、Commit、Rollback。`BeginTx` 返回带相同方言的 Tx，事务内结构化操作复用同一事务，提交或回滚后继续使用返回 `sql.ErrTxDone`，空 Context 不启动事务。
- [x] **4.2**　Transaction 回调。新增 `TransactionContext`，成功自动提交，回调错误自动回滚，panic 回滚后继续抛出，提交和回滚错误保留在错误链中。
- [x] **4.3**　隔离级别、只读事务、超时与取消。`BeginTx` 透传 `sql.TxOptions`，取消和超时 Context 贯穿开始事务、事务查询和事务写入，底层驱动错误原样保留。
- [x] **4.4**　SavePoint、RollbackTo、嵌套事务。新增保存点创建、回滚、释放和嵌套事务回调，验证局部回滚、panic 处理、名称安全和外层事务保持可用。

<a id="b12"></a>
### B12 · 锁与并发正确性

- [x] **4.5**　用两条独立连接验证行锁阻塞、NOWAIT、SKIP LOCKED、提交和回滚后的释放。新增 MySQL/PostgreSQL 双库联测入口，使用 ORM `Tx` 和独立连接验证锁冲突、跳过和释放。
- [x] **4.6**　乐观锁与版本号。`lorm:"version"` 标记版本字段，`UpdateModelOptimisticContext` 使用主键和旧版本条件原子更新并递增版本。并发使用同一旧版本时，仅一次更新成功，其他请求返回 `ErrOptimisticConflict`，MySQL 与 PostgreSQL 已联测。
- [x] **4.7**　识别死锁、锁等待超时及取消。`ClassifyError`、`IsDeadlock`、`IsLockTimeout` 和 `IsExecutionCanceled` 区分 MySQL 错误码、PostgreSQL SQLSTATE 与 Context 错误。ORM 不做隐式重放，避免重复执行非幂等写入。两库真实死锁联测已通过。

**核心版本验收**　以余额扣减和流水入账为例。成功时两项一起提交，流水写入失败时余额回滚。多个请求竞争有限余额时，余额不为负，实际扣款总额与成功流水一致。

## 第五阶段 · 高级 ORM 能力

<a id="b13"></a>
### B13 · 生命周期与路由（P1）

- [x] **5.1**　`lorm:"autoCreateTime"` 和 `lorm:"autoUpdateTime"` 支持 `time.Time` 与 `*time.Time`。新增 Before/After Create、Update、Delete Hooks，DB 写入自动包事务，Tx 使用保存点，失败和 panic 回滚，显式选择时间字段保留调用方值。单条与批量写入已在 MySQL、PostgreSQL 真实联测。
- [x] **5.2**　`lorm:"softDelete"` 标记 `*time.Time` 删除字段，模型查询默认过滤已删除记录。`Unscoped()` 查询已删除记录和执行物理删除，新增 `RestoreModelContext` 恢复入口。MySQL 与 PostgreSQL 已真实联测默认过滤、恢复和物理删除。
- [x] **5.3**　新增 `MonthlyShardTable`、`MonthlyShardTables` 和 DB/Tx `TableForMonth`。按 UTC `YYYYMM` 生成并校验表名，范围使用半开区间并限制最多 1200 个月，已验证月份边界、跨月 UNION、缺表错误和注入输入拒绝。
- [x] **5.4**　读写分离与数据库路由。新增 `Router` 与 `RoutingConfig`，写入固定主库，读取轮询副本，事务固定主库，支持可配置写后读一致性窗口。单元测试覆盖副本轮询、构建失败不触库、写后读和事务路由，MySQL 与 PostgreSQL 真实联测通过。

<a id="b14"></a>
### B14 · 关联与工具（P2）

- [x] **5.5**　Preload、一对一、一对多、多对多关联和批量回填。新增 `PreloadContext`，支持 `hasMany`、`hasOne`、`belongsTo` 和 `manyToMany`，每个关联批量查询并回填，重复中间表关系去重，空父集合不触库。MySQL 与 PostgreSQL 真实联测覆盖关联结果、父记录去重、空关联和三种关联方向。
- [x] **5.6**　AutoMigrate、索引和约束管理。新增 `PreviewMigration`、`AutoMigrateContext` 和 `MigrationPlan`，支持安全建表、主键、唯一约束、普通索引和重复执行。`index`、`uniqueIndex` 标签经过标识符校验，计划可预览并标记破坏性操作，默认不生成删除或缩减字段 DDL。MySQL 与 PostgreSQL 真实联测通过。
- [x] **5.7**　插件扩展机制。`Plugin` 按注册顺序初始化，`ExecutionPlugin` 在 DB、Tx、查询、写入、保存点和迁移索引检查路径上执行前后钩子。前置钩子错误阻止数据库调用，后置钩子按逆序执行，驱动错误与钩子错误均保留在 `errors.Is` 错误链中。事件中的 SQL 和参数是快照，插件修改事件不会改变实际执行语句。

## 第六阶段 · 性能优化与生产验证

<a id="b15"></a>
### B15 · 基线与优化

- [x] **6.1 · P0**　从 B01 开始记录 Build 基准。覆盖单表、JOIN 聚合、嵌套、集合查询、批量写入和并发复用，记录 ns/op、B/op、allocs/op。结果见 [PERFORMANCE_BASELINE.md](PERFORMANCE_BASELINE.md)。
- [x] **6.2 · P1**　根据 profiling 结果优化 SQL 构建和执行层的内存分配，补充参数容量预留、调用方栈快速路径和插件状态快速路径，对照前后基准与正确性测试。
- [x] **6.3 · P1**　完成执行层基线和日志、插件路径评估，覆盖 QueryRow、结构体映射、批量写入、并发连接和显式 prepared API。结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)。
- [x] **6.8 · P1**　为 INSERT、UPDATE、UPDATE 表达式、DELETE 和 Upsert 增加显式 prepared API。固定 SQL 结构并允许等数量参数复用，支持 DB、Tx 和 RETURNING 结果读取，自动缓存暂不启用。
- [x] **6.9 · P1**　实现自动 Prepared Statement 缓存。按方言和 SQL 形状使用有界 DB/Tx 级 LRU，支持淘汰、Reset、Close 和事务生命周期，显式 API 继续由调用方管理。

<a id="b16"></a>
### B16 · 稳定性与性能对比

- [x] **6.4 · P0**　MySQL、PG 支持版本矩阵。记录数据库、驱动、Go 版本、SQL 模式和失败用例。已在 Ubuntu 24.04 ARM64 Docker 验证 MySQL 8.0/8.4 和 PostgreSQL 14/16。
- [x] **6.5 · P0**　并发、竞态、连接泄漏及长时间稳定性验证。MySQL 8.4、PostgreSQL 16、MariaDB 11.8 各完成 30 秒真实长测，记录 QPS、P50/P95/P99、prepared 命中、连接池等待和取消后的连接归还，三库均为 `WaitCount=0`、`InUse=0`。锁等待、死锁分类、`NOWAIT`/`SKIP LOCKED`、连接取消恢复和服务端连接终止后的池恢复均通过，`go vet` 与 `-race` 通过。服务端连接终止故障注入已扩展到 MySQL 8.0/8.4、PostgreSQL 14/16、MariaDB 10.6/11.4/11.8 七个版本。此前 MariaDB 容器重启恢复验证仍保留，详见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)。
- [x] **6.6 · P1**　完成原生 database/sql、GORM 与本 ORM 的统一单行执行对比基线。三者使用同一临时表、单连接、固定投影和绑定值，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)。完整并发、事务、P95/P99 压测保留到 6.7。
- [x] **6.7 · P1**　覆盖批量查询与写入，记录 QPS、P95、P99、错误率、CPU、内存和连接等待。三库 10 秒批量压力、30 秒主机趋势和单连接长测均已完成，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)。

## 每批验收与记录

<a id="sql-safety"></a>
### 每批双库兼容与安全验收（P0）

每个涉及 SQL 的批次分别记录 MySQL、PostgreSQL 和安全回归的结果。未执行的检查标明待验收。

**双库兼容**

1. 对同一链式调用分别断言两库的 SQL、标识符引用和参数顺序。检查 MySQL 的 `?` 数量、PostgreSQL 的 `$n` 连续编号，覆盖嵌套和多分支查询。
2. 涉及数据库行为时，用同一组边界数据对比两库的结果、类型、NULL、错误或受影响行数。注明版本和测试环境，区分构建测试、PGlite 与独立数据库服务联测。
3. 对方言或版本差异，测试等价写法或明确的拒绝行为，记录限制及可行替代方案。不得静默改变查询或写入语义。

**SQL 安全与注入防护**

1. **数据值**　固定查询结构和参数个数，替换含引号、注释符、分号、`?` 或 `$1` 的值。两库的 SQL 文本应各自保持不变，只有参数值变化。
2. **标识符和结构**　验证动态表名、字段、别名、排序和运算符等入口会拒绝非法输入。普通字符串不能变成 SQL 片段。
3. **组合查询**　检查嵌套和多分支语句的参数顺序。任何分支校验失败，整条语句都必须返回空 SQL、nil 参数和错误。
4. **写入范围**　验证无条件更新和删除的默认保护，覆盖空集合、取反和非法过滤条件，确保错误不会扩大操作范围。
5. **执行与扩展**　执行层分别传递 SQL 和参数，构建失败不调用驱动。原生 SQL 只使用可信模板，外部值仍通过参数绑定。

### 通用验收

完成一项后只勾选上面的对应任务。每批结束时核对以下内容。

1. 补充正常、非法输入和边界测试。涉及 SQL 时核对两库 SQL 文本、参数顺序和错误行为。构建失败应返回空 SQL 和 nil 参数。
2. 检查原有 API、查询分支隔离和并发复用。新功能同步更新 `orm/README.md` 及可运行示例。
3. 在仓库根目录运行适用的检查。涉及数据库实际行为时，另记实测数据库版本、数据样例和结果。未运行的项目保留待验收状态。

```sh
go test -race -count=1 ./orm/...
go vet ./orm/...
go run ./orm/examples/sqlbuild

# 构建性能基准
go test -run '^$' -bench . -benchmem ./orm/...
```

<a id="history"></a>
### 批次记录

| 日期 | 批次与状态 | 已验收任务或证据 | 未完成项与下一步 |
|---|---|---|---|
| 2026-12-14 | 基线已核对 | 当前工作区包含显式 On。ORM 竞态测试和 go vet 通过 | B01 待开始，先做 1.1a |
| 2026-12-14 | B01 · 进行中 | 1.1a～1.1c 完成。新增 compatibility_test.go，竞态测试和 go vet 通过。临时 MySQL 9.6、PostgreSQL 19（PGlite 0.6.3）验证分页、通配符、HAVING 和 NULL，MySQL 同表删除验证后回滚 | 下一项 1.2a Union / UnionAll |
| 2026-12-14 | B01 · 进行中 | 1.2a～1.2c 完成。MySQL 9.6 验证 18 组，PostgreSQL 19（PGlite 0.6.3）验证 19 组。竞态测试、go vet、示例及 FuzzUnionBoundValues 通过。覆盖分支绑定、非法标识符、整体排序和出错无部分结果 | 1.11 Intersect、Except 及 ALL 变体 |
| 2026-12-14 | B15 · 基线采集 | 6.1 部分完成。Apple M2 双分支 BenchmarkUnionAllBuild，MySQL 992 ns/op、1056 B/op、41 allocs/op，PG 1068 ns/op、1072 B/op、45 allocs/op。仅测重复 BuildSelect | 其余场景待补 |
| 2026-12-15 | B01 · 已完成 | 1.11 完成。MySQL 9.6 与 PostgreSQL 19（PGlite 0.6.3）各验证 86 组集合结果，含重复行、NULL、左右嵌套及分页。MySQL 8.0.30 / 8.0.31 分界由单测验证。竞态测试、go vet、FuzzSetOperationBindings 通过，非法标识符和错误分支不返回部分 SQL | B02 · 1.3a 条件补全 |
| 2026-12-15 | B02 · 进行中 | 1.3a 完成。MySQL 9.6 与 PostgreSQL 19（PGlite 0.6.3）各验证 20 组，覆盖闭区间、反向区间、NULL、通配符、嵌套取反、JOIN 和 HAVING。竞态测试、go vet、示例及 FuzzRangeAndNotBindings 通过。值绑定、非法标识符、空 IN 取反及错误无部分 SQL 均有回归测试 | 1.3b 多字段 IN，随后 1.12a JOIN USING |
| 2026-12-15 | B02 · 进行中 | 1.3b 完成。MySQL 9.6 与 PostgreSQL 19（PGlite 0.6.3）各验证 21 组。在四种组合中只命中 (A, 1) 和 (B, 2)，覆盖空集合、NULL、三列、等宽子查询与集合查询。竞态测试、go vet、示例和 FuzzTupleBindings 通过。非法列名、行宽错误、空集合取反均不返回部分 SQL | 1.12a JOIN USING |
| 2026-12-15 | B02 · 已完成 | 1.12a 完成。MySQL 9.6 与 PostgreSQL 19（PGlite 0.6.3）各验证 15 组，覆盖多列 USING、内外连接、NULL、重复匹配、合并输出列和派生表。竞态测试、go vet、示例与 FuzzUsingBindings 通过。列名校验、ON 与 USING 互斥、CROSS JOIN 限制及出错无部分 SQL 均有回归测试 | B03 · 1.4 可组合表达式 |
| 2026-12-15 | B03 · 进行中 | 1.4 完成。MySQL 9.6 验证 25 组，PostgreSQL 19（PGlite 0.6.3）验证 26 组。覆盖括号、NULL、聚合、子查询、集合查询及整数除法差异，含 PG 除零和纯参数类型推断的预期错误。竞态测试、go vet、示例和 FuzzArithmeticBindings 通过，非法操作数不返回部分 SQL | 1.5 CASE WHEN |
| 2026-12-15 | B03 · 进行中 | 1.5 完成。MySQL 9.6 验证 27 组，PostgreSQL 19（PGlite 0.6.3）验证 28 组。覆盖按条件和按值匹配、首个命中、无 ELSE、NULL、嵌套 CASE、子查询和 PG 参数类型推断。竞态测试、go vet、示例和 FuzzCaseBindings 通过。非法分支和未完成的 CASE 不返回部分 SQL | 1.6 常用 SQL 函数 |
| 2026-12-15 | P0.1～P0.4 · 已完成 | MySQL 9.6.0（go-sql-driver/mysql v1.9.3）和独立 PostgreSQL 18.7（lib/pq v1.12.3）通过基础查询、JOIN 与子查询、列名大小写、写入联测。特殊字符原样读回，空 IN 更新和删除各 0 行，定向更新和删除各 1 行，其余 2 行未改变。竞态、go vet、示例和 11 项短时 Fuzz 通过 | B03 · 1.6 常用 SQL 函数 |
| 2026-12-15 | B03 · 进行中 | 1.6 完成。MySQL 9.6.0 与独立 PostgreSQL 18.7 均通过 NULL、精确舍入、五种转换目标和组合查询联测。Concat 统一传播 NULL，验证 MySQL 聚合小数结果及显式整数转换。非法参数、类型、聚合位置和错误分支无部分 SQL。竞态、go vet、示例及 12 项短时 Fuzz 通过 | 1.15a 条件聚合与表达式分组 |
| 2026-12-15 | B03 · 已完成 | 1.15a 完成。MySQL 9.6.0（ONLY_FULL_GROUP_BY）与独立 PostgreSQL 18.7 各通过商户汇总、CASE 分组、数字与文本 MIN/MAX、纯参数聚合 5 组联测。成功金额 150、手续费 4、净额 146、去重买家 1。验证空值、重复绑定、非法嵌套、标识符与错误无部分 SQL。竞态、go vet、示例及 13 项短时 Fuzz 通过 | B04 · 1.7 表达式更新 |
| 2026-12-15 | B04 · 进行中 | 1.7 完成。BuildUpdateExpr 支持增减、列赋值、CASE 和标量子查询。MySQL 9.6.0 与独立 PostgreSQL 18.7 各通过 5 组更新联测。余额 100 扣 30 后为 70，原值保留 100，再扣 80 影响 0 行。子查询多行分别返回 1242 与 21000。MySQL 根据旧值依赖排序，拒绝循环。验证参数顺序、注入防护、零值、无 WHERE 和空集合保护。竞态、go vet、示例与 14 项短时 Fuzz 通过 | 1.8 InsertSelect，并发余额验证留到 B12 |
| 2026-12-15 | B04 · 进行中 | 1.8 完成。MySQL 9.6.0（go-sql-driver/mysql v1.9.3）和独立 PostgreSQL 18.7（lib/pq v1.12.3）均通过按列写入、JOIN 分组、六种集合运算与分页联测。验证特殊字符、NULL、空 IN、重复行数和嵌套参数顺序。非法目标列、已知列数不符及分支错误不返回部分 SQL。通配符展开后列数不符分别返回 1136 和 42601。竞态、go vet、示例和 15 项短时 Fuzz 通过 | 1.9 Upsert |
| 2026-12-15 | B04 · 进行中 | 1.9 完成。MySQL 9.6.0（go-sql-driver/mysql v1.9.3）与独立 PostgreSQL 18.7（lib/pq v1.12.3）各通过 7 组 Upsert 联测。复合键日报金额从 5 改为 12，重复写入仍为 12。同批重复命中同一行，MySQL 依次更新，PG 报 21000。另在临时 MySQL 实例验证自赋值触发一次 BEFORE UPDATE。验证多唯一键、参数顺序、特殊字符、NULL、零值及错误无部分 SQL。竞态、go vet、示例和 16 项短时 Fuzz 通过 | 1.17a Default |
| 2026-12-21 | B04 · 进行中 | 1.17a 完成。MySQL 9.6.0 与 PostgreSQL 18.7 均验证空 map 默认行、显式 DEFAULT、NULL、Go 零值、UPDATE 和 Upsert。值仍通过参数绑定，DEFAULT 由结构化类型生成。单元测试、双库联测和错误路径通过 | 1.17b Returning |
| 2026-12-21 | B04 · 进行中 | 1.17b 完成。PostgreSQL 18.7 实际读取 INSERT RETURNING 的 id 和特殊字符串，MySQL 9.6.0 在构建阶段返回 ErrUnsupportedClause。INSERT、UPDATE、DELETE、Upsert 均支持生成 RETURNING，非法列名和空列表返回空 SQL 与 nil 参数。单元测试、双库联测、竞态、go vet、示例和短时 Fuzz 通过 | B05 · 1.10 ForUpdate |
| 2026-12-21 | B05 · 进行中 | 1.10 完成。新增不可变 ForUpdate、ForShare、NoWait、SkipLocked，锁子句固定追加在分页之后，所有值继续绑定。拒绝 NOWAIT 与 SKIP LOCKED 互斥、缺少锁强度、写入、集合、DISTINCT、GROUP BY、HAVING 和聚合投影。MySQL 与 PostgreSQL 精确 SQL 单元测试、双库执行入口、竞态和 go vet 通过；锁等待与释放留到 B12 | B05 · 1.13 With |
| 2026-12-21 | B05 · 进行中 | 1.13 完成。新增 With、WithRecursive 和可选 CTE 列名，支持多个定义、嵌套源、CTE 内 UNION、集合查询提升、读写语句前缀及参数顺序校验。CTE 名称、列名、重复定义、方言不匹配和空源返回空 SQL 与 nil 参数。MySQL 与 PostgreSQL SQL 单元测试、双库执行入口、竞态、go vet 和示例通过；递归实际执行留待双库环境验证 | B05 · 1.14 Over |
| 2026-12-21 | B05 · 进行中 | 1.14 完成。新增可复用 Window、PartitionBy、ROWS/RANGE 帧、RowNumber、Rank、DenseRank、Lag、Lead 和 Over。窗口参数按投影 SQL 顺序绑定，非法标识符、方向、偏移、帧顺序和嵌套窗口返回空 SQL 与 nil 参数。窗口函数拒绝进入 WHERE、HAVING、GROUP BY、写入赋值和行锁组合。MySQL 与 PostgreSQL SQL 单元测试、双库执行入口、竞态、go vet 和示例通过；实际窗口结果留待双库环境验证 | B06 · 1.12b LATERAL |
| 2026-12-21 | B06 · 进行中 | 1.12b 完成。新增 FromLateral、JoinLateral、LeftJoinLateral、CrossJoinLateral、FullOuterJoin 和 FullJoin。MySQL 与 PostgreSQL 生成 LATERAL，PostgreSQL 生成 FULL OUTER JOIN，MySQL 和不支持的版本在构建阶段返回错误。相关标识符、连接条件、方言、别名和空源校验通过，参数顺序保持不变。SQL 单元测试、双库执行入口、竞态、go vet 和示例通过；实际数据库结果留待 DSN 配置后验证 | B06 · 1.15b 字符串聚合 |
| 2026-12-21 | B06 · 进行中 | 1.15b 完成。新增 StringAgg、Distinct、聚合内 OrderBy 和 GroupByRollup。PostgreSQL 生成 STRING_AGG 与 ROLLUP，MySQL 生成 GROUP_CONCAT 与 WITH ROLLUP，分隔符和表达式继续参数化。校验空分组、非法列名、方向、嵌套聚合和非字符串聚合调用，错误返回空 SQL 与 nil 参数。SQL 单元测试、双库执行入口、竞态、go vet 和示例通过；实际 NULL 聚合结果留待 DSN 配置后验证 | B06 · 1.16 关联写入 |
| 2026-12-21 | B06 · 进行中 | 1.16 完成。新增 UpdateFrom/JoinUpdate 与 DeleteUsing/JoinDelete，PostgreSQL 生成 UPDATE FROM、DELETE USING，MySQL 生成关联 UPDATE 和多表 DELETE。关联源必须是带 ON 的 INNER JOIN，禁止 USING、CROSS JOIN、LATERAL 和把关联写入当 SELECT 子查询。SET、JOIN 源和 WHERE 参数按 SQL 顺序绑定，目标别名只在关联写入中开放，UPDATE/DELETE 继续要求 WHERE 或显式 AllowGlobalWrite。单元测试覆盖双库语法、多源、子查询源、绑定顺序、错误路径和不可变 Query；实际数据库联测留待 DSN 配置 | B06 · 1.18 Scopes |
| 2026-12-21 | B06 · 进行中 | 1.18 完成。新增 Scope、Query.Scopes 和 WhereScope。作用域按传入顺序应用，父 Query、同一 Scope 派生的多个查询互不污染，普通值继续参数绑定。nil Scope、返回 nil 和原有 Query 错误均安全处理，错误返回空 SQL 与 nil 参数。单元测试覆盖 SELECT、UPDATE、DELETE、绑定值快照、顺序和不可变语义；实际数据库联测无需额外 SQL 行为，集成编译留待全量回归 | B06 · 1.19 Raw、受控模板和命名参数 |
| 2026-12-21 | B06 · 进行中 | 1.19 完成。新增 Raw/RawExpr、RawCondition、Named、Ident，并兼容 database/sql.Named 与 @name。Raw 模板只允许显式占位符绑定值，动态标识符单独校验引用，拒绝多语句、注释、未闭合引号、方言占位符和参数数量错误。普通 Select、Where、写入值校验保持不变，错误返回空 SQL 与 nil 参数。单元测试覆盖双库占位符、命名参数、重复命名、标识符引用、RawCondition、写入表达式和注入边界；实际数据库联测留待 DSN 配置 | B06 · 1.20 JSON、日期时间和字符串扩展 |
| 2026-12-21 | B06 · 进行中 | 1.20 完成。新增 Upper/Lower/Trim/Length/Replace/Left/Right、CurrentDate/CurrentTime/CurrentTimestamp、DateAdd/DateSub、JSONExtract/JSONExtractText/JSONSet/JSONContains/JSONExists，以及 ILike/Regexp 条件。JSON 路径、文档值、正则模式和日期数量继续参数绑定，日期单位使用固定枚举，MySQL 与 PostgreSQL 生成各自语法。校验空路径、非法单位、错误表达式和方言能力，错误返回空 SQL 与 nil 参数。单元测试覆盖双库 SQL、参数顺序、嵌套表达式和注入边界；实际 JSON 类型结果留待 DSN 配置 | B06 · 1.21 NULLS FIRST/LAST 和高级分组 |
| 2026-12-21 | B06 · 进行中 | 1.21 完成。新增 OrderByNulls/OrderByExprNulls、DistinctOn、聚合 Filter、GroupByGroupingSets 和 GroupByCube。PostgreSQL 生成原生 NULLS、DISTINCT ON、FILTER、GROUPING SETS、CUBE，MySQL 对不等价能力明确返回 ErrUnsupportedClause，并用 IS NULL 模拟显式 NULL 排序。校验空集合、非法表达式、分组形式混用、写入语句误用和参数顺序，错误返回空 SQL 与 nil 参数。单元测试覆盖双库 SQL、不可变 Query、MySQL 能力拒绝和安全边界 | B06 · 1.22 优化器提示和 MERGE |
| 2026-12-21 | B06 · 已完成 | 1.22 完成。新增 UseIndex、ForceIndex、IgnoreIndex、BuildExplain、MySQL 单表 OrderByWrite/LimitWrite 和 PostgreSQL NewMerge。索引名、排序列、表名、别名和 MERGE 动作均经结构化校验，普通值继续绑定，MySQL 与 PostgreSQL 不支持的能力明确返回 ErrUnsupportedClause。覆盖提示注入、EXPLAIN 选项、参数顺序、UPDATE/DELETE WHERE 防护、MERGE 表源与 SELECT 源的单测 | 进入 B07 连接与执行接口 |
| 2026-12-21 | B06 · 双库联测已完成 | 配置本地 MySQL 9.6.0 和 PostgreSQL 19.0 DSN 后，integration 双库竞态联测全部通过。修正窗口、FULL OUTER JOIN 和字符串聚合样例预期，并补充 MySQL `GROUP_CONCAT SEPARATOR` 的安全字面量方言实现。主模块 `go test`、`go vet` 和 `go test -race` 全部通过 | 进入 B07 连接与执行接口 |
| 2026-12-21 | B07/B08 · 结果封装进行中 | `orm.DB`、`orm.Tx` 已支持显式 Context、结构化读写、事务、`Rows`、`Row` 和 `QueryRow*Context`。结果测试覆盖列信息、扫描、关闭、迭代错误和构建失败不触库。`go test ./orm/...` 通过 | 下一步覆盖 RowsAffected、LastInsertId、RETURNING 的驱动差异，并补双库执行错误与取消联测 |
| 2026-12-21 | B08 · Result 封装完成 | 写入方法返回 `*Result`，提供 `RowsAffected`、`LastInsertId` 并实现 `sql.Result`。驱动不支持 `LastInsertId` 时保留原始错误。单元测试、竞态测试和 dbpool 回归通过 | 继续补 PostgreSQL RETURNING、取消、超时和驱动错误双库联测 |
| 2026-12-21 | B08 · 双库执行联测完成 | 新增执行层联测。MySQL 与 PostgreSQL 均验证 `RowsAffected` 和取消查询，PostgreSQL 实际验证 INSERT/UPDATE/DELETE `RETURNING`，MySQL 在构建阶段拒绝 `RETURNING`。两库竞态联测通过 | 继续补连接失败、超时和唯一键冲突的原始错误传播 |
| 2026-12-21 | B08 · 错误传播联测完成 | 双库执行层联测增加唯一键冲突、已取消 Context、过期 Deadline 和错误端口连接。MySQL/PostgreSQL 均通过，冲突错误保留驱动可识别信息，`Open` 失败不返回半初始化 DB | 下一步进入 SQL 日志、执行耗时和慢查询阈值 |
| 2026-12-21 | B08 · 日志兼容层接入 | `Config.Logger` 接受现有 `logger.MyDBlogger` 的 `Trace` 能力，复用 `SQLLOG`、`SQLSLOWLOG`、`SQLERRLOG` 字段和耗时格式。日志回调收到参数化 SQL 模板，敏感绑定值不会展开，查询关闭时记录实际行数 | 补慢查询阈值双库联测 |
| 2026-12-21 | B08 · 日志结果生命周期补齐 | `QueryRowContext` 延迟到 `Scan` 记录，覆盖 `ErrNoRows`、扫描错误、查询错误、迭代错误和结果集关闭错误。新增 `SQLSLOWLOG` 阈值单元测试，并加入 MySQL `SLEEP(?)`、PostgreSQL `pg_sleep(?)` 双库联测入口。两库实际联测、竞态和执行层全量回归通过 | 进入 B08.2.10 独立数据库 CRUD、跨月查询和失败路径收尾 |
| 2026-12-21 | B08 · 执行层验收完成 | 独立 MySQL 与 PostgreSQL 测试库通过 CRUD、跨月边界、Upsert、RowsAffected、RETURNING、唯一键冲突、取消、超时和连接失败。新增跨月结构化查询回归，值仍全部通过绑定参数 | 进入 B09.3.1 Model 入口与表名推导 |
| 2026-12-21 | B09 · 3.1 Model 入口完成 | `Query.Model`、`DB.Model` 和 `Tx.Model` 支持结构体、指针、切片和数组模型。默认表名经过 snake_case 与复数推导，显式 `Table` 不受链式顺序影响，nil、匿名结构体和非结构体返回 `ErrInvalidModel`。MySQL、PostgreSQL、注入边界和空 SQL 回归通过 | 进入 B09.3.2 Struct Tag 解析 |
| 2026-12-21 | B09 · 3.2 Struct Tag 完成 | 新增 `DescribeModel`、`ModelMeta` 和 `ModelField`。只解析 `lorm` 标签，支持 `column`、`primaryKey`、`autoIncrement`、`-`、`embedded` 和 `embeddedPrefix`，记录嵌入字段路径。重复列、未知选项、非法列名和冲突组合返回 `ErrInvalidModel`。MySQL、PostgreSQL、标签命名空间和注入边界测试通过 | 进入 B09.3.3 表名、列名与显式覆盖 |
| 2026-12-21 | B09 · 3.3 表名与覆盖完成 | 支持模型 `TableName() string`，覆盖默认 snake_case 复数表名。显式 `Table(...)` 在任意链式顺序中优先，TableName 和列名全部经过逐段标识符校验，非法自定义名称不产生 SQL。MySQL、PostgreSQL、指针接收者和注入边界测试通过 | 进入 B09.3.4 主键与复合主键 |
| 2026-12-21 | B09 · 3.4 主键完成 | `ModelMeta.PrimaryKeys` 支持单主键和复合主键，新增 `RequirePrimaryKey`、`PrimaryKeyValues`、`ErrMissingPrimaryKey` 和 `ErrMissingKeyValue`。主键值按声明顺序提取，零值、nil 指针、模型类型不匹配和多个自增字段均安全报错。ORM 全量、竞态和 vet 通过 | 进入 B09.3.5 反射元数据缓存 |
| 2026-12-21 | B09 · 3.5 反射缓存完成 | 按最终结构体类型缓存字段、嵌入路径、主键和默认表名元数据，首次并发加载只发布完整结果。每次 `DescribeModel` 返回独立字段快照，外部修改不会污染缓存。并发、隔离、ORM 全量和竞态测试通过 | 进入 B09.3.6 类型转换与精度处理 |
| 2026-12-21 | B09 · 3.6 类型转换完成 | 新增 `ConvertValue`、`ModelField.Convert` 和 `ModelMeta.ConvertField`。支持整数、无符号数、浮点、字符串、字节、布尔、时间、指针和 `big.Rat` 精确金额文本，拒绝溢出、负数转无符号、小数转整数和无效时间。字节输入复制，避免底层缓冲区复用影响模型值。ORM 全量、竞态和 vet 通过 | 进入 B09.3.7 NULL、指针、零值和未选择字段 |
| 2026-12-21 | B09 · 3.7 NULL 与零值完成 | 新增 `FieldValueState`、`ModelFieldValue`、`ModelMeta.DecodeRow` 和 `InspectModel`，明确区分未选择、NULL、零值和有值。结果列数量不匹配、重复列和转换错误不会返回部分映射。ORM 全量、竞态和 vet 通过 | 进入 B09.3.8 Scanner 与 Valuer |
| 2026-12-21 | B09 · 3.8 Scanner 与 Valuer 完成 | `ConvertValue` 读取时优先调用 `sql.Scanner`，新增 `ConvertValueForDriver`、`ModelField.ValueForDriver` 和 `ModelMeta.ValueForColumn` 支持 `driver.Valuer`。原始 Scanner/Valuer 错误保留在错误链，非法驱动值被拒绝。ORM 全量、竞态和 vet 通过 | 进入 B10.3.9 Scan、Find、First、Last、Take |
| 2026-12-21 | B10 · 3.9 模型读取完成 | `DB`/`Tx` 新增显式 Context 的 `ScanContext`、`FindContext`、`FirstContext`、`LastContext`、`TakeContext`。覆盖结构体、结构体切片、指针切片、NULL、嵌入指针、Scanner、空结果和多行错误。First/Last 的主键排序、Limit、参数绑定和无效目标不触库均有测试，ORM 普通测试、竞态测试通过 | 进入 B10.3.10 Count、Pluck |
| 2026-12-21 | B10 · 3.10 Count 与 Pluck 完成 | 新增 `BuildCount`、`CountContext` 和 `PluckContext`。Count 忽略最终排序与分页，DISTINCT、分组、HAVING 和集合查询使用受控派生表，MySQL/PostgreSQL 占位符与参数顺序均有测试。Pluck 对列名、目标切片、NULL、指针和绑定值做安全校验。ORM 普通测试、竞态测试和 vet 均通过 | 进入 B10.3.11 结构体插入、更新、删除 |
| 2026-12-22 | B10 · 3.11 结构体写入完成 | 新增 `CreateContext`、`UpdateModelContext` 和 `DeleteModelContext`。插入默认跳过零值自增字段，显式选择保留零值。MySQL 使用 `LastInsertId`，PostgreSQL 使用 `RETURNING` 回填主键。更新和删除强制加入非零主键条件，更新默认保留零值并跳过主键。字段选择、注入输入、缺失主键和参数顺序均有测试，ORM 普通测试、竞态测试和 vet 通过 | 进入 B10.3.12 批量查询、批量写入与自动拆批 |
| 2026-12-22 | B10 · 3.12 批量查询与写入完成 | 新增 `FindInBatchesContext` 和 `CreateInBatchesContext`。查询按 Limit/Offset 分批并回调非空批次，写入按 batchSize 拆分并累计 RowsAffected。PostgreSQL 批量 RETURNING 可回填每个自增主键，MySQL 多行自增回填为安全起见明确拒绝，单行批次仍使用 LastInsertId。覆盖末批不足、空集合、批大小错误、部分失败、参数绑定和竞态安全测试，ORM 普通测试、竞态测试和 vet 通过 | 进入 B11.4.1 Begin、Commit、Rollback |
| 2026-12-22 | B11 · 4.1 事务生命周期完成 | 验证 `BeginTx`、`Commit`、`Rollback`、事务内结构化更新、同方言 Tx、提交或回滚后的 `sql.ErrTxDone`、空 Context 拒绝和 nil Tx 错误。ORM 普通测试、竞态测试和 vet 通过 | 进入 B11.4.2 Transaction 回调 |
| 2026-12-22 | B11 · 4.2 Transaction 回调完成 | 新增 `TransactionContext`，成功回调自动提交，回调错误自动回滚，panic 先回滚再继续抛出，提交错误和回滚错误保留在错误链中。覆盖 nil 回调、panic、错误组合和结构化事务操作，ORM 普通测试、竞态测试和 vet 通过 | 进入 B11.4.3 隔离级别、只读事务、超时与取消 |
| 2026-12-22 | B11 · 4.3 隔离级别与取消完成 | 验证 `sql.TxOptions` 的隔离级别和 `ReadOnly` 原样传给驱动，已取消 Context 无法开始事务，事务操作取消与 Deadline 超时均保留原始错误。ORM 普通测试、竞态测试和 vet 通过 | 进入 B11.4.4 SavePoint、RollbackTo、嵌套事务 |
| 2026-12-22 | B11 · 4.4 保存点与嵌套事务完成 | 新增 `SavePointContext`、`RollbackToContext`、`ReleaseSavePointContext` 和 Tx 级 `TransactionContext`。保存点名称严格校验为标识符，MySQL/PostgreSQL 引用语法均有测试。嵌套事务成功释放保存点，错误和 panic 回滚到保存点并保留外层事务，ORM 普通测试、竞态测试和 vet 通过 | 进入 B12.4.5 行锁和并发行为验证 |
| 2026-12-22 | B12 · 4.5 行锁并发验证完成 | 新增 `orm/integration/locking_contention_test.go`，两条独立连接覆盖 `FOR UPDATE` 锁定、`NOWAIT` 冲突、`SKIP LOCKED` 跳过、提交释放和回滚释放。显式加载 `~/.zshrc` 后 MySQL 与 PostgreSQL 联测均通过，主模块 ORM 测试、竞态和 vet 通过 | 进入 B12.4.6 乐观锁与版本号 |
| 2026-12-22 | B10/B11 真实双库回归与 B12 · 4.6 完成 | 新增 `orm/integration/model_transaction_test.go`，真实 MySQL 与 PostgreSQL 覆盖结构体写入、读取、Count、Pluck、批量读写、事务回调、只读事务、取消、保存点和嵌套事务。新增 `lorm:"version"`、`UpdateModelOptimisticContext` 和 `ErrOptimisticConflict`，双库并发验证同一旧版本仅一次更新成功 | 进入 B12.4.7 死锁、锁等待超时及取消 |
| 2026-12-22 | B12 · 4.7 错误分类完成 | 新增 `ExecutionErrorKind` 与 `ClassifyError`，识别 Context 取消/超时、MySQL 1213/1205、PostgreSQL 40P01/55P03/40001/57014。新增双库真实死锁和锁等待超时联测，确认只分类原始错误，不自动重试 | 进入 B13.5.1 生命周期与 Hooks |
| 2026-12-22 | B13 · 5.1 生命周期与 Hooks 完成 | 新增 `autoCreateTime`、`autoUpdateTime` 字段标签和六类 Context Hook。DB 写入使用事务保证 After Hook 失败回滚，Tx 使用保存点保留外层事务，批量写入按批次整体回滚。MySQL 与 PostgreSQL 已验证时间填充、显式覆盖、调用顺序、失败回滚和嵌套事务继续执行 | 进入 B13.5.2 软删除与恢复 |
| 2026-12-22 | B13 · 5.2 软删除与恢复完成 | 新增 `softDelete` 元数据、默认查询过滤、`Query.Unscoped()` 和 `RestoreModelContext`。删除模型默认写入删除时间，Unscoped 入口执行物理删除，已删除记录可恢复。MySQL 与 PostgreSQL 真实联测和竞态测试通过 | 进入 B13.5.3 动态表名与分表 |
| 2026-12-22 | B13 · 5.3 动态表名与分表完成 | 新增月分片安全命名和 DB/Tx 查询入口，动态表名只由已校验基础名与 UTC 月份生成，禁止将外部字符串直接拼入 SQL。MySQL 与 PostgreSQL 真实联测覆盖 2025 年跨月查询、缺表路径、月份边界和注入输入 | 进入 B13.5.4 读写分离与数据库路由 |
| 2026-12-22 | B13 · 5.4 读写分离与数据库路由完成 | 新增 `Router`、`RoutingConfig`、主库写入、副本轮询读取和写后读一致性窗口。dbpool 新增 `RouterConfig`、`ParseRouterConfig`、`AddRouter` 和 `LgoRouters`，INI 路由段只引用物理连接段。事务从主库开始并在整个 `Tx` 生命周期固定主库，构建错误不触库，动态值仍由 Builder 参数绑定。MySQL 与 PostgreSQL 真实联测覆盖 ORM 路由和 dbpool INI 路由 | 进入 B14 · 5.5 关联加载 |
| 2026-12-22 | B14 · 5.5 关联加载完成 | 新增 `ModelAssociation` 元数据和 `DB`、`Tx`、`Router` 的 `PreloadContext`。`lorm` 支持 `hasMany`、`hasOne`、`belongsTo`、`manyToMany`，关联字段、中间表和连接列都经过标识符校验。父记录先批量查询，关联按批次回填，重复多对多关系去重，值继续参数绑定。ORM 竞态、go vet 以及 MySQL/PostgreSQL 真实集成测试通过 | 进入 B14.5.6 迁移、索引和约束 |
| 2026-12-22 | B14 · 5.6 迁移、索引和约束完成 | 新增 `MigrationPlan`、`MigrationStatement`、`PreviewMigration`、`AutoMigrateContext` 和事务/路由入口。支持 `lorm` 的 `index`、`uniqueIndex`、主键和固定 Go 类型映射，DDL 标识符全部校验，默认拒绝破坏性计划。MySQL 与 PostgreSQL 真实联测覆盖预览、建表、索引、重复执行和写入 | 进入 B14.5.7 插件扩展机制 |
| 2026-12-22 | B14 · 5.7 插件扩展机制完成 | 新增有序 `Plugin` 注册、初始化回滚、`ExecutionKind`、参数化执行前后钩子和明确错误传播规则。插件快照不会改变实际 SQL 或绑定参数，DB、Tx、保存点和迁移索引检查统一走钩子。单元测试覆盖顺序、重复注册、初始化并发可见性、前置拒绝、后置错误合并和事务路径，MySQL 与 PostgreSQL 真实联测通过 | 进入 MariaDB 兼容性差异设计 |
| 2026-12-22 | MariaDB 兼容性差异设计完成 | 对照 MariaDB 与 MySQL 官方 SQL 文档，整理方言身份、RETURNING、Upsert、集合运算、锁、分页、CTE、JSON、正则、EXPLAIN、迁移和版本门槛差异。新增 `MARIADB_COMPATIBILITY.md`，先实现 10.6+ 公共能力，再按 11.6、11.8.1、12.3 特性做版本开关 | 进入 B06 · 1.23 MariaDB 兼容性开发 |
| 2026-12-22 | B06 · 1.23 MariaDB 基础兼容已完成 | 新增独立 `mariadb.Dialect` 与 dbpool `driver = mariadb` 映射，MariaDB 使用 MySQL database/sql 驱动但不复用 MySQL 方言版本判断。实现按操作拆分的 RETURNING 能力、MariaDB `VALUES(column)` Upsert、`LOCK IN SHARE MODE`、集合运算版本校验、分页、EXPLAIN 和索引提示。关联 DELETE RETURNING、UPDATE RETURNING、聚合、显式 LATERAL 和 FULL OUTER JOIN 均明确拒绝，单列标量子查询按 MariaDB 语义保留。补充 SQL 注入边界、空 SQL 错误传播、dbpool 配置和可选真实 MariaDB 集成入口。ORM 单测和 dbpool 定向测试通过 | 进入 MariaDB 10.6、11.4、11.8 实测矩阵 |
| 2026-12-22 | B06 · MariaDB 13.1.2 真实联测通过 | 本机安装并启动 MariaDB 13.1.2，使用 3307 端口和独立 `orm_test` 数据库。`ORM_MARIADB_DSN` 集成测试真实验证 INSERT RETURNING、MariaDB `VALUES(column)` Upsert、DELETE RETURNING、特殊字符参数、INTERSECT、LIMIT/OFFSET 和 `LOCK IN SHARE MODE`，全部通过。MySQL 仍保持 3306 端口运行，命令行链接已恢复为 MySQL | 继续补 MariaDB 10.6、11.4、11.8 版本矩阵，再处理性能 |
| 2026-12-22 | B06 · MariaDB 专项写入和分页完成 | 新增结构化 `BuildReplace`、`BuildReplaceSelect` 及 DB/Tx 执行入口，MariaDB 支持 `REPLACE ... RETURNING`，MySQL/PostgreSQL 明确拒绝。新增 `Fetch`、`WithTies`，MariaDB 10.6 版本门槛和 `ORDER BY` 安全校验已接入。MariaDB 13.1.2 真实联测覆盖 REPLACE RETURNING、FETCH、INTERSECT、LIMIT/OFFSET 和共享锁 | 继续补 MariaDB 10.6、11.4、11.8 版本矩阵，再处理性能 |
| 2026-12-22 | B06 · MariaDB system-versioned 查询完成 | 新增 `ForSystemTimeAsOf`、`ForSystemTimeBetween`、`ForSystemTimeFromTo` 和 `ForSystemTimeAll`。时间值保持绑定，MySQL/PostgreSQL、MariaDB 10.2、派生表和写入均明确拒绝。MariaDB 13.1.2 真实服务验证 `FOR SYSTEM_TIME ALL` 和绑定的 `AS OF` 查询 | 继续补 MariaDB 10.6、11.4、11.8 版本矩阵，再处理性能 |
| 2026-12-22 | B16 · 版本矩阵入口完成 | 新增 `orm/integration/version_matrix_test.go` 和 [VERSION_MATRIX.md](VERSION_MATRIX.md)。测试会探测 MySQL、PostgreSQL、MariaDB 的 `SELECT VERSION()`，按真实版本构造方言并检查版本敏感能力。新增 MySQL 8.0/8.4、PostgreSQL 16 和 MariaDB 10.6/11.4/11.8 配置入口。本机 MySQL 9.6.0、PostgreSQL 19.0、MariaDB 10.6、11.4、11.8、13.1.2 已通过 | 继续维护版本矩阵 |
| 2026-12-22 | B16 · Docker 版本矩阵完成 | Ubuntu 24.04 ARM64 Docker Engine 29.1.3 启动 MySQL 8.0.46、8.4.13、PostgreSQL 14.25、16.16 和 MariaDB 10.6.28、11.4.14、11.8.10。七个容器均健康，版本矩阵、连接稳定性和完整 ORM 集成测试均通过 | 进入 B15 · 6.1 性能基线 |
| 2026-12-22 | B06/B16 · MariaDB 矩阵与 P0 稳定性完成 | 三个 MariaDB 版本均通过兼容性和 system-versioned 测试。三个数据库各执行 50 轮稳定性测试，重启 MariaDB 10.6 容器验证连接中断后的恢复，296 次查询恢复成功。ORM `-race` 与 `go vet` 通过 | 进入 B15 · 6.1 性能基线 |
| 2026-12-22 | B15 · 6.1 Build 性能基线完成 | 新增 `orm/internal/builder/benchmark_test.go` 和 [PERFORMANCE_BASELINE.md](PERFORMANCE_BASELINE.md)，覆盖单表、JOIN 聚合、嵌套子查询、UNION ALL、32 行批量 INSERT 和并发复用。Apple M2 上 MySQL/PostgreSQL 各运行 3 轮，记录 ns/op、B/op、allocs/op | 暂不优化，下一步先做 profiling 设计 |
| 2026-12-22 | B15 · 6.2 profiling 与首项优化完成 | 使用 CPU 和内存 profile 识别出 SQL 文本生成、参数绑定、标识符引用和编译器初始化热点。补充串行 profile 后将 `identifier.Quote` 的校验与引用合并为一次安全分段，单表 MySQL 分配从 792 B/33 allocs 降到 680 B/26 allocs，JOIN 聚合从 1600 B/67 allocs 降到 1248 B/54 allocs。结果见 [PERFORMANCE_BASELINE.md](PERFORMANCE_BASELINE.md) | 继续评估字符串写入和参数绑定优化 |
| 2026-12-22 | B15 · 6.2 容量优化完成 | 为 `strings.Builder` 设置 128 字节初始容量，首次绑定预留 4 个参数槽位，并按批量写入的行列数预留容量。单表 MySQL 为 512 B/20 allocs，JOIN 聚合为 1152 B/49 allocs，32 行批量 INSERT 为 4392 B/17 allocs，并发复用为 992 B/34 allocs；PostgreSQL 同样下降。ORM race、vet、Fuzz 以及 MySQL、PostgreSQL、MariaDB 真实集成回归均通过，详见 [PERFORMANCE_BASELINE.md](PERFORMANCE_BASELINE.md) | 继续评估更细粒度的参数容量预估和数据库执行性能 |
| 2026-12-22 | B15 · 6.3 执行层性能基线完成 | 新增 `orm/integration/execution_benchmark_test.go` 和 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)，在 MySQL、PostgreSQL、MariaDB 真实服务测量 ORM `QueryRowContext`、直接 `database/sql` 和 `FindContext` 结构体映射。ORM QueryRow 约 72–76 微秒，直接 SQL 约 65–73 微秒，结构体映射约 79–94 微秒。基准只固定单连接和单行结果，不据此推断生产吞吐 | 进入 B15 · 6.4 连接池并发、批量写入和预编译语句评估 |
| 2026-12-22 | B15 · 6.4 执行场景基准完成 | 扩展真实数据库基准，覆盖 8 连接并发 ORM QueryRow、32 行 ORM INSERT 和直接 `database/sql` 预编译 QueryRow。并发 ORM QueryRow 约 22–24 微秒，批量写入约 175–321 微秒，预编译 SQL 约 29–37 微秒。批量清理在计时外完成，所有基准均使用独立临时表。race、vet 和三数据库集成测试通过，详见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 B15 · 6.5 执行层优化评估 |
| 2026-12-22 | B15 · 6.5 执行层首轮优化完成 | 无日志、无插件时跳过调用方栈采集、参数快照复制和无效 trace 闭包，并为空插件注册表增加无锁执行插件状态标记。ORM QueryRow 降至 MySQL 1,376 B/40 allocs，PostgreSQL 1,560 B/45 allocs；32 行 INSERT 降至 MySQL 14,920 B/27 allocs；8 连接并发查询降至约 19–23 微秒。日志、插件事件、SQL、参数和错误传播回归通过，真实三数据库集成、race 与 vet 通过，详见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 B15 · 6.6 日志、插件和预编译路径优化评估 |
| 2026-12-22 | B15 · 6.6 日志与插件路径评估完成 | 新增日志、插件、日志加插件三组真实数据库基准。仅插件约 44–49 allocs，日志约 47–52 allocs，同时启用约 51–56 allocs。调用方来源、事件快照、插件顺序和错误传播保持现有语义，真实三数据库基准、集成测试、race 与 vet 通过，详见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 B15 · 6.7 预编译语句 API 设计评估 |
| 2026-12-22 | B15 · 6.7 预编译查询 API 完成 | 新增 `DB.PrepareContext`、`Tx.PrepareContext` 和 `Prepared`，只接受已经通过 Builder 校验的 SELECT。支持默认参数与等数量动态参数，参数数量错误在触库前返回 `ErrInvalidValues`。MySQL、PostgreSQL、MariaDB 真实测试验证绑定注入边界、事务 prepared 和重复关闭，ORM Prepared QueryRow 约 28–37 微秒，比直接 prepared 仅增加约 1 次分配 | 进入 B15 · 6.8 写入 prepared API |
| 2026-12-22 | B15 · 6.8 写入 prepared API 完成 | 新增 `PrepareInsertContext`、`PrepareUpdateContext`、`PrepareUpdateExprContext`、`PrepareDeleteContext` 和 `PrepareUpsertContext`，DB 与 Tx 均支持。固定 SQL 形状，只替换等数量绑定参数，`QueryContext` 可读取写入 RETURNING。MySQL、PostgreSQL、MariaDB 真实集成覆盖写入、事务、参数数量错误、恶意值和 RETURNING，普通与竞态测试通过。自动缓存暂不启用 | 进入 B15 · 6.9 自动 prepared 缓存评估 |
| 2026-12-22 | B15 · 6.9 自动 prepared 缓存评估完成 | 新增每次 Prepare/Close 与显式复用的三数据库基准。复用 ORM Prepared QueryRow 约 28–36 微秒、20–26 allocs，每次 Prepare/Close 约 69–89 微秒、52–58 allocs。确认显式复用有明显收益，但隐式缓存还涉及 SQL 形状、事务边界、连接池关闭、失效和淘汰，当前不引入自动全局缓存 | 进入 B16 · 6.6 原生 database/sql 与 GORM 对比 |
| 2026-12-22 | B16 · 6.6 原生 SQL、GORM 与本 ORM 对比完成 | 新增 `orm_comparison_benchmark_test.go`，三种数据库同一临时表和单连接对比单行查询、结构体映射、32 行批量查询、32 行批量 INSERT 和 8 连接并发。单行与批量结果记录在 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)，本 ORM 直接批量扫描为 108–173 allocs，批量结构体映射为 483–514 allocs，GORM 批量结构体映射为 357 allocs。批量映射和 PostgreSQL 批量 INSERT 进入后续优化候选 | 进入 B16 · 6.7 批量与并发压测 |
| 2026-12-22 | B16 · 6.7 批量与并发压测初轮完成 | 新增 `pressure_test.go`，8 连接、8 worker、可配置时长的混合批量查询和批量写入。5 秒真实长测中三数据库错误数和连接池 WaitCount 均为 0，记录 QPS、P50/P95/P99、Go runtime CPU、堆分配和连接池状态。MySQL 写入 P99 为 23ms，低于短测的偶发 152ms | 继续补主机 CPU/IO 外部采集和更长时间稳定性趋势 |
| 2026-12-22 | B15/B16 · 批量结构体映射优化完成 | `ModelMeta` 增加可复用列映射计划，查询循环复用扫描缓冲区，扁平基础字段直接扫描，预分配切片后直接写入，复杂字段继续走安全转换路径。32 行结构体映射分配从 419–450 allocs 降到 164–229 allocs，内存从 24–28KB 降到 9–11KB。统一 PostgreSQL 使用 pgx 后，本 ORM 32 行批量 INSERT 约 285µs，GORM 约 380µs，批量结构体映射本 ORM 约 61µs，GORM 约 69µs | 继续观察长测并评估剩余反射路径 |
| 2026-12-23 | B15/B16 · SELECT 读路径基准补充 | 新增 `read_benchmark_test.go`，覆盖 256 行结构体 SELECT、JOIN 聚合、EXISTS 子查询、Count、Pluck 和 8 连接并发 SELECT。MySQL、PostgreSQL pgx、MariaDB 三库均使用真实服务与 GORM 进行同驱动对比，记录耗时、B/op 和 allocs/op，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 继续补 5 分钟以上压力趋势和主机 CPU/IO 采集 |
| 2026-12-23 | B15 · Pluck 读路径优化完成 | `PluckContext` 为常见 `[]int` 目标增加直接扫描路径并预留切片容量，复杂类型、指针、Scanner、NULL 和转换错误继续使用原有通用路径。三库真实复测中耗时降低到 GORM 以下，内存减少约 45%，分配次数减少约 56%。ORM 单测、竞态、vet 和三库集成测试通过 | 进入 PostgreSQL Count/EXISTS 差距分析 |
| 2026-12-23 | B15 · Count/EXISTS 差距复核 | Count 增加原生 `database/sql` 基线并完成三库 2 秒三轮复测，本 ORM 与 GORM 持平或更快。EXISTS 完成三库 5 秒三轮长测，本 ORM 分别快约 5.1%、7.7%、5.0%，内存少约 52%～53%，分配次数少约 41%。PostgreSQL CPU profile 主要样本位于 pgx 网络读写，暂未发现可安全优化的 ORM 热点 | 转向 MariaDB JOIN 聚合差距分析 |
| 2026-12-23 | B15 · JOIN 聚合差距复核 | MySQL、PostgreSQL、MariaDB 均完成 `-benchtime=5s -count=3` 长测。本 ORM 分别快约 1.2%、0.5%、2.5%，内存少约 27%、27%、26%，分配次数持平或少 1 次。短测差距来自采样波动，未修改 SQL 构建或扫描代码 | 进入 6.7 批量查询与写入压力基准 |
| 2026-12-23 | B15 · 6.7 批量压力基准完成 | `TestBatchPressureBenchmark` 三库使用 8 连接、16 并发、1,024 行分片数据持续 10 秒，记录 QPS、P95、P99、错误数、连接池等待、Go CPU 和 TotalAlloc。批量查询 MySQL/PostgreSQL/MariaDB 分别为 21.7k/31.1k/26.6k QPS，GORM 为 20.9k/29.5k/25.6k；普通批量更新仅 MariaDB 低于 GORM。prepared 更新的内存分配明显更少，但 MariaDB 吞吐低于普通路径，未改变默认执行路径 | 继续做主机 CPU/IO 外部采集和更长时间稳定性趋势 |
| 2026-12-23 | B15 · 6.7 主机监控与 30 秒趋势完成 | 新增 `pressure_host_monitor.sh`，采集进程树 CPU、RSS 和 `iostat` 磁盘吞吐。MySQL 30 秒真实运行中测试二进制峰值 CPU 182.9%、峰值 RSS 34,592 KB，包含编译子进程的树峰值 RSS 260,800 KB，磁盘平均 5.09 MB/s、峰值 157.94 MB/s，错误数为 0。三库 30 秒 Go runtime 趋势也全部通过 | 继续做主机级更长时间稳定性和数据库侧锁等待采集 |
| 2026-12-23 | B15 · MySQL/MariaDB 批量 UPDATE 差距复核 | 新增单连接 `Benchmark(ORM|GORM)BatchUpdate32`，相同 32 行 UPDATE 三轮 5 秒中，本 ORM 在 MySQL 快约 48.3%，MariaDB 快约 65.8%，内存少约 46%，分配次数从 GORM 146 次降到 28 次。高并发压力中的 MariaDB 反向结果未在单连接复现，暂不修改生产执行路径 | 继续做数据库侧锁等待和长时间稳定性采集 |
| 2026-12-23 | B15 · MySQL 单库全量矩阵完成 | 固定 MySQL 和同一驱动完成三轮核心矩阵，覆盖 QueryRow、结构体查询、批量查询、批量结构体映射、INSERT、UPDATE、256 行 SELECT、JOIN、EXISTS、Count、Pluck 和并发 SELECT。本 ORM 所有项目达到或超过 GORM，JOIN 聚合统计持平，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 PostgreSQL 单库全量矩阵 |
| 2026-12-23 | B15 · PostgreSQL 单库全量矩阵完成 | 固定 PostgreSQL pgx 驱动完成三轮核心矩阵，覆盖 QueryRow、结构体查询、批量查询、批量结构体映射、INSERT、UPDATE、256 行 SELECT、JOIN、EXISTS、Count、Pluck 和并发 SELECT。本 ORM 所有项目达到或超过 GORM，内存和分配次数均更低，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 MariaDB 单库全量矩阵 |
| 2026-12-23 | B15 · MariaDB 单库全量矩阵完成 | 固定 MariaDB 和 MySQL 兼容驱动完成核心矩阵，QueryRow、结构体查询、批量查询、批量结构体映射、INSERT、UPDATE、256 行 SELECT、JOIN、EXISTS、Count、Pluck 和并发 SELECT 均达到或超过 GORM。新增映射计划缓存后，MariaDB 结构体查询快约 28%，结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 三库矩阵进入跨版本复核和长期稳定性测试 |
| 2026-12-23 | B15 · 6.9 自动 prepared LRU 完成 | `Config` 新增 `PrepareStmt` 和 `PrepareCacheSize`。启用后 DB 使用默认 256 条容量的方言加 SQL 形状 LRU，命中复用 `*sql.Stmt`，淘汰、Reset 和 Close 均释放语句，事务使用独立缓存并在提交或回滚时关闭。参数值继续独立绑定，显式 `Prepared` 不进入自动缓存。单元、竞态、vet 及 MySQL、PostgreSQL、MariaDB 真实联测通过 | 补充三库自动 prepared 长测和 GORM `PrepareStmt` 对照 |
| 2026-12-23 | B15 · 6.9 自动 prepared 性能对照完成 | 新增 `prepared_cache_benchmark_test.go`，三库固定单连接、单行结构体查询完成 `-benchtime=5s -count=3` 三轮对照。ORM 自动 prepared 相比 ORM 默认在 MySQL 约快 43.9%、MariaDB 约快 46.2%、PostgreSQL 约快 0.5%；三库均快于 GORM `PrepareStmt: true`，内存少约 37%～40%，分配次数少约 10%～12%。结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进入 dbpool 配置接入和长时间压力验证 |
| 2026-12-23 | B15 · dbpool prepared 配置接入完成 | `DatabaseConfig` 支持 `prepare_stmt`、`prepare_cache_size`，`ORMConfig` 会把配置安全传给 LGO ORM，默认仍为关闭和零容量覆盖。补充布尔值、负容量、别名和 ORM 映射单测，dbpool 测试与 vet 通过 | 进行 dbpool 三库真实链路和自动 prepared 长时间压力验证 |
| 2026-12-23 | B15 · dbpool prepared 三库链路完成 | 临时 INI 经 `Dbpool.Add(USE_LGOORM)` 在 MySQL、PostgreSQL、MariaDB 真实服务创建连接，验证自动缓存命中、Reset 后重建和 SQL 参数绑定。MariaDB 配置补充 `allow_native_passwords`，兼容本机 `mysql_native_password` 用户 | 继续做 dbpool 压力长测和缓存指标 |
| 2026-12-23 | B15/B16 · dbpool prepared 并发压力完成 | 新增 `dbpool_prepared_pressure_test.go`，通过 dbpool INI 链路在三库各执行 5 秒、8 worker、8 连接、两种 SQL 形状的自动 prepared 压力，并记录 P50/P95/P99。MySQL/PostgreSQL/MariaDB 分别完成 336,257/371,524/411,571 次查询，错误数和 WaitCount 均为 0，缓存命中率均超过 99.99%，容量始终为 2/2。结果见 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md) | 进行数据库侧长时稳定性、锁等待和连接中断恢复采集 |
| 2026-12-23 | B16 · Prepared 七版本矩阵完成 | 新增 `TestPreparedVersionMatrix`，真实验证 MySQL 8.0.46/8.4.13、PostgreSQL 14.25/16.16、MariaDB 10.6.28/11.4.14/11.8.10。七个版本均通过自动缓存、显式/事务 prepared、Reset、恶意参数绑定和容量限制，普通测试与 `-race` 均通过 | 进入数据库侧长时稳定性、锁等待和连接中断恢复采集 |
| 2026-12-23 | B16 · 数据库侧长时稳定性与故障恢复完成 | `TestLongExecutionStability` 在 MySQL 8.4.13、PostgreSQL 16.16、MariaDB 11.8.10 各运行 30 秒，三库总操作数分别为 87,944/170,553/160,266，QPS 为 2,931/5,684/5,342，P99 查询为 3.874/2.521/3.057ms，P99 写入为 13.224/4.705/6.188ms。三库均无错误、`WaitCount=0`、`InUse=0`，prepared 命中率超过 99.99%。锁等待、死锁、NOWAIT/SKIP LOCKED、取消恢复、连接稳定性、`go vet` 和 `-race` 均通过 | 按需安排数据库重启/网络中断故障注入或继续性能优化 |
| 2026-12-23 | B16 · 连接中断故障注入完成 | 新增 `connection_fault_recovery_test.go`，通过独立管理连接终止 MySQL 8.4.13、PostgreSQL 16.16、MariaDB 11.8.10 的单个后端连接，三库均能由 ORM 池丢弃坏连接并建立新连接，恢复后 `InUse=0`。测试使用参数绑定的 `KILL CONNECTION` 和 `pg_terminate_backend`，未修改业务数据 | 继续性能优化或扩展数据库版本故障注入 |
| 2026-12-23 | B16 · 七版本合成数据功能矩阵完成 | 新增 `synthetic_version_matrix_test.go`，在 MySQL 8.0/8.4、PostgreSQL 14/16、MariaDB 10.6/11.4/11.8 的真实服务上使用隔离合成表验证结构体读取、JOIN 聚合、EXISTS、Count、Pluck、事务回滚和注入参数绑定。七个目标均通过，`-race` 与 `go vet` 通过 | 继续扩展高级 SQL 的逐版本真实结果验证 |
| 2026-12-23 | B06/B16 · 高级 SQL 七版本真实矩阵完成 | 新增 `advanced_version_matrix_test.go`，七个版本真实验证 JSON、递归 CTE、窗口函数、字符串聚合、ROLLUP、LATERAL、EXPLAIN 和参数绑定。PostgreSQL 14/16 验证 DISTINCT ON、FILTER、GROUPING SETS、CUBE，PostgreSQL 16 执行 MERGE，PostgreSQL 14 按版本拒绝 MERGE，MySQL 和 MariaDB 验证索引提示。修正 PostgreSQL `Dialect.ServerVersion` 和 MERGE 15+ 能力判断，普通测试、`-race` 和 `go vet` 通过 | 继续扩展版本故障注入或进入生产验收流程 |
| 2026-12-15 | B16 · 七版本连接中断故障恢复完成 | `TestConnectionFaultRecovery` 扩展到 MySQL 8.0/8.4、PostgreSQL 14/16、MariaDB 10.6/11.4/11.8。每个版本都通过独立管理连接终止 ORM 池中的后端连接，坏连接被丢弃并自动替换，恢复查询成功且 `InUse=0`。普通测试、`-race` 和 `go vet` 通过，终止 SQL 的动态值均使用参数绑定 | 进入生产验收清单，补充网络中断演练和发布前检查 |
| 2026-12-15 | 仓库测试链路整理完成 | 外部数据库、Redis、RPC、HTTP、私有证书测试改为 `external` 标签，默认 `go test ./...` 不访问外部服务。修复不可达代码，默认测试、`-race` 和 `go vet` 均通过。新增根目录 [TESTING.md](../TESTING.md) 和 [PRODUCTION_READINESS.md](PRODUCTION_READINESS.md) | 在预发布环境补做网络丢包、数据库重启和发布回滚演练 |
| YYYY-MM-DD | Bxx · 进行中 / 已完成 / 暂缓 | 填任务编号、测试版本、结果及提交号或报告位置 | 填剩余编号、阻塞原因和下一步 |
