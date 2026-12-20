# 模块依赖关系

[项目总览](overview.md) · [组件版本](module-inventory.md) · [数据归属](database.md) · [业务流程](workflows.md)

从[应用组装代码](../internal/app/bootstrap.go)看，六个业务模块运行在同一个进程内。HTTP 请求通过 Gin 中间件进入 Handler，再调用 Service。订单和注册会在同一数据库事务里调用多个模块的 Repository（数据访问层）。

## 哪些模块互相调用

| 调用方 | 直接使用的能力 | 目的 |
|---|---|---|
| [认证中间件](../internal/middleware/auth.go) → [认证服务](../internal/auth/service.go) | Redis 会话、PostgreSQL 的 `users` | 校验令牌后读取最新角色、状态，再判断访问权限 |
| [用户服务](../internal/user/service.go) → [钱包 Repository](../internal/wallet/repository.go) | 创建默认钱包、查询余额 | 注册时保证账号与钱包一起创建，查询本人资料时附带余额 |
| [商品服务](../internal/product/service.go) → 商品 Repository、`users`、可选的搜索客户端 | 商品读写、卖家身份检查、卖家名称、搜索副本 | 发布时复查卖家，列表、详情和搜索时补全卖家名称 |
| [订单服务](../internal/order/service.go) → 商品、优惠券、钱包 Repository | 锁商品、增减库存、锁券、核销和返券、支付记账 | 在下单、支付或关单的事务中组合多张表的操作 |
| [超时 Worker](../internal/order/timeout_worker.go) → 订单 Repository、[发布器](../internal/order/timeout_publisher.go) | 领取到期事件、发送消息、回写发布结果 | 让已提交的订单在消息发送失败后仍可恢复 |
| [消息消费者](../internal/order/mq_handler.go) → 订单服务 | 调用 `HandleOrderTimeout` | 根据数据库中的状态和截止时间决定是否关单 |
| [退款 Worker](../internal/order/refund_worker.go) → 订单、钱包、优惠券 Repository | 扫描数据库任务、转账、返券、更新退款和订单 | 在独立事务里完成退款，不经过 RabbitMQ |

[ExecuteTransaction](../internal/pkg/database/transaction.go) 把 GORM 事务放进上下文，[BaseRepo.GetDB](../internal/pkg/database/base_repo.go) 优先取出该事务。跨模块调用因而可以共用一个事务。卖家审核在[审核服务](../internal/user/review.go)里直接使用 GORM 事务。各事务具体写入的表见[数据库说明](database.md)。

## 启动和就绪

`cmd/main.go` 调用 `Bootstrap` 加载配置、日志和遥测，再由 `Run` 组装连接、服务、后台任务和路由。启动时需要 PostgreSQL、Redis 和 RabbitMQ 消费者初始化成功。Elasticsearch 默认关闭，显式启用后初始化失败也会阻止启动。

[`/ready`](../internal/app/health.go) 检查数据库与 Redis 的 Ping，以及超时消费者是否已订阅。它不检查发布确认、退款任务积压、搜索索引或遥测后端。`/health` 只回答进程能否响应。

## Redis 中保存什么

[认证 Repository](../internal/auth/repository.go) 用 Lua 脚本创建、更新和删除会话，键的用途如下。

| 键模式 | 类型 | 内容与生命周期 |
|---|---|---|
| `ident:sess:<sid>` | Hash | 账号 ID、两种令牌及各自的过期时间。会话 TTL 取刷新令牌有效期 |
| `ident:opaque:<令牌摘要>` | String | 由令牌定位会话 ID。校验还会核对会话内的令牌种类、原值和过期时间 |
| `ident:u_sess:<账号ID>` | Set | 记录该账号的会话 ID。登录时加入，显式登出时移除 |

[登录限流](../internal/middleware/ratelimit.go)使用每个进程自己的 IP 令牌桶，每秒补充 5 个令牌，突发容量 10。多实例不会共享计数。钱包 Repository 虽然接收 Redis 客户端，但余额和流水都读写 PostgreSQL。

## RabbitMQ 怎样传递订单超时消息

新订单由数据库计时。`order_timeout_outbox` 是一张待办表，保存订单 ID、到期时间和下次允许发送的时间。下单事务提交后，HTTP 请求不等待消息发布。以下名称来自[默认配置](../configs/config.yaml)。

