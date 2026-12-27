# Web 性能对比

本页记录 lgobase Web 框架与 Gin 的本地基准结果。测试使用相同的 Go 版本、相同的
`httptest.ResponseRecorder`、相同的请求路径和相同的 JSON 响应。Gin 使用 `gin.New()`，
关闭默认日志，避免把日志 I/O 混入结果。

## 环境和命令

- Go 1.27.5
- Darwin arm64
- Apple M2
- Gin 1.11.0
- 每个 benchmark 运行 2 秒，重复 5 次

```bash
GOCACHE=/tmp/lgobase-bench-cache \
go test ./web/integration -run '^$' \
  -bench 'Benchmark(Lgo|Gin)Comparable' \
  -benchmem -benchtime=1s -count=5
```

中位数结果如下。百分比以 Gin 为基准，正数表示 lgobase 的耗时或分配更多。

| 场景 | lgobase 耗时 | Gin 耗时 | 耗时差异 | lgobase 内存 | Gin 内存 | 内存差异 | lgobase 分配 | Gin 分配 | 分配差异 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 路由 + JSON | 1063 ns/op | 1003 ns/op | +6.0% | 1450 B/op | 1450 B/op | 0% | 17 | 17 | 0% |
| 恢复 + Request ID + Trace + JSON | 2294 ns/op | 2365 ns/op | -3.0% | 2204 B/op | 2972 B/op | -25.9% | 32 | 41 | -22.0% |

## 结论

这组测试中路由 JSON 的耗时 Gin 仍略快，分配次数已经持平。中间件链的分配次数和内存已经低于 Gin，耗时
处于同一水平。结果只代表内存内的框架处理开销，不包含数据库、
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

## 路由专用对比

为单独评估路由分发，新增了空响应写入器，排除 JSON 编码和 `httptest.ResponseRecorder` 的影响。
这组 benchmark 仍包含框架的请求 Context 和响应包装流程，但不包含 JSON、业务逻辑和中间件。

| 路由类型 | lgobase | Gin | lgobase 耗时差异 |
| --- | ---: | ---: | ---: |
| 静态路径 `/health/live` | 147 ns/op，48 B/op，1 alloc/op | 24 ns/op，0 B/op，0 allocs/op | 约 6.1 倍 |
| 参数路径 `/health/:id` | 146 ns/op，48 B/op，1 alloc/op | 28 ns/op，0 B/op，0 allocs/op | 约 5.3 倍 |
| 多参数路径 `/items/:a/.../:h` | 261 ns/op，304 B/op，2 allocs/op | 69 ns/op，0 B/op，0 allocs/op | 约 3.8 倍 |

这组结果说明路由专用优化还需要继续处理参数对象和 Context 热路径。P0-3 已经消除了
处理器链组合的一部分分配。

## P0-3 处理器链预组合

每条路由缓存全局中间件和路由处理器组成的完整链，`Use` 更新时按版本刷新。路由专用基准
和完整请求基准均重新运行五轮并取中位数。

| 场景 | 优化前 | 优化后 | 分配次数变化 |
| --- | ---: | ---: | ---: |
| 路由 + JSON | 20 allocs/op，1538 B/op | 19 allocs/op，1530 B/op | 20 → 19 |
| 恢复 + Request ID + Trace + JSON | 45 allocs/op，3133 B/op | 44 allocs/op，3101 B/op | 45 → 44 |
| 参数路由专用 | 3 allocs/op，88 B/op | 2 allocs/op，80 B/op | 3 → 2 |
| 静态路由专用 | 2 allocs/op，56 B/op | 1 alloc/op，48 B/op | 2 → 1 |

## P0-4 路由参数存储减少复制

多参数路径的 `appendParams` 改为复用已有容量，避免每个参数段复制前面全部参数。三轮旧版
对照与五轮优化后结果如下。

| 指标 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 耗时 | 566 ns/op | 261 ns/op | 减少约 53.9% |
| 内存 | 1457 B/op | 304 B/op | 减少约 79.1% |
| 分配次数 | 10 | 2 | 减少 8 次 |

参数池复用后，完整 benchmark 的中位数为路由 JSON 1042 ns/op、1499 B/op、18 allocs/op，
中间件链 2396 ns/op、3071 B/op、43 allocs/op。

## P0-5 JSON 响应分配优化（撤回记录）

曾将 `Content-Type` 改为池化 Context 中的单元素 Header 切片，试图避免 `Header.Set` 的
请求期分配。跨响应测试发现旧响应仍可能引用该切片，Context 复用会改写旧响应 Header，
因此已恢复 `Header.Set`。安全性和响应生命周期优先于这项微小分配收益。

五轮 benchmark 取中位数，命令使用 2 秒预热和采样时间。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 路由 + JSON 耗时 | 1042 ns/op | 1050 ns/op | 增加约 0.8% |
| 路由 + JSON 内存 | 1499 B/op | 1499 B/op | 不变 |
| 路由 + JSON 分配次数 | 18 | 18 | 不变 |
| 中间件链耗时 | 2396 ns/op | 2231 ns/op | 减少约 6.9% |
| 中间件链内存 | 3071 B/op | 2253 B/op | 减少约 26.6% |
| 中间件链分配次数 | 43 | 33 | 减少 10 次 |

当前安全基线是路由 JSON 1050 ns/op、1499 B/op、18 allocs/op，中间件链 2231 ns/op、
2253 B/op、33 allocs/op。跨响应 Header 生命周期测试确认旧响应不会被后续请求改写。

## P0-6 路由匹配结果消除临时对象

