# ORM 性能基线

本文记录 SQL 构建阶段的初始基线。基准只调用 `BuildSelect` 或
`BuildInsert`，不连接数据库，不包含网络、驱动和结果映射耗时。后续优化必须
在相同命令和场景下重新采样，并先通过正确性与安全回归。

## 运行环境

- 日期：2026-12-22
- 平台：macOS darwin/arm64
- CPU：Apple M2
- Go：1.27.5
- 方言：MySQL、PostgreSQL
- 采样：每个场景 3 轮，`-benchtime=1s -benchmem`

## 运行命令

```sh
GOCACHE=/tmp/lgobase-benchmark-cache \
  go test -run '^$' -bench '^BenchmarkBuild' \
  -benchtime=1s -benchmem -count=3 ./orm/internal/builder
```

## 结果范围

| 场景 | MySQL ns/op | PostgreSQL ns/op | MySQL B/op | PostgreSQL B/op | MySQL allocs/op | PostgreSQL allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| 单表查询 | 848–885 | 944–975 | 792 | 808 | 33 | 37 |
| JOIN 聚合 | 1901–2127 | 1953–2132 | 1600 | 1616 | 67 | 69 |
| 嵌套子查询 | 1218–1290 | 1282–1320 | 1200 | 1200 | 46 | 48 |
| UNION ALL | 1127–1174 | 1243–1342 | 1056 | 1072 | 41 | 45 |
| 32 行批量 INSERT | 5669–5871 | 8356–8681 | 6744 | 7280 | 32 | 189 |
| 并发复用 | 569–605 | 586–691 | 1256 | 1271–1272 | 48 | 51 |

场景定义位于 `orm/internal/builder/benchmark_test.go`。查询对象在计时前构造并
在循环中安全复用，批量写入固定为 32 行。并发复用使用 `testing.B.RunParallel`。

## 解读边界

这些数据用于后续比较 SQL 构建成本。它们不能代表数据库吞吐、端到端延迟或
生产环境 QPS。Prepared Statement 缓存、结构体映射和数据库执行基准属于后续
任务，当前不根据单次采样直接改动实现。

## 初步 profiling

使用 `-cpuprofile` 和 `-memprofile` 采样后，内存分配热点集中在
`strings.Builder.WriteString`、`strings.genSplit`、`compiler.bind`、
`Query.compiler` 和方言 `QuoteIdentifier`。这些路径分别对应 SQL 文本生成、
标识符分段校验、参数绑定、编译器初始化和标识符引用。CPU profile 同时包含
并发复用场景的 Go runtime 调度成本，因此暂不把 runtime 样本直接归因于构建器。

采样命令如下，profile 文件保存在临时目录：

```sh
GOCACHE=/tmp/lgobase-profile-cache \
  go test -o /tmp/lgobase-builder-profile.test \
  -run '^$' -bench '^BenchmarkBuild' -benchtime=500ms -benchmem \
  -cpuprofile=/tmp/lgobase-orm-cpu-clean.pprof \
  -memprofile=/tmp/lgobase-orm-mem-clean.pprof ./orm/internal/builder
```

这份 profile 用于定位候选路径。每项修改都需要用相同基准、竞态测试和真实数据库
回归验证收益。

串行 profile 的补充结果如下：应用代码中 `BuildSelect` 的累计耗时约占样本
29%，`compiler.simpleSelect` 约占 25%，`identifier.Quote` 约占 16%。内存分配中
`strings.Builder.WriteString` 约占 32.7%，`strings.genSplit` 约占 26.5%，
`compiler.bind` 约占 20.0%。profile 总体仍包含 Go GC 和调度成本，因此这些百分比
用于确定候选优化方向，不作为单个函数的精确成本结论。

首个候选项是让标识符校验和引用共享一次安全分段结果，减少重复 `strings.Split`。
这条路径已经完成，并保持逐段校验和错误行为不变。

## 首次安全优化结果

已将 `identifier.Quote` 的校验和引用改为共享一次分段结果，保持原有逐段校验、
方言长度校验和错误返回。使用同一组 `-benchtime=1s -benchmem -count=3` 基准后，
单表 MySQL 从 792 B/33 allocs 降到 680 B/26 allocs，JOIN 聚合从 1600 B/67 allocs
降到 1248 B/54 allocs，嵌套子查询从 1200 B/46 allocs 降到 1008 B/35 allocs。
UNION ALL 从 1056 B/41 allocs 降到 912 B/32 allocs。PostgreSQL 也有相同方向的
下降。批量 INSERT 的 MySQL 分配从 32 降到 27，PostgreSQL 从 189 降到 184。

优化后已通过 `go test -race ./orm/...`、`go vet ./orm/...`，以及真实 MySQL 8.0、
PostgreSQL 14、MariaDB 10.6、11.4、11.8 集成回归。当前没有引入缓存或放宽任何
标识符校验规则。

## 第二次容量优化结果

`compiler` 初始化时为 SQL 缓冲区提供 128 字节的初始容量。首次绑定参数时预留
4 个槽位。批量 INSERT 和 REPLACE 在 CTE 参数已经写入后，按行列数为后续绑定参数
预留容量。参数仍然统一经过 `bind`，默认值不生成占位符，SQL 文本、参数顺序和
校验行为保持不变。

相同命令重新采样后的结果如下。

| 场景 | MySQL ns/op | PostgreSQL ns/op | MySQL B/op | PostgreSQL B/op | MySQL allocs/op | PostgreSQL allocs/op |
|---|---:|---:|---:|---:|---:|---:|
| 单表查询 | 668–731 | 760–779 | 512 | 528 | 20 | 24 |
| JOIN 聚合 | 1556–1568 | 1651–1689 | 1152 | 1168 | 49 | 51 |
| 嵌套子查询 | 970–984 | 1024–1051 | 896 | 896 | 30 | 32 |
| UNION ALL | 924–1021 | 996–1011 | 880 | 888 | 27 | 31 |
| 32 行批量 INSERT | 5104–5206 | 7823–8562 | 4392 | 4928 | 17 | 174 |
| 并发复用 | 450–467 | 466–505 | 992 | 1008 | 34 | 37 |

本次修改已通过 `go test -race ./orm/...`、`go vet ./orm/...`，以及 MySQL、
PostgreSQL 和 MariaDB 的真实集成回归。固定容量只是分配提示，没有改变任何标识符
或 Raw SQL 的安全规则。
