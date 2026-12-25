# lgobase HTTP 框架开发计划

## 1. 目标和边界

HTTP 框架基于标准库 `net/http` 实现，提供路由、请求上下文、中间件、参数绑定、
校验、响应渲染和服务器生命周期管理。框架实现自己的请求处理层，不依赖 Gin 的运行时。
现有 `httpclient` 继续作为 HTTP 客户端包保留，服务端框架使用独立目录，避免客户端和
服务端职责混在一起。

首要目标是安全、可预测和高并发下的低开销。性能目标是常见路由、参数绑定和中间件场景
达到或超过 Gin 的同等测试结果。性能结论必须基于相同 Go 版本、相同请求处理逻辑和相同
响应内容进行测量。

## 2. 总体设计决定

- 以 `http.Handler` 和 `http.Server` 为基础，不重新实现 TCP、TLS、HTTP/1.1 或 HTTP/2。
- 路由使用压缩 Radix Tree。静态段优先于路径参数，路径参数优先于通配符。
- 路由注册发生在服务启动前。服务启动后冻结路由表，避免请求路径上的写锁。
- 使用 Gin 风格的 `HandlerFunc`、处理器链、`Next` 和 `Abort` 语义，保持调用方式直观。
- `Context` 包装 `*http.Request` 和 `http.ResponseWriter`，请求的标准 Context 通过
  `Request.Context()` 传递给 ORM，不把 Context 保存到全局对象。
- 结构体绑定使用常见标签 `json`、`form`、`query`、`path`、`header` 和 `cookie`。
  校验使用 `validate` 标签，标签解析结果做缓存。
- 数据库调用继续使用显式 Context，例如 `db.FindContext(ctx, query, &dest)`。
- 默认不记录完整请求体、Cookie、Authorization 和敏感响应。日志字段采用现有 logger
  的结构化格式，并支持脱敏和关闭响应体记录。
- 普通参数只作为数据绑定，不会被拼入 SQL、路由模板、响应头或日志模板。需要动态标识符
  时使用允许列表和专门校验。

## 3. 目标目录结构

第一阶段建立以下独立模块。实现过程中可以合并内部文件，但对外职责保持稳定。

```text
httpserver/
├── engine.go              # Engine、路由注册、ServeHTTP
├── server.go              # http.Server 创建、启动和优雅退出
├── context.go             # Context、Param、Query、响应和状态
├── handler.go             # HandlerFunc、处理器链、Next、Abort
├── router/
│   ├── tree.go            # 压缩 Radix Tree
│   ├── route.go           # 方法、路径参数、通配符和冲突校验
│   └── tree_test.go
├── binding/
│   ├── binder.go          # JSON、表单、查询、路径和请求头绑定
│   ├── metadata.go        # 结构体字段和 tag 元数据缓存
│   └── validation.go      # validate 标签和 Validator 接口
├── render/
│   ├── json.go            # JSON 响应
│   ├── text.go            # 文本和空响应
│   └── error.go           # 统一错误响应
├── middleware/
│   ├── recovery.go        # panic 恢复
│   ├── requestid.go       # 请求 ID
│   ├── logger.go          # 请求日志
│   └── timeout.go         # 请求超时
└── integration/
    ├── routing_test.go
    ├── binding_test.go
    └── benchmark_test.go
```

## 4. 开发优先级

### P0.1 · 包边界和基础 API

交付内容包括 `Engine`、`HandlerFunc`、`Context` 和 `ServeHTTP`。

```go
type HandlerFunc func(*Context)

func New() *Engine
func (e *Engine) ServeHTTP(http.ResponseWriter, *http.Request)
func (e *Engine) GET(path string, handlers ...HandlerFunc)
func (e *Engine) POST(path string, handlers ...HandlerFunc)
func (e *Engine) Use(handlers ...HandlerFunc)
```

验收要求如下。