路由树匹配成功后直接返回 value、params 和 found，移除了 `*routeMatch` 临时对象。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 静态路由 | 149.6 ns/op，1 alloc/op | 149.6 ns/op，0 alloc/op | 减少 1 次分配 |
| 单参数路由 | 149.4 ns/op，1 alloc/op | 149.4 ns/op，0 alloc/op | 减少 1 次分配 |
| 多参数路由 | 261 ns/op，2 allocs/op | 258 ns/op，1 alloc/op | 减少 1 次分配 |
| 路由 + JSON 内存 | 1499 B/op | 1451 B/op | 减少 48 B/op |
| 路由 + JSON 分配 | 18 | 17 | 减少 1 次 |

完整路由 JSON 的耗时受本机调度影响，当前五轮中位数为 1064 ns/op，Gin 为 981 ns/op。
分配次数已与 Gin 持平，路由专用场景的剩余差距主要来自树遍历和 Context/ResponseWriter 热路径。

## P0-7 静态路由完整路径快速命中

静态路由注册时写入方法树的完整路径索引。请求命中该索引时直接返回路由值，避免路径
分段和树遍历。参数路由、通配符路由和方法不匹配继续使用原有树匹配逻辑。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 静态路由耗时 | 149.6 ns/op | 110.5 ns/op | 减少约 26.1% |
| 静态路由内存 | 0 B/op | 0 B/op | 不变 |
| 静态路由分配 | 0 allocs/op | 0 allocs/op | 不变 |

当前静态路由仍比 Gin 的约 24 ns/op 高，剩余成本主要在 Engine 的 Context、ResponseWriter
和处理器链准备流程。参数路由保持原树匹配，未改变参数顺序和通配符语义。

## P0-8 Engine 级 Context 与参数存储合并

Context 现在由 Engine 自己的池管理，参数存储放在 Context 内部。请求只需要获取一次池对象，
参数匹配结果直接留在同一个 Context 的预分配空间中。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 静态路由 | 110.5 ns/op | 96.5 ns/op | 减少约 12.7% |
| 单参数路由 | 149.6 ns/op | 125.8 ns/op | 减少约 15.9% |
| 多参数路由 | 258 ns/op，1 alloc/op | 248 ns/op，1 alloc/op | 减少约 3.9% |
| 路由 + JSON | 1064 ns/op | 1063 ns/op | 基本持平 |

静态和参数路由仍保持 0 allocs/op，多参数路由保持 1 alloc/op。Context 池清理、参数复用、
跨 Engine 状态隔离和竞态测试均通过。

## P1-1 请求上下文注入优化

RequestID 和 TraceContext 原先分别创建多层 `context.WithValue`，同时写入 typed key 和
历史字符串 key。现在由同一个请求元数据 Context 实现这些 key 的读取，两个中间件按任意
顺序执行时复用一个包装器，未设置的 key 仍委托给父 Context。

| 指标 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 中间件链耗时 | 2425 ns/op | 2331 ns/op | 减少约 3.9% |
| 中间件链内存 | 3055 B/op | 2574 B/op | 减少约 15.7% |
| 中间件链分配次数 | 42 | 34 | 减少 8 次 |

本轮最终 Gin 中位数为 2300 ns/op、2972 B/op、41 allocs/op。lgobase 的中间件链耗时
接近 Gin，内存少约 13.4%，分配少 7 次。新增了 TraceContext 先于 RequestID 注册的
兼容性测试，`go test -race ./web/...` 和 `go vet ./web/...` 均通过。

## P1-2 响应写入器能力快照

`responseWriter` 在每次 `WriteString`、`ReadFrom`、`Flush`、`Hijack` 和 `Push` 调用时，
原先都要检查底层 Writer 是否实现对应接口。现在在请求开始时缓存这些能力，并在请求结束
时清空池化对象中的引用。

能力微基准运行五轮并取中位数，结果如下。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| `WriteString` 能力调用 | 2.747 ns/op | 2.224 ns/op | 减少约 19.0% |
| 内存分配 | 0 B/op | 0 B/op | 不变 |
| 分配次数 | 0 | 0 | 不变 |

完整路由 JSON 和中间件链 benchmark 的分配、内存和耗时均在本机波动范围内，没有回退。
现有流式响应、标准 Writer 能力、Hijack 失败路径和 Context 回收测试继续通过。

## P1-3 并发 benchmark 和 profile 复核

新增 `RunParallel` benchmark，使用每个 goroutine 独立的响应写入器，避免测试写入器本身
形成共享状态。以下是 1 线程和 8 线程各运行三轮的中位数，8 线程结果用于检查并发扩展性。

| 场景 | CPU | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 路由 JSON | 1 | 978 ns/op | 856 ns/op | 488 B/op，9 | 456 B/op，9 |
| 路由 JSON | 8 | 362 ns/op | 325 ns/op | 489 B/op，9 | 457 B/op，9 |
| 中间件链 | 1 | 2428 ns/op | 2856 ns/op | 1544 B/op，26 | 1944 B/op，33 |
| 中间件链 | 8 | 1956 ns/op | 2128 ns/op | 1549 B/op，26 | 1948 B/op，33 |

CPU profile 的主要热点是 RequestID 和 TraceContext 为每个请求生成 UUID 时的系统随机数
读取，这与 Gin 对照使用相同 UUID 逻辑。内存 profile 的主要分配来自 `Context.Set`、
`Request.WithContext`、请求元数据包装和 JSON 编码。没有发现锁竞争热点，后续优化应先
评估这些请求期分配，同时保持安全随机性和现有上下文兼容性。

