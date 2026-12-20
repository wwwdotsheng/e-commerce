# 数据库结构与数据归属

[项目总览](overview.md) · [业务流程](workflows.md) · [已知缺口](gaps.md)

基线的 [15 份 SQL 迁移](../migrations/)按文件名顺序应用后，得到 **13 张业务表**，其中 `shops` 只保留历史数据。这里描述迁移定义的结构，不含迁移工具自己的元数据表，也没有假定某个在运行的数据库已应用全部迁移。

## 从哪张表开始读

以 `orders` 为中心能串起一次交易。每笔订单保存买家、卖家、一个商品及数量。商品改价后，订单仍使用下单时的单价和应付金额。可选的用户券、超时事件和退款记录都能关联回这笔订单。

```text
orders
  ├─ user_id        → users.id（买家）
  ├─ seller_id      → users.id（卖家）
  ├─ product_id     → products.id ← stock_change_logs.product_id
  ├─ user_coupon_id → user_coupon.id（可选，template_id 指向 coupon_template.id）
  ├─ id             ← order_timeout_outbox.order_id（最多一条）
  └─ id             ← refunds.order_id（最多一条）
                       refunds.id ← refund_jobs.refund_id（最多一条）

users.id ← user_wallets.user_id（每账号最多一个钱包）
         ← wallet_logs.user_id（可有多条流水）
```

图中连线表示业务关联。迁移实际定义的外键只有下文列出的三处。

## 表清单

除特殊说明外，主键均为 `id uuid`。归属表示哪个模块负责维护数据，其他模块也可以在同一事务中调用它的数据访问方法。

| 表 | 归属 | 关键字段、状态与约束 |
|---|---|---|
| `users` | 用户，认证读取 | `user_name` 和 `email` 分别唯一。`user_type` 为 `buyer/seller/admin`，`status` 为 `pending/active/rejected/disabled`。只有卖家可为待审核或被拒绝。`seller_name`、`application_note` 和审核字段保存当前申请 |
| `seller_application_reviews` | 用户 | `id bigserial` 主键。`user_id` 是申请人，`reviewer_id` 是审核人。保存申请快照、`approve/reject`、理由及审核时间 |
| `user_wallets` | 钱包 | `user_id uuid` 既是主键也是账号标识。`balance numeric(16,2)` 默认 0，支付和退款由业务代码检查余额 |
| `wallet_logs` | 钱包 | `user_id`、`session_id`、带符号的 `amount`、`type` 和 `idempotency_key`。键长最多 64，整张表唯一 |
| `products` | 商品 | `seller_id`、名称、描述、`price`、`status`、`stock`、`frozen_stock`、`version`。两种库存各有非负检查。订单只改 `stock` |
| `stock_change_logs` | 商品 | `product_id`、带符号的 `quantity`、`before`、`after`、`reason`。当前订单路径写 `1` 下单扣减、`3` 超时归还，无直接 `order_id` 列 |
| `coupon_template` | 优惠券 | `fixed_amount` 或 `percentage`。保存优惠额或抵扣比例、封顶额、门槛、发放总量与余量、每人限额、起止时间、状态和版本 |
| `user_coupon` | 优惠券 | `user_id`、`template_id`、`unused/used/expired`、`expire_time`、`used_order_id`、`used_at`、`version`。同一用户和模板可以对应多条券 |
| `orders` | 订单 | `user_id`、`seller_id`、`product_id`、`quantity`、商品快照、优惠与应付金额、用户券、状态、截止和支付/关闭时间。`idempotency_key` 最多 64 字符，整张表唯一 |
| `order_timeout_outbox` | 订单与超时 Worker | `order_id` 唯一，已完成事件也占用该键。`due_at`、`next_attempt_at`、租约、尝试次数、最近发布结果和 `completed_at` 控制调度 |
| `refunds` | 订单与退款 Worker | `order_id` 唯一，记录 `buyer_id`、非负 `amount`、`status`、内部失败原因和 `refunded_at`。按订单去重 |
| `refund_jobs` | 退款 Worker | `refund_id` 唯一，`job_type` 和 `next_run_at` 决定扫描范围。新任务为 `transfer_refund`，处理结束后删除任务，保留退款记录 |
| `shops` | 历史结构 | `owner_id`、名称和描述。与 `products.shop_id` 一起保留，当前商品和订单按 `seller_id` 识别卖家 |

## 外键与逻辑关联

[审核迁移](../migrations/20261031000100_user_registration_review.sql)定义三处指向 `users.id` 的外键，分别是 `users.reviewed_by`、`seller_application_reviews.user_id` 和 `seller_application_reviews.reviewer_id`。其余关系由应用查询、事务和部分唯一索引维护。

