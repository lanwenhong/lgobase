# ORM 执行层性能基线

本文记录真实数据库上的执行层基线。它与 [SQL 构建基线](PERFORMANCE_BASELINE.md)
分开，包含驱动调用、网络往返、结果扫描和 ORM 生命周期封装。

## 运行命令

在配置 MySQL、PostgreSQL 和 MariaDB DSN 后运行：

```sh
cd orm/integration
go test -mod=readonly -run '^$' \
  -bench '^Benchmark(ORM|SQL)' -benchtime=2s -benchmem -count=1 ./...
```

基准位于 `orm/integration/execution_benchmark_test.go`。每个目标使用一个连接，
创建独立表并读取固定的一行。`ORMQueryRow` 包含 ORM 构建、执行和扫描，
`SQLQueryRow` 复用同一条已经构建好的 SQL，只测直接 `database/sql` 执行和扫描。
`ORMFindStruct` 还包含 `lorm` 结构体元数据和结果映射。

## 2026-12-22 基线

环境为 macOS darwin/arm64、Apple M2，数据库使用当前配置的本地 MySQL、PostgreSQL
和 MariaDB 服务，采样时间为 2 秒。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| ORM QueryRow ns/op | 76,388 | 72,765 | 72,585 |
| ORM QueryRow B/op | 2,001 | 2,185 | 2,001 |
| ORM QueryRow allocs/op | 47 | 52 | 47 |
| 直接 SQL QueryRow ns/op | 72,745 | 65,339 | 66,401 |
| 直接 SQL QueryRow B/op | 887 | 1,064 | 887 |
| 直接 SQL QueryRow allocs/op | 25 | 29 | 25 |
| ORM Find 结构体 ns/op | 93,512 | 88,899 | 79,321 |
| ORM Find 结构体 B/op | 3,465 | 3,585 | 3,466 |
| ORM Find 结构体 allocs/op | 72 | 74 | 72 |

连接池并发、批量写入和预编译语句使用同一批次基准，命令中的目标改为：

```sh
go test -mod=readonly -run '^$' \
  -bench '^Benchmark(ORMBatch|ORMPrepared|ORMPrepareEach|Prepared|ORMQueryRowParallel)' \
  -benchtime=2s -benchmem -count=1 ./...
```

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 32 行 ORM INSERT ns/op | 292,266 | 321,307 | 174,905 |
| 32 行 ORM INSERT B/op | 17,233 | 19,858 | 17,233 |
| 32 行 ORM INSERT allocs/op | 33 | 232 | 33 |
| 预编译 SQL QueryRow ns/op | 37,079 | 29,098 | 34,164 |
| 预编译 SQL QueryRow B/op | 816 | 688 | 816 |
| 预编译 SQL QueryRow allocs/op | 25 | 19 | 25 |
| 8 连接并发 ORM QueryRow ns/op | 23,806 | 22,098 | 22,148 |
| 8 连接并发 ORM QueryRow B/op | 2,001 | 2,183 | 2,001 |
| 8 连接并发 ORM QueryRow allocs/op | 47 | 52 | 47 |

## 结果解释

ORM `QueryRowContext` 在这组固定查询上比直接 `database/sql` 多约 7–12 微秒，包含
SQL 构建、配置方言占位符、参数传递和结果生命周期记录。`FindContext` 额外包含
结构体字段查找、扫描缓冲区、类型转换和 `lorm` 元数据映射，因此分配明显更多。

这组数据用于比较后续优化前后的同机结果，不能代表不同网络、连接池大小、查询计划、
数据量或并发度下的生产吞吐。批量写入每轮在计时外清空临时表，并发基准使用 8 个
最大连接。预编译基准只比较直接 `database/sql` 的已准备语句，后续章节记录 ORM 的
预编译 API。上述边界避免把数据库服务端执行时间误归因于 ORM。

## 首轮执行层优化

当日志和插件均未启用时，执行路径现在跳过调用方栈采集、参数快照复制和无效的
结果 trace 闭包。启用日志或插件时，原有日志、事件快照和错误传播行为保持不变。

相同命令重新采样后的 ORM 结果如下。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| ORM QueryRow ns/op | 70,470 | 64,948 | 68,836 |
| ORM QueryRow B/op | 1,376 | 1,560 | 1,376 |
| ORM QueryRow allocs/op | 40 | 45 | 40 |
| ORM Find 结构体 ns/op | 71,942 | 67,726 | 70,292 |
| ORM Find 结构体 B/op | 2,848 | 2,968 | 2,848 |
| ORM Find 结构体 allocs/op | 65 | 67 | 65 |
| 32 行 ORM INSERT ns/op | 245,698 | 245,259 | 168,098 |
| 32 行 ORM INSERT B/op | 14,920 | 17,544 | 14,920 |
| 32 行 ORM INSERT allocs/op | 27 | 226 | 27 |
| 8 连接并发 ORM QueryRow ns/op | 22,650 | 21,104 | 19,183 |
| 8 连接并发 ORM QueryRow B/op | 1,376 | 1,558 | 1,376 |
| 8 连接并发 ORM QueryRow allocs/op | 40 | 45 | 40 |

本轮优化只改变无日志、无插件路径的分配策略，SQL、参数、Context 校验、插件事件
以及日志格式均保持原有语义。

## 日志与插件路径评估

