# MariaDB 兼容性差异与实现计划

本文只记录 MariaDB 兼容性设计，不改变当前 MySQL 和 PostgreSQL 的行为。
MariaDB 使用 MySQL 协议，Go 侧通常仍通过 `go-sql-driver/mysql` 连接，但 SQL
方言不能直接复用当前 `mysql.Dialect`。当前 MySQL 方言包含 Oracle MySQL
8.0 的版本判断和语法假设，需要单独的 `mariadb.Dialect`。

## 支持基线

建议先支持 MariaDB 10.6 及以上的公共能力。MariaDB 11.6、11.8.1 和 12.3
开始出现的语法分别按版本能力开关处理，不把高版本语法静默发给旧服务器。
最终版本号仍要在真实 MariaDB 服务上建立矩阵，不能只依赖 DSN 文本猜测。

## 需要和 MySQL 分开的差异

| 能力 | 当前 MySQL 方言 | MariaDB 文档与差异 | 对 ORM 的影响 |
|---|---|---|---|
| 方言身份 | 名称为 `mysql`，`ServerVersion` 按 Oracle MySQL 8.0 解析 | MariaDB 版本号格式为 `10.x`、`11.x`，不能套用 MySQL 8.0 判断 | 新增 `dialect/mariadb`，独立解析版本和能力。`dbpool` 增加 MariaDB 类型映射，但底层驱动仍可使用 `mysql` |
| 驱动和 DSN | `go-sql-driver/mysql`，驱动名 `mysql` | MariaDB 兼容 MySQL 协议，官方 Go 连接可以继续使用 MySQL 驱动 | `Driver` 和 `Dialect` 分开校验，允许 `Driver: "mysql", Dialect: mariadb.Dialect{}`，避免强制要求不存在的 `mariadb` database/sql 驱动名 |
| INSERT RETURNING | Oracle MySQL 不支持，当前构建时报 `ErrUnsupportedClause` | MariaDB 文档支持 `INSERT ... RETURNING`，返回插入行和自增/默认值。聚合函数禁止，返回子查询必须是单值 | `ReturningSupported()` 不能继续用一个布尔值，要按 INSERT、UPDATE、DELETE 分别描述能力并补表达式限制 |
| DELETE RETURNING | Oracle MySQL 不支持 | MariaDB 支持单表 `DELETE ... RETURNING`，多表 DELETE 不支持 RETURNING | 普通删除可以支持，关联删除继续拒绝 RETURNING。需要执行层真实读取结果集 |
| UPDATE RETURNING | Oracle MySQL 不支持 | MariaDB 当前 DML 文档列出 INSERT、REPLACE、DELETE RETURNING，没有可直接复用的 UPDATE RETURNING 语法 | 默认按不支持处理，直到目标版本实测确认。不能因为 INSERT RETURNING 可用就放开 UPDATE RETURNING |
| REPLACE RETURNING | 当前 ORM 没有独立 REPLACE API | MariaDB 支持 `REPLACE ... RETURNING`，包括 VALUES、SET 和 SELECT 形式 | 先不扩展普通 API。若后续增加 Replace，必须单独建模为 MariaDB 能力，不把它伪装成 Upsert |
| Upsert 新值引用 | 当前 MySQL 新版本优先使用行别名，旧版本使用 `VALUES(col)` | MariaDB 文档仍以 `VALUES(col)` 为主要写法。MySQL 8.0.20 起 `VALUES()` 已弃用，MariaDB 不应套用 MySQL 行别名版本判断 | MariaDB Upsert 使用 `VALUES(column)`，保留绑定参数和标识符校验。`Incoming` 的编译路径需要方言化 |
| Upsert 受影响行数 | 插入通常为 1，更新通常为 2，受 `CLIENT_FOUND_ROWS` 影响 | MariaDB 文档保持同一语义，并且多个唯一键命中时只更新第一个匹配键 | 结果层继续透传驱动值，文档明确不能把 2 行解释成两行数据 |
| INTERSECT / EXCEPT | 当前 MySQL 按 8.0.31 版本门槛判断 | MariaDB 支持 `INTERSECT`、`EXCEPT`、`ALL`、`DISTINCT`，标准模式下 `INTERSECT` 优先级高于 UNION/EXCEPT。Oracle mode 会改变优先级，并增加 `MINUS` | 使用 MariaDB 版本能力判断，默认标准模式。Oracle mode 的 `MINUS` 不自动启用，括号仍由构建器显式生成 |
| 集合中的 VALUES | 当前集合分支主要是 SELECT Query | MariaDB 集合运算文档允许 SELECT 或 VALUES 作为分支 | 先保持 Query 分支模型，后续单独评估 `VALUES` 源，不把普通字符串放宽成 SQL |
| LATERAL | MySQL 8.0.14 起支持显式 LATERAL 派生表 | MariaDB 文档当前主要描述内部的 Lateral Derived 优化，没有与 MySQL 相同的公共 `LATERAL` 语法保证 | `mariadb.Dialect` 默认拒绝显式 LATERAL，待目标版本实测后再提供能力开关 |
| FULL OUTER JOIN | MySQL 不支持 | MariaDB 常规 JOIN 文档也没有 FULL OUTER JOIN | 继续返回 `ErrUnsupportedClause`，不能用左右连接拼接替代而改变重复行和 NULL 语义 |
| 共享锁 | 当前 MySQL 输出 `FOR SHARE` | MariaDB 文档主写法是 `LOCK IN SHARE MODE`，并以 `FOR UPDATE` 说明锁定读取 | MariaDB 的 `ForShare` 使用 `LOCK IN SHARE MODE`。`NOWAIT`、`SKIP LOCKED` 要按版本和锁强度分别联测 |
| FOR UPDATE 生效条件 | InnoDB 事务中使用 | MariaDB 文档说明 autocommit=1 时 InnoDB 的锁定读取不产生预期锁效果，非事务引擎可能使用表锁 | ORM 保持事务入口和真实双连接测试，不能只断言 SQL 文本相同 |
| LIMIT / OFFSET | 当前使用 MySQL `LIMIT`，OFFSET 单独补最大 LIMIT | MariaDB 保持 LIMIT 语法，并从 10.6 支持标准 `OFFSET ... FETCH`，包括 `WITH TIES` | 默认继续输出公共 LIMIT。`FETCH` 和 `WITH TIES` 作为 MariaDB 专项能力，不能影响现有分页参数绑定 |
| 多表写入分页 | 当前 MySQL 只对受控单表 UPDATE/DELETE 开放 ORDER BY/LIMIT | MariaDB 文档允许多表 UPDATE 使用 LIMIT。多表 DELETE 的 ORDER BY/LIMIT 从 11.8.1 才支持 | 先保留公共安全子集，后续按版本扩展。不能绕过关联写入的全表保护 |
| CTE 写入 | 当前支持公共 WITH/RECURSIVE 前缀 | MariaDB 支持 CTE 和递归 CTE，并额外提供非标准 `CYCLE ... RESTRICT`。DELETE 的 CTE 语法文档标为 12.3 起 | 公共 CTE 继续复用。`CYCLE`、高版本 DELETE CTE 先不加入普通 API |
| ROLLUP / 高级分组 | 当前 MySQL 使用 `WITH ROLLUP`，拒绝 GROUPING SETS/CUBE | MariaDB 支持 `WITH ROLLUP`。当前文档仍没有可直接依赖的 MySQL 风格 GROUPING SETS/CUBE 公共能力 | 继续使用公共 ROLLUP，GROUPING SETS/CUBE 默认拒绝 |
| JSON | 当前按 MySQL JSON 函数和二进制 JSON 语义生成 | MariaDB 的 `JSON` 类型是 LONGTEXT 兼容层，函数返回类型、校验时机、路径和部分函数行为与 MySQL 不同 | 新方言逐项验证 JSON_EXTRACT、JSON_SET、JSON_CONTAINS、JSON_EXISTS 和 NULL 行为。不能仅复用函数名就声称兼容 |
| 正则表达式 | MySQL 8 使用 ICU 正则语义 | MariaDB 使用 PCRE 系列正则语义，边界、字符类和转义可能不同 | `REGEXP` 继续绑定模式值，但补双方言差异测试和文档说明，不做语义改写 |
| 字符串聚合 | `GROUP_CONCAT` | MariaDB 同名函数兼容，并有自己的语法扩展 | 公共语法先复用，MariaDB 专项选项单独建模 |
| 优化器提示 | 当前使用 MySQL `MAX_EXECUTION_TIME` | MariaDB 的语句超时和提示名称不同，不能直接假定 MySQL hint 可用 | MariaDB 方言返回独立提示或明确不支持，禁止把任意注释文本传入普通 API |
| EXPLAIN | 当前支持 MySQL `EXPLAIN ANALYZE` 和 `FORMAT=` 组合规则 | MariaDB 的分析执行计划语法和输出格式有版本差异 | `BuildExplain` 增加方言能力判断，先覆盖基础 EXPLAIN，再按版本补分析格式 |
| 时间版本表 | 当前普通表/字段映射 | MariaDB 支持 system-versioned table 和 `FOR SYSTEM_TIME`，并在 JOIN/DELETE 语法中出现版本时间限定 | 这是 MariaDB 专项能力，首轮不放进普通 Model 标签，避免 SQL_MODE 和表结构隐式变化 |
| Oracle mode | 当前 MySQL 方言不考虑 Oracle mode | MariaDB Oracle mode 增加 `MINUS`、`ROWNUM` 和 `(+)` 外连接等语法，并会改变集合优先级 | 默认标准模式。除非配置明确声明 mode，否则不生成这些语法 |
| 迁移类型 | 当前按 MySQL 类型映射生成 AUTO_INCREMENT 等 DDL | MariaDB 基础整数、索引和 AUTO_INCREMENT 大多兼容，但 JSON、序列、系统版本表存在差异 | 先复用安全公共 DDL，JSON 和版本表不自动迁移，所有标识符继续逐段校验 |

