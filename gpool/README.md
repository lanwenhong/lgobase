# Gpool 空闲连接复用顺序

`GPoolConfig.PoolFIFO` 控制借用空闲连接时的顺序：

| 配置 | 复用顺序 |
|---|---|
| 不设置或 `PoolFIFO: false` | LIFO：优先复用最近归还的连接 |
| `PoolFIFO: true` | FIFO：优先复用最早归还的连接 |

```go
conf := &gpool.GPoolConfig[YourClient]{
    Addrs:        "summer:7120/3000",
    MaxConns:     500,
    MaxIdleConns: 200,
    PoolFIFO:     false, // LIFO；省略此字段也使用 LIFO。
    Cfunc:        createConn,
    Nc:           newClient,
}
pool, err := gpool.NewRpcPoolSelectorWithError(ctx, conf)
```

`GpoolInit2` 和 `NewRpcPoolSelector` / `NewRpcPoolSelectorWithError` 均支持此配置。
旧的 `GpoolInit` 方法签名不变，默认也使用 LIFO。
升级后，已有按字段名构造的配置无需补充字段即可使用，但默认复用顺序由 FIFO 变为 LIFO；
需要保留原顺序时，显式设置 `PoolFIFO: true`。
按字段位置构造的 Go 结构体字面量需要在末尾补充 `false`，建议改为按字段名构造。

配置在池初始化时生效，不支持通过修改配置对象动态切换。
两种模式的借还操作均为 O(1)。空闲池满时仍淘汰最老的空闲连接，
等待连接的请求仍按 FIFO 排队。

LIFO 让低频串行请求集中复用最近使用的连接，减少大池轮转造成单条连接
长期闲置的情况。它不会新增后台回收或心跳，也不保证消除 RPC 调度、
编解码、日志和网络带来的耗时。