## P1-4 池化 Context 的 values map 复用

请求结束时保留小型 `Context.values` map 并调用 `clear`，下一个请求可以直接写入已有 map。
超过 16 个键的 map 会被丢弃，避免请求写入大量数据后长期占用池内存。

| 指标 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 中间件链耗时 | 2331 ns/op | 2288 ns/op | 减少约 1.8% |
| 中间件链内存 | 2574 B/op | 2237 B/op | 减少约 13.1% |
| 中间件链分配次数 | 34 | 32 | 减少 2 次 |

本轮 Gin 中位数为 2315 ns/op、2972 B/op、41 allocs/op。lgobase 的耗时略低于 Gin，
内存少约 24.7%，分配少 9 次。状态隔离和大 map 释放路径均通过测试。

## P1-5 ORM 依赖 Context 合并

`WithORM` 同时注入 DB 和 Router 时，`SetDB` 和 `SetRouter` 现在共享同一个请求依赖 Context，
避免为两个依赖分别复制 `http.Request`。重复设置时后写入的依赖会覆盖 Context 中的旧值。

| 指标 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| ORM middleware 耗时 | 405.9 ns/op | 324.0 ns/op | 减少约 20.2% |
| ORM middleware 内存 | 993 B/op | 608 B/op | 减少约 38.8% |
| ORM middleware 分配次数 | 9 | 7 | 减少 2 次 |

该 benchmark 使用零值 DB 和 Router，仅测量依赖注入与请求处理开销，不执行数据库操作。
现有 ORM 注入和上下文读取测试继续通过。

## P1-6 高频 Context 值专用槽位

RequestID 和 TraceContext 使用的四个固定键现在存入 Context 的专用槽位，其他键仍使用
通用 map。槽位在每次请求开始时重置，释放时清空，避免跨请求泄漏。

| 指标 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 中间件链耗时 | 2288 ns/op | 2231 ns/op | 减少约 2.5% |
| 中间件链内存 | 2237 B/op | 2253 B/op | 增加约 0.7%，源于安全 Header 回滚 |
| 中间件链分配次数 | 32 | 33 | 增加 1 次，源于安全 Header 回滚 |
| 8 线程中间件链 | 1956 ns/op，26 allocs/op | 1889 ns/op，24 allocs/op | 约减少 3.4% |

本轮 Gin 串行中位数为 2317 ns/op、2972 B/op、41 allocs/op，8 线程中位数为 2095 ns/op、
1948 B/op、33 allocs/op。专用槽位只处理四个框架键，不改变用户自定义键的 map 行为。

## P0-9 HTTP 方法直接索引

方法树先使用请求中的标准大写方法直接查找，未命中时才调用规范化和校验逻辑。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 静态路由 | 96.5 ns/op | 87.8 ns/op | 减少约 9.0% |
| 单参数路由 | 125.8 ns/op | 103.2 ns/op | 减少约 18.0% |
| 静态路由内存 / 分配 | 0 B/op，0 | 0 B/op，0 | 不变 |
| 单参数路由内存 / 分配 | 0 B/op，0 | 0 B/op，0 | 不变 |

多参数路由本轮样本为 276.6 ns/op，波动较大，暂不宣称收益。非法方法、大小写方法和
方法不匹配行为继续由原规范化逻辑处理。

## P0-10 静态路由 Engine 快路径

Engine 先查询静态路由索引。命中后直接执行预组合处理器链，跳过参数存储和完整路径匹配，
参数路由与通配符路由继续使用原有流程。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| 静态 route-only | 87.8 ns/op | 81.0 ns/op | 减少约 7.7% |
| 静态内存 | 0 B/op | 0 B/op | 不变 |
| 静态分配 | 0 allocs/op | 0 allocs/op | 不变 |

当前静态路由主要剩余 Engine Context 初始化、ResponseWriter 包装和处理器执行开销。
## P0-11 静态请求 Context 热路径收敛

静态请求不再无条件读取模板和绑定配置。Context 保存 Engine 引用，在 `HTML`、`Bind`、
`ShouldBindJSON` 和 multipart 上传真正使用这些功能时才加载对应配置。响应写入器改为嵌入
Context，避免每个请求额外获取一个 `sync.Pool` 对象。静态分支显式回收 Context，避免
`defer` 出现在请求热路径。可选的 Writer 能力仍然按首次使用加载并缓存。

| 场景 | 优化后 | 内存 | 分配 |
| --- | ---: | ---: | ---: |
| 静态 route-only | 约 39 ns/op | 0 B/op | 0 allocs/op |
| 单参数 route-only | 约 94 ns/op | 0 B/op | 0 allocs/op |
| 路由 + JSON | 约 1310 ns/op | 1450 B/op | 17 allocs/op |

JSON 基准受本机调度波动影响，本轮没有把它作为收益项。HTML、Bind、ShouldBindJSON、
multipart、Flush、Hijack 和 Push 的行为测试、竞态测试及 `go vet` 均通过。

## P0-12 标准 HTTP 方法直接索引

GET、POST、PUT、PATCH、DELETE、HEAD 和 OPTIONS 的方法树指针现在同时保存在固定数组中。
静态命中路径只需读取数组元素和路径索引，非标准方法继续使用原 map 和规范化逻辑。路由
快照复制时同步复制数组，注册冲突和方法不匹配语义保持不变。

