# TASK-011 集成测试资源隔离

- 状态：已完成开发机验证，待人工审查
- 关联分支：`fix/test-isolation`
- 需求来源：[订单超时](../../requirements/order-timeout.md) 与 [测试设计](../../design/testing.md)

## 1. 任务概述

审计 CI 的全部集成用例，防止前序订单残留影响 Worker。保留业务断言，不修改业务代码、迁移、CI 或部署环境。

## 2. 实施方案（Plan）

用户同意从 master 创建修复分支、补全用例资源回收并在开发机临时环境验证。先检查用例边界，再统一回收仅属于本次 Testcontainers 的测试数据。每个用例自建所需前置数据。先停止后台任务并释放局部资源，再回收共享容器中的数据。失败路径也执行清理。

补充方案经用户批准，仅修复订单超时握手单元测试。退出时关闭监听器，由接收协程关闭通道，测试回收通道中未取出的连接。

## 3. 任务清单

- [x] 审计所有用例和套件级资源，记录例外。
- [x] 用回归检查复现跨用例残留，再修复。
- [x] 验证普通测试、Race Detector、三个失败种子及随机顺序。
- [x] 验证握手测试提前退出时回收已接收的连接，并复测正常路径。

## 4. 验证记录

本机 Windows 缺少 Docker，集成测试在 BeforeSuite 报 rootless Docker is not supported on Windows。转到开发机临时环境验证。

### 回归与修复

- 在旧代码加入用例开始前的 Outbox 空表检查。开发机执行 `go test ./tests -count=1 -ginkgo.focus=OrderApi -ginkgo.fail-fast -ginkgo.no-color`，第一个用例通过，第二个用例开始前发现 1 条遗留事件。修复后 7 个 OrderApi 用例通过。
- 测试统一在最外层 BeforeEach 注册 DeferCleanup。按逆序先执行各用例的局部清理，再清空公共队列、Redis 当前库及 PostgreSQL 中列明的 13 张表。三个回收动作分开注册。下个用例建数据前检查 Outbox 和 Redis 为空。
- 适用范围仅为 BeforeSuite 新建的临时 Testcontainers。禁止把这套清理逻辑接到已有服务或部署验收库。以后新增持久化表时同步检查清单。路由按用例创建，避免共享限流状态。
- 套件启动时逐个注册容器、连接池、Redis、AMQP 和应用停止函数的清理，测试结束恢复临时环境变量。业务代码和 CI 配置无变化。
- 取消六组 Ordered，改为当前用例准备数据。相同种子可以复测，但移除分组后排列和旧版会有差异。

### 按文件核对资源

以下为 `tests/` 目录下的 Ginkgo 用例，文件名省略 `_test.go`。同一文件中共用一套清理方式的用例合并列出。计数按 It 与表驱动 Entry 统计，包含默认跳过的历史复现。

| 文件 | 数量 | 检查结果和处理 |
|---|---:|---|
| account_balance | 2 | 注册、钱包、流水和会话统一清理。历史迁移使用事务临时表。 |
| auth_api | 10 | 按需登录，失效测试自己登出。检查实际会话 ID，等待并发刷新结束。 |
| coupon_api | 18 | 每例建账号，发券前创建模板。模板、用户券及会话统一清理。 |
| indexes | 1 | 只读索引。 |
| merchant_account | 2 | 账号、钱包、商品和会话统一清理。 |
| opaque_auth | 1 | 保留会话删除，统一回收注册数据和其余键。 |
| order_api | 7 | 每例重建商品、账号，删除列表用例中单独删订单的步骤，连同库存流水与事件统一回收。 |
| order_fields_migration | 2 | 事务临时表 ON COMMIT DROP，失败回滚。 |
| order_invariants | 24 | 并发操作等待结束，Worker 停止后回收连接与队列。触发器创建失败也会回收函数。 |
| order_payment_fields | 5 | 原先无统一回收，补齐订单、事件、账号、库存和券数据。 |
| order_payment | 12 | 移除遗漏事件的局部删除，统一回收支付相关数据和会话。并发支付有等待。 |
| order_refund | 18 | 统一回收退款任务、订单、事件、库存和资金流水。保留行锁事务回滚、等待 Worker 与移除故障约束。 |
| order_timeout_outbox | 24 | 每例独立队列，连接、发布器和后台任务分开回收。补齐失败时等待支付协程和移除故障函数。历史 TASK003Legacy 默认跳过。 |
| product_api | 7 | 修改、下架和详情自建商品，不再读取上一例保存的编号。 |
| quality_coupon_atomicity | 2 | 保留 GORM 回调撤销和模板清理。 |
| ratelimit | 1 | 每例新路由，独立 IP 的令牌桶不再跨例保留。 |
| user_api | 7 | 冲突测试自行注册已有用户，并发请求有等待。统一回收钱包和账号。 |
| user_review | 2 | 等待并发审核，统一回收审核记录、账号、商品和会话。 |
| wallet_api | 5 | 每例独立账号、余额和幂等键，统一回收流水及会话。 |
| 合计 | 150 | 19 个文件。 |

