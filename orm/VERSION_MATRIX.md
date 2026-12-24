# ORM 数据库版本矩阵

本文记录 `orm/integration` 版本矩阵测试的运行方式和已验证环境。测试不会把
DSN 或密码写入日志，只记录驱动、方言和 `SELECT VERSION()` 的返回值。

## 运行方式

```sh
export ORM_MYSQL_DSN='...'
export ORM_POSTGRES_DSN='...'
export ORM_MARIADB_DSN='...'

# 可选的 MariaDB 历史版本服务
export ORM_MARIADB_DSN_106='...'
export ORM_MARIADB_DSN_114='...'
export ORM_MARIADB_DSN_118='...'
export ORM_MYSQL_DSN_80='...'
export ORM_MYSQL_DSN_84='...'
export ORM_POSTGRES_DSN_16='...'

(cd orm/integration && go test -race -count=1 -v .)

# MariaDB 路由副本摘除和回退演练
export ORM_MARIADB_DSN='...'
(cd orm/integration && go test -mod=readonly -run '^TestMariaDBRouterReplicaEjectionAndFallback$' -count=1 -v .)
```

Docker Engine 可用时，可以直接启动 MySQL 8.0、MySQL 8.4、PostgreSQL 14、
PostgreSQL 16、MariaDB 10.6、MariaDB 11.4 和 MariaDB 11.8 的矩阵服务。
Compose v2 使用 `docker compose` 命令：

```sh
docker compose -f orm/integration/docker-compose.matrix.yml up -d
export ORM_MYSQL_DSN_80='root:password@tcp(127.0.0.1:3308)/orm_test?charset=utf8mb4&parseTime=true'
export ORM_MYSQL_DSN_84='root:password@tcp(127.0.0.1:3309)/orm_test?charset=utf8mb4&parseTime=true'
export ORM_POSTGRES_DSN_14='host=127.0.0.1 port=55444 dbname=orm_test user=postgres password=password sslmode=disable'
export ORM_POSTGRES_DSN_16='host=127.0.0.1 port=55445 dbname=orm_test user=postgres password=password sslmode=disable'
export ORM_MARIADB_DSN_106='root:password@tcp(127.0.0.1:3310)/orm_test?charset=utf8mb4&parseTime=true'
export ORM_MARIADB_DSN_114='root:password@tcp(127.0.0.1:3311)/orm_test?charset=utf8mb4&parseTime=true'
export ORM_MARIADB_DSN_118='root:password@tcp(127.0.0.1:3312)/orm_test?charset=utf8mb4&parseTime=true'
(cd orm/integration && go test -race -count=1 -v -run 'TestDatabaseVersionMatrix|TestConnectionStability')
docker compose -f orm/integration/docker-compose.matrix.yml down -v
```

`ORM_MYSQL_DSN` 和 `ORM_POSTGRES_DSN` 是双库基础联测的必需配置。
MariaDB 以及三个历史版本入口是可选配置。配置后连接失败或能力检查失败会使测试失败，
未配置的可选目标会跳过。

## 当前已验证环境

| 目标 | 数据库版本 | database/sql 驱动 | ORM 方言 | 结果 |
|---|---|---|---|---|
| MySQL | 9.6.0 | go-sql-driver/mysql v1.9.3 | `mysql.Dialect` | 通过 |
| MySQL 8.0 | 8.0.46 | go-sql-driver/mysql v1.9.3 | `mysql.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| MySQL 8.4 | 8.4.13 | go-sql-driver/mysql v1.9.3 | `mysql.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| PostgreSQL | 19.0 | pgx/v5/stdlib v5.3.0 | `postgres.Dialect` | 通过 |
| PostgreSQL 14 | 14.25 | pgx/v5/stdlib v5.3.0 | `postgres.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| PostgreSQL 16 | 16.16 | pgx/v5/stdlib v5.3.0 | `postgres.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| MariaDB | 13.1.2-MariaDB | go-sql-driver/mysql v1.9.3 | `mariadb.Dialect` | 通过 |
| MariaDB 10.6 | 10.6.28 | go-sql-driver/mysql v1.9.3 | `mariadb.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| MariaDB 11.4 | 11.4.14 | go-sql-driver/mysql v1.9.3 | `mariadb.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |
| MariaDB 11.8 | 11.8.10 | go-sql-driver/mysql v1.9.3 | `mariadb.Dialect` | 通过，Ubuntu 24.04 ARM64 Docker |

## 真实读写分离故障演练矩阵

在 Ubuntu 24.04 ARM64 Docker 上为每个目标启动一个主库和两个只读副本。测试向主库写入
合成探针行，确认两个副本同步后停止副本 1，验证 Router 摘除副本 1、继续使用副本 2，
再启动副本 1，验证恢复探活成功后重新加入轮询。

| 目标 | 复制方式 | 结果 |
|---|---|---|
| MySQL 8.0.46 | GTID | 通过 |
| MySQL 8.4.13 | GTID | 通过 |
| PostgreSQL 14.25 | `pg_basebackup` 流复制 | 通过 |
| PostgreSQL 16.16 | `pg_basebackup` 流复制 | 通过 |
| MariaDB 10.6.28 | GTID | 通过 |
| MariaDB 11.4.14 | GTID | 通过 |
| MariaDB 11.8.10 | GTID | 通过 |

这组演练使用合成数据，不访问生产表。数据库容器和清理命令见
[ROUTING_FAILOVER.md](integration/ROUTING_FAILOVER.md)。

当前运行使用 Go 1.27.5，模块声明的最低 Go 版本为 1.24.4。

## 覆盖内容