## 当前实现状态

基础兼容层已经完成。`mariadb.Dialect`、dbpool 映射、MariaDB `VALUES(column)` Upsert、
INSERT/DELETE/REPLACE RETURNING、共享锁语法、集合版本门槛、LIMIT/OFFSET、FETCH、EXPLAIN、索引提示和安全
验证已接入构建器。MariaDB 连接仍使用 database/sql 注册名 `mysql`，方言身份通过
`mariadb.Dialect` 保留。本机 MariaDB 13.1.2 已在 3307 端口完成真实联测，覆盖 CRUD、
Upsert、RETURNING、INTERSECT、分页、共享锁和特殊字符参数。未配置 `ORM_MARIADB_DSN`
时，集成测试入口会跳过。

system-versioned table 查询已提供 `ForSystemTimeAsOf`、`ForSystemTimeBetween`、
`ForSystemTimeFromTo` 和 `ForSystemTimeAll`。这些入口只生成固定的
`FOR SYSTEM_TIME` 结构，时间值通过占位符绑定，并在 MariaDB 10.3 以下或非 MariaDB
方言返回明确错误。写入、派生表和任意 Raw 片段均不能开启 system-time。

MariaDB 的普通公共能力继续复用 MySQL 结构化表达式和参数绑定。JSON、正则、时间函数、
CTE、ROLLUP、迁移等功能不接受任意 SQL 文本，暂按公共语法生成，语义差异保留在版本矩阵
中验证。Oracle mode、system-versioned table、`CYCLE ... RESTRICT`
专项选项和高版本 DELETE CTE 不会由普通链式 API 静默生成。RETURNING 允许普通表达式和
单列标量子查询，仍然拒绝聚合表达式和不受结构化 API 约束的 SQL 片段。