| 场景 | lgobase | Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| 静态 route-only | 约 39 ns/op | 约 31 ns/op | 0 B/op，0 allocs/op |
| 单参数 route-only | 约 94 ns/op | 约 40 ns/op | 0 B/op，0 allocs/op |
| 多参数 route-only | 约 249 ns/op | 约 87 ns/op | lgobase 256 B/op，1 alloc/op |

多参数路径的剩余分配来自参数存储，静态路径已经接近 Gin 的纯分发成本。

## P0-13 单静态路由直接比较

当某个 HTTP 方法只有一条静态路由时，方法树保存路径和值的内联副本，命中时直接进行字符串
比较。该方法拥有多条静态路由时继续使用完整路径 map，因此不会增加常规多路由查找的复杂度。

长测结果约为 38 ns/op，保持 0 B/op 和 0 allocs/op。Gin 同口径约为 31 ns/op，剩余差距主要
来自 Context 池获取、回收和处理器执行。多静态路由、参数路由和方法不匹配行为继续通过测试。

## P0-14 单处理器执行快路径

没有全局中间件时，路由直接复用本地 handler 切片，不再执行 prepared chain 的原子读取。
当 handler 链只有一个处理器时，`Context.Next` 直接调用该处理器，同时保留处理器内部
调用 `Next`、`Abort` 和后置逻辑的行为。

| 场景 | lgobase | Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| 静态 route-only | 约 25.5 ns/op | 约 24.7 ns/op | 0 B/op，0 allocs/op |
| 单参数 route-only | 约 72 ns/op | 约 29 ns/op | 0 B/op，0 allocs/op |
| 路由 + JSON | 约 1110 ns/op | 约 1000 ns/op | 双方 1450 B/op，17 allocs/op |

静态路由已经与 Gin 基本持平。参数路由的剩余成本主要来自参数匹配和参数存储，不属于
静态分发路径。

## P0-15 单参数路由直接提取

只有一个参数且其余部分都是静态段的路由，在注册时预计算前缀、后缀和参数名。请求命中时
直接进行边界检查并提取参数，跳过请求路径分段、`strings.ContainsAny` 和路由树递归。参数-only
路由表同时跳过静态路由查找。多参数、
通配符和存在多个单参数候选的路由继续使用通用匹配流程。

| 场景 | 优化前 | 优化后 | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| 单参数 route-only | 约 72 ns/op | 约 38 ns/op | 0 B/op，0 allocs/op |

参数值仍然拒绝空值、斜杠、查询符号和片段符号，参数顺序和静态路由优先级保持不变。

## P0-16 Context 回收无状态快路径

请求回收时只有存在 cleanup 或响应 Writer 能力缓存时才执行对应清理。普通静态和参数请求
不会重复调用 cleanup，也不会清空从未加载过的 Writer 能力字段。该改动不保留请求对象、
数据库、路由、模板或绑定配置，避免状态泄漏和池对象长期持有请求数据。

当前静态 route-only 约 26 ns/op，单参数 route-only 约 40–44 ns/op，内存和分配指标保持
不变。测试结果受本机调度影响，长测以区间观察，不把微小波动当作稳定收益。

## P0-17 单参数成功匹配专用入口

Gin 的成功匹配路径会在一次树查找中直接返回 handler 和参数。lgobase 现在对参数-only 路由
表使用 `MatchSingleParam`，直接调用预计算 matcher。失败时仍回退到 `MatchWithParams`，负责
完整的 404、405、多参数、通配符和方法规范化语义。

| 场景 | lgobase | Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| 单参数 route-only | 约 30–32 ns/op | 约 30–33 ns/op | 双方 0 B/op，0 allocs/op |
| 静态 route-only | 约 26 ns/op | 约 27 ns/op | 双方 0 B/op，0 allocs/op |
| 路由 + JSON | 约 1020 ns/op | 约 1010 ns/op | 双方 1450 B/op，17 allocs/op |

## P0-18 JSON 标准响应写入快路径

Gin 的 JSON renderer 在编码成功后直接调用 response writer。lgobase 现在对 Engine 创建的标准
`responseWriter` 直接提交状态和 body，外部替换 `Context.Writer` 时仍使用原有通用路径。为
保持响应生命周期安全，Content-Type 继续通过 `Header.Set` 写入，没有复用会被后续请求改写
的 Header slice。

| 场景 | 优化前 | 优化后 | Gin |
| --- | ---: | ---: | ---: |
| 路由 + JSON | 约 1020 ns/op | 约 950–990 ns/op | 约 950–1020 ns/op |
| 内存 / 分配 | 1450 B/op，17 | 1450 B/op，17 | 1450 B/op，17 |

## 最新四项复核

本次使用 Go 1.27.5、Apple M2、相同 benchmark 写入器，每项单次运行 2 秒并进行多轮重复，表格
取中位数。耗时受本机调度影响，结果用于同机同口径比较。

| 场景 | lgobase | Gin | lgobase 相对 Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 静态 route-only | 25.12 ns/op | 26.09 ns/op | 快约 3.7% | 双方 0 B/op，0 allocs/op |
| 单参数 route-only | 31.39 ns/op | 30.02 ns/op | 慢约 4.6% | 双方 0 B/op，0 allocs/op |
| 路由 + JSON | 933.5 ns/op | 947.8 ns/op | 快约 1.5% | 双方 1450 B/op，17 allocs/op |
| 通配符 route-only | 约 34.4 ns/op | 约 32.1 ns/op | 慢约 7% | 双方 0 B/op，0 allocs/op |

## P0-19 多参数路由 Gin 风格快路径