- 可以直接传给 `http.Server.Handler`。
- Handler 中可以读取原始 Request Context。
- Context 不能在请求结束后继续使用内部可复用状态。
- 空处理器、重复注册和非法路径在注册阶段返回明确错误。

### P0.2 · 路由树

先支持静态路径、命名参数和单段通配符，随后支持末尾多段通配符。

```text
/users
/users/:id
/files/*path
```

验收要求如下。

- 支持 GET、POST、PUT、PATCH、DELETE、HEAD、OPTIONS。
- 静态段、参数段和通配符的优先级固定且有测试覆盖。
- 同一方法和同一路径不能重复注册。
- 参数名冲突、通配符位置错误和中间通配符直接拒绝。
- 404 和 405 分开处理，并正确设置 `Allow` 响应头。
- 路由匹配不修改 `http.Request.URL`，路径参数只解码一次。
- 路由查找的热路径不使用全局互斥锁。

### P0.3 · 处理器链和基础中间件

实现 `Next`、`Abort`、`IsAborted` 和处理器链的执行顺序。内置中间件先完成恢复、
请求 ID、日志和超时。

验收要求如下。

- 全局中间件、路由组中间件和路由处理器按注册顺序执行。
- `Next` 返回后可以执行后置逻辑。
- `Abort` 阻止后续处理器执行，同时保留当前处理器的后置逻辑。
- panic 恢复后返回统一 500，生产响应不泄露堆栈和内部路径。
- 请求取消和超时沿 `Request.Context()` 传递给下游。
- 请求 ID 可以注入 Context、响应头和日志。

### P0.4 · 响应和错误处理

提供 JSON、文本、空响应、重定向和统一错误响应。响应写入前允许设置状态码和响应头，
写入后禁止静默修改状态。

```go
c.JSON(http.StatusOK, value)
c.String(http.StatusCreated, "created")
c.NoContent(http.StatusNoContent)
c.Error(http.StatusBadRequest, code, message)
```

验收要求如下。

- Content-Type、Content-Length 和状态码符合实际响应。
- HEAD 请求不写响应体，204 和 304 不写响应体。
- JSON 编码错误不会发送半截成功响应。
- 错误响应格式可以由 Engine 配置覆盖。

### P0.5 · 参数绑定和结构体校验

实现查询参数、路径参数、请求头、Cookie、URL 编码表单、multipart 表单和 JSON 请求体
到结构体的绑定。字段元数据和校验规则按反射类型缓存，避免每次请求重新解析。

```go
type CreateOrderRequest struct {
    UserID int64  `json:"user_id" query:"user_id" validate:"required,gt=0"`
    Note   string `json:"note" validate:"max=200"`
}

var req CreateOrderRequest
if err := c.ShouldBind(&req); err != nil {
    c.Error(http.StatusBadRequest, "invalid_request", err.Error())
    return
}
```

验收要求如下。

- 指针、结构体、嵌套结构体、切片和数组有明确绑定语义。
- 数字、布尔、时间和枚举转换失败时返回 400，不静默使用零值。
- 请求体设置最大读取大小，超限返回 413。
- JSON 默认拒绝未知字段的策略要可配置，并在文档中固定默认值。
- 校验错误返回字段名、规则和安全的用户提示，不回显敏感原始值。
- 绑定失败不会调用业务 Handler 或数据库。

### P0.6 · 服务器生命周期和安全默认值

封装 `http.Server` 的启动、监听、TLS 和优雅关闭，提供明确的超时配置。

必须覆盖 `ReadHeaderTimeout`、`ReadTimeout`、`WriteTimeout`、`IdleTimeout`、
`MaxHeaderBytes` 和请求体大小。TLS 默认启用证书校验，禁止提供隐式的
`InsecureSkipVerify` 开关。

还需要明确代理头信任策略。未配置受信代理时，不直接信任 `X-Forwarded-For`、
`X-Real-IP` 和类似头部。

### P0.7 · ORM 和现有基础设施集成

