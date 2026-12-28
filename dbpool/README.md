# dbpool 读写路由配置

生产环境可以继续使用原有的 URL token 和加密 `db.ini`。`DbpoolNewFromFile` 会自动识别
明文 INI 与历史 `FFFFFFFF` AES-CBC 文件格式，解密只发生在内存中，之后仍使用原来的
`qfconf://配置节?maxopen=...&maxidle=...` token。

```go
pool, err := dbpool.DbpoolNewFromFile(ctx, "/etc/myapp/db.ini")
if err != nil {
    return err
}
if err := pool.Add(ctx, "orders", "qfconf://orders_primary?maxopen=100&maxidle=50", dbpool.USE_LGOORM); err != nil {
    return err
}
```

已有程序也可以继续使用 `dbenc.DbConfNew` 加 `dbpool.DbpoolNew`，无需修改 token 格式。

保留原有单库段即可继续使用。读写分离由一个路由段引用主库和副本段。

```ini
[orders_primary]
driver = mysql
host = 10.0.0.10
port = 3306
user = app
pswd = password
dtbs = orders
charset = utf8mb4
prepare_stmt = true
prepare_cache_size = 256

[orders_replica_01]
driver = mysql
host = 10.0.0.11
port = 3306
user = app_read
pswd = password
dtbs = orders
charset = utf8mb4

[orders_replica_02]
driver = mysql
host = 10.0.0.12
port = 3306
user = app_read
pswd = password
dtbs = orders
charset = utf8mb4

[orders_router]
kind = readwrite
primary = orders_primary
replicas = orders_replica_01,orders_replica_02
read_after_write = 1s
replica_recovery_interval = 5s
maxopen = 100
maxidle = 50
```

`replicas` 支持多个副本，使用英文逗号分隔，名称按配置顺序轮询。每个副本名称都必须
对应一个独立的 INI 连接段，不能重复，也不能与 `primary` 相同。没有副本时可以省略
`replicas`，查询会继续使用主库。

PostgreSQL 连接段使用 `driver = postgres` 和 `sslmode`。`driver = pgx` 也可作为别名，dbpool
会默认通过 `pgx/v5/stdlib` 注册的 `pgx` database/sql 驱动连接 PostgreSQL。路由段不保存连接地址和密码，只引用物理连接段。

MariaDB 连接段使用 `driver = mariadb`。它仍通过 `go-sql-driver/mysql` 建立连接，
但 dbpool 会把 ORM 方言设置为 `mariadb.Dialect`，因此不会套用 Oracle MySQL 的版本
判断或 RETURNING、锁和 Upsert 语法。

MySQL 和 MariaDB 默认允许 `mysql_native_password` 认证，未指定 `driver` 的旧 MySQL
连接段也沿用该默认值，无需修改 `db.ini`。如需禁用，在对应的物理连接段设置
`allow_native_passwords = false`（也支持 `allowNativePasswords = false`）。
该选项只控制客户端是否接受这种认证方式，不会更改服务端的认证插件。

`prepare_stmt` 和 `prepare_cache_size` 只影响 `USE_LGOORM`。前者默认关闭，后者为零时
由 ORM 使用 256 条缓存容量。缓存按 DB/事务独立维护，参数值仍通过占位符绑定。`USE_SQLX`
和 `USE_GORM` 不读取这两个 ORM 专用配置项。应用可以通过 LGO ORM 的
`PreparedCacheStats()` 读取缓存命中和淘汰统计。

启动时可以继续使用 URL token 风格调用 Router。Router token 指向的是逻辑路由段，
路由段内部再引用 `primary` 和 `replicas` 物理连接段：

```go
if err := pool.AddRouter(ctx, "orders", "qfconf://orders_router?maxopen=100&maxidle=50"); err != nil {
    return err
}
router := pool.LgoRouters["orders"]
```

为兼容已有代码，第三个参数也可以直接写 `orders_router` 配置节名。使用 token 时，
`maxopen` 和 `maxidle` 会覆盖路由段中的同名值。

写入和事务固定使用主库。查询在健康副本间轮询。连接拒绝、连接断开、网络超时和驱动坏连接
会暂时摘除副本，所有副本不可用时查询回退主库。摘除副本会在恢复间隔到期后的下一次读请求
中通过 Ping 探活，成功后重新加入轮询。没有读请求时不会为每个副本启动后台探活。SQL 语法
错误、约束错误、锁冲突和调用方取消不会触发摘除。成功写入后，`read_after_write` 窗口内的
查询回到主库。设置为 `0` 可关闭该窗口。主库和副本必须使用相同的 MySQL 或 PostgreSQL
方言。

会触发摘除的连接故障包括 `driver.ErrBadConn`、`sql.ErrConnDone`、网络连接错误，以及
MySQL/MariaDB 错误号 1053、2002、2003、2006、2013、2055 和 PostgreSQL `08xxx` 连接类 SQLSTATE。