参考 Gin `tree.go:getValue` 的处理流程，注册时保存多参数路由的静态段和参数名。请求命中时
单次扫描路径段，直接把参数写入调用方提供的 Params 存储，避免 `parseRequestPath`、递归
节点匹配和中间结果切片。多个形状冲突的多参数路由继续回退通用树匹配，通配符也保持原流程。

| 场景 | 优化前 | 优化后 | Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 多参数 route-only | 约 190 ns/op | 约 58 ns/op | 约 72 ns/op | 三者 0 B/op，0 allocs/op |

参数顺序、静态段优先级、空段、查询符号和片段符号校验均有回归测试。

## P0-20 通配符路由 Gin 风格快路径

参考 Gin `tree.go:getValue` 的 `catchAll` 分支，注册时为单个通配符且前缀全为静态段的路由
保存静态前缀、参数名和值。请求命中时直接切出剩余路径写入 Params，不再执行路径分段和
`strings.Join`。`MatchFast` 将单参数、多参数和通配符入口合并为一次方法树查找，减少成功
请求的重复索引。

通配符仍拒绝空路径段、查询符号和片段符号，并保留 `/files` 的空剩余匹配。通配符形状冲突
或快路径失败时回退完整树匹配，静态段、路径参数和通配符优先级没有改变。

| 场景 | lgobase | Gin | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| 通配符 route-only `/files/*path` | 约 34.4 ns/op | 约 32.1 ns/op | 双方 0 B/op，0 allocs/op |

本轮完成 `go test ./web/...`、`go test -race ./web/...` 和 `go vet ./web/...`。基准受本机调度
影响，当前差距约 2 ns，继续以多轮中位数判断后续优化收益。

## P0-21 请求 Context wrapper 合并

RequestID、TraceContext、WithDB 和 WithRouter 现在共享一个请求级 Context wrapper。组合使用时
只创建一次 wrapper 和一次 `Request.WithContext`，同时保留 `c.Request.Context()` 的标准语义。
wrapper 不放回 Context 池复用，避免调用方保留请求 Context 后看到后续请求的数据。

| 场景 | lgobase | Gin 对照 | 内存 / 分配 |
| --- | ---: | ---: | ---: |
| Timeout 中间件 | 约 359–369 ns/op | 约 365–400 ns/op | 双方 592 B/op，5 allocs/op |
| RequestID + Trace + ORM Context | 约 609–778 ns/op | 约 555–680 ns/op | lgobase 608 B/op、11 allocs/op，Gin 800 B/op、15 allocs/op |

Timeout 保持标准 `context.WithTimeout` 和 `Request.WithContext`，只将超时判断改为直接比较
Context 的错误状态，没有改变父 Context 取消语义。父 Context 已取消时仍不会错误返回 504。

## P0-22 中间件链错误路径优化

profile 显示 `TraceContext` 在缺少 `X-Trace-Depth` 时调用 `strconv.Atoi("")`，错误对象成为
中间件链的稳定分配来源。现在使用无分配的数字扫描，只接受 0 到 64 的值，同时保留 `+2`、
`-0` 等原有 `strconv.Atoi` 兼容结果。

| 场景 | 优化前 | 优化后 | Gin 对照 |
| --- | ---: | ---: | ---: |
| RequestID + Trace + ORM Context | 608 B/op，11 allocs/op | 560 B/op，10 allocs/op | 800 B/op，15 allocs/op |
| 恢复 + RequestID + Trace + JSON | 2219 B/op，32 allocs/op | 2171 B/op，31 allocs/op | 2972 B/op，41 allocs/op |

`Request.WithContext` 和 Header 写入仍保持标准实现，避免改变请求 Context 生命周期和响应 Header
安全语义。中间件组合基准、深度值边界测试、race 和 vet 均通过。

## P0-23 默认错误响应快路径

profile 显示默认 404 和 405 每次都会为固定的错误结构执行 JSON 编码。现在对框架内置的两种
错误响应保存不可变 JSON 字节，仍通过统一的响应写入路径发送，并保留已提交响应保护。自定义
ErrorHandler 和其他错误内容继续使用原有 JSON 编码流程。

| 场景 | 优化前 | 优化后 | Gin 对照 |
| --- | ---: | ---: | ---: |
| 404 未匹配路由 | 约 470 ns/op，152 B，6 allocs | 约 242 ns/op，24 B，2 allocs | 约 330–385 ns/op，96 B，3 allocs |
| 405 方法不允许 | 约 550 ns/op，200 B，8 allocs | 约 330 ns/op，56 B，4 allocs | 约 375–490 ns/op，128 B，4 allocs |

错误响应 body、Content-Type、Allow Header、已提交响应和自定义错误处理均有回归测试。

## P0-24 绑定失败路径优化

绑定失败基准覆盖空 JSON、非法 JSON、unknown field、类型转换失败和 body 超限。lgobase 对已知
`Content-Length` 的请求直接使用 JSON decoder，避免先复制整个 body。未知长度的请求使用受限流，
仍然拒绝超过 `MaxBodyBytes` 的内容，并保持尾随 JSON 值校验。错误只返回安全的固定绑定错误，
不会把用户提交的值写入错误信息。

以下数据来自 Go 1.27.5、Apple M2，同一 benchmark writer，`-benchtime=1s -count=5`。Gin 的
unknown field 基准启用了 `EnableJsonDecoderDisallowUnknownFields`，body 超限基准使用同样的
16-byte `MaxBytesReader` 限制。处理器只写相同的 400 状态，避免把错误响应编码差异混入绑定测量。