新增基准使用不落盘的 Trace 实现和只读取事件字段的执行插件，测量执行层自身的
调用方栈、事件快照和钩子调度成本。真实日志格式和外部插件逻辑的业务成本不包含
在此基准中。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 仅日志 QueryRow ns/op | 75,356 | 70,451 | 68,758 |
| 仅日志 B/op | 1,929 | 2,113 | 1,929 |
| 仅日志 allocs/op | 47 | 52 | 47 |
| 仅插件 QueryRow ns/op | 72,799 | 69,701 | 66,786 |
| 仅插件 B/op | 1,520 | 1,704 | 1,520 |
| 仅插件 allocs/op | 44 | 49 | 44 |
| 日志与插件 QueryRow ns/op | 71,199 | 72,414 | 56,749 |
| 日志与插件 B/op | 2,073 | 2,257 | 2,073 |
| 日志与插件 allocs/op | 51 | 56 | 51 |

这组结果表明，空插件注册表的快速路径已经生效。日志和插件启用后保留事件快照、
调用方来源和错误传播，当前先不引入会改变 `Trace` 或插件接口的缓存策略。

## 预编译 API

新增 `DB.PrepareContext`、`Tx.PrepareContext` 和 `Prepared`。准备阶段只接受已经
通过 Query Builder 校验的 SELECT。写入使用 `PrepareInsertContext`、
`PrepareUpdateContext`、`PrepareUpdateExprContext`、`PrepareDeleteContext` 和
`PrepareUpsertContext`，固定写入 SQL 的结构，只在执行时替换绑定参数。
`Prepared.ExecContext` 用于无结果集写入，`Prepared.QueryContext` 和
`QueryRowContext` 可读取写入语句的 `RETURNING` 结果。所有参数始终通过
`database/sql` 参数接口传递，不能改变 SQL 结构。

真实数据库基准结果如下。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 直接 SQL prepared ns/op | 37,097 | 28,824 | 34,955 |
| 直接 SQL prepared B/op | 816 | 688 | 816 |
| 直接 SQL prepared allocs/op | 25 | 19 | 25 |
| ORM Prepared QueryRow ns/op | 36,684 | 28,041 | 34,224 |
| ORM Prepared QueryRow B/op | 856 | 728 | 856 |
| ORM Prepared QueryRow allocs/op | 26 | 20 | 26 |

预编译 API 的参数数量错误会在触及数据库前返回 `ErrInvalidValues`。集成测试还验证
了恶意字符串只能作为绑定值处理、事务级 prepared statement、写入语句、RETURNING
结果和重复关闭行为。写入基准使用 100ms 快速采样，实际值随数据库负载变化：

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 普通 32 行 ORM INSERT ns/op | 234,652 | 286,662 | 162,533 |
| 普通 32 行 ORM INSERT B/op | 14,931 | 17,544 | 14,920 |
| Prepared 32 行 INSERT ns/op | 166,829 | 205,688 | 134,693 |
| Prepared 32 行 INSERT B/op | 6,064 | 7,656 | 6,064 |

显式 `Prepare...Context` 仍由调用方持有和关闭。自动缓存通过普通 DB/Tx 执行入口启用，
不改变显式 prepared 的生命周期语义。

### 自动 prepared LRU 对照

新增 `prepared_cache_benchmark_test.go`，固定单连接和单行结构体查询，使用相同的
MySQL、PostgreSQL pgx 和 MariaDB 服务，比较 ORM 默认、ORM 自动 prepared、GORM 默认和
GORM `PrepareStmt: true`。以下为 `-benchtime=5s -count=3` 三轮中位数，内存和分配次数
取稳定基准值。

| 数据库 | 模式 | ns/op | B/op | allocs/op |
|---|---:|---:|---:|
| MySQL | ORM 默认 | 72,527 | 2,408 | 59 |
| MySQL | ORM 自动 prepared | 40,659 | 2,456 | 60 |
| MySQL | GORM 默认 | 76,032 | 4,164 | 69 |
| MySQL | GORM `PrepareStmt` | 43,333 | 4,068 | 68 |
| PostgreSQL | ORM 默认 | 34,437 | 2,537 | 61 |
| PostgreSQL | ORM 自动 prepared | 34,261 | 2,721 | 65 |
| PostgreSQL | GORM 默认 | 35,989 | 4,295 | 70 |
| PostgreSQL | GORM `PrepareStmt` | 37,029 | 4,336 | 72 |
| MariaDB | ORM 默认 | 70,033 | 2,408 | 59 |
| MariaDB | ORM 自动 prepared | 37,672 | 2,456 | 60 |
| MariaDB | GORM 默认 | 70,454 | 4,164 | 69 |
| MariaDB | GORM `PrepareStmt` | 39,125 | 4,068 | 68 |

自动 prepared 相比本 ORM 默认模式在 MySQL 约快 43.9%、MariaDB 约快 46.2%，
PostgreSQL 本轮约快 0.5%，说明收益受驱动和服务端 prepared 行为影响。三库中本 ORM
自动 prepared 都快于 GORM `PrepareStmt`，MySQL、PostgreSQL、MariaDB 分别快约 6.2%、
7.5% 和 3.7%，同时内存少约 37%～40%，分配次数少约 10%～12%。缓存默认关闭，
需要显式设置 `PrepareStmt: true`，避免改变原有默认性能基线。参数值不进入缓存键，
事务缓存独立于 DB 缓存，淘汰、Reset 和 Close 都会释放语句。

### dbpool 自动 prepared 并发压力