- 商品的 `seller_id` 和订单的 `seller_id` 都取卖家账号 ID。订单的 `user_id` 指向买家，退款的 `buyer_id` 来自该买家。
- `user_coupon.user_id` 指持有人，`template_id` 指向 `coupon_template.id`。`orders.user_coupon_id` 记录下单时用的券。`user_coupon.used_order_id` 记录当前占用它的订单，返券时清空。订单保留历史引用，之后其他订单可以再次使用这张券。
- 钱包流水没有单独的订单和退款外键。支付两条流水的键为 `order:<订单ID>:payment`、`order:<订单ID>:income`。退款使用 `order:refund:<退款ID>:debit`、`order:refund:<退款ID>:credit`，再由 `refunds.order_id` 关联订单。充值与这四种流水共用 `wallet_logs` 的唯一索引。
- `orders.idempotency_key` 和 `wallet_logs.idempotency_key` 分属两张表，各自全表唯一。订单重放会比较账号与请求参数，充值遇到重复键直接按成功处理。

## 订单金额与状态

[订单模型](../internal/model/order.go)中 `status` 对应数据库 `smallint`，接口也返回数字。

| 值 | 代码含义 | 当前入口 |
|---:|---|---|
| 0 | `processing`，待支付 | 创建订单 |
| 1 | `completed`，已完成 | 保留状态，未见履约完成入口 |
| 2 | `cancelled`，已取消 | 保留状态，未见主动取消入口 |
| 3 | `timeout`，超时关闭 | 超时事务写入 `closed_at` 和 `payment_timeout` |
| 4 | `paid`，已支付 | 支付事务写入 `paid_at` |
| 5 | `refunded`，已退款 | 退款 Worker 成功转账或完成零元退款 |

`snapshot_title` 和 `snapshot_price` 固定商品快照。`payable_amount` 为单价乘数量减去 `discount_amount`，最低 0，接口的 `total_amount` 与之相同。`payment_deadline` 非空。`close_reason` 可为空，非空时只能是状态 3 下的 `payment_timeout`。

[退款模型](../internal/model/refund.go)使用字符串状态。新申请从 `pending` 进入 `succeeded` 或 `failed`。模型还保留 `processing`、`wait_retry`、`manual`，不表示当前钱包退款必经这些状态。

## 一次事务会写哪些数据

| 事务 | 一起提交或回滚的操作 |
|---|---|
| 注册 | 写 `users`，创建零余额 `user_wallets` |
| 卖家审核 | 锁定卖家，更新 `users` 审核字段并追加 `seller_application_reviews` |
| 模拟充值 | 插入 `wallet_logs` 并增加 `user_wallets.balance` |
| 发券 | 扣减 `coupon_template.remaining_qty`、增加版本并写 `user_coupon`。每人限额的统计在事务前 |
| 下单 | 扣减 `products.stock`、写 `stock_change_logs`、按需核销 `user_coupon`、写 `orders` 和 `order_timeout_outbox` |
| 支付 | 正金额时改两个钱包、写两条流水。更新订单并完成超时事件，零元时跳过资金操作 |
| 到期关单 | 更新订单、恢复库存、写库存流水、按需返券、完成超时事件 |
| 申请退款 | 新建 `refunds` 和 `refund_jobs`，暂不改订单或余额 |
| 退款成功 | 正金额时修改两个钱包、写两条流水。按规则返券、更新退款与订单、删除任务。库存不变 |
| 退款余额不足 | 将退款标记为 `failed` 并删除任务，订单保持 `paid`，双方余额不变 |

消息发布、消费确认、Redis 和 Elasticsearch 写入都在上述 PostgreSQL 事务之外。提前消息、重复投递和错误回滚见[业务流程](workflows.md)。

## 迁移、索引与模型差异

- 最初的自增 `users` 表被删除后，按 [UUID 结构](../migrations/20260507035237.sql)重建。[卖家身份迁移](../migrations/20261031000200_seller_account_identity.sql)把 `shop_name` 改为 `seller_name`、`publisher` 改为 `seller_id`。退款表早期的 `idempotency_key` 和 `attempts` 已由[异步任务迁移](../migrations/20261102000100_async_refund_jobs.sql)删除。
- [列表索引](../migrations/20261101000300_add_list_indexes.sql)中，订单和用户券按 `user_id, created_at DESC, id DESC` 排列，商品按 `created_at DESC, id DESC` 排列。退款任务索引覆盖 `next_run_at`。[超时表](../migrations/20261121000100_order_timeout_outbox.sql)只有 `next_attempt_at` 的扫描索引限定 `completed_at IS NULL`，`order_id` 唯一索引没有该条件。
- 迁移中 `products.status` 为 `text`，[商品模型](../internal/model/product.go)标注 `varchar(16)`。`FrozenStock` 的模型检查标签写的是 `stock >= 0`，SQL 另有独立的 `frozen_stock >= 0`。`refunds.status` 在[建表迁移](../migrations/20261101000400_add_refunds.sql)为 `varchar(16)`，模型标注 `varchar(20)`。
- `orders.quantity` 的数据库检查允许 0，[下单请求](../internal/order/request.go)要求至少 1。迁移允许 `orders.user_id` 和 `product_id` 为空，当前下单路径会提供这两个 ID。数据库允许的范围与接口可提交的范围有区别。