| 场景 | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 空 JSON body | 约 58–63 ns/op | 约 208–260 ns/op | 24 B/op，1 alloc | 568 B/op，5 allocs |
| 非法 JSON | 约 493–518 ns/op | 约 464–506 ns/op | 808 B/op，15 allocs | 808 B/op，15 allocs |
| unknown field | 约 753–861 ns/op | 约 745–817 ns/op | 769 B/op，12 allocs | 769 B/op，12 allocs |
| 类型转换失败 | 约 586–634 ns/op | 约 554–617 ns/op | 800 B/op，10 allocs | 800 B/op，10 allocs |
| body 超限 | 约 60–66 ns/op | 约 386–424 ns/op | 24 B/op，1 alloc | 664 B/op，7 allocs |

与本轮改动前相比，非法 JSON 从约 1392 B/op、18 allocs 降到 808 B/op、15 allocs，unknown
field 从约 1355 B/op、15 allocs 降到 769 B/op、12 allocs，类型转换失败从约 1481 B/op、
14 allocs 降到 800 B/op、10 allocs。body 上限在已知长度时可以在 decoder 创建前拒绝，未知长度
仍走流式限制器。截断 JSON 现在通过 `io.ErrUnexpectedEOF` 直接分类，跳过错误字符串扫描。
绑定行为、尾随 JSON、未知长度 body 限制、race 和 vet 均有覆盖。

## P0-25 成功 JSON 绑定路径优化

成功绑定基准覆盖简单结构体和包含嵌套结构体、切片及校验标签的请求。校验规则现在在已有的
结构体 metadata 缓存中预编译，单次请求不再重复执行 `strings.Split`。已知 `Content-Length`
且 decoder 已消费完整 body 时，直接通过 `InputOffset` 判断没有尾随内容，跳过第二次 Decode。
存在空白、额外 JSON 值或未知长度时仍保留完整尾随内容校验。

以下数据来自 Go 1.27.5、Apple M2，同一 benchmark writer，`-benchtime=2s -count=3`。

| 场景 | 优化前 lgobase | 优化后 lgobase | Gin | 优化后内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 简单成功 JSON | 约 555–568 ns | 约 530–544 ns | 约 559–576 ns | lgobase 577 B/op，6 allocs，Gin 相同 |
| 嵌套、切片和校验标签 | 约 1491–1548 ns | 约 1228–1344 ns | 约 1267–1299 ns | lgobase 809 B/op，9 allocs，Gin 810 B/op，9 allocs |

嵌套成功绑定耗时下降约 17%–21%，分配从 1066 B/op、20 allocs 降到 809 B/op、9 allocs。
尾随 JSON 的已知长度和未知长度回归测试均保留，绑定测试、web 测试、race 和 vet 均通过。

## P0-26 查询、路径、Header、Cookie 和表单绑定优化

`bindExternal` 现在根据 metadata 中实际使用的来源懒加载 query、Header 和 Cookie。query-only
请求不再创建空 Header/Cookie/Form 容器，也不再复制 Header value slice。字符串切片参数直接
复用当前请求解析出的只读 `[]string`，避免重复创建切片和逐项反射赋值。没有路径参数时，
`Context.Bind` 也不再创建空 path map。重复 Cookie 名称仍保留全部值。

以下数据来自 Go 1.27.5、Apple M2，同一 benchmark writer，`-benchtime=5s -count=3`。Gin 的
外部绑定基准每轮清空 `Request.Form`、`PostForm` 和 `MultipartForm`，避免复用请求缓存造成失真。路径和 query 在
Gin 中分别执行 `ShouldBind` 与 `ShouldBindUri`，对应 lgobase 一次 `ShouldBind` 同时处理两类来源。

| 场景 | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| query 参数 | 约 808–880 ns | 约 1467–1607 ns | 552 B/op，8 allocs | 728 B/op，14 allocs |
| path + query | 约 504–625 ns | 约 1363–1510 ns | 448 B/op，5 allocs | 960 B/op，14 allocs |
| Header + Cookie | 约 483–501 ns | 约 702–723 ns | 248 B/op，4 allocs | 232 B/op，3 allocs |
| form-urlencoded | 约 1217–1401 ns | 约 1570–1620 ns | 1144 B/op，12 allocs | 1521 B/op，14 allocs |

query 和 path + query 长测在每轮清理 Gin 的 Request.Form 缓存后，lgobase 分别少 176 B、6 次
分配和少 512 B、9 次分配。Header/Cookie 和 form 也已低于 Gin 耗时，绑定来源优先级、重复
Cookie、类型转换和校验标签均有回归覆盖。

## P0-27 校验失败路径优化

校验失败时，`Errors` 现在只在首次失败时创建，并按场景预留合理容量，避免多字段失败时反复
扩容。`oneof` 的候选值在 metadata 构建阶段预编译，不再在每个请求中执行 `strings.Fields`。
成功校验路径不创建错误切片。

以下数据来自 Go 1.27.5、Apple M2，同一 benchmark writer，`-benchtime=1s -count=3`。

| 场景 | 优化前 lgobase | 优化后 lgobase | Gin | 优化后内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| JSON 两个校验错误 | 约 619–705 ns，745 B，9 allocs | 约 595–628 ns | 约 762–1303 ns | 697 B，8 allocs |
| JSON 多字段校验错误 | 约 948–1055 ns，1010 B，11 allocs | 约 863–905 ns | 约 1250–1375 ns | 833 B，8 allocs |
| query 校验错误 | 约 510–532 ns，536 B，6 allocs | 约 540–640 ns | 约 986–1019 ns | 584 B，6 allocs |