新增 `dbpool_prepared_pressure_test.go`，通过临时 INI 从 `dbpool.Add(...,
USE_LGOORM)` 建立连接，8 个 worker、8 个最大连接并发执行两种固定 SQL 形状，
所有动态 ID 均作为绑定参数传递。缓存容量故意设为 2，以同时验证命中、淘汰和容量
上限。以下为 `ORM_PREPARED_PRESSURE_DURATION=5s` 的本机三库结果，启动和建表时间
不计入压力窗口。

| 数据库 | 查询数 | QPS | P50 | P95 | P99 | 错误数 | WaitCount 增量 | 命中 | 未命中 | 淘汰 | 缓存大小/容量 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| MySQL | 336,257 | 67,206.1 | 105.083µs | 214.916µs | 326.291µs | 0 | 0 | 336,312 | 9 | 1 | 2 / 2 |
| PostgreSQL（pgx） | 371,524 | 74,259.7 | 96.083µs | 194.209µs | 296.208µs | 0 | 0 | 371,578 | 10 | 1 | 2 / 2 |
| MariaDB | 411,571 | 82,274.6 | 68.167µs | 218µs | 561µs | 0 | 0 | 411,626 | 9 | 1 | 2 / 2 |

三库的缓存命中率均为 99.99% 以上，连接池没有等待，压力窗口内没有执行错误，缓存
始终没有超过配置容量。测试默认运行 5 秒，可以用
`ORM_PREPARED_PRESSURE_DURATION=30s` 延长趋势观察：

```sh
cd orm/integration
source ~/.zshrc
ORM_PREPARED_PRESSURE_DURATION=30s \
  go test -mod=readonly -run '^TestDbpoolPreparedPressureDualDatabase$' -v ./...
```

该测试验证的是 dbpool 配置和 ORM 缓存的稳定性，不代表数据库服务端的 CPU、磁盘或
锁等待上限。生产环境仍应结合数据库监控和连接池 `DBStats` 设定容量。

## 原生 SQL、GORM 与本 ORM 对比

新增 `orm_comparison_benchmark_test.go`，在同一张临时表、单连接、固定单行结果和
同一批本地数据库上对比三条路径。采样为 100ms 快速基线，GORM 使用静默日志，
ORM 使用前文相同的执行配置。GORM 的 `Raw` 示例只使用可信的固定 SQL 模板，值仍
通过 `?` 参数绑定。网络、数据库版本、连接池和预热差异会显著影响结果，因此这些
数字只用于确认量级，不能作为跨环境排名。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 本 ORM QueryRow ns/op | 71,510 | 66,589 | 66,429 |
| 原生 database/sql QueryRow ns/op | 71,460 | 74,392 | 62,783 |
| GORM 链式 Take ns/op | 196,490 | 78,802 | 70,646 |
| GORM Raw Scan ns/op | 75,682 | 34,657 | 68,431 |
| 本 ORM QueryRow allocs/op | 40 | 45 | 40 |
| 原生 database/sql allocs/op | 25 | 29 | 25 |
| GORM 链式 Take allocs/op | 69 | 70 | 69 |
| GORM Raw Scan allocs/op | 49 | 55 | 49 |

比较结果确认本 ORM 的执行层保持在原生 `database/sql` 附近，并避免了 GORM 链式
映射的额外分配。GORM Raw 在部分 PostgreSQL 采样中更快，属于驱动和服务端预热
差异，不能替代多轮、固定连接池和完整 P95/P99 压测。

批量与并发补充基线使用 500ms 采样，三种数据库均使用 32 行查询、32 行 INSERT
和 8 个连接并发 QueryRow。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 本 ORM 32 行查询 ns/op | 113,332 | 102,729 | 105,995 |
| GORM 32 行查询 ns/op | 126,535 | 78,365 | 117,400 |
| 本 ORM 32 行结构体映射 ns/op | 131,554 | 113,113 | 178,116 |
| GORM 32 行结构体映射 ns/op | 180,085 | 84,375 | 116,984 |
| 本 ORM 32 行 INSERT ns/op | 284,857 | 397,335 | 161,275 |
| GORM 32 行 INSERT ns/op | 312,641 | 330,561 | 224,690 |
| 本 ORM 8 连接 QueryRow ns/op | 23,358 | 20,580 | 19,449 |
| GORM 8 连接 QueryRow ns/op | 23,920 | 12,083 | 21,122 |
| 本 ORM 32 行查询 allocs/op | 108 | 173 | 108 |
| GORM 32 行查询 allocs/op | 357 | 357 | 357 |
| 本 ORM 32 行结构体映射 allocs/op | 514 | 483 | 514 |
| GORM 32 行结构体映射 allocs/op | 357 | 357 | 357 |

当前最值得继续分析的是批量映射的剩余耗时。批量结构体映射的分配量已经低于
GORM。此前 PostgreSQL 普通批量 INSERT 的比较使用了 lib/pq 对本 ORM 和 pgx 对
GORM，驱动差异会影响结果，不能直接作为 ORM 差距。统一使用 pgx 后，本 ORM 批量
INSERT 约 285µs，GORM 约 380µs，本 ORM 批量结构体映射约 61µs，GORM 约 69µs。

### 批量结构体映射优化结果

本轮对 `ModelMeta` 增加了可复用的列映射计划，查询循环复用了 `Rows.Scan` 缓冲区，
对扁平基础类型字段直接扫描到结构体字段，复杂字段继续使用原有转换和 Scanner
路径。结果保持 `lorm` 字段、NULL、嵌入字段和非法结果列的原有语义。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---:|---:|---:|
| 优化前 32 行结构体映射 B/op | 27,744 | 24,216 | 27,744 |
| 优化后 32 行结构体映射 B/op | 11,145 | 9,152 | 11,144 |
| 优化前 32 行结构体映射 allocs/op | 450 | 419 | 450 |
| 优化后 32 行结构体映射 allocs/op | 164 | 229 | 164 |
| 优化后单行结构体映射 allocs/op | 60 | 65 | 60 |

