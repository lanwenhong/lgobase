# lgobase Web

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

`middleware.Logger` 只记录方法、路径、状态、响应大小、请求 ID 和耗时。查询串、Cookie、
Authorization 和请求体不会被默认记录。
