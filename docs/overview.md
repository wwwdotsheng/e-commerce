# 项目总览

这是一个 Go 电商后端。卖家通过审核后发布商品，买家下单时扣库存、用券，支付时把余额转给卖家。未付款的订单到期后由后台关闭，已付款的订单可以申请站内全额退款。

第一次阅读时，先看[功能列表](../FEATURES.md)，再看[一笔订单的库存、余额和券如何变化](workflows.md)。需要定位代码时，按下面的问题查阅。

## 文档导航

| 想弄清的问题 | 入口 |
|---|---|
| 当前有哪些功能，哪些只实现了一部分？ | [功能与边界](../FEATURES.md) |
| 六个业务模块的代码在哪里，依赖哪些版本？ | [模块与组件版本](module-inventory.md) |
| 模块之间怎么调用，Redis、RabbitMQ 和搜索分别做什么？ | [模块依赖关系](dependency-map.md) |
| 哪个接口能做什么，谁有权限调用？ | [HTTP 接口清单](api-inventory.md) |
| 哪些表归哪个模块，哪些写入必须一起成功？ | [数据库结构与数据归属](database.md) |
| 哪些操作会扣钱、扣库存、返券，失败时怎样处理？ | [业务流程和状态变化](workflows.md) |
| 代码、接口说明和测试之间还有哪些差异？ | [问题与已知缺口](gaps.md) |
| 这轮盘点覆盖了什么，实际检查了什么？ | [盘点路线与验证记录](REFACTOR-ROADMAP.md) |

## 从入口找到实现

```text
cmd/main.go → internal/app/bootstrap.go
  ├─ HTTP → 中间件 → Handler → Service → Repository → PostgreSQL
  │                        ├─ 认证会话 → Redis
  │                        └─ 商品搜索 → Elasticsearch（可选）→ PostgreSQL 回查
  ├─ 超时 Worker → 读取到期事件 → RabbitMQ → 消费者 → 订单关单事务
  └─ 退款 Worker → 读取退款任务 → 钱包退款事务
```

以上是同一进程中的不同执行路径。对照[启动与路由代码](../internal/app/bootstrap.go)、[数据库迁移](../migrations/)和[集成测试](../tests/)可以跟踪一次请求从入口到落库的全过程。

## 如何使用已有资料

- [需求索引](requirements/README.md)记录预期业务规则和验收条件。实现与文字存在差异时，在[已知缺口](gaps.md)中分开说明。
- [配置与部署](design/configuration.md)、[测试说明](design/testing.md)、[订单超时设计](design/order-timeout-outbox.md)和[钱包退款设计](design/order-refund-wallet-design.md)保留详细操作和设计依据。
- [历史任务](tasks/)保留原先的实施记录。旧任务的勾选和旧分支上的审计结论只适用于其记录的版本。本轮进度统一记录在[盘点路线](REFACTOR-ROADMAP.md)。

[返回仓库首页](../README.md)