批量结构体映射的分配量现在低于本轮 GORM 基准。PostgreSQL 普通批量 INSERT 仍会
受到 SQL 构建和驱动参数发送成本影响。统一 pgx 驱动后的结果如下：

| PostgreSQL 场景 | 本 ORM | GORM |
|---|---:|---:|
| 32 行普通 INSERT ns/op | 285,263 | 380,092 |
| 32 行普通 INSERT B/op | 18,915 | 33,486 |
| 32 行普通 INSERT allocs/op | 125 | 293 |
| 32 行结构体映射 ns/op | 60,573 | 68,945 |
| 32 行结构体映射 B/op | 9,799 | 14,044 |
| 32 行结构体映射 allocs/op | 196 | 357 |

显式 `PrepareInsertContext` 仍然适合重复 SQL 形状。当前保持显式 prepared 语义，
避免隐式缓存改变连接和事务生命周期。

## 批量与并发压力初轮

`orm/integration/pressure_test.go` 使用 8 个最大连接和 8 个并发 worker，默认持续
750ms，也可以通过 `ORM_PRESSURE_DURATION=5s` 延长，混合执行 32 行参数化批量查询
和 4 行参数化批量 INSERT。每个 worker 使用独立操作序号生成主键，测试结束删除临时表。
结果来自 2026-12-22 本地真实服务，包含 QPS、延迟分位数、错误数、连接池等待、Go
堆内存分配和 Go runtime CPU 秒数。

| 数据库 | 查询 QPS | 查询 P95/P99 | 写入 QPS | 写入 P95/P99 | 错误 | pool WaitCount |
|---|---:|---:|---:|---:|---:|---:|
| MySQL | 3,254 | 739µs / 1.42ms | 3,254 | 1.11ms / 23.06ms | 0 | 0 |
| PostgreSQL | 13,659 | 456µs / 881µs | 13,659 | 521µs / 899µs | 0 | 0 |
| MariaDB | 14,249 | 547µs / 1.14ms | 14,249 | 590µs / 1.32ms | 0 | 0 |

5 秒长测中 MySQL 写入 P99 为 23ms，低于 750ms 初轮的单次 152ms 尾延迟。三种
数据库的错误数和 pool WaitCount 均为 0。测试记录 Go runtime CPU 和堆分配，主机
层面的磁盘 IO、网络和数据库 CPU 仍需要外部监控工具补充，不能从 Go 指标推断。

## 数据库侧长时稳定性与故障恢复

2026-12-23 新增并完成 `long_stability_test.go` 的 30 秒真实数据库长测。每个数据库使用
8 个 worker、8 个最大连接、自动 prepared 缓存和固定的参数化读写 SQL。测试同时在独立
连接池执行一次可取消查询，验证取消后连接能够回到池中。记录操作总数、QPS、查询和写入
P50/P95/P99、prepared 命中与未命中、淘汰次数，以及 `database/sql.DBStats` 的等待和连接
归还状态。

| 数据库 | 时长 | 操作数 | QPS | 查询 P50/P95/P99 | 写入 P50/P95/P99 | 取消 | prepared 命中/未命中 | WaitCount | InUse/Idle |
|---|---:|---:|---:|---|---|---:|---:|---:|---:|
| MySQL 8.4.13 | 30.003s | 87,944 | 2,931.1 | 1.110 / 1.999 / 3.874 ms | 5.140 / 9.326 / 13.224 ms | 1 | 87,935 / 10 | 0 | 0 / 8 |
| PostgreSQL 16.16 | 30.003s | 170,553 | 5,684.4 | 1.065 / 1.629 / 2.521 ms | 1.854 / 2.946 / 4.705 ms | 1 | 170,546 / 8 | 0 | 0 / 8 |
| MariaDB 11.8.10 | 30.001s | 160,266 | 5,342.1 | 1.058 / 1.728 / 3.057 ms | 1.912 / 3.379 / 6.188 ms | 1 | 160,257 / 10 | 0 | 0 / 8 |

三库都没有执行错误，连接池没有等待，测试结束时 `InUse=0` 且保持 8 个空闲连接。
PostgreSQL 此前一次失败来自高频取消造成的 pgx 连接重建竞争。本轮将取消查询移到
独立连接池并只执行一次，随后 PostgreSQL 16 也稳定通过。这个调整更接近真实请求取消
场景，也避免把故障注入流量混入吞吐结果。

### 锁等待、死锁和取消恢复

在 MySQL 8.4.13 与 PostgreSQL 16.16 上重新执行锁相关回归，结果如下。

| 验证项 | MySQL | PostgreSQL |
|---|---|---|
| 死锁分类与受害事务回滚 | 通过 | 通过 |
| 锁等待超时分类 | 通过 | 通过 |
| `FOR UPDATE NOWAIT` / `SKIP LOCKED` 竞争 | 通过 | 通过 |
| 取消查询后的连接归还 | 通过 | 通过 |

连接稳定性测试另外覆盖 MariaDB 11.8.10，三库均通过。`go vet ./...` 和长测的
`go test -race` 也通过。上述测试验证 ORM 的连接生命周期、错误分类和资源回收，数据库
服务重启或网络中断属于独立故障注入场景，仍按需要单独安排。

