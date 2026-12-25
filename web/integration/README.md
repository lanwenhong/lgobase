# Web 集成与性能回归

这些测试只使用 `httptest` 和本地内存，不依赖 MySQL、PostgreSQL、Redis、外部 HTTPS
或生产配置。

运行完整回归：

```bash
go test ./web/...
go test -race ./web/...
go vet ./web/...
go test -bench=. -benchmem ./web/integration
```

基准结果应在相同 Go 版本、相同请求处理逻辑和相同响应内容下与 Gin 对照记录。当前基准
先记录 lgobase 自身的路由和中间件基线，尚未把 Gin 作为运行时依赖加入核心模块。
