# Web 性能优化清单

这份清单以 [`PERFORMANCE.md`](PERFORMANCE.md) 中的 Gin 对比结果为基线。每次只完成一个
编号，单独提交代码、测试和 benchmark 结果，避免多个改动互相掩盖收益。

## 当前基线

| 场景 | lgobase 耗时 | Gin 耗时 | lgobase 内存 | Gin 内存 | lgobase 分配 | Gin 分配 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 路由 + JSON | 1063 ns/op | 1003 ns/op | 1450 B/op | 1450 B/op | 17 | 17 |
| 恢复 + Request ID + Trace + JSON | 2294 ns/op | 2365 ns/op | 2204 B/op | 2972 B/op | 32 | 41 |

基线来自 Apple M2、Go 1.27.5、Gin 1.11.0，每项运行 2 秒并重复 5 次，表格取中位数。

## 优先级清单

### P0-1 路由路径解析降分配（已完成）

现状是请求路径经过 `strings.Split` 形成段切片，参数匹配还会复制参数切片。目标是为常见
静态路径和单参数路径减少临时字符串、切片和递归对象。

验证方式是保持路由优先级、编码、通配符和 404/405 行为不变，单独比较路由 + JSON benchmark。

本次改动用固定容量的小路径数组解析常见请求路径，避免 `strings.Split` 的请求期切片分配。
五轮 benchmark 中路由 JSON 的中位数从 1116 ns/op、1841 B/op、23 allocs/op 变为
1064 ns/op、1809 B/op、22 allocs/op。与 Gin 的差距从约 14.1% 降到约 10.6%，分配次数
减少 1 次，内存减少约 1.7%。

### P0-2 请求 Context 和 ResponseWriter 复用（已完成）

现状是每个请求创建 `Context` 和 `responseWriter`。可以使用受控 `sync.Pool`，请求结束时
清理 Request、Writer、处理器、参数、绑定配置、临时文件清理函数和请求值。

验证方式是增加并发竞态测试，确认请求之间没有状态串扰，也不能让 Context 在请求结束后继续
使用内部状态。

本次增加受控 `sync.Pool`，请求结束时清理 Request、Writer、处理器、参数、绑定配置、请求值
和临时文件清理函数。路由 JSON 从 22 降到 20 allocs/op、1809 降到 1538 B/op，中间件链
从 48 降到 45 allocs/op、3435 降到 3133 B/op。竞态测试和请求状态隔离测试均通过。

### P0-3 处理器链预组合（已完成）

现状是 `ServeHTTP` 每次把全局处理器和路由处理器 append 到新的切片。路由冻结后可以缓存
完整链，或者让 Context 分开遍历全局链和路由链，避免请求路径上的组合切片。

验证方式是覆盖全局中间件、组中间件、路由处理器、`Next`、`Abort` 和后置逻辑。

本次为每条路由缓存全局中间件和路由处理器组成的完整链，并使用版本号在 `Use` 更新后刷新。
路由组顺序、`Next`、`Abort` 和后置逻辑保持不变。路由专用参数路径从 3 降到 2 allocs/op，
静态路径从 2 降到 1 allocs/op。完整路由 JSON 和中间件链也各减少 1 次分配。

### P0-4 参数存储减少复制（已完成）

现状是参数匹配过程中用 `appendParams` 逐段复制 `Params`。可以在匹配过程中使用固定容量
的小数组，只有超过内联容量时才分配，或者把参数键和值存入路由匹配结果的连续缓冲区。

验证方式是分别测试零参数、单参数、多参数和通配符路径，并检查 `Params()` 仍然返回独立副本。

本次将参数追加改为复用已有切片容量，并参考 Gin 增加 Engine 级参数切片池。单参数路径从
2 降到 1 alloc/op、80 降到 48 B/op。多参数路径从 10 降到 2 allocs/op、1457 降到
304 B/op，耗时从约 566 降到 261 ns/op。`Params()` 仍然返回独立副本。

### P0-5 JSON 响应分配优化（尝试后撤回）

