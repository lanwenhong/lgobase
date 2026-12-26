# Web 性能对比

本页记录 lgobase Web 框架与 Gin 的本地基准结果。测试使用相同的 Go 版本、相同的
`httptest.ResponseRecorder`、相同的请求路径和相同的 JSON 响应。Gin 使用 `gin.New()`，
关闭默认日志，避免把日志 I/O 混入结果。

## 环境和命令

- Go 1.27.5
- Darwin arm64
- Apple M2
- Gin 1.11.0
- 每个 benchmark 运行 1 秒，重复 5 次

```bash
GOCACHE=/tmp/lgobase-bench-cache \
go test ./web/integration -run '^$' \
  -bench 'Benchmark(Lgo|Gin)Comparable' \
  -benchmem -benchtime=1s -count=5
```

中位数结果如下。百分比以 Gin 为基准，正数表示 lgobase 的耗时或分配更多。

| 场景 | lgobase 耗时 | Gin 耗时 | 耗时差异 | lgobase 内存 | Gin 内存 | 内存差异 | lgobase 分配 | Gin 分配 | 分配差异 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 路由 + JSON | 1116 ns/op | 978 ns/op | +14.1% | 1841 B/op | 1450 B/op | +27.0% | 23 | 17 | +35.3% |
| 恢复 + Request ID + Trace + JSON | 2521 ns/op | 2395 ns/op | +5.3% | 3435 B/op | 2972 B/op | +15.6% | 48 | 41 | +17.1% |

## 结论

这组测试中 Gin 仍然更快，尤其是纯路由 JSON 场景。中间件链的耗时差距已经较小，但
lgobase 的内存分配和分配次数仍然更高。结果只代表内存内的框架处理开销，不包含数据库、
日志 I/O、网络传输和业务逻辑。

基准代码位于 `web/integration/benchmark_test.go`。后续优化应优先检查 `Context` 创建、
处理器链切片、路由参数复制和响应 JSON 的分配，然后用相同命令复测。

## P0-1 路由路径解析优化

请求路径解析改为使用固定容量的小路径数组，常见路径不再调用 `strings.Split` 创建请求期
切片。Gin 对照保持不变，五轮结果取中位数。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 耗时 | 1116 ns/op | 1064 ns/op | 减少 4.7% |
| 内存 | 1841 B/op | 1809 B/op | 减少 1.7% |
| 分配次数 | 23 | 22 | 减少 1 次 |
| 与 Gin 的耗时差距 | 14.1% | 10.6% | 缩小 3.5 个百分点 |

## P0-2 Context 和 ResponseWriter 复用

请求 Context 和响应包装器使用受控 `sync.Pool`，请求结束时清理所有请求状态。五轮结果取
中位数，耗时受本机调度波动影响，分配指标更稳定。

| 场景 | 优化前 | 优化后 | 内存变化 | 分配次数变化 |
| --- | ---: | ---: | ---: | ---: |
| 路由 + JSON | 1064 ns/op，1809 B/op | 1055 ns/op，1538 B/op | 减少 271 B/op | 22 → 20 |
| 恢复 + Request ID + Trace + JSON | 2521 ns/op，3435 B/op | 2446 ns/op，3133 B/op | 减少 302 B/op | 48 → 45 |
