# 测试说明

## 默认测试

默认测试只运行不依赖外部数据库、Redis、RPC、HTTP 服务或私有证书的测试。工作区根目录执行：

```sh
go test ./...
go test -race ./...
go vet ./...
```

这些命令不读取开发者本机配置，也不访问固定的远程地址。

`go test -race ./...` 会跳过 `gpool/tls_test.go`。该文件仍在普通测试中运行，跳过只针对
竞态模式，因为 Apache Thrift 的 TLS server 在 `Stop` 与 `Accept` 并发时存在上游竞态。

## 外部集成测试

下列测试文件保留在代码库中，但默认不参与构建。它们需要通过 `external` 标签显式启用：

```sh
go test -tags external ./dbenc
go test -tags external ./gpool
go test -tags external ./httpclient
go test -tags external ./network
go test -tags external ./redispool
```

启用前需要自行提供对应服务和配置。测试不会替代 ORM 的真实数据库矩阵测试，ORM 集成测试
仍按 `orm/integration` 下的 DSN 配置单独执行。

## 约定

- 单元测试必须使用内存对象、临时文件或测试内创建的本地 listener。
- 外部服务、私有证书、开发者路径和生产配置只能放在 `external` 标签测试中。
- 测试失败应返回错误，不能因为连接失败触发空指针 panic。
- 测试日志不得输出密码、完整 DSN 或其他敏感配置。