现状是 `Context.JSON` 先 `json.Marshal` 再写入响应。需要用独立 benchmark 区分 JSON 编码、
响应包装和路由匹配的成本，再决定是否引入受控缓冲池或保持标准库编码路径。

验证方式是比较固定结构体、map、切片和编码错误，确保错误不会发送半截响应。

验收目标是 JSON 场景减少内存分配，同时不改变字段、转义和错误语义。

曾尝试使用池化 Context 中的 Header 切片，基准显示可以减少 1 次分配和 16 B/op。跨响应
生命周期测试发现，响应记录器可能继续引用该切片，后续请求复用 Context 时会改写旧响应的
Header。为保持响应正确性和并发安全，已恢复 `Header.Set`，当前基线保留为 18 allocs/op
和 1499 B/op。

### P0-6 路由匹配结果消除临时对象（已完成）

现状是路由树匹配成功后创建 `*routeMatch` 临时对象，再由调用方读取 value 和 params。
可以直接返回三个结果值，避免成功匹配时的对象分配。

本次将匹配函数改为直接返回 value、params 和 found。静态、单参数路由从 1 alloc/op 降到
0 alloc/op，多参数路由从 2 降到 1 alloc/op。完整路由 JSON 从 18 降到 17 allocs/op、
1499 降到 1451 B/op。路由行为、参数顺序、竞态测试和 `go vet` 均通过。

### P0-7 静态路由完整路径快速命中（已完成）

静态路由不需要路径分段和树遍历，可以在每个方法树中保存完整路径索引。命中静态索引时
直接返回处理器值，参数路由和通配符路由继续走原有匹配逻辑。

本次为静态路由增加完整路径 map，并在注册快照复制时同步复制。静态路由专用 benchmark
从约 150 ns/op 降到约 110 ns/op，保持 0 allocs/op。路由快照、方法不匹配、404 和参数
路由测试均通过。

### P0-8 Engine 级 Context 与参数存储合并（已完成）

现状是 Context 使用包级池，参数使用 Engine 级独立池。每次请求需要分别获取两个池对象，
参数匹配完成后还要把参数切片交接给 Context。可以仿照 Gin，把参数存储放进 Engine 自己的
Context 池中，让一次请求只获取一个池对象。

本次将 Context 池移到 Engine，并把参数存储放入 Context。静态路由中位数从约 110 ns 降到
96 ns，单参数路由从约 150 ns 降到 126 ns。多参数路由保持 1 alloc/op，完整 JSON 路由
保持 17 allocs/op。请求状态隔离、跨 Engine 使用和竞态测试均通过。

### P1-1 请求上下文注入优化

现状是 Request ID 和 TraceContext 各自创建 `context.WithValue`，同时写入 Context 值和
`web.Context` 值。应先用 profile 确认它们是否是主要成本，再考虑内部聚合值或惰性读取。

验证方式是保持现有 logger、ORM 和 `RequestContext()` 兼容性，不能直接删除字符串键。

验收目标是中间件场景至少减少 2 次分配，日志和 ORM trace 字段完整。

本次新增请求元数据 Context，同时保存 Request ID、Trace ID、client service 和 trace depth，
并在 RequestID 与 TraceContext 按任意顺序执行时复用同一个包装器。typed key 和历史字符串
key 的读取方式保持兼容。中间件链从 42 降到 34 allocs/op、3055 降到 2574 B/op，五轮
中位数耗时为 2331 ns/op。正向和反向中间件顺序、竞态测试、完整 Web 测试及 `go vet` 均通过。

### P1-2 响应写入器能力快照（已完成）

现状是 `responseWriter` 每次写入都检查底层接口能力。可以在创建时缓存 `Flusher`、`Hijacker`、
`ReaderFrom` 和 `StringWriter` 能力，减少重复类型断言。

验证方式是覆盖普通响应、流式响应、文件发送、Hijack 和 gzip 包装器。

验收目标是常规响应耗时下降，扩展接口行为保持一致。

本次在 `responseWriter` 初始化时缓存底层 Writer 的 `StringWriter`、`ReaderFrom`、`Flusher`、
`Hijacker` 和 `Pusher` 能力，请求结束时清空，避免池化对象保留底层 Writer。能力调用微基准
从 2.747 ns/op 降到 2.224 ns/op，减少约 19%。普通路由 JSON 和中间件链的完整基准没有
回退，所有能力的现有行为测试、竞态测试和 `go vet` 均通过。

