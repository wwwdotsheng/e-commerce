# TASK-004 Outbox 与订单超时关单

- **状态：** 已完成，独立测试验收 PASS，人工最终验收通过（2026-11-27）；待归档决定
- **来源：** [TASK-003 故障复现](TASK-003-order-timeout-publish-failure.md)
- **业务需求：** [订单创建与超时关单恢复](../../requirements/order-timeout.md)
- **长期设计：** [订单超时关单与 Outbox](../../design/order-timeout-outbox.md)

## 1. 目标与范围

通过事务内写入关单事件，恢复订单提交后消息发送失败、进程重启及消费失败的关单流程。完整方案和待确认的业务语义见关联设计。

## 2. 实施方案（Plan）

1. 已确认下单事务提交后返回成功，消息发送失败由后台恢复。本期暂缓跨版本升级和历史回填。到期由数据库调度并直接投递消费队列。
2. 增加 Outbox 模型、表和索引，复用现有事务机制，将事件与订单及资源操作一起提交。同幂等键请求复用唯一事件。
3. 增加短事务领取、租约与条件回写、MQ 确认及重连，MQ 调用在事务外进行。
4. 复用现有关单事务，增加 Outbox 完成或重新安排逻辑。将支付、提前消息和重复消息接入同一状态判断。
5. 按用户分工，开发 Agent 不编写或运行测试；实现交付后由 Tester Agent 独立编写及执行普通测试、集成测试和 Race Detector，开发 Agent 根据报告修复业务实现。

2026-11-21 用户明确选择「实现 TASK-004 Outbox + 超时关单」，批准对应设计、新表、事务边界和调度方式。开发范围以关联设计为准。

## 3. Tasks

- [x] **T1 方案审批**。确认到期直接投递及完整事务方案，记录下单响应和版本范围的已确认决策。验证方式为本次用户选择及已确认的下单响应和版本范围记录。
- [x] **T2 持久化与投递**。订单和事件原子提交，失败后自动恢复，多个 Worker 可接管。验证方式为 Tester Agent 的数据库、MQ 故障与并发用例。
- [x] **T3 关单闭环**。到期关单、退券和返库存整体提交，重复投递与支付竞争符合规则。验证方式为独立集成验收。
- [x] **T4 交付验证**。普通测试和 Race Detector 有实际结果。验证方式为记录命令、通过范围与阻塞。

## 4. 验证与交付记录

### 已实现范围

- `internal/model/order_timeout_outbox.go` 及 `migrations/20261121000100_order_timeout_outbox.sql`：当前版本事件表、订单唯一索引、未完成事件扫描索引。新订单和事件在现有订单事务中提交，移除请求内直接发送 MQ。
- `internal/order/timeout_outbox_repository.go`、`timeout_worker.go`：短事务逐条领取、15 秒租约、随机 token 条件回写、1～60 秒退避、成功确认后 30 秒回查重投。到期和租约统一使用数据库时间。
- `internal/order/timeout_publisher.go`、`pkg/mq/session.go`：专用发布连接、持久化消息、稳定 MessageId、mandatory 与 Confirm/Return 匹配。建立连接及确认总计最多 5 秒，取消时关闭底层连接，失败后重建。
- 关单、库存返还、退券和事件完成一起提交；提前消息重新安排事件后 Ack。支付事务结束事件；锁顺序为订单在先、Outbox 在后。
- 消费连接中断后自动重连及重新订阅，单次业务处理限时 5 秒，保留原有有界重试。就绪检查使用当前消费者订阅状态。
- 补充发布结果、逾期数量及最老逾期秒数指标；每次发布失败记录 Error，长期积压记录 Warn。外部告警通知规则尚未配置。
- 已同步需求、设计和 OpenAPI 的下单响应说明。本次没有改变 Scalar 文档入口。

### 前序交付状态（由下方最新验收报告补齐）

T2、T3 的代码已实现，T4 等待独立测试；尚未完成数据库、MQ 故障、并发及回滚的运行验收，不能勾选。现有自动关单用例需要测试 Agent 核对 Outbox 夹具和 Worker 初始化，开发 Agent 保留了原有测试文件及断言。

按用户要求，测试交接、执行命令和运行结果留在聊天中。本次仅做格式、编译与差异检查，未执行数据库迁移、部署或 Git 提交与推送。

### 最新独立 VERIFY 与人工验收（2026-11-27）

证据来源为用户提供的 Tester Agent VERIFY 报告，本轮仅同步结果，未重新执行远端测试或独立核验远端文件。

- 验证版本：`f24faa8f06201321ac6005eb3a6c51402b59bd9d` 加验收时工作区。报告确认 136 个交付文件哈希一致且测试前后不变：`7cfe704b26b163dadcaf668800297cf78657b7f86bd308a292d3381743ef700c`。
- 已验证下单/事件原子提交、MQ 故障时下单成功、幂等并发、自然到期后台关单、不可路由、真实 broker 确认丢失、发布回写失败恢复、租约接管、旧 Worker 回写拒绝、提前消息调度、消费重试耗尽后恢复及消费者重新订阅。
- 已验证关单与资源返还整体回滚、重复消息只返一次、支付与事件原子提交、支付/关单竞争、锁等待后的截止判断、事件缺失时支付及关单不留下部分变动。
- 以下集成命令实际均附带 `-overlay <临时验收目录>/overlay.json`，仅排除远端多留的两份无关 TASK-008 测试，不修改源文件。临时目录具体位置见聊天原报告；此处命令中的占位符需替换后执行，不能省略 overlay 声称复现同一次验证。

```bash
APP_OTEL_ENABLED=false go test -overlay <临时验收目录>/overlay.json -v ./tests -count=1 -timeout=8m '-ginkgo.focus=TASK-004 Outbox'
APP_OTEL_ENABLED=false go test -overlay <临时验收目录>/overlay.json -race -v ./tests -count=1 -timeout=8m '-ginkgo.focus=TASK-004 Outbox'
APP_OTEL_ENABLED=false go test -overlay <临时验收目录>/overlay.json -race -v ./tests -count=1 -timeout=8m '-ginkgo.focus=Order invariants|OrderApi|订单余额支付|订单退款'
go test -race ./internal/order ./internal/wallet ./internal/app ./pkg/mq -count=1
go vet ./internal/order ./internal/app ./pkg/mq
```

- PASS：TASK-004 普通及 Race 各 23 项通过、0 失败；相关集成 Race 回归 63 项通过、0 失败；order、wallet、app 包 Race 通过；mq 包无测试文件；go vet 通过。最终失败测试：无。
- NOT RUN：全量回归、Kubernetes 部署验收及整机/broker 重启演练。
- 范围限制：不包含历史数据升级及外部告警通知配置；不把已验证故障恢复场景扩大为全部故障均已验证。
- 独立验收 PASS，本轮未发现阻塞交付问题；用户随后回复“同意验收”，人工最终验收通过，T2–T4 勾选依据为该报告。前序待验收记录保留为历史。