- 通过 `c.Request.Context()` 调用 ORM，保持取消、超时、读写路由和日志链路。
- 请求日志复用现有 `logger`，保留 request_id、trace_id、client_service 和 source。
- 不在 HTTP 层复制 ORM 连接池或事务逻辑。
- 错误响应与 ORM 错误分类分离，业务层可以根据 `errors.Is` 决定 HTTP 状态码。
- 提供从 Handler 获取 `*orm.DB`、`*orm.Router` 的推荐方式，但不把数据库对象藏进全局变量。

### P0.8 · 单元测试、集成测试和安全回归

P0 阶段必须包含以下测试。

- 路由优先级、冲突、404、405、参数解码和通配符测试。
- 中间件顺序、Abort、panic 恢复和请求取消测试。
- JSON、表单、查询、路径、请求头、Cookie、multipart 和结构体校验测试。
- 超时、请求体大小、错误响应和敏感字段脱敏测试。
- `go test -race ./httpserver/...` 和 `go vet ./...`。
- 使用 `httptest` 的本地集成测试，不依赖外部 HTTPS、Redis 或生产服务。
- 对比 Gin 的路由、绑定和中间件基准，记录吞吐、延迟、分配次数和分配字节数。

## 5. P1 功能

P0 稳定后再实现以下能力。

1. 路由组、路由前缀和组级中间件。
2. 静态文件、目录索引关闭、缓存头和安全路径校验。
3. CORS、CSRF、限流和 IP 访问控制中间件。
4. multipart 文件上传、文件大小限制、临时文件清理和文件名安全校验。
5. gzip 或 Brotli 响应压缩，按 Content-Type 和客户端能力选择。
6. 结构化访问日志、慢请求日志、指标和 trace 注入。
7. WebSocket 适配器，保持与标准 HTTP Handler 的边界清晰。
8. 可插拔 Validator 和 Renderer，不把具体第三方库写死在核心接口。
9. OpenAPI 描述生成，作为独立工具，不进入请求热路径。

## 6. P2 功能

P1 稳定后根据真实业务需要评估以下能力。

- Host 和子域名路由。
- 路由动态热更新和无损切换。
- HTTP/3 专用适配。HTTP/2 继续交给标准库和 TLS 配置。
- 请求重试、熔断和反向代理。它们属于客户端或网关能力，不默认放入核心框架。
- 代码生成绑定器，减少高频接口的反射开销。

## 7. 安全验收清单

- 外部输入不会拼接进 SQL、Shell、响应头或日志格式字符串。
- 路由参数、查询参数和 JSON 字段分别经过类型转换和规则校验。
- 所有请求体、Header、Cookie 和上传文件都有大小限制。
- 静态文件路径经过清理、根目录约束和符号链接策略校验。
- panic、绑定错误、超时和数据库错误不会泄露凭据、DSN、堆栈或本地路径。
- 默认不信任代理头，不允许通过请求头伪造来源 IP 和协议。
- TLS 证书校验默认开启，密钥只从受控配置加载。
- 日志中的 Authorization、Cookie、密码、Token 和完整请求体默认脱敏。
- 每次新增绑定、路由或中间件 API 都补充恶意输入和并发回归测试。

## 8. 分批交付顺序

1. P0.1 基础 API 和 `http.Handler` 适配。
2. P0.2 Radix Tree 路由和 404/405。
3. P0.3 处理器链、恢复、请求 ID 和超时。
4. P0.4 响应、错误格式和状态管理。
5. P0.5 绑定、`validate` 标签和元数据缓存。
6. P0.6 Server 生命周期、TLS 和安全默认值。
7. P0.7 ORM、logger 和请求 Context 集成。
8. P0.8 双库无关的 HTTP 测试、竞态测试、基准和安全回归。
9. P1 按业务需求逐项实现，每项完成后再更新 API 手册和性能记录。

每批改动都必须同时更新 API 示例、单元测试、基准数据和已知边界。没有测试覆盖的能力
标为未完成，不能仅凭编译通过进入生产建议。