### P1-3 并发 benchmark 和 pprof 复核（已完成）

在串行 benchmark 达到稳定结果后，增加 `RunParallel`、CPU profile 和 memory profile。并发
数据用于发现锁竞争，profile 用于确认优化没有只针对 benchmark 表面数字。

验证方式是同一机器、同一 Go 版本、同一 Gin 版本重复运行，记录中位数和波动范围。

验收目标是每次优化同时保留串行和并发结果，任何回退超过 5% 都需要解释。

本次增加 Lgo 与 Gin 的 `RunParallel` 路由 JSON 和中间件链 benchmark，并采集 CPU、内存
profile。8 线程下路由 JSON 约 362 ns/op、9 allocs/op，中间件链约 1956 ns/op、26
allocs/op。CPU profile 的主要成本是 RequestID 和 TraceContext 使用 UUID 生成器时的系统
随机数读取，内存 profile 的主要分配来自 `Context.Set`、`Request.WithContext` 和 JSON
编码，没有发现锁竞争热点。该结果为后续优化提供了 profile 基线。

### P1-4 池化 Context 的 values map 复用（已完成）

现状是请求结束时直接丢弃 `Context.values`，下一次请求第一次调用 `Set` 需要重新创建 map。
可以清空小型 map 并留在 Context 池中，同时丢弃超过阈值的 map，避免大对象长期保留。

本次对不超过 16 个键的 map 使用 `clear` 复用，较大的 map 仍然释放。中间件链从 34 降到
32 allocs/op、2574 降到 2237 B/op，五轮中位数耗时从 2331 降到 2288 ns/op。状态隔离、
竞态测试和 `go vet` 均通过。

### P1-5 ORM 依赖 Context 合并（已完成）

`WithORM` 连续调用 `SetDB` 和 `SetRouter` 时，原先会创建两次 `Request.WithContext`。可以
让两个依赖复用同一个请求包装器，同时保留 `DBFromContext` 和 `RouterFromContext` 的读取
方式。

本次增加请求依赖 Context，连续设置依赖时只创建一次 Request 副本。专用 benchmark 从
405.9 ns/op、993 B/op、9 allocs/op 降到 324.0 ns/op、608 B/op、7 allocs/op。重复设置时
最新 DB 和 Router 值的行为测试、竞态测试和 `go vet` 均通过。

### P1-6 高频 Context 值专用槽位（已完成）

RequestID 和 TraceContext 每次都会写入四个固定键，继续走通用 map 会产生字符串哈希和查找
开销。为这些键增加池化 Context 内的专用槽位，其他业务键仍然使用通用 map，保持 `Set/Get`
的通用行为。

本次将 `request_id`、`trace_id`、`client_service` 和 `trace_depth` 映射到四个槽位。恢复
安全 Header 写入后，最终中间件链为 33 allocs/op、2253 B/op，五轮中位数耗时为
2231 ns/op。8 线程并发中位数约 1889 ns/op、24 allocs/op，竞态测试和 `go vet` 均通过。

### P0-9 HTTP 方法直接索引（已完成）

请求方法通常已经是标准化的大写字符串。方法树先直接查找该方法，只有未命中时才执行
规范化和字符校验，保留自定义方法和非法方法的错误语义。

本次为大写方法增加直接索引路径。单参数路由中位数从约 126 ns 降到 103 ns，静态路由从
约 96 ns 降到 88 ns，均保持 0 allocs/op。多参数路由样本波动较大，暂未计入稳定收益。

### P0-10 静态路由 Engine 快路径（已完成）

静态路由命中后不需要参数池、路径分段或参数匹配。可以在 Engine 中先查询静态索引，命中后
直接创建 Context 并执行处理器链，参数和通配符请求继续使用完整匹配流程。