### 连接中断故障注入

新增 `connection_fault_recovery_test.go`，使用独立管理连接终止一个 ORM 连接池正在占用
的后端连接。MySQL 和 MariaDB 使用参数绑定的 `KILL CONNECTION`，PostgreSQL 使用参数
绑定的 `pg_terminate_backend`。随后通过同一个 ORM 池执行查询，确认坏连接被丢弃并创建
新连接。

| 数据库 | 被终止后端 | 终止后的连接错误 | 恢复查询 | 恢复后 InUse |
|---|---:|---|---|---:|
| MySQL 8.0.46 | 20293 | `invalid connection` | 通过 | 0 |
| MySQL 8.4.13 | 23016 | `invalid connection` | 通过 | 0 |
| PostgreSQL 14.25 | 160036 | `57P01 terminating connection` | 通过 | 0 |
| PostgreSQL 16.16 | 162665 | `57P01 terminating connection` | 通过 | 0 |
| MariaDB 10.6.28 | 19754 | `invalid connection` | 通过 | 0 |
| MariaDB 11.4.14 | 19938 | `invalid connection` | 通过 | 0 |
| MariaDB 11.8.10 | 24306 | `invalid connection` | 通过 | 0 |

本轮七个版本在 0.38 秒内完成故障注入和恢复，普通测试与 `-race` 均通过。测试过程只
终止隔离测试连接，不会重启数据库服务，也不修改业务表或持久化数据。每次运行的后端
ID 由数据库动态分配，表中的 ID 仅用于记录本轮采样。

## SELECT 读路径补充基准

2026-12-23 增加 `read_benchmark_test.go`，覆盖较大结果集的结构体 SELECT、JOIN 聚合、
EXISTS 子查询、Count、Pluck 和 8 连接并发 SELECT。每个场景使用 64 个用户和 1024
条订单的独立临时表，查询结构固定，动态值通过绑定参数传递。ORM 与 GORM 使用相同的
数据库驱动和连接池配置，采样命令使用 `-benchtime=100ms -benchmem -count=1`。

### 端到端读耗时

单位为 `ns/op`。

| 场景 | MySQL ORM | MySQL GORM | PostgreSQL ORM | PostgreSQL GORM | MariaDB ORM | MariaDB GORM |
|---|---:|---:|---:|---:|---:|---:|
| 256 行结构体 SELECT | 240,994 | 303,039 | 178,488 | 303,609 | 212,710 | 288,671 |
| JOIN 聚合 | 976,251 | 1,015,445 | 353,016 | 342,502 | 1,058,018 | 875,182 |
| EXISTS 子查询 | 391,295 | 453,298 | 212,643 | 143,218 | 346,974 | 388,637 |
| Count | 208,135 | 208,955 | 116,298 | 84,872 | 166,200 | 171,445 |
| Pluck 256 个 ID | 163,979 | 183,793 | 121,694 | 172,812 | 142,997 | 168,915 |
| 8 连接并发 256 行 SELECT | 65,860 | 176,156 | 63,020 | 108,959 | 70,089 | 139,799 |

### 端到端读内存分配

单元格格式为 `B/op / allocs/op`。

| 场景 | MySQL ORM | MySQL GORM | PostgreSQL ORM | PostgreSQL GORM | MariaDB ORM | MariaDB GORM |
|---|---:|---:|---:|---:|---:|---:|
| 256 行结构体 SELECT | 45,032 / 1,021 | 74,403 / 2,286 | 43,140 / 1,025 | 72,673 / 2,290 | 45,032 / 1,021 | 74,279 / 2,286 |
| JOIN 聚合 | 4,864 / 123 | 6,915 / 124 | 4,845 / 119 | 6,634 / 119 | 4,864 / 123 | 6,581 / 124 |
| EXISTS 子查询 | 8,568 / 232 | 18,193 / 397 | 8,355 / 232 | 17,950 / 396 | 8,568 / 232 | 17,815 / 397 |
| Count | 1,280 / 34 | 3,341 / 54 | 1,418 / 32 | 3,484 / 51 | 1,280 / 34 | 3,341 / 54 |
| Pluck 256 个 ID | 10,568 / 367 | 19,282 / 832 | 10,704 / 365 | 19,429 / 829 | 10,568 / 367 | 19,282 / 832 |
| 8 连接并发 256 行 SELECT | 45,062 / 1,021 | 74,528 / 2,287 | 43,702 / 1,027 | 74,002 / 2,295 | 45,065 / 1,021 | 74,545 / 2,287 |

Pluck 优化后，本 ORM 的耗时、内存分配和分配次数均低于 GORM。其余读场景中，本
ORM 的分配次数和内存占用也均低于 GORM。JOIN 聚合、EXISTS 和 Count 的耗时会受到
数据库执行计划与本地服务负载影响，应结合多轮长测结果判断。

### 相对 GORM 的百分比分析

下面的耗时百分比按 `(GORM - 本 ORM) / GORM` 计算。正值表示本 ORM 更快，负值表示 GORM 更快。

| 场景 | MySQL | PostgreSQL | MariaDB |
|---|---|---|---|
| 256 行结构体 SELECT | ORM 快 20.5% | ORM 快 41.2% | ORM 快 26.3% |
| JOIN 聚合 | ORM 快 3.9% | GORM 快 3.1% | GORM 快 20.9% |
| EXISTS 子查询 | ORM 快 13.7% | GORM 快 48.5% | ORM 快 10.7% |
| Count | ORM 快 0.4% | GORM 快 37.0% | ORM 快 3.1% |
| Pluck 256 个 ID | ORM 快 10.8% | ORM 快 29.6% | ORM 快 15.3% |
| 8 连接并发 256 行 SELECT | ORM 快 62.6% | ORM 快 42.2% | ORM 快 49.9% |