- 连接和 `PingContext`
- 读取真实数据库版本
- 基础 SELECT 和参数绑定
- MariaDB `INTERSECT` 版本门槛
- MariaDB system-versioned SELECT 版本门槛
- 全量 ORM 集成测试和竞态测试
- 连接池重复查询、结果集关闭、取消查询和 `InUse` 归还检查
- 服务端终止单个后端连接后的连接池故障恢复，覆盖七个支持版本
- MariaDB 路由连接拒绝后的副本摘除、健康副本接管和失败探活回退

## Prepared 专项矩阵

`TestPreparedVersionMatrix` 使用 `ORM_MYSQL_DSN_80`、`ORM_MYSQL_DSN_84`、
`ORM_POSTGRES_DSN_14`、`ORM_POSTGRES_DSN_16`、`ORM_MARIADB_DSN_106`、
`ORM_MARIADB_DSN_114` 和 `ORM_MARIADB_DSN_118` 逐个执行自动缓存、显式
`Prepared`、事务 prepared、Reset、参数绑定和缓存容量检查。PostgreSQL 版本使用
`pgx` database/sql 驱动，MySQL 和 MariaDB 使用 `go-sql-driver/mysql`。

七个 Docker 目标已经真实验证。MySQL 8.0.46、8.4.13，PostgreSQL 14.25、16.16，
MariaDB 10.6.28、11.4.14、11.8.10 均通过自动缓存、恶意参数绑定、显式 prepared、
事务 prepared 和 Reset。专项测试使用 MySQL/MariaDB 的 `go-sql-driver/mysql`，
PostgreSQL 使用 `pgx` database/sql 驱动，并且 `-race` 复核通过。

`TestSyntheticFeatureVersionMatrix` 另外在上述七个版本逐个创建隔离的 users/orders
合成表，验证结构体读取、JOIN 聚合、EXISTS、Count、Pluck、事务回滚和恶意参数绑定。
七个目标均通过，测试不读取生产数据。

`TestAdvancedSQLVersionMatrix` 在七个版本继续验证 JSON 提取、JSON 存在判断、递归 CTE、
窗口函数、字符串聚合、ROLLUP、LATERAL、EXPLAIN 和参数绑定。PostgreSQL 14/16 额外
验证 DISTINCT ON、FILTER、GROUPING SETS、CUBE，PostgreSQL 16 执行真实 MERGE，
PostgreSQL 14 验证 MERGE 被版本能力拒绝。MySQL 8.0/8.4 验证索引提示和
`MAX_EXECUTION_TIME`，MariaDB 10.6/11.4/11.8 验证索引提示和不支持 LATERAL 的拒绝，
其他方言对 PostgreSQL 专属能力返回 `ErrUnsupportedClause`。

矩阵测试不会把旧版本能力静默降级为其他语法。版本不满足要求时，构建器必须返回
`ErrUnsupportedClause`。

## 当前环境限制

Homebrew 版本的 MySQL 8.x 和 PostgreSQL 16 在当前 macOS 环境仍有启动限制，已使用
Ubuntu 24.04 ARM64 Docker 完成真实验证。该虚拟机使用 Docker Engine 29.1.3 和
Docker Compose 2.40.3，容器端口映射为 MySQL 3308/3309、PostgreSQL 55444/55445。
由于 Docker Hub 在当前网络超时，Docker daemon 配置了可访问的镜像加速地址后再拉取
镜像。镜像加速配置属于运行环境设置，不写入 ORM 代码。

七个容器均通过健康检查。`go test -race -count=1 ./...` 在 MySQL 8.0 + PostgreSQL 14
以及 MySQL 8.4 + PostgreSQL 16 两组组合上均通过，版本矩阵和连接稳定性测试也均通过。
MariaDB 10.6、11.4、11.8 的兼容性和 system-versioned 测试均通过。

## 连接中断故障恢复矩阵

`TestConnectionFaultRecovery` 使用独立管理连接终止 ORM 池当前占用的一个后端连接，
随后通过同一个 ORM 池执行 `SELECT 1`，确认坏连接被丢弃并自动建立替代连接。MySQL 和
MariaDB 使用参数绑定的 `KILL CONNECTION`，PostgreSQL 使用参数绑定的
`pg_terminate_backend`。七个版本均真实通过，测试不修改业务表或持久化数据。

| 目标 | 版本 | 驱动 | 终止方式 | 恢复结果 |
|---|---|---|---|---|
| MySQL 8.0 | 8.0.46 | go-sql-driver/mysql | `KILL CONNECTION ?` | 通过，`InUse=0` |
| MySQL 8.4 | 8.4.13 | go-sql-driver/mysql | `KILL CONNECTION ?` | 通过，`InUse=0` |
| PostgreSQL 14 | 14.25 | pgx/v5/stdlib | `pg_terminate_backend($1)` | 通过，`InUse=0` |
| PostgreSQL 16 | 16.16 | pgx/v5/stdlib | `pg_terminate_backend($1)` | 通过，`InUse=0` |
| MariaDB 10.6 | 10.6.28 | go-sql-driver/mysql | `KILL CONNECTION ?` | 通过，`InUse=0` |
| MariaDB 11.4 | 11.4.14 | go-sql-driver/mysql | `KILL CONNECTION ?` | 通过，`InUse=0` |
| MariaDB 11.8 | 11.8.10 | go-sql-driver/mysql | `KILL CONNECTION ?` | 通过，`InUse=0` |

普通测试和 `-race` 测试均通过。MySQL/MariaDB 被终止连接由驱动报告为
`invalid connection`，PostgreSQL 报告 SQLSTATE `57P01`，两类错误都不会阻止连接池
恢复后继续执行查询。
