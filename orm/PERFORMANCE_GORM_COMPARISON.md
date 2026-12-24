# ORM 与 GORM 最终性能对比

本文只记录本 ORM 与 GORM 在相同数据库驱动、相同临时表、相同连接池和相同测试场景下的最终对比结果。

SELECT 读路径的扩展基准已记录在 [EXECUTION_PERFORMANCE.md](EXECUTION_PERFORMANCE.md)，
包含 256 行结构体 SELECT、JOIN 聚合、EXISTS、Count、Pluck、并发 SELECT，以及相对 GORM
的耗时、内存和分配次数百分比分析。

## 测试条件

| 项目 | 设置 |
|---|---|
| 日期 | 2026-12-22 |
| 平台 | macOS darwin/arm64，Apple M2 |
| 采样 | `-benchtime=300ms -benchmem -count=1` |
| MySQL 驱动 | `go-sql-driver/mysql` |
| PostgreSQL 驱动 | `github.com/jackc/pgx/v5/stdlib` |
| MariaDB 驱动 | `go-sql-driver/mysql` |
| 数据表 | 同一张 `orm_execution_benchmark` 临时表 |
| 连接池 | 同一基准中的相同连接池配置 |

`ns/op`、`B/op` 和 `allocs/op` 均来自 Go benchmark。数值越低表示开销越小。

## 耗时对比

| 数据库 | 场景 | 本 ORM ns/op | GORM ns/op | 本 ORM 更快 |
|---|---|---:|---:|---:|
| MySQL | 32 行批量查询 | 111,342 | 123,258 | 9.7% |
| PostgreSQL | 32 行批量查询 | 65,715 | 69,125 | 4.9% |
| MariaDB | 32 行批量查询 | 103,117 | 116,836 | 11.7% |
| MySQL | 32 行批量 `INSERT` | 300,353 | 323,582 | 7.2% |
| PostgreSQL | 32 行批量 `INSERT` | 213,190 | 300,219 | 29.0% |
| MariaDB | 32 行批量 `INSERT` | 166,423 | 214,585 | 22.4% |
| PostgreSQL | 32 行结构体映射 | 61,369 | 69,317 | 11.5% |

## 内存分配对比

| 数据库 | 场景 | 本 ORM B/op | GORM B/op | 内存减少 | 本 ORM allocs/op | GORM allocs/op | 分配次数减少 |
|---|---|---:|---:|---:|---:|---:|---:|
| MySQL | 32 行批量查询 | 7,248 | 15,729 | 53.9% | 108 | 357 | 69.7% |
| PostgreSQL | 32 行批量查询 | 5,901 | 14,302 | 58.7% | 140 | 357 | 60.8% |
| MariaDB | 32 行批量查询 | 7,248 | 15,729 | 53.9% | 108 | 357 | 69.7% |
| MySQL | 32 行批量 `INSERT` | 14,920 | 27,456 | 45.7% | 27 | 238 | 88.7% |
| PostgreSQL | 32 行批量 `INSERT` | 18,927 | 34,373 | 44.9% | 125 | 294 | 57.5% |
| MariaDB | 32 行批量 `INSERT` | 14,922 | 28,632 | 47.9% | 27 | 290 | 90.7% |
| PostgreSQL | 32 行结构体映射 | 9,800 | 14,047 | 30.2% | 196 | 357 | 45.1% |

## 复测命令

在设置 `ORM_MYSQL_DSN`、`ORM_POSTGRES_DSN` 和 `ORM_MARIADB_DSN` 后运行：

```sh
cd orm/integration
go test -mod=readonly -run '^$' \
  -bench '^Benchmark(ORMBatchQuery32|GORMBatchQuery32|ORMBatchInsert32|GORMBatchInsert32|ORMBatchFindStruct32PGX|GORMBatchFindStruct32PGX)$' \
  -benchtime=300ms -benchmem -count=1 ./...
```

PostgreSQL 的结构体映射对比使用专门的 `pgx` 基准。MySQL 和 MariaDB 当前基准套件没有对应的 GORM 批量结构体映射成对基准，因此表中只列出已完成同场景复测的数据。

## 结论

在本次同驱动复测中，本 ORM 的批量查询和批量写入耗时均低于 GORM。内存分配和分配次数也均低于 GORM。PostgreSQL 的默认执行驱动已统一为 `pgx`，因此 PostgreSQL 对比结果具备同驱动可比性。