本次增加 `MatchStatic` 并在 `ServeHTTP` 中使用静态专用分支。静态 route-only benchmark
从约 88 ns/op 降到 81 ns/op，保持 0 allocs/op。完整 JSON 参数路由没有回退，404、405、
处理器状态写入和竞态测试均通过。

## 单项交付流程

1. 运行基线 benchmark 并保存原始输出。
2. 只实现一个编号的改动。
3. 补充行为测试和分配回归测试。
4. 运行 `go test ./web/...`、`go test -race ./web/...` 和 `go vet ./web/...`。
5. 运行相同参数的 Gin 对比 benchmark。
6. 更新 `PERFORMANCE.md`，记录耗时、内存、分配次数和结论。
7. 单独提交，确认结果后再开始下一个编号。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-12、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项继续评估 Timeout 等中间件中的
`Request.WithContext` 请求期开销，只有在不改变标准 `c.Request.Context()` 语义时才进行合并。
### P0-11 静态请求 Context 热路径收敛（已完成）

静态处理器通常不会使用模板、绑定或 multipart。Context 现在只在这些 API 首次调用时读取
Engine 配置，避免每个静态请求执行两次原子配置读取。responseWriter 嵌入 Context 池对象，
请求开始时不再获取第二个池对象。静态分支显式回收 Context，避免 defer 开销。可选的响应
Writer 能力在首次使用时加载，保持 `WriteString`、`ReadFrom`、`Flush`、`Hijack` 和 `Push`
行为。

静态 route-only 约 39 ns/op，保持 0 B/op 和 0 allocs/op。HTML、Bind、ShouldBindJSON、
multipart 上传及响应 Writer 能力测试均通过。

### P0-12 标准 HTTP 方法直接索引（已完成）

标准 HTTP 方法树指针现在保存在固定数组中。静态命中时先读取数组，再查完整路径索引。非
标准方法仍走 map 和原有规范化逻辑，路由快照复制会同步复制标准方法数组。

当前静态 route-only 约 39 ns/op，单参数约 94 ns/op，多参数约 249 ns/op。三者保持原有
分配指标，`go test -race ./web/...` 和 `go vet ./web/...` 已通过。

### P0-14 单处理器执行快路径（已完成）

没有全局中间件时直接使用路由本地 handler 切片，单 handler 链由 `Context.Next` 走直接调用
路径。处理器内部的 `Next`、`Abort` 和后置逻辑保持原语义。

静态 route-only 约 25.5 ns/op，Gin 约 24.7 ns/op，双方保持 0 B/op 和 0 allocs/op。完整
JSON 和中间件链基准没有回退，竞态测试和 vet 已通过。

### P0-15 单参数路由直接提取（已完成）

单参数且其余部分为静态段的路由在注册时保存前缀、后缀和参数名。请求命中时直接校验边界
并提取参数，参数-only 路由表同时跳过静态查找，避免路径分段和树递归。单参数 route-only 从约 72 ns/op 降到约 38 ns/op，
保持 0 B/op 和 0 allocs/op。空参数、斜杠、查询符号、片段符号和静态优先级均有回归测试。

### P0-16 Context 回收无状态快路径（已完成）

只有存在 cleanup 或 Writer 能力缓存时才执行对应清理，普通静态和参数请求减少无效状态操作。
请求对象、数据库、路由、模板和绑定配置仍会在回收时清除。静态路由约 26 ns/op，单参数路由
约 40–44 ns/op，竞态测试和 vet 已通过。

### P0-17 单参数成功匹配专用入口（已完成）

参数-only 路由表现在先走 `MatchSingleParam`，直接使用预计算的前缀、后缀和参数名。失败
时回退 `MatchWithParams`，保持完整路由语义。单参数 route-only 已降到约 30–32 ns/op，
与 Gin 的约 30–33 ns/op 持平，双方保持 0 B/op 和 0 allocs/op。

### P0-19 多参数路由 Gin 风格快路径（已完成）

参考 Gin `tree.go:getValue`，多参数路由注册时保存静态段和参数名，请求时单次扫描路径并
直接写入调用方 Params 存储。多参数 route-only 从约 190 ns/op 降到约 58 ns/op，Gin 约
72 ns/op，双方保持 0 B/op 和 0 allocs/op。冲突形状、通配符和非法路径回退到通用匹配逻辑。