## 开发顺序

1. [x] 新增 `mariadb.Dialect` 和独立版本结构，完成 `dbpool` 的驱动/方言映射。
2. [x] 补 MySQL/MariaDB 共用的 capability 接口，拆分 Returning、Locking、Upsert 和集合运算版本判断。
3. [x] 实现 MariaDB Upsert 的 `VALUES(column)` 新值引用。
4. [x] 实现 INSERT/DELETE/REPLACE RETURNING，明确拒绝 UPDATE RETURNING 和多表 DELETE RETURNING。
5. [x] 接入 `LOCK IN SHARE MODE`，并拒绝没有经过版本矩阵验证的共享锁 NOWAIT/SKIP LOCKED 组合。
6. [x] 补集合运算、分页、JSON、正则、EXPLAIN、索引提示和安全边界的 MariaDB 单元测试。
7. [x] 接入 system-versioned table 的 SELECT 入口，并在 MariaDB 13.1.2 真实服务验证 `FOR SYSTEM_TIME ALL` 与绑定的 `AS OF` 查询。
8. [ ] 建立 MariaDB 10.6、11.4、11.8 版本矩阵。当前已完成 13.1.2，其他版本需要 `ORM_MARIADB_DSN` 指向实际服务后运行集成入口，不能用 MySQL 服务替代。

## 安全边界

- 数据值仍然只走占位符，MariaDB 不引入字符串拼接。
- 标识符、排序方向、函数和类型继续使用允许列表与逐段标识符校验。
- 版本差异只能让构建器返回明确错误或选择固定方言分支，不能静默降级成另一种语义。
- Oracle mode、system-versioned table 和 MariaDB 专项函数必须通过显式结构化 API，不能用普通字符串入口开启。

## 官方文档

- [MariaDB INSERT...RETURNING](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/inserting-loading-data/insertreturning)
- [MariaDB REPLACE...RETURNING](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/changing-deleting-data/replacereturning)
- [MariaDB DELETE](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/changing-deleting-data/delete)
- [MariaDB INSERT ON DUPLICATE KEY UPDATE](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/inserting-loading-data/insert-on-duplicate-key-update)
- [MariaDB Set Operations](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/set-operations)
- [MariaDB INTERSECT](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/set-operations/intersect)
- [MariaDB EXCEPT](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/set-operations/except)
- [MariaDB JOIN Syntax](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/joins/join-syntax)
- [MariaDB FOR UPDATE](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/for-update)
- [MariaDB SELECT ... OFFSET ... FETCH](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/select-offset-fetch)
- [MariaDB Common Table Expressions](https://mariadb.com/docs/server/reference/sql-statements/data-manipulation/selecting-data/common-table-expressions/with)
- [MySQL INSERT ON DUPLICATE KEY UPDATE](https://dev.mysql.com/doc/refman/8.4/en/insert-on-duplicate.html)
- [MySQL Set Operations](https://dev.mysql.com/doc/refman/8.4/en/set-operations.html)
- [MySQL Lateral Derived Tables](https://dev.mysql.com/doc/refman/8.4/en/lateral-derived-tables.html)
- [MySQL Locking Reads](https://dev.mysql.com/doc/refman/8.4/en/innodb-locking-reads.html)
