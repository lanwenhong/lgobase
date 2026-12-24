# 真实读写分离故障演练

这组编排在隔离 Docker 网络中启动一个主库和两个只读副本，使用合成测试表，不读取生产
数据。默认目标是 MySQL 8.4、PostgreSQL 16 和 MariaDB 11.8。测试环境也可以把镜像标签
替换成支持矩阵中的其他版本。

## 启动

```sh
./setup-routing-mysql.sh
./setup-routing-postgres.sh
./setup-routing-mariadb.sh
```

主库和副本端口如下。

| 数据库 | 主库 | 副本 1 | 副本 2 |
| --- | ---: | ---: | ---: |
| MySQL 8.4 | 3323 | 3324 | 3325 |
| PostgreSQL 16 | 55543 | 55544 | 55545 |
| MariaDB 11.8 | 3313 | 3314 | 3315 |

脚本会等待服务就绪、创建复制用户、启动 GTID 或流复制，并在副本上确认复制线程已经运行。

## 故障演练

运行中的 Router 读取应继续返回健康副本的数据。停止副本 1 后，第一次连接错误会摘除该
副本，后续读取转到副本 2。重新启动副本 1 后，恢复间隔到期的下一次读取会通过 `Ping`
探活，成功后副本重新加入轮询。

```sh
docker-compose -p lgobase-routing-mysql -f docker-compose.routing-mysql.yml \
  stop mysql-route-replica-01
docker-compose -p lgobase-routing-mysql -f docker-compose.routing-mysql.yml \
  start mysql-route-replica-01
```

PostgreSQL 和 MariaDB 只需替换项目名、编排文件和服务名。运行 ORM 集成测试时，通过 SSH
端口转发或在 Docker 主机上使用相应端口的 DSN。现有测试入口如下。

```sh
ORM_MARIADB_DSN='root:password@tcp(127.0.0.1:3313)/orm_test?parseTime=true' \
go test -mod=readonly -run '^TestMariaDBRouterReplicaEjectionAndFallback$' -count=1 -v .
```

该专项测试使用一个真实 MariaDB 连接和一个故意不可达的副本，验证连接错误分类和健康
副本接管。主库加两个真实副本的停止、恢复演练由监控程序配合 Docker `stop`、`start` 完成。

## 清理

```sh
docker-compose -p lgobase-routing-mysql -f docker-compose.routing-mysql.yml down -v
docker-compose -p lgobase-routing-postgres -f docker-compose.routing-postgres.yml down -v
docker-compose -p lgobase-routing-mariadb -f docker-compose.routing-mariadb.yml down -v
```
