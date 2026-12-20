# 模块与组件版本

[项目总览](overview.md) · [依赖关系](dependency-map.md) · [接口清单](api-inventory.md)

一个 Go 进程对外提供 HTTP API，同时运行订单超时消费者、超时发布 Worker 和退款 Worker。业务代码按六个模块组织。接口数只统计注册了业务处理函数的路由。

## 业务模块

| 模块 | 接口数 | 职责和实现入口 | 主要读写 |
|---|---:|---|---|
| [认证](../internal/auth/) | 4 | [Service](../internal/auth/service.go) 处理登录、验令牌、轮换和登出，[Repository](../internal/auth/repository.go) 用 Redis 脚本管理会话 | 读 `users`，写 Redis 会话和索引 |
| [用户](../internal/user/) | 7 | [注册](../internal/user/service.go)同时创建钱包，[卖家审核](../internal/user/review.go)处理申请、重提、审批与个人资料 | `users`、`seller_application_reviews`，调用钱包 Repository |
| [钱包](../internal/wallet/) | 2 | [Service](../internal/wallet/service.go) 处理模拟充值和余额查询，[Repository](../internal/wallet/repository.go) 还为支付、退款记账 | `user_wallets`、`wallet_logs` |
| [商品](../internal/product/) | 7 | [Service](../internal/product/service.go) 校验卖家、查询和维护商品，[Repository](../internal/product/repository.go) 处理库存和变动记录，[搜索](../internal/product/search.go)调用可选索引 | `products`、`stock_change_logs`，读 `users` 和 Elasticsearch，异步写索引 |
| [优惠券](../internal/coupon/) | 3 | [Service](../internal/coupon/service.go) 创建模板、发券、查券，[Repository](../internal/coupon/repository.go) 提供锁券、核销和返券操作 | `coupon_template`、`user_coupon` |
| [订单](../internal/order/) | 5 | [下单、支付与关单](../internal/order/service.go)、[退款申请与详情](../internal/order/refund_service.go)、[超时发布](../internal/order/timeout_worker.go)、[消息消费](../internal/order/mq_handler.go)和[退款处理](../internal/order/refund_worker.go) | `orders`、`order_timeout_outbox`、`refunds`、`refund_jobs`，跨模块修改库存、钱包和券 |

共 **28 个业务接口**。管理员审核归用户模块，库存变动归商品模块，退款和超时归订单模块。另有 4 个系统接口和 1 条未绑定业务处理函数的路由。

## 应用与共享代码

| 位置 | 用途 |
|---|---|
| [cmd/main.go](../cmd/main.go) → [internal/app/bootstrap.go](../internal/app/bootstrap.go) | 加载配置、日志和遥测，创建连接、组装各层、启动后台任务并注册路由 |
| [internal/app/health.go](../internal/app/health.go) · [internal/app/openapi.go](../internal/app/openapi.go) | 存活和就绪检查、OpenAPI 分片合并，配合 [Swagger 页面](../internal/app/swagger.go)使用 |
| [internal/config](../internal/config/) · [internal/middleware](../internal/middleware/) | 配置与校验、日志、Trace、登录限流、令牌和角色检查 |
| [internal/model](../internal/model/) · [migrations](../migrations/) | Go 数据模型与 PostgreSQL 版本迁移，差异见[数据库说明](database.md) |
| [internal/pkg](../internal/pkg/) · [internal/app/identity](../internal/app/identity/) | 通过请求上下文传递配置、事务和登录账号，统一业务响应 |
| [pkg](../pkg/) | `dbconn`、`redis`、`mq`、`esconn` 管理外部连接，`clog` 和 `errno` 提供日志与错误码 |
| [tests](../tests/) · [scripts](../scripts/) · [GitLab CI](../.gitlab-ci.yml) | 临时容器集成测试、部署验收、构建与测试脚本 |
| [configs](../configs/) · [Compose](../docker-compose.yaml) · [k8s](../k8s/) | 应用配置、本地编排、集群资源和可观测性配置 |

基线中 `git ls-files frontend` 没有返回文件。工作区里即使存在本地依赖或构建产物，也无法据此从这个提交还原前端源码。

## 组件版本

以下是仓库声明的版本和镜像标签。镜像前缀、部署覆盖项、CI 变量和实际运行版本需在对应环境另行核实。

| 位置 | 组件和版本 |
|---|---|
| [go.mod](../go.mod) | Go `1.25.4`，Gin `v1.11.0`，GORM `v1.31.1`，PostgreSQL 驱动 `gorm.io/driver/postgres v1.6.0`，decimal `v1.4.0` |
| [Go 客户端与测试依赖](../go.mod) | go-redis/v8 `v8.11.5`，amqp091-go `v1.11.0`，go-elasticsearch/v8 `v8.19.6`，OpenTelemetry SDK `v1.43.0`，Ginkgo `v2.28.1`，Testcontainers Go `v0.41.0` |
| [Dockerfile](../Dockerfile) | 构建镜像 `golang:1.26-alpine`，运行镜像 `alpine:latest` |
| [集成测试脚本](../scripts/test-integration.sh) · [验收脚本](../scripts/test-api.sh) · [工具镜像](../scripts/ci-tools.Dockerfile) | 默认使用 `golang:1.26`。GitLab 的 `unit` 和 `integration` 使用 `GOLANG_IMAGE`，部署验收使用 `API_TEST_IMAGE` |
| [Compose](../docker-compose.yaml) · [测试容器默认值](../internal/config/config.go) | PostgreSQL `15-alpine`，Redis `7-alpine`，RabbitMQ `3-alpine` |
| Kubernetes 基础清单 | [PostgreSQL](../k8s/postgres/statefulset.yaml) `15-alpine`，[Redis](../k8s/redis/statefulset.yaml) `7-alpine`，[RabbitMQ](../k8s/rabbitmq/statefulset.yaml) `3-management-alpine` |
| [Compose 可选服务](../docker-compose.yaml) | Elasticsearch `8.17.3`，Prometheus `v3.9.1`，Tempo `2.10.0`，Loki 和 Promtail `3.6.4`，Grafana `12.3.2` |
| [Kubernetes 可观测性](../k8s/observability/) | Alloy `v1.8.3`，Loki `3.6.4`，Grafana `12.3.2` |

Go 模块声明、构建镜像和测试镜像分别描述不同环节。版本标签不同本身不足以说明 CI 或部署发生故障。