另查了 5 个普通 Go 日志测试，已有 t.Cleanup、t.Setenv 和连接关闭。迁移辅助文件没有独立用例。部署验收 tests/acceptance 不属于本套件，未运行或修改。其写入流程按设计保留无删除 API 的数据，现有登出注册在两个账号创建之后，第二个账号创建失败时第一个会话可能保留到过期。

### 验证命令

- 本机 `go test ./tests -run '^Test(GORM|Login)' -count=1`、`go vet ./tests/...`、`go test ./internal/... ./pkg/... -count=1` 通过。
- 开发机独立容器 `go test -v ./tests -count=1 -timeout=10m -ginkgo.randomize-all -ginkgo.no-color`，种子 1797688974，149 通过、1 跳过。

- 失败路径验证在仅用于验证的临时副本内进行。第一个用例写入 Outbox、Redis 和两个公共队列，确认都写入后故意失败。第二个用例通过空表、空库和空队列检查。初次探针立即读取队列时还未看到消息，改为等待 RabbitMQ 确认可见后再注入失败。故意失败的用例未放入项目。
- 额外审计了 internal 与 pkg 下 19 个测试文件的 46 个顶层 Go 测试。配置测试使用 t.TempDir、t.Chdir 和 t.Setenv。订单、钱包 Handler 测试设置 Gin 测试模式后没有恢复，仅记录。它们运行在独立的 Go 包测试进程，不接触本次集成套件的数据库。
- 握手测试补充验证用 `go test -overlay` 临时注入提前退出路径，连接进入通道后退出，在 t.Cleanup 中检查客户端能否读到 EOF。修复前等待 1 秒超时，修复后提前返回连续 3 次通过，探针未写入仓库。本机 `go test ./internal/order -count=1`、`go test ./internal/order -run '^TestTimeoutPublisherBoundsStalledHandshake$' -count=10` 通过。本机缺少 gcc，改在开发机临时目录执行 `go test -race ./internal/order -count=1 -timeout=90s` 通过。

- 开发机执行 `go test -v -race ./tests -count=1 -timeout=12m -ginkgo.randomize-all -ginkgo.seed=<seed> -ginkgo.no-color`，各轮独立启动测试容器。

| 来源 | 种子 | 通过 | 失败 | 跳过 | 套件用时 |
|---|---:|---:|---:|---:|---:|
| Job 179 | 1797680413 | 149 | 0 | 1 | 110.082 秒 |
| Job 182 | 1797680434 | 149 | 0 | 1 | 105.503 秒 |
| Job 183 | 1797682629 | 149 | 0 | 1 | 120.652 秒 |

开发机 `go test -race ./internal/... ./pkg/... -count=1` 和 `go vet ./tests/...` 通过。远程与本地 tests 目录下的 24 个顶层 Go 文件校验一致。开发机使用独立 Go 容器和主机 Docker，与 Runner 的 rootless Docker 环境不同。尚未推送，未触发 GitLab CI，未验证 Job 179 后期发生的容器连接异常是否还会出现。