### P0-18 JSON 标准响应写入快路径（已完成）

参考 Gin 的 JSON renderer，标准 `responseWriter` 现在直接提交状态和 JSON body。替换过的
`Context.Writer` 仍走通用路径，Content-Type 继续使用安全的 `Header.Set`，避免池化 Header
slice 造成旧响应被后续请求改写。路由 + JSON 约 950–990 ns/op，已与 Gin 处于同一范围，
双方保持 1450 B/op 和 17 allocs/op。

### P0-13 单静态路由直接比较（已完成）

方法树只有一条静态路由时跳过路径 map 查找，直接比较保存的路径字符串。存在多条静态路由
时继续使用 map。长测约 38 ns/op，保持 0 B/op 和 0 allocs/op，行为回归测试通过。

### P0-20 通配符路由 Gin 风格快路径（已完成）

参考 Gin `tree.go:getValue` 的 `catchAll` 分支，静态前缀加单个末尾通配符的路由在注册时
保存前缀和参数名，请求时直接切出剩余路径并写入 Params，避免路径分段和 `strings.Join`。
`MatchFast` 合并单参数、多参数和通配符的成功匹配入口，只进行一次方法树查找。

通配符 route-only 约 34 ns/op，Gin 约 32 ns/op，双方保持 0 B/op 和 0 allocs/op。空段、查询
符号、片段符号和 `/files` 空剩余语义均有测试，快路径失败时回退通用树匹配。`go test`、race
和 vet 已通过。

### P0-21 请求 Context wrapper 合并（已完成）

RequestID、TraceContext、WithDB 和 WithRouter 共享一个请求级 wrapper，只执行一次
`Request.WithContext`。wrapper 不复用，保证调用方保留的请求 Context 不会在后续请求中被修改。
Timeout 保留标准 `context.WithTimeout` 语义，只将超时错误判断改为直接比较。

RequestID、Trace 和 ORM Context 组合场景为 608 B/op、11 allocs/op，Gin 对照为 800 B/op、
15 allocs/op。Timeout 场景双方均为 592 B/op、5 allocs/op，耗时处于同一范围。完整 Web 测试、
race 和 vet 均通过。

### P0-23 默认错误响应快路径（已完成）

默认 404 和 405 响应改为复用不可变 JSON 字节，跳过固定错误结构的重复编码。自定义
ErrorHandler 继续使用原有流程，已写响应仍然不会追加错误 body。

404 从约 470 ns/op、152 B、6 allocs 降到约 242 ns/op、24 B、2 allocs。405 从约 550 ns/op、
200 B、8 allocs 降到约 330 ns/op、56 B、4 allocs。两项耗时均低于 Gin 对照，错误 body、Allow
Header、Content-Type 和自定义错误处理测试已覆盖。

### P0-22 中间件链错误路径优化（已完成）

profile 发现 `TraceContext` 对缺省或非法 `X-Trace-Depth` 调用 `strconv.Atoi`，错误路径每次
产生分配。改为手写数字范围校验，保留 0 到 64、带正号和 `-0` 的兼容行为。

RequestID + Trace + ORM Context 从 608 B/op、11 allocs/op 降到 560 B/op、10 allocs/op。完整
恢复、RequestID、Trace 和 JSON 链从 2219 B/op、32 allocs/op 降到 2171 B/op、31 allocs/op。
`Request.WithContext` 和 Header 写入保持标准实现，避免改变请求生命周期和响应安全语义。

### P0-24 绑定失败路径优化（已完成）

绑定 JSON 时，已知 `Content-Length` 的请求现在直接交给 decoder，避免先执行整段 body 的复制。
未知长度的请求使用 `bodyLimitReader` 流式限制到 `MaxBodyBytes + 1`，在解码后排空输入并判断是否
超限。尾随 JSON 值仍会被拒绝，body 超限优先于 JSON 语法错误，保持原有安全语义。