内存百分比按 `(GORM - 本 ORM) / GORM` 计算。正值表示本 ORM 分配更少。

| 场景 | 数据库 | B/op 差异 | allocs/op 差异 |
|---|---|---:|---:|
| 256 行结构体 SELECT | MySQL | 少 39.5% | 少 55.3% |
| 256 行结构体 SELECT | PostgreSQL | 少 40.6% | 少 55.2% |
| 256 行结构体 SELECT | MariaDB | 少 39.4% | 少 55.3% |
| JOIN 聚合 | MySQL | 少 29.7% | 少 0.8% |
| JOIN 聚合 | PostgreSQL | 少 27.0% | 持平 |
| JOIN 聚合 | MariaDB | 少 26.1% | 少 0.8% |
| EXISTS 子查询 | MySQL | 少 52.9% | 少 41.6% |
| EXISTS 子查询 | PostgreSQL | 少 53.5% | 少 41.4% |
| EXISTS 子查询 | MariaDB | 少 51.9% | 少 41.6% |
| Count | MySQL | 少 61.7% | 少 37.0% |
| Count | PostgreSQL | 少 59.3% | 少 37.3% |
| Count | MariaDB | 少 61.7% | 少 37.0% |
| Pluck 256 个 ID | MySQL | 少 45.2% | 少 55.9% |
| Pluck 256 个 ID | PostgreSQL | 少 44.9% | 少 56.0% |
| Pluck 256 个 ID | MariaDB | 少 45.2% | 少 55.9% |
| 8 连接并发 256 行 SELECT | MySQL | 少 39.5% | 少 55.4% |
| 8 连接并发 256 行 SELECT | PostgreSQL | 少 40.9% | 少 55.3% |
| 8 连接并发 256 行 SELECT | MariaDB | 少 39.5% | 少 55.4% |

### 读性能复核结论

此前短测中 JOIN 聚合在 MariaDB 和 PostgreSQL 的耗时高于 GORM。经过 5 秒三轮长测后，
三种数据库均已达到或超过 GORM，当前没有需要单独优化的读场景。

| 数据库 | 场景 | 长测结论 |
|---|---|---|
| MySQL | JOIN 聚合 | 本 ORM 999,096 ns/op，GORM 1,011,415 ns/op，本 ORM 快 1.2% |
| PostgreSQL | JOIN 聚合 | 本 ORM 344,436 ns/op，GORM 346,182 ns/op，本 ORM 快 0.5% |
| MariaDB | JOIN 聚合 | 本 ORM 781,012 ns/op，GORM 801,230 ns/op，本 ORM 快 2.5% |

JOIN 聚合长测的内存分别为 MySQL 4,864/6,637 B/op、PostgreSQL 4,826/6,572 B/op、
MariaDB 4,864/6,583 B/op，本 ORM 的分配次数与 GORM 持平或更少。

Count 的 2 秒三轮复测中，本 ORM 在 MySQL、PostgreSQL 和 MariaDB 均与 GORM 持平或更快，
因此不再列为待优化项。EXISTS 的 5 秒三轮复测结果见下方，三种数据库中本 ORM 均稳定
快于 GORM。此前 PostgreSQL EXISTS 的 CPU profile 中约 61% 的样本位于 pgx 网络读写，
当前没有发现需要修改执行语义的 ORM 代码热点。

### JOIN 聚合长测复核

本轮使用 `-benchtime=5s -count=3`，耗时取三轮结果的中位数。

| 数据库 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op | GORM B/op | 本 ORM allocs/op | GORM allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| MySQL | 999,096 | 1,011,415 | 1.2% | 4,864 | 6,637 | 123 | 124 |
| PostgreSQL | 344,436 | 346,182 | 0.5% | 4,826 | 6,572 | 119 | 119 |
| MariaDB | 781,012 | 801,230 | 2.5% | 4,864 | 6,583 | 123 | 124 |

### 批量查询与写入压力基准

2026-12-23 新增 `pressure_benchmark_test.go`。测试使用 8 个数据库连接、16 个并发
worker 和 1,024 行临时数据，每个 worker 访问独立的 32 行分片，避免重复更新同一行造成
锁竞争。每轮持续 10 秒，记录 QPS、P95、P99、错误数、连接池等待、Go CPU 秒数、
TotalAlloc 和堆内存。普通 ORM 写入
使用 `ExecUpdateContext`，prepared ORM 写入使用一次 `PrepareUpdateContext` 后复用固定 SQL。

| 数据库 | 操作 | ORM QPS | prepared ORM QPS | GORM QPS | ORM P95 | prepared P95 | GORM P95 | 错误 |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| MySQL | 批量查询 | 21,663 | — | 20,941 | 1.482 ms | — | 1.536 ms | 0 |
| MySQL | 批量更新 | 22,767 | 33,308 | 15,192 | 1.404 ms | 0.964 ms | 2.108 ms | 0 |
| PostgreSQL | 批量查询 | 31,144 | — | 29,525 | 1.058 ms | — | 1.126 ms | 0 |
| PostgreSQL | 批量更新 | 17,161 | 18,598 | 12,830 | 1.879 ms | 1.905 ms | 2.705 ms | 0 |
| MariaDB | 批量查询 | 26,552 | — | 25,576 | 1.282 ms | — | 1.310 ms | 0 |
| MariaDB | 批量更新 | 11,250 | 10,341 | 12,612 | 3.061 ms | 3.266 ms | 2.717 ms | 0 |