多字段校验错误减少 2 次分配和约 177 B，单字段校验错误减少 1 次分配和约 48 B。校验错误
内容、字段顺序、`oneof` 语义和安全错误消息均保持不变。

## P0-28 multipart/form-data 与文件上传路径优化

multipart 请求同时覆盖普通字段、文件字段和 body 超限。lgobase 与 Gin 使用相同的 multipart
payload、响应写入器和 `ParseMultipartForm` 入口。lgobase 的已知长度请求在进入解析器前执行总
大小检查，Gin 对照仍按其 benchmark 中的显式 `MaxBytesReader` 流程执行，因此 body 超限场景
体现了框架的提前拒绝收益。

以下是 Go 1.27.5、Apple M2、`-benchtime=2s -count=3` 的本轮结果。耗时受本机调度影响，内存和
分配次数更稳定。

| 场景 | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| multipart 普通字段 | 约 4489–5044 ns/op | 约 4376–5027 ns/op | 7066–7068 B/op，28 | 7067–7068 B/op，28 |
| multipart 文件字段 | 约 4250–4853 ns/op | 约 5527–11618 ns/op | 6488–6489 B/op，25 | 6490–6491 B/op，25 |
| 已知长度 body 超限 | 约 64.9–94.2 ns/op | 约 2779–3229 ns/op | 0 B/op，0 | 4829 B/op，14 |

普通字段的分配次数和内存已与 Gin 持平，文件字段的分配次数和内存也处于同一水平。已知长度
超限请求现在不读取 body、不创建 `MaxBytesReader`、不进入 multipart 解析，保留相同的错误类型，
因此该失败路径降为零分配。未知长度请求仍覆盖流式限制路径，避免通过优化绕过 body 上限。

### 绑定场景长测汇总

绑定场景使用 `-benchtime=5s -count=3` 同时运行 lgobase 和 Gin，Gin 对照每轮清理 Request 的
表单解析缓存，完整总表见
[`PRESSURE_TEST.md`](PRESSURE_TEST.md)。长测覆盖成功 JSON、嵌套 JSON、校验失败、query、
path + query、Header/Cookie、form、空 body、非法 JSON、unknown field、类型错误、body 超限和
multipart。主要场景已持平或由 lgobase 占优。

## P0-29 纯文本响应写入路径优化

`Context.String` 在底层 Writer 支持 `io.StringWriter` 时直接写入字符串，普通 Writer 仍使用
`[]byte` 回退。测试 Writer 的 Header、状态码和 body 行为与标准 `http.ResponseWriter` 保持一致。

以下是 Go 1.27.5、Apple M2、`-benchtime=2s -count=3` 的本轮结果。

| 场景 | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| `Context.String` + `io.StringWriter` | 约 114–127 ns/op | 约 125–126 ns/op | 16 B/op，1 | 48 B/op，1 |
| 路由直接 `WriteString` | 约 52.7–53.1 ns/op | 约 41.8–46.2 ns/op | 双方 8 B/op，1 | 双方 8 B/op，1 |

在支持字符串写入的响应器上，lgobase 的分配次数与 Gin 相同，内存少 32 B。普通 Writer、Gzip
包装器和已提交响应路径继续使用原有安全回退，完整 web 测试覆盖了这些行为。

## P0-30 Gzip 协商和内容类型判断优化

Gzip 中间件的编码协商从多次 `strings.Split` 改为索引扫描，内容类型从分割切片改为分号位置
截取。gzip 的质量值、通配符和首个匹配编码的选择规则保持不变。

以下数据来自 Go 1.27.5、Apple M2、`-benchtime=1s -count=1`。优化前数据使用同一版本代码中
保存的旧解析函数复现，优化后数据来自当前实现。

| 场景 | 优化前 | 优化后 | 变化 |
| --- | ---: | ---: | ---: |
| `Accept-Encoding: gzip` | 37.9 ns，32 B，2 allocs | 约 2.0 ns，0 B，0 allocs | 约减少 94.6% |
| `br, gzip;q=0.8` | 98.0 ns，80 B，3 allocs | 约 49–53 ns，0 B，0 allocs | 约减少 46%–50% |
| `br, gzip;q=0` | 90.8 ns，80 B，3 allocs | 约 44 ns，0 B，0 allocs | 约减少 51% |

压缩响应本身仍由标准库 `compress/gzip` 负责，压缩级别和输出内容没有改变。新增的协商测试
覆盖大小写、质量参数、通配符、非法质量值和不支持编码，现有 Gzip response 行为测试继续通过。

### Gin Gzip 对照

使用 `gin-contrib/gzip v1.2.12`，双方使用相同的响应 body、`Accept-Encoding: gzip` 请求头和
benchmark writer。Gin 插件和本轮优化后的 lgobase 都使用池化 `gzip.Writer`。

| 场景 | lgobase | Gin + gin-contrib/gzip | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| gzip 压缩响应，池化前 | 约 116–121 µs/op | 约 2.59–2.97 µs/op | 约 1.077 MB/op，19 | 约 201–203 B/op，5 |
| gzip 压缩响应，池化后 | 约 3.21–3.52 µs/op | 约 3.17–3.39 µs/op | 约 364–393 B/op，5 | 约 198–219 B/op，5 |

池化后 lgobase 的耗时已经与 Gin 处于同一范围，分配次数相同，内存差距约 150–190 B。剩余差异
主要来自两边中间件包装器和响应状态管理，不再是 gzip 压缩器创建成本。

