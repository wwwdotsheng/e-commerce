# 订单金额与时间字段

订单新增 `payable_amount`、`payment_deadline`、`paid_at`、`closed_at`，并增加可为空的 `close_reason`。

- 下单时将优惠金额统一保留两位小数，并计算、保存应付金额：商品快照单价 × 数量 − 优惠金额，最低为0。不改变优惠可以超过商品总额的现有规则。
- `payment_deadline` 使用下单时间加当前 `order_mq.ttl_ms`，默认 30 秒。后台按数据库保存的截止时间调度，到期直接投递超时消费队列。重复下单请求不延长原订单截止时间。
- 列表和详情返回已保存的 `payable_amount`；兼容字段 `total_amount` 返回相同值，不再重新计算。三个新增时间字段使用带时区的 RFC3339 格式，尚未支付/关闭时返回 null。
- 当前超时关闭流程在同一事务中写入 `closed_at`、更新状态、释放库存和归还优惠券；重复消息不改写关闭时间。
- `paid_at` 在支付成功时写入。未支付时保持为空，历史记录不根据“已完成”状态推算。当前没有主动取消接口。

迁移会依据历史快照计算并回填 `payable_amount`。历史记录没有保存原始支付时长，`payment_deadline` 按原默认30秒补齐；历史 `paid_at` 和 `closed_at` 保持 null，不伪造事件时间。新订单使用实际运行配置。

这些字段由[余额支付](order-payment.md)、[订单超时恢复](order-timeout.md)和[全额退款](order-refund.md)共同使用。

`close_reason` 使用代码字符串枚举及数据库 `varchar(32)`，当前仅支持 `payment_timeout`。未关闭订单返回 null，超时关闭与状态、关闭时间在同一事务写入；历史超时订单按 status=3 回填原因，其他历史订单保持 null。不增加主动取消原因。