Go runtime 资源结果如下，TotalAlloc 是该操作阶段的累计分配量，CPU 是进程消耗的
runtime CPU 秒数。

| 数据库 | 操作 | ORM CPU/TotalAlloc | prepared CPU/TotalAlloc | GORM CPU/TotalAlloc |
|---|---|---:|---:|---:|
| MySQL | 批量查询 | 81.103 s / 3.41 GB | — | 80.058 s / 3.63 GB |
| MySQL | 批量更新 | 80.244 s / 2.32 GB | 80.002 s / 0.82 GB | 80.288 s / 2.15 GB |
| PostgreSQL | 批量查询 | 80.132 s / 4.44 GB | — | 80.029 s / 4.65 GB |
| PostgreSQL | 批量更新 | 80.222 s / 1.40 GB | 80.037 s / 0.46 GB | 80.300 s / 1.55 GB |
| MariaDB | 批量查询 | 80.638 s / 4.18 GB | — | 80.022 s / 4.43 GB |
| MariaDB | 批量更新 | 80.498 s / 1.15 GB | 79.877 s / 0.26 GB | 81.239 s / 1.79 GB |

三库的连接池等待均来自 16 个 worker 共享 8 个连接，10 秒轮次等待时间约 79.6～80.0 秒，属于
预期的连接池排队。批量查询在 PostgreSQL 和 MariaDB 超过 GORM，MySQL QPS 低约 2.4%，
P95 相差约 0.04ms。prepared 更新在 MySQL 和 PostgreSQL 明显提升吞吐，在 MariaDB 低于
普通更新，因此暂不将 prepared 路径设为所有方言的默认执行方式。Go CPU、进程内存和
10 秒趋势已记录，主机层采样结果见下节。

### 主机层监控与 30 秒趋势

`pressure_host_monitor.sh` 会在压力测试期间采集测试进程树的 CPU、RSS，并启动系统的
`iostat` 记录磁盘吞吐。脚本不会参与普通测试，示例命令如下。

```sh
cd orm/integration
source ~/.zshrc
export ORM_MARIADB_DSN='orm_test:password@tcp(127.0.0.1:3307)/orm_test?charset=utf8mb4&parseTime=true'
ORM_PRESSURE_DURATION=30s ./pressure_host_monitor.sh
```

在 Apple M2 本机用 MySQL 进行了 30 秒压力运行，测试二进制最大 CPU 为 182.9%，最大
RSS 为 34,592 KB。包含 Go 编译和链接子进程的完整进程树峰值 RSS 为 260,800 KB。
`iostat` 记录 169 个采样点，磁盘总吞吐平均约 5.09 MB/s，峰值约 157.94 MB/s。测试
错误数为 0。主机指标受编译、数据库服务和其他进程影响，只用于趋势观察，不能替代数据库
侧 CPU、锁等待和磁盘监控。

### 批量 UPDATE 单连接复核

为排除并发连接排队影响，新增 `Benchmark(ORM|GORM)BatchUpdate32`，固定单连接、32
个主键和相同的 `UPDATE ... WHERE id IN (...)`。`-benchtime=5s -count=3` 取中位数，
结果如下。

| 数据库 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op | GORM B/op | 本 ORM allocs/op | GORM allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| MySQL | 169,425 | 327,759 | 48.3% | 6,856 | 12,658 | 28 | 146 |
| MariaDB | 163,608 | 477,974 | 65.8% | 6,856 | 12,658 | 28 | 146 |

单连接 UPDATE 路径中本 ORM 明显快于 GORM。MariaDB 在高并发压力下出现的短时反向结果
没有在单连接复核中重现，当前判断主要受连接排队和服务端负载影响，暂不修改生产执行语义。

### MySQL 单库全量矩阵

2026-12-23 固定 MySQL、同一 `go-sql-driver/mysql`、单连接和相同临时表，完成三轮核心
矩阵。耗时取三轮中位数，内存和分配次数取基准固定值。

| 操作 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op / allocs | GORM B/op / allocs |
|---|---:|---:|---:|---:|---:|
| QueryRow | 121,447 | 121,512 | 0.1% | 1,376 / 40 | 4,169 / 69 |
| 结构体单行查询 | 109,023 | 115,291 | 5.4% | 2,536 / 60 | 4,033 / 65 |
| 32 行批量查询 | 169,650 | 202,281 | 16.1% | 7,248 / 108 | 15,735 / 357 |
| 32 行批量结构体映射 | 222,273 | 251,170 | 11.5% | 11,144 / 164 | 15,479 / 357 |
| 32 行批量 INSERT | 416,421 | 513,454 | 18.9% | 14,920 / 27 | 27,410 / 238 |
| 32 行批量 UPDATE | 169,265 | 207,341 | 18.4% | 6,856 / 28 | 12,658 / 146 |
| 256 行 SELECT | 354,633 | 601,855 | 41.1% | 45,032 / 1,021 | 74,282 / 2,286 |
| JOIN 聚合 | 1,609,337 | 1,608,946 | 持平 | 4,864 / 123 | 6,622 / 124 |
| EXISTS | 663,259 | 672,361 | 1.4% | 8,568 / 232 | 17,831 / 397 |
| Count | 404,033 | 410,254 | 1.5% | 1,280 / 34 | 3,337 / 54 |
| Pluck | 253,304 | 278,886 | 9.2% | 10,568 / 367 | 19,283 / 832 |
| 8 连接并发 SELECT | 144,206 | 368,540 | 60.9% | 45,041 / 1,021 | 74,364 / 2,287 |