JSON 类型和语法错误通过类型分支归一化，只有 unknown-field 需要检查标准库错误前缀，避免调用
`UnmarshalTypeError.Error()` 产生额外字符串分配。空的 `http.NoBody` 请求直接返回 `ErrEmptyBody`。
截断 JSON 产生的 `io.ErrUnexpectedEOF` 也直接按哨兵判断，避免无意义的错误字符串扫描。

绑定失败基准覆盖空 body、非法 JSON、unknown field、类型转换失败和 body 超限。常见失败场景的
内存和分配已经与 Gin 持平，空 body 与已知长度超限还少于 Gin。绑定单元测试、web 测试、race 和
vet 已通过。

### P0-25 成功 JSON 绑定路径优化（已完成）

成功 JSON 绑定现在复用 metadata 中预编译的校验规则，避免每个请求重复拆分 `validate` 标签。
已知长度且首个 JSON 值正好消费完整 body 时，通过 `Decoder.InputOffset` 跳过第二次 Decode。尾随
空白、额外 JSON 值和未知长度请求仍执行完整校验。

简单成功 JSON 从约 555–568 ns 降到 530–544 ns，分配从 593 B、7 allocs 降到 577 B、6 allocs。
嵌套结构体、切片和校验标签从约 1491–1548 ns、1066 B、20 allocs 降到 1228–1344 ns、809 B、
9 allocs，已达到或略优于 Gin 对照。相关回归测试、race 和 vet 已通过。

### P0-26 外部参数绑定路径优化（已完成）

`bindExternal` 按 metadata 中实际出现的来源懒加载 query、Header 和 Cookie，去掉无关容器创建
及 Header value 复制。字符串切片直接复用当前请求的只读值切片，避免逐项反射分配。没有路径
参数时 `Context.Bind` 不再创建空 map。Cookie 使用 `CookiesNamed`，重复名称仍保留全部值。

query、path + query、Header + Cookie 和 form-urlencoded 基准均已加入 integration benchmark。
lgobase 的耗时已低于 Gin，query 约 931–1024 ns，path + query 约 587–600 ns，Header/Cookie
约 483–501 ns，form 约 1217–1401 ns。绑定单元测试、web 测试、race 和 vet 已通过。

### P0-27 校验失败路径优化（已完成）

校验失败时延迟创建 `Errors`，首次失败按字段数量预留容量，减少多字段失败的切片扩容。`oneof`
候选值在 metadata 构建阶段编译，避免请求内重复执行 `strings.Fields`。成功校验路径不增加错误
切片分配。

JSON 两个校验错误从约 745 B、9 allocs 降到 697 B、8 allocs，多字段校验错误从 1010 B、11
allocs 降到 833 B、8 allocs。校验错误 benchmark、绑定单元测试、web 测试、race 和 vet 已通过。

### P0-28 multipart/form-data 与文件上传路径优化（已完成）

`Context.MultipartForm` 现在直接使用标准库的 `ParseMultipartForm` 进行媒体类型判断，避免
重复调用 `mime.ParseMediaType`。已知 `Content-Length` 超过 `MaxBodyBytes` 时在读取和解析前直接
返回 `binding.ErrBodyTooLarge`。未知长度请求继续使用 `http.MaxBytesReader`，因此分块请求仍受
到相同的总大小限制。multipart 临时文件清理从每次请求注册闭包改为 Context 回收阶段直接调用
`RemoveAll`，保留 panic、恢复和错误返回路径上的清理保证。

新增了已知长度超限不读取 body、非 multipart 错误映射和 multipart 对照 benchmark。所有上传文件
仍必须经过文件名安全校验，目标路径仍由应用显式选择。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-28、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项
继续评估剩余中间件和响应辅助 API 的请求期分配，必须先用 profile 确认收益，再保持标准 HTTP 语义和
请求生命周期安全。

### P0-29 纯文本响应写入路径优化（已完成）

`Context.String` 现在优先调用底层 `io.StringWriter`，避免在支持字符串写入的 ResponseWriter
上先创建 `[]byte`。普通 Writer、压缩包装器和自定义 ResponseWriter 继续使用原有字节切片回退，
并保留 Content-Type、HEAD、204、304 和响应提交状态语义。

