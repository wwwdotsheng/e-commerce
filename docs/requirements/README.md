# 业务需求索引

这里保留已写成需求文档的业务规则与验收条件。查当前实现请先看[功能清单](../../FEATURES.md)和[接口清单](../api-inventory.md)。本轮进度只在[盘点路线](../REFACTOR-ROADMAP.md)中维护。

| 现有文档 | 说明 |
|---|---|
| [用户注册与卖家审核](user-registration-review.md) | 买家和卖家注册、申请审核、重提、账号身份及权限 |
| [账号余额](account-balances.md) | 注册初始化钱包、本人余额查询和模拟充值 |
| [订单金额与时间字段](order-payment-fields.md) | 快照、应付金额、截止时间、支付时间和关闭原因 |
| [订单余额支付](order-payment.md) | 正金额和零元支付、重复请求、余额不足、支付与超时竞争 |
| [订单创建与超时恢复](order-timeout.md) | 下单事务、事件持久化、故障恢复、重复消息和资源返还。历史验收见[归档记录](../tasks/archive/TASK-004-order-timeout-outbox.md) |
| [订单退款](order-refund.md) | 站内钱包全额退款、重复申请、退款结果与时间线 |

认证会话、商品目录、库存、优惠券和完整订单生命周期尚无各自独立的需求文件。现有实现可从[业务流程](../workflows.md)和[依赖关系](../dependency-map.md)查阅。尚未确定的规则和文档差异列在[已知缺口](../gaps.md)。

[需求模板](TEMPLATE.md)只说明文档格式。