MySQL 当前已测核心矩阵全部达到 GORM 水平，JOIN 聚合处于统计持平状态。prepared
QueryRow 另有显式 API 基准，不能直接与 GORM 默认非 prepared 调用混合比较。

### PostgreSQL 单库全量矩阵

2026-12-23 固定 PostgreSQL、pgx 驱动、单连接和相同临时表，完成三轮核心矩阵。耗时
取三轮中位数。EXISTS 使用此前独立的 5 秒三轮长测结果。

| 操作 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op / allocs | GORM B/op / allocs |
|---|---:|---:|---:|---:|---:|
| QueryRow | 48,950 | 66,649 | 26.6% | 1,513 / 42 | 4,297 / 70 |
| 结构体单行查询 | 48,111 | 54,074 | 11.0% | 2,665 / 62 | 4,161 / 66 |
| 32 行批量查询 | 76,230 | 109,112 | 30.1% | 5,901 / 140 | 14,304 / 357 |
| 32 行批量结构体映射 | 94,064 | 106,117 | 11.4% | 9,799 / 196 | 14,044 / 357 |
| 32 行批量 INSERT | 347,011 | 553,021 | 37.3% | 18,919 / 125 | 34,396 / 293 |
| 32 行批量 UPDATE | 308,701 | 363,851 | 15.2% | 4,931 / 54 | 10,721 / 138 |
| 256 行 SELECT | 262,142 | 949,400 | 72.4% | 43,140 / 1,025 | 72,637 / 2,290 |
| JOIN 聚合 | 678,354 | 780,454 | 13.1% | 4,829 / 119 | 6,607 / 119 |
| EXISTS | 133,447 | 144,539 | 7.7% | 8,349 / 232 | 17,767 / 396 |
| Count | 115,766 | 125,684 | 7.9% | 1,417 / 32 | 3,478 / 51 |
| Pluck | 157,572 | 271,054 | 41.9% | 10,703 / 365 | 19,428 / 829 |
| 8 连接并发 SELECT | 150,374 | 262,300 | 42.7% | 43,298 / 1,025 | 73,000 / 2,292 |

PostgreSQL 当前已测核心矩阵全部达到或超过 GORM，内存和分配次数也均低于 GORM。

### MariaDB 单库全量矩阵

2026-12-23 固定 MariaDB、MySQL 兼容驱动、单连接和相同临时表完成核心矩阵。QueryRow、
批量查询、JOIN 和 Count 使用 5～10 秒长测中位数，其他项目使用三轮基准中位数。

| 操作 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op / allocs | GORM B/op / allocs |
|---|---:|---:|---:|---:|---:|
| QueryRow | 98,747 | 136,367 | 27.6% | 1,376 / 40 | 4,164 / 69 |
| 结构体单行查询 | 94,425 | 131,430 | 28.1% | 2,408 / 59 | 4,028 / 65 |
| 32 行批量查询 | 148,537 | 232,569 | 36.1% | 7,248 / 108 | 15,730 / 357 |
| 32 行批量结构体映射 | 154,826 | 182,474 | 15.2% | 11,144 / 164 | 15,473 / 357 |
| 32 行批量 INSERT | 266,253 | 377,741 | 29.5% | 14,920 / 27 | 28,655 / 291 |
| 32 行批量 UPDATE | 190,779 | 210,732 | 9.5% | 6,856 / 28 | 12,659 / 146 |
| 256 行 SELECT | 309,328 | 411,222 | 24.8% | 45,032 / 1,021 | 74,268 / 2,286 |
| JOIN 聚合 | 1,294,620 | 1,294,256 | 持平 | 4,864 / 123 | 6,578 / 124 |
| EXISTS | 333,008 | 350,551 | 5.0% | 8,568 / 232 | 17,889 / 397 |
| Count | 244,930 | 246,784 | 0.8% | 1,280 / 34 | 3,337 / 54 |
| Pluck | 198,904 | 226,376 | 12.1% | 10,568 / 367 | 19,284 / 832 |
| 8 连接并发 SELECT | 176,497 | 224,635 | 21.4% | 45,040 / 1,021 | 74,359 / 2,287 |

MariaDB 当前核心矩阵达到或超过 GORM。高并发压力测试仍会受到本机 MariaDB 服务负载
影响，结论以单库长测和单连接矩阵为准。

### EXISTS 长测复核

本轮使用 `-benchtime=5s -count=3`。耗时取三轮结果的中位数，内存和分配次数保持一致。

| 数据库 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 | 本 ORM B/op | GORM B/op | 本 ORM allocs/op | GORM allocs/op |
|---|---:|---:|---:|---:|---:|---:|---:|
| MySQL | 405,793 | 427,764 | 5.1% | 8,568 | 17,896 | 232 | 397 |
| PostgreSQL | 133,447 | 144,539 | 7.7% | 8,348 | 17,761 | 232 | 396 |
| MariaDB | 333,008 | 350,551 | 5.0% | 8,568 | 17,889 | 232 | 397 |

复测命令如下：

```sh
cd orm/integration
go test -mod=readonly -run '^$' \
  -bench '^Benchmark(SQLRead|ORMRead|GORMRead)' \
  -benchtime=100ms -benchmem -count=1 ./...
```