## P0-36 Gzip 字符串响应内存收敛

CPU 和内存 profile 显示，`Context.String` 经过 Gzip Writer 时会退化成临时 `[]byte`。Gin 的
Gzip Writer 暴露了 `WriteString` 路径，lgobase 现在也提供该路径，并使用有上限的 32 KiB
字符串缓冲池。超过上限的缓冲不会归还池，避免大响应长期占用池内存。缓冲只在同步压缩期间
使用，不保留调用方字符串。

短基准和 10 秒 × 3 次长测均使用相同 body、请求和 Gin 1.13.0 对照。

| 场景 | lgobase | Gin | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| Gzip 字符串响应长测 | 约 2536–2593 ns/op | 约 2581–3211 ns/op | 136–141 B/op，5 | 201–202 B/op，5 |

Gzip 的内存分配从池化后的约 364–393 B 降到 136–141 B，分配次数保持 5 次，耗时与 Gin
区间重叠。Gzip Header、Vary、内容类型判断、空响应和错误响应语义保持不变。完整 web 测试、
race 和 vet 已通过。

## P0-31 Gzip Writer 池化

lgobase 增加了受控 `sync.Pool`。压缩器从池中取出后通过 `Reset` 绑定当前响应，关闭后重置到
`io.Discard` 再归还，避免跨请求保留响应 Writer。无压缩、空响应、错误状态和请求 panic 路径
不会创建压缩器，现有响应清理流程保持不变。

池化前每次压缩请求约分配 1.077 MB，池化后降到约 364–393 B。完整 web 测试、竞态测试、Gin
对照 benchmark 和错误响应回归均已通过。

## P0-32 HTML 模板渲染路径优化

HTML 基线使用相同的 `html/template` 模板、数据、状态码和 benchmark writer。lgobase 的内置
`TemplateSet.Render` 现在从共享 `sync.Pool` 获取 `bytes.Buffer`，模板执行出错时先归还 buffer，
成功写入响应后再清空归还。`Context.HTML` 对内置 TemplateSet 使用该路径，自定义 Renderer
仍保持原有接口和行为。

| 场景 | 优化前 lgobase | 优化后 lgobase | Gin 1.13.0 | 优化后内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| HTML 成功渲染 | 约 655–689 ns/op | 约 675–690 ns/op | 约 630–636 ns/op（基线） | 400 B、12 → 288 B、10，Gin 320 B、10 |

优化后多轮结果受调度影响，耗时与 Gin 处于同一范围，分配次数少 2 次，内存少约 32 B。模板
错误仍不会提交响应，新增了错误回归测试。

## P0-33 Redirect 成功路径对照

Redirect 使用相同的 `http.Redirect`、302 状态、目标 URL 和 benchmark writer。lgobase 额外保留
了 CRLF 注入校验，并在状态码非法时返回错误，不改变合法重定向的标准库行为。

| 场景 | lgobase | Gin 1.13.0 | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 302 重定向 | 约 353–387 ns/op | 约 384–474 ns/op | 256 B/op，6 | 288 B/op，7 |

Redirect 已经快于 Gin，内存少约 32 B，分配少 1 次。本项没有修改生产代码，只增加了 Gin
对照 benchmark 和文档记录。

## P0-34 响应状态、Header 和 Cookie 辅助路径对照

本轮使用相同的路由、请求、benchmark writer 和响应操作。Header 对照分别使用
`Context.Header().Set` 与 Gin 的 `Context.Header`，Cookie 对照统一使用
`Header().Add("Set-Cookie", cookie.String())`，避免把 Cookie 序列化差异误判为框架差异。
状态路径都只提交 204 响应。

以下数据来自 Go 1.27.5、Apple M2、`-benchtime=2s -count=5`。耗时受调度影响，内存和分配次数
更稳定。

| 场景 | lgobase | Gin 1.13.0 | lgobase 内存 / 分配 | Gin 内存 / 分配 |
| --- | ---: | ---: | ---: | ---: |
| 状态码 204 | 约 30.9–31.7 ns/op | 约 31.8–35.0 ns/op | 0 B/op，0 | 0 B/op，0 |
| Header 写入 | 约 98.5–104.0 ns/op | 约 120.5–127.2 ns/op | 16 B/op，1 | 16 B/op，1 |
| Cookie Header 写入 | 约 225.5–267.7 ns/op | 约 237.7–272.8 ns/op | 144 B/op，2 | 144 B/op，2 |

三条路径都没有稳定的分配或内存劣势。Header 和状态码路径的耗时与 Gin 持平或更快，Cookie
耗时区间明显重叠，当前没有足够证据支持修改生产代码。本项只增加对照 benchmark，保留标准
`http.Header`、Cookie 序列化和响应提交语义。

## P0-35 JSON 响应提交检查收敛

CPU profile 复核了成功 JSON 响应路径。`Context.JSON` 在序列化前已经完成响应提交检查，原实现
在内部写入函数中再次检查。现在已拆分出完成前置检查后的内部写入路径，默认错误响应等其他调用
仍保留完整检查。

Go 1.27.5、Apple M2、`-benchtime=3s -count=5` 的结果为，lgobase 约 1168–1195 ns/op、
1450 B/op、17 allocs，Gin 约 1158–1198 ns/op、1450 B/op、17 allocs。耗时区间完全重叠，
内存和分配次数没有变化，因此本项只减少成功路径的一次重复状态判断，不宣称有稳定的耗时提升。
JSON 序列化错误、已提交响应、HEAD、204 和 304 的行为保持不变。
