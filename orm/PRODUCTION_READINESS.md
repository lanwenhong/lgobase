# ORM 生产验收清单

这份清单区分代码仓库内可以重复执行的验证和必须在部署环境确认的项目。没有生产表或生产数据时，数据库验证统一使用隔离数据库和合成数据。

## 已完成的仓库验证

- [x] `go test ./...` 通过。默认测试不访问外部数据库、Redis、RPC、HTTP 服务或私有证书。
- [x] `go test -race ./...` 通过。Apache Thrift 上游 TLS server 的 `Stop/Accept` 竞态测试在 race 模式跳过，普通模式仍执行。
- [x] `go vet ./...` 通过。
- [x] ORM 单元测试、SQL 注入边界、参数绑定和错误传播通过。
- [x] MySQL 8.0/8.4、PostgreSQL 14/16、MariaDB 10.6/11.4/11.8 七版本真实矩阵通过。
- [x] 七版本 prepared、合成数据、高级 SQL 和连接故障恢复通过。
- [x] MySQL 8.4、PostgreSQL 16、MariaDB 11.8 30 秒稳定性测试通过，错误数为 0，连接池 `InUse=0`。
- [x] ORM 默认执行路径保持参数化 SQL，动态值不拼入 SQL 文本。

## 发布前必须确认

- [ ] 使用目标环境的 DSN 完成 `PingContext`、迁移预览和最小读写回归。
- [ ] 确认目标数据库版本在支持矩阵内，并设置正确的 `driver` 和方言。
- [ ] 确认连接池 `MaxOpenConns`、`MaxIdleConns`、连接生命周期和超时符合部署容量。
- [ ] 如果启用自动 prepared，确认 `prepare_stmt` 和 `prepare_cache_size` 已经过容量评估。
- [ ] 在预发布环境执行数据库重启恢复和网络中断演练，记录恢复时间、错误率和连接池状态。
- [ ] 检查 SQL 日志已经脱敏，不输出密码、完整 DSN、绑定参数中的敏感字段或生产数据。
- [ ] 配置慢查询、连接失败、连接池等待、事务回滚和 prepared 缓存淘汰的监控告警。
- [ ] 准备回滚方案，包含应用版本、配置版本和迁移计划的回滚步骤。
- [ ] 使用最小权限数据库账号，不使用 root 或超级用户运行应用。

## 推荐命令

仓库级检查：

```sh
go test ./...
go test -race ./...
go vet ./...
```

ORM 真实数据库检查：

```sh
cd orm/integration
go test -mod=readonly -count=1 .
go test -race -mod=readonly -count=1 .
go test -mod=readonly -run '^TestConnectionFaultRecovery$' -count=1 -v .
```

真实数据库命令必须通过环境变量传入 DSN。不要把密码写入脚本、日志或文档。

## 当前边界

连接故障恢复测试通过服务端终止单个后端连接验证连接池自愈。它不等同于真实网络丢包、
防火墙切换或数据库主机宕机演练。生产发布前仍需在预发布环境补做这些演练，并保留结果。
