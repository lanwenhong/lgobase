# lgobase Web

这是 lgobase Web 的使用手册。框架基于标准库 `net/http`，对外提供 Engine、Context、路由、
中间件、结构体绑定、校验、渲染和安全的服务器生命周期管理。

## 目录

- [快速开始](#快速开始)
- [服务器生命周期](#服务器生命周期)
- [路由和处理器](#路由和处理器)
- [绑定和校验](#绑定和校验)
- [响应](#响应)
- [ORM Context](#orm-context)
- [安全边界](#安全边界)
- [中间件和扩展](#中间件和扩展)
- [性能和压测](#性能和压测)

## 快速开始

```go
package main

import (
    "log"
    "net/http"

    "github.com/lanwenhong/lgobase/web"
    "github.com/lanwenhong/lgobase/web/middleware"
    "github.com/lanwenhong/lgobase/web/server"
)

func main() {
    engine := web.New()
    engine.Use(middleware.RequestID(), middleware.TraceContext())
    _ = engine.GET("/health", func(c *web.Context) {
        _ = c.JSON(http.StatusOK, map[string]string{"status": "ok"})
    })

    httpServer, err := server.New(engine, server.DefaultConfig())
    if err != nil {
        log.Fatal(err)
    }
    if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
        log.Fatal(err)
    }
}
```

`web.Engine` 实现 `http.Handler`，可以直接交给标准库 `http.Server`。路由注册应在启动前
完成，第一次处理请求后路由表冻结。

## 服务器生命周期

`web/server` 提供超时、请求头大小和 TLS 的安全默认值。

```go
config := server.DefaultConfig()
config.Addr = ":8443"
config.TLSCertFile = "/etc/app/tls/server.crt"
config.TLSKeyFile = "/etc/app/tls/server.key"

httpServer, err := server.New(engine, config)
if err != nil {
    return err
}
go func() { _ = httpServer.ListenAndServe() }()

// 收到退出信号后调用
_ = httpServer.ShutdownWithTimeout()
```

默认启用 `ReadHeaderTimeout`、`ReadTimeout`、`WriteTimeout`、`IdleTimeout` 和
`MaxHeaderBytes`。TLS 最低版本默认为 TLS 1.2，拒绝 `InsecureSkipVerify`。

## 路由和处理器

支持静态路径、命名参数和末尾多段通配符。静态段优先于参数段，参数段优先于通配符。

```go
engine.GET("/orders", listOrders)
engine.GET("/orders/:id", getOrder)
engine.GET("/assets/*path", serveAsset)

api, err := engine.Group("/api", authMiddleware)
if err != nil {
    log.Fatal(err)
}
v1, _ := api.Group("/v1")
_ = v1.POST("/orders", createOrder)
```

`Context.Next`、`Abort` 和 `IsAborted` 用于控制处理器链。处理器可以在 `Next` 返回后执行
后置逻辑。

### 全局和局部中间件

`engine.Use` 注册全局中间件，对 Engine 中的所有路由生效。

```go
engine.Use(
    middleware.Recovery(),
    middleware.RequestID(),
    middleware.TraceContext(),
)
```

`Group` 接收的中间件只对当前路由组及其子组生效。

```go
api, _ := engine.Group("/api", authMiddleware)
v1, _ := api.Group("/v1", auditMiddleware)

_ = v1.GET("/orders", listOrders)
```

请求处理顺序是全局中间件、父级路由组中间件、子级路由组中间件和路由处理器。调用
`Next` 后的后置逻辑按调用栈反向执行，调用 `Abort` 会阻止后续处理器。

下面是一个可以直接运行的完整示例。全局中间件给所有路由添加 request ID，`/api` 组要求
管理员角色，`/api/admin` 子组还会执行审计中间件。

```go
package main

import (
	"log"
	"net/http"

	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/middleware"
	webserver "github.com/lanwenhong/lgobase/web/server"
)

func requireAdmin(c *web.Context) {
	if c.Request.Header.Get("X-Role") != "admin" {
		c.Abort()
		_ = c.Error(http.StatusForbidden, "forbidden", "admin role required")
		return
	}
	c.Next()
}

func audit(c *web.Context) {
	// 前置逻辑
	c.Next()
	// 后置逻辑会在路由处理器返回后执行
	log.Printf("audit method=%s path=%s status=%d", c.Request.Method, c.Request.URL.Path, c.StatusCode())
}

func listOrders(c *web.Context) {
	_ = c.JSON(http.StatusOK, map[string]any{"orders": []string{"A-1001", "A-1002"}})
}

func deleteOrder(c *web.Context) {
	_ = c.NoContent(http.StatusNoContent)
}

func main() {
	engine := web.New()

	// 全局中间件。所有路由都会执行。
	engine.Use(middleware.Recovery(), middleware.RequestID())

	// 局部中间件。只有 /api 及其子路由会执行 requireAdmin。
	api, err := engine.Group("/api", requireAdmin)
	if err != nil {
		log.Fatal(err)
	}

	if err := api.GET("/orders", listOrders); err != nil {
		log.Fatal(err)
	}

	// 嵌套组会继承父组中间件，并追加自己的中间件。
	admin, err := api.Group("/admin", audit)
	if err != nil {
		log.Fatal(err)
	}
	if err := admin.DELETE("/orders/:id", deleteOrder); err != nil {
		log.Fatal(err)
	}

	// 这个路由只执行全局中间件，不执行 requireAdmin 或 audit。
	if err := engine.GET("/health", func(c *web.Context) {
		_ = c.NoContent(http.StatusNoContent)
	}); err != nil {
		log.Fatal(err)
	}

	httpServer, err := webserver.New(engine, webserver.DefaultConfig())
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(httpServer.ListenAndServe())
}
```

启动后，请求范围如下。

```bash
# 只执行 Recovery、RequestID，然后返回 204
curl -i http://127.0.0.1:8080/health

# 执行全局中间件和 requireAdmin。没有 X-Role 时返回 403
curl -i http://127.0.0.1:8080/api/orders

# 执行全局中间件、requireAdmin、audit 和 deleteOrder
curl -i -X DELETE -H 'X-Role: admin' http://127.0.0.1:8080/api/admin/orders/A-1001
```

局部中间件在路由注册时展开到该路由的处理器链中。路由开始服务后不能再创建新组或注册新
路由，这保证请求热路径不需要注册锁。

## 绑定和校验

`ShouldBind` 根据 Content-Type 选择 JSON、form 或外部参数绑定。字段来源使用 `json`、`form`、
`query`、`path`、`header` 和 `cookie` 标签。校验规则使用 `validate` 标签。

```go
type ListOrdersRequest struct {
    UserID int64    `query:"user_id" validate:"required,gt=0"`
    Page   int      `query:"page" validate:"gte=1"`
    Tags   []string `query:"tag" validate:"min=1"`
}

engine.GET("/orders", func(c *web.Context) {
    var input ListOrdersRequest
    if err := c.ShouldBind(&input); err != nil {
        _ = c.Error(http.StatusBadRequest, "invalid_request", "invalid request")
        return
    }
    _ = c.JSON(http.StatusOK, input)
})
```

JSON 请求可以使用 `ShouldBindJSON`。默认最大请求体为 1 MiB，并拒绝未知 JSON 字段。
应用可以在启动时修改配置。

```go
config := binding.DefaultConfig()
config.MaxBodyBytes = 2 << 20
_ = engine.SetBindingConfig(config)
```

绑定目标必须是非空指针。类型转换失败、校验失败和请求体超限都会返回错误，业务处理器应在
错误分支直接返回，不要继续访问数据库。

## 响应

```go
_ = c.JSON(http.StatusOK, value)
_ = c.String(http.StatusCreated, "created")
_ = c.NoContent(http.StatusNoContent)
_ = c.Redirect(http.StatusFound, "/orders")
_ = c.Error(http.StatusBadRequest, "invalid_request", "invalid request")
```

Header 应在写入状态或响应体前设置。JSON 编码失败不会提交半截成功响应。HEAD、204 和 304
响应不会写入响应体。`Context.Hijack` 只转移底层连接，WebSocket 握手和帧处理交给外部库。

## ORM Context

请求级数据库调用必须使用 `c.RequestContext()`，以便取消、超时、request_id 和 trace_id
传递到 ORM。

```go
engine.Use(middleware.WithORM(db, router))

engine.GET("/orders/:id", func(c *web.Context) {
    db, ok := c.DB()
    if !ok {
        _ = c.Error(http.StatusInternalServerError, "db_unavailable", "database unavailable")
        return
    }
    query := db.NewQuery().Table("orders").Where(orm.Eq("id", c.Param("id")))
    var orders []Order
    if err := db.FindContext(c.RequestContext(), query, &orders); err != nil {
        _ = c.Error(http.StatusInternalServerError, "query_failed", "query failed")
        return
    }
    _ = c.JSON(http.StatusOK, orders)
})
```

`middleware.WithORM` 只注入已有的 `*orm.DB` 和 `*orm.Router`，不会创建或关闭连接池。

## 安全边界

- 外部参数不会拼接进 SQL、Shell、响应头或日志格式字符串。
- 默认不信任 `X-Forwarded-For`、`X-Real-IP` 和其他代理头。
- 静态文件限制在配置的根目录内，目录索引默认关闭。
- 上传文件名会拒绝路径分隔符、控制字符和过长名称。
- 日志默认不记录完整请求体、Cookie、Authorization 和敏感响应。
- CSRF、CORS、限流、IP 访问控制和 gzip 都通过独立中间件启用。

HTTP 请求使用 `web.Context` 传递标准 `Request.Context()`。ORM 调用应显式使用这个
Context，以便请求取消、超时、`request_id` 和 `trace_id` 继续向数据库执行层传播。

```go
engine := web.New()
engine.Use(
    middleware.RequestID(),
    middleware.TraceContext(),
    middleware.WithORM(db, router),
)

engine.GET("/orders/:id", func(c *web.Context) {
    db, ok := c.DB()
    if !ok {
        _ = c.Error(http.StatusInternalServerError, "db_unavailable", "database unavailable")
        return
    }

    query := db.NewQuery().Table("orders").Where(orm.Eq("id", c.Param("id")))
    var orders []Order
    if err := db.FindContext(c.RequestContext(), query, &orders); err != nil {
        _ = c.Error(http.StatusInternalServerError, "query_failed", "query failed")
        return
    }
    _ = c.JSON(http.StatusOK, orders)
})
```

`middleware.WithORM` 只注入已有的 `*orm.DB` 和 `*orm.Router`，不会创建或关闭连接池。
读写路由仍由 ORM Router 决定，HTTP 层只负责传递请求 Context。

### ORM 中间件的参数和注册方式

这三个函数本身都返回一个 `web.HandlerFunc`。它们的参数是固定的，变长参数属于
`engine.Use`。

```go
// 单库模式，只注入一个数据库
engine.Use(middleware.WithDB(db))

// 只注入读写 Router
engine.Use(middleware.WithRouter(router))

// 同时注入主库和读写 Router
engine.Use(middleware.WithORM(primary, router))
```

`engine.Use` 可以一次注册多个中间件：

```go
engine.Use(
	middleware.Recovery(),
	middleware.RequestID(),
	middleware.TraceContext(),
	middleware.WithDB(db),
)
```

函数签名分别是：

```go
func WithDB(db *orm.DB) web.HandlerFunc
func WithRouter(router *orm.Router) web.HandlerFunc
func WithORM(db *orm.DB, router *orm.Router) web.HandlerFunc
```

单库模式一般使用 `WithDB(db)`，Handler 中通过 `c.DB()` 获取数据库。读写分离模式一般使用
`WithORM(primary, router)`，查询和写入通过 `c.Router()` 或启动阶段保存的 Router 调用。
同一个请求中重复注册多个 `WithDB` 时，后注册的数据库会覆盖前一个数据库，通常只应注册一次。

### 带 dbpool 和读写分离的完整 main.go

数据库连接池应在进程启动阶段初始化一次，位置通常是 `main` 的配置加载部分。不要在
HTTP Handler 中读取 db.ini、创建 `sql.DB` 或打开 ORM 连接。下面的例子使用生产兼容的
加密或明文 `db.ini`，通过 `qfconf://` token 创建一个读写 Router。

示例中的 `Order` 和 `CreateOrderRequest` 是应用自己的结构体，实际项目中替换为对应的模型和
请求类型即可。应用已经初始化现有 logger 时，不需要重复调用 `logger.NewDefaultGLog()`。

```go
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/lanwenhong/lgobase/dbpool"
	"github.com/lanwenhong/lgobase/logger"
	"github.com/lanwenhong/lgobase/orm"
	"github.com/lanwenhong/lgobase/web"
	"github.com/lanwenhong/lgobase/web/middleware"
	webserver "github.com/lanwenhong/lgobase/web/server"
)

func main() {
	ctx := context.Background()

	// 日志和数据库池都在启动阶段初始化一次。
	logger.NewDefaultGLog()
	pool, err := dbpool.DbpoolNewFromFile(ctx, "/etc/orders/db.ini")
	if err != nil {
		log.Fatal(err)
	}

	if err := pool.AddRouter(
		ctx,
		"orders",
		"qfconf://orders_router?maxopen=100&maxidle=50",
	); err != nil {
		log.Fatal(err)
	}
	router := pool.LgoRouters["orders"]
	if router == nil {
		log.Fatal("orders router was not initialized")
	}
	defer router.Close()

	// Primary 用于需要直接访问主库的场景，Router 负责读写分离。
	primary := router.Primary()
	engine := web.New()
	engine.Use(
		middleware.Recovery(),
		middleware.RequestID(),
		middleware.TraceContext(),
		middleware.WithORM(primary, router),
	)

	if err := engine.GET("/orders/:id", func(c *web.Context) {
		requestContext := c.RequestContext()
		query := router.NewQuery().Table("orders").Where(orm.Eq("id", c.Param("id")))
		var orders []Order
		if err := router.FindContext(requestContext, query, &orders); err != nil {
			_ = c.Error(http.StatusInternalServerError, "query_failed", "query failed")
			return
		}
		_ = c.JSON(http.StatusOK, orders)
	}); err != nil {
		log.Fatal(err)
	}

	if err := engine.POST("/orders", func(c *web.Context) {
		var input CreateOrderRequest
		if err := c.ShouldBindJSON(&input); err != nil {
			_ = c.Error(http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}
		if _, err := router.CreateContext(c.RequestContext(), &input); err != nil {
			_ = c.Error(http.StatusInternalServerError, "create_failed", "create failed")
			return
		}
		_ = c.NoContent(http.StatusCreated)
	}); err != nil {
		log.Fatal(err)
	}

	httpServer, err := webserver.New(engine, webserver.DefaultConfig())
	if err != nil {
		log.Fatal(err)
	}
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
```

初始化顺序是日志、dbpool 配置、物理连接池、读写 Router、Web Engine 和 HTTP Server。
`DbpoolNewFromFile` 会在内存中解密 db.ini，`AddRouter` 打开主库和副本连接。正常退出时调用
`router.Close()`，它会关闭 Router 管理的主库和所有副本连接。

`router.FindContext` 会把查询轮询到健康副本，写操作 `CreateContext` 固定使用主库。读写 Router
的 `read_after_write` 窗口会在写入后把短时间内的查询切回主库。每个数据库操作都使用
`c.RequestContext()`，因此客户端断开、HTTP 超时和服务关闭可以取消数据库调用。

`db.ini` 的逻辑路由只引用物理连接段，示例配置如下。

```ini
[orders_primary]
driver = mysql
host = 10.0.0.10
port = 3306
user = app
pswd = password
dtbs = orders

[orders_replica_01]
driver = mysql
host = 10.0.0.11
port = 3306
user = app_read
pswd = password
dtbs = orders

[orders_router]
kind = readwrite
primary = orders_primary
replicas = orders_replica_01
read_after_write = 1s
replica_recovery_interval = 5s
```

生产环境可以把同一文件替换为历史加密格式，代码和 token 不变。密码、主机和数据库名称
只放在配置文件中，不要从请求参数读取，也不要在 Handler 里拼接 DSN。

`middleware.Logger` 只记录方法、路径、状态、响应大小、请求 ID 和耗时。查询串、Cookie、
Authorization 和请求体不会被默认记录。

性能基线见 [`PERFORMANCE.md`](PERFORMANCE.md)，长期合成业务压测和 profile 结果见
[`PRESSURE_TEST.md`](PRESSURE_TEST.md)。

## 路由组

路由组可以复用路径前缀和组级中间件，嵌套组会按父组、子组、路由处理器的顺序执行。

```go
api, _ := engine.Group("/api", authMiddleware)
v1, _ := api.Group("/v1")
v1.GET("/orders/:id", getOrder)
```

## 静态文件

`Static` 将本地目录挂载到 URL 前缀，同时注册 GET 和 HEAD。目录索引默认关闭，路径穿越
和指向根目录外的符号链接会返回 404。成功响应默认使用 `Cache-Control: public, max-age=3600`。

```go
if err := engine.Static("/assets", "./public"); err != nil {
    log.Fatal(err)
}
```

需要自定义缓存策略时使用 `StaticWithOptions`。

```go
_ = engine.StaticWithOptions("/assets", "./public", web.StaticOptions{
    CacheControl: "public, max-age=86400, immutable",
})
```

静态根目录应在应用启动时配置。框架不会把请求路径拼接到响应头、SQL 或日志格式中，文件
路径会先校验为根目录内的安全相对路径，再打开文件。

## CORS

跨域策略使用显式允许列表。带凭据时不能配置 `*` 来源，预检请求会校验请求方法和请求头，
校验失败返回 403。

```go
engine.Use(middleware.CORS(middleware.CORSConfig{
    AllowedOrigins:   []string{"https://app.example.com"},
    AllowedMethods:   []string{http.MethodGet, http.MethodPost},
    AllowedHeaders:   []string{"Content-Type", "X-Request-ID"},
    AllowCredentials: true,
    MaxAge:           10 * time.Minute,
}))
```

没有 `Origin` 的请求按普通请求继续处理。未允许的实际跨域请求也会继续处理，但不会添加
跨域响应头。`NewCORS` 可用于在应用启动阶段显式处理配置错误。

## CSRF

需要 Cookie 会话的写操作可以启用带 HMAC 签名的双提交令牌。`Secret` 至少使用 32 字节，
并在同一负载均衡集群的实例之间保持一致。令牌默认写入 `_csrf` Cookie，客户端通过
`X-CSRF-Token` Header 回传。Cookie 有意不设置 `HttpOnly`，以便浏览器脚本读取后设置 Header。

```go
engine.Use(middleware.CSRF(middleware.CSRFConfig{
    Secret:   appConfig.CSRFSecret,
    Secure:   true,
    SameSite: http.SameSiteLaxMode,
}))
```

GET、HEAD、OPTIONS 和 TRACE 只会下发令牌。POST、PUT、PATCH、DELETE 等方法必须提交与
Cookie 完全匹配且签名有效的令牌，失败返回 403。表单请求也可以使用默认的 `csrf_token`
字段，框架会恢复请求体供后续绑定继续读取。

## 限流

`RateLimit` 使用并发安全的固定时间窗口计数。默认键是 TCP 直接对端 IP，不读取
`X-Forwarded-For`。超过限制返回 429，并带有 `Retry-After`、`X-RateLimit-Limit`、
`X-RateLimit-Remaining` 和 `X-RateLimit-Reset`。

```go
engine.Use(middleware.RateLimit(middleware.RateLimitConfig{
    Limit:  100,
    Window: time.Minute,
}))
```

部署在受信反向代理后时，应用可以显式提供 `Key`，并使用 `web/server.ClientIP` 配合已经
解析好的受信代理网段。框架不会自动信任转发头。`MaxKeys` 用于限制内存中的客户端键数量，
新键无法进入满的窗口时返回 503。

## IP 访问控制

`IPAccess` 支持 IPv4、IPv6、单个地址和 CIDR。deny 列表优先于 allow 列表，默认只解析
TCP 直接对端地址。配置 allow 列表后，未匹配的地址会返回 403。

```go
engine.Use(middleware.IPAccess(middleware.IPAccessConfig{
    Allow: []string{"10.0.0.0/8", "2001:db8::/32"},
    Deny:  []string{"10.10.10.10"},
}))
```

反向代理场景应通过 `IP` 函数显式调用 `web/server.ClientIP`，并传入受信代理网段。框架
不会把 `X-Forwarded-For` 自动当成客户端地址。

## 性能和压测

lgobase 与 Gin 的可重复对比结果记录在 [`PERFORMANCE.md`](PERFORMANCE.md)，长期合成业务压测
和 profile 结果记录在 [`PRESSURE_TEST.md`](PRESSURE_TEST.md)。路由、JSON、绑定、中间件和错误
响应的主要场景已经与 Gin 持平或更快。Gzip 字符串响应经过缓冲池优化后，内存分配也低于 Gin。

逐项优化计划记录在 [`OPTIMIZATION_PLAN.md`](OPTIMIZATION_PLAN.md)，每次只改一个编号并重新
运行相同 benchmark。

## 文件上传

`Context.FormFile` 解析 multipart 文件时遵守绑定配置中的 `MaxBodyBytes`，并在请求结束时
清理解析器创建的临时文件。`SaveUploadedFile` 会拒绝客户端文件名中的路径分隔符、控制字符
和过长名称，保存目标仍由应用程序显式选择。

```go
engine.POST("/upload", func(c *web.Context) {
    file, err := c.FormFile("attachment")
    if err != nil {
        _ = c.Error(http.StatusBadRequest, "invalid_upload", "invalid upload")
        return
    }
    if err := c.SaveUploadedFile(file, filepath.Join(uploadDir, "stored.bin")); err != nil {
        _ = c.Error(http.StatusBadRequest, "upload_failed", "upload failed")
        return
    }
    _ = c.NoContent(http.StatusCreated)
})
```

上传大小应通过 `SetBindingConfig` 配置。客户端文件名不应直接作为授权判断或最终存储路径。

## gzip 压缩

`middleware.Gzip` 只在客户端声明支持 gzip、响应内容类型适合压缩且响应尚未编码时启用。
它会设置 `Content-Encoding: gzip` 和 `Vary: Accept-Encoding`，并跳过 HEAD、204、304 和升级
连接。压缩通过原始响应写入器完成，Context 的状态码和写入字节统计仍然有效。

```go
engine.Use(middleware.Gzip())
```

## 指标和慢请求日志

`MetricsCollector` 统计请求总数、完成数、在途数、错误数、总耗时和状态码分布，不使用请求
路径等高基数标签。`SlowRequests` 在处理链耗时达到阈值时写入一条脱敏的结构化告警日志。

```go
metrics := middleware.NewMetrics()
engine.Use(metrics.Handler())
engine.Use(middleware.SlowRequests(500 * time.Millisecond))

snapshot := metrics.Snapshot()
```

已有的 `middleware.Logger` 负责常规访问日志，`middleware.TraceContext` 负责 trace_id、
client_service 和 trace_depth 的请求上下文注入。

## 可插拔校验器和渲染器

绑定配置可以替换默认的 `validate` 标签校验器。自定义校验器只接收已经完成类型转换的
目标值，不会参与 SQL 拼接。

```go
config := binding.DefaultConfig()
config.Validator = binding.ValidatorFunc(func(value any) error {
    return validateWithApplicationRules(value)
})
_ = engine.SetBindingConfig(config)
```

`SetRenderer` 接收一个只返回渲染字节的实现。默认的 `html/template` 仍然负责 HTML 转义，
自定义实现应在应用启动时创建并保证并发安全。

```go
_ = engine.SetRenderer(render.RendererFunc(func(name string, data any) ([]byte, error) {
    return renderWithApplicationEngine(name, data)
}))
```

## OpenAPI

`web/openapi` 根据启动阶段注册的静态路由生成 OpenAPI 3.0.3 文档。生成过程只读取路由快照，
不进入请求路径，也不会处理请求参数。路径参数和末尾通配符会转换为 OpenAPI path 参数。

```go
document, err := openapi.FromEngine(engine, "orders", "1.0.0")
if err != nil {
    log.Fatal(err)
}
payload, err := openapi.Marshal(document)
```

## WebSocket 边界

`Context.Hijack` 只负责通过标准 `http.ResponseController` 转移底层连接，WebSocket 握手、
帧解析、Origin 校验和关闭流程交给选定的协议库。这样 HTTP 路由和中间件仍然可以复用，核心
不会引入固定的 WebSocket 实现。

```go
engine.GET("/ws", func(c *web.Context) {
    connection, buffered, err := c.Hijack()
    if err != nil {
        _ = c.Error(http.StatusNotImplemented, "upgrade_unavailable", "connection upgrade unavailable")
        return
    }
    serveWebSocket(connection, buffered)
})
```