### 实际投递路径

```text
order_timeout_outbox 到期
  → TimeoutWorker 领取一条事件并提交领取事务
  → TimeoutPublisher 发布持久消息
  → 默认交换机 ""，routing key = order_timeout_queue
  → order_timeout_queue
  → MqHandler 读取消息体中的订单 UUID
  → HandleOrderTimeout 完成数据库事务
  → 消费者手动 Ack
```

消息的 `MessageId` 是 Outbox 事件 ID，消息体是订单 ID。**发布确认只表示 RabbitMQ 接收了消息**。只有支付或关单等业务处理在数据库写入 `completed_at`，后续扫描才会跳过该事件。

| 环节 | 代码行为 |
|---|---|
| [领取](../internal/order/timeout_outbox_repository.go) | 启动即扫描，之后按 1 秒节拍扫描，每批最多 20 条。用 `FOR UPDATE SKIP LOCKED` 逐条领取，租约 15 秒。发送时不持有领取事务的锁 |
| [发布](../internal/order/timeout_publisher.go) | 独立连接，默认交换机，`mandatory=true`，等待确认最多 5 秒。消息被退回、收到 Nack、断连或超时都算本次发布失败 |
| [重新投递](../internal/order/timeout_worker.go) | 失败按 1、2、4 秒等间隔退避，最多 60 秒。发布已确认但业务仍未完成，30 秒后可再次投递。过期租约允许其他 Worker 接手 |
| [消费](../internal/order/mq_handler.go) | 手动确认，首次处理失败后最多再试 3 次。取消时 `Nack` 并重新入队，格式错误或重试耗尽时 `Reject(false)`。未完成的持久事件仍可重投。订阅断开后尝试重连并重新声明拓扑 |

### 保留的延迟队列和死信交换机

[队列声明](../internal/order/repository.go)仍创建两个持久队列和一个持久的 direct 交换机。若消息进入延迟队列并过期，声明的转发关系如下。

```text
order_delay_queue                order_mq.delay_queue
  ├─ x-message-ttl = 30000 ms    order_mq.ttl_ms
  └─ x-dead-letter-exchange = dlx_exchange
       └─ x-dead-letter-routing-key = timeout
            → dlx_exchange 按 timeout 绑定转发
            → order_timeout_queue
```

`order_mq.exchange`、`order_mq.routing_key`、`order_mq.consumer_queue` 分别配置上述交换机、绑定键和消费队列。新订单用 `order_mq.ttl_ms` 计算 `payment_deadline`，到期直接投递消费队列。这样即使 RabbitMQ 在截止时间之后恢复，也无须再等一轮 TTL。保留这组声明是[已确认的设计](design/order-timeout-outbox.md)，[集成用例](../tests/order_invariants_test.go)也包含没有延迟队列时通过 Outbox 恢复关单的场景。

## Elasticsearch 怎样参与商品查询

PostgreSQL 保存商品主数据。关闭搜索时，[商品服务](../internal/product/service.go)直接返回空数组和总数 0，没有 PostgreSQL 全文检索回退。启用后使用 [`products` 索引](../pkg/esconn/esconn.go)。

| 操作 | PostgreSQL | Elasticsearch |
|---|---|---|
| 应用启动 | `FindAll` 读全部商品 | 后台批量写入，未按状态筛选，也未先清空旧文档 |
| 创建商品、修改名称、描述或价格 | 创建或更新商品 | 异步写入对应 ID 的文档 |
| `DELETE` 下架 | 设为 `inactive` | 异步删除文档 |
| 状态接口上架或下架 | 更新 `status` | 没有同步调用 |
| 搜索 | `FindByIDs` 按命中 ID 回查并补全卖家名 | 先按关键词、价格及卖家筛选，返回排序后的 ID 和总数 |

[搜索查询](../internal/product/search.go)和[按 ID 回查](../internal/product/repository.go)都没有限定 `active`。列表、详情和搜索的可见范围会不同，相关风险见[已知缺口](gaps.md)。

## 日志、链路与指标

[OpenTelemetry](../internal/app/otel.go) 导出默认关闭。Compose 的可选监控配置将 Trace 送往 Tempo、指标送往 Prometheus，文件日志可由 Promtail 采集到 Loki。Kubernetes 清单另有 Alloy 日志采集配置。具体开关见[配置与部署](design/configuration.md)。