新增了底层 `WriteString` 调用测试和 Gin 对照 benchmark。标准响应记录器的回退路径没有改变，
支持 `io.StringWriter` 的 Writer 则减少了一次 body 临时内存分配。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-29、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项
继续用 profile 检查 HTML、重定向和压缩响应的请求期开销，任何修改都必须保持响应提交和内容编码语义。

### P0-30 Gzip 协商和内容类型判断优化（已完成）

Gzip 中间件的 `Accept-Encoding` 解析改为索引扫描，避免常见请求中的 `strings.Split` 临时切片，
并保留 gzip、通配符、质量参数和首个匹配编码的既有语义。内容类型判断改为分号索引切片，避免
为媒体类型创建额外的字符串切片。

新增了大小写、质量参数、通配符和拒绝场景测试，并保留压缩 body、Vary、Content-Encoding 和
不支持内容类型的回归测试。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-30、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项
继续评估 HTML 模板执行和重定向成功路径，优先处理有稳定分配收益且不改变安全校验的代码。

### P0-31 Gzip Writer 池化（已完成）

Gin 对照显示，`gin-contrib/gzip v1.2.12` 通过 `sync.Pool` 复用 `gzip.Writer`。lgobase 现在也
使用受控池，压缩响应约为 3.21–3.52 µs、364–393 B、5 allocs，Gin 约为 3.17–3.39 µs、198–219 B、
5 allocs。池化前的 116–121 µs、1.077 MB、19 allocs 差距已经消除。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-31、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项
继续对 HTML 模板和重定向成功路径做 Gin 对照，先确认稳定热点，再决定是否修改。

### P0-32 HTML 模板渲染路径优化（已完成）

HTML 成功渲染使用共享 `sync.Pool` 复用 `bytes.Buffer`，模板执行错误时在响应提交前归还 buffer。
内置 `TemplateSet` 走池化 Render 路径，自定义 Renderer 保持原有 `Execute` 接口。基准中分配从
12 次降到 10 次，内存从 400 B 降到 288 B，Gin 对照为 10 次、320 B。模板错误、HTML 转义和
响应提交顺序均有回归测试。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-32、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。下一项
对重定向成功路径做 Gin 对照，重点检查标准库 URL 校验和 Header 写入的分配成本。

### P0-33 Redirect 成功路径对照（已完成）

302 重定向已与 Gin 1.13.0 使用相同请求和目标 URL 对照。lgobase 约 353–387 ns、256 B、6 allocs，
Gin 约 384–474 ns、288 B、7 allocs。现有 CRLF 校验和状态码校验保持不变，本项没有生产代码优化。

## 当前建议顺序

P0-1 至 P0-4、P0-6 至 P0-36、P1-1 至 P1-6 已完成。P0-5 的 Header 直接写入方案已撤回。
响应状态、Header、Cookie、query 绑定和 Gzip 内存路径已完成最终 Gin 对照。下一步进入 API 使用
手册、封板清单和生产前验证，不再进行没有 profile 证据的微优化。

### P0-34 响应状态、Header 和 Cookie 辅助路径对照（已完成）

状态码和 Header 写入与 Gin 持平或更快，Cookie 使用完全相同的 Header 写入和标准库序列化，内存
和分配次数均为 144 B、2 allocs。Cookie 的耗时区间与 Gin 重叠，没有稳定差距，因此本项不修改
生产代码，只保留基线 benchmark 和结果记录。

### P0-35 JSON 响应提交检查收敛（已完成）

成功 JSON 路径复用已经完成的响应检查，默认错误响应继续走带检查的通用路径。基准中内存和分配
次数与 Gin 持平，耗时区间重叠，因此不宣称稳定提速。HEAD、204、304、序列化错误和已提交响应
测试保持通过。

### P0-36 Gzip 字符串响应内存收敛（已完成）

Gzip Writer 增加 `WriteString` 路径，使用上限为 32 KiB 的临时字符串缓冲池，避免 `Context.String`
在压缩响应中创建重复的字节切片。长测内存为 136–141 B，Gin 为 201–202 B，分配次数均为 5。
超过上限的缓冲不会归还池，保持内存上界和响应生命周期安全。
