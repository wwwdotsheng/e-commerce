# 接口与集成测试

## 选择测试范围

| 层次 | 入口 | 依赖和边界 |
|---|---|---|
| 普通包测试 | `go test -count=1 ./internal/... ./pkg/...` | 无需 Docker，覆盖已有单元和组件用例 |
| 集成测试 | `go test -count=1 -timeout=5m ./tests` | Ginkgo + Testcontainers，启动临时 PostgreSQL、Redis、RabbitMQ，验证 HTTP、事务、并发和异步处理 |
| 部署验收 | `go test -v -count=1 -timeout=3m ./tests/acceptance` | 访问指定的已部署服务。未设目标时跳过，写入场景还要显式启用 |

业务错误通常也使用 HTTP 200。测试需要检查业务 `code` 及相关状态变化。下文命令均从仓库根目录执行。

## 集成测试与隔离

[测试套件](../../tests/tests_suite_test.go)在 `BeforeSuite` 创建临时容器，按顺序应用仓库的 SQL 迁移，注册连接和容器清理。多个用例共用这组容器，不会为每个用例启动一套新服务。

[隔离逻辑](../../tests/isolation_test.go)为每个用例重建路由和进程内登录限流器，检查上一例没有遗留超时事件和 Redis 键。用例结束时先执行该用例后注册的清理，再清空两个共享队列、测试 Redis 库和 13 张业务表。**这些清理只能面向套件新建的临时资源。** 不要把它们指向共享开发库或已部署服务，也不要在同一套资源上并行运行多个用例。

具备 Go、Docker 和可用的 Race Detector 工具链时，可在 Bash 中运行以下检查。

```bash
go vet ./cmd/... ./internal/... ./pkg/... ./tests/...
go test -race -count=1 ./internal/... ./pkg/...
APP_OTEL_ENABLED=false go test -race -count=1 -timeout=5m ./tests -ginkgo.randomize-all
```

Linux 主机可以通过 `bash scripts/test-integration.sh` 使用 Docker、Bash 和 Docker socket 运行[测试脚本](../../scripts/test-integration.sh)。脚本的单元测试范围是 `internal/config` 和 `internal/order`，集成测试运行 `./tests`。输出在 `tmp/test-results/integration.log` 和 `integration.xml`。镜像前缀可用 `IMAGE_REPOSITORY` 设置。

## 主要回归场景

| 测试 | 代码中覆盖的行为 |
|---|---|
| [认证会话](../../tests/opaque_auth_test.go) · [卖家审核](../../tests/user_review_test.go) | 令牌类型、轮换、过期、登出、账号状态和审核 |
| [订单约束](../../tests/order_invariants_test.go) | 并发扣库存、订单重放、访问范围、退券失败回滚、重复关单只释放一次资源、并发重复充值 |
| [优惠券原子性](../../tests/quality_coupon_atomicity_test.go) | 写入用户券失败时恢复模板余量和版本 |
| [支付](../../tests/order_payment_test.go) · [退款](../../tests/order_refund_test.go) | 双方余额与流水、重复请求、零元支付与退款、余额不足、失败回滚和退券 |
| [超时事件](../../tests/order_timeout_outbox_test.go) · [消费者](../../internal/order/mq_handler_test.go) | 到期直接投递消费队列、不可路由、确认丢失、租约接管、重新订阅、提前消息和有界重试 |

这里列出已有用例的目的。实际执行范围和结果以对应运行记录为准。新订单由数据库调度，保留的延迟队列不参与正常发布，详见[消息路径](../dependency-map.md)。

## 部署验收

[验收测试](../../tests/acceptance/api_test.go)要求通过环境变量 `API_TEST_BASE_URL` 显式选择测试服务。如使用入口 IP 访问，还可以设置 `API_TEST_HOST` 指定 Ingress 主机名。仅选择开发或测试环境。

**只读检查**在已设置目标的 Bash 环境执行 `API_TEST_ALLOW_WRITES=0 bash scripts/test-api.sh`。检查存活、就绪、OpenAPI 和非法令牌，写入场景跳过。

**完整业务验收**会写入数据。需先通过测试环境安全注入 `API_TEST_ADMIN_TOKEN`，用于审核本次创建的卖家。[本地 Docker 脚本](../../scripts/test-api.sh)没有把这个变量传入容器，具备 Go 的环境可以直接运行下列命令。

```bash
API_TEST_ALLOW_WRITES=1 go test -v -count=1 -timeout=3m ./tests/acceptance
```

测试会注册专用账号、审批卖家、轮换令牌、重复充值、创建商品、发券和下单，并轮询两次超时结果，每次最多等待 75 秒。取得本次商品 ID 后会注册下架清理，结束时还会注销测试会话。账号、优惠券、订单和钱包记录会保留，不能把这类验收当成一次性容器测试。

## CI 自动部署与验收

[GitLab CI](../../.gitlab-ci.yml) 在 `master` 和 `product` 构建镜像，只有 `product` 自动执行部署验收。
验收任务先将 ecommerce-api 更新为 IMAGE_REPO:CI_COMMIT_SHORT_SHA，
等待滚动更新成功并核对镜像，再执行完整 HTTP 业务链路。
部署或验收失败都会令流水线失败，日志保存在 test-results/。
一个 resource_group 锁覆盖部署和验收全过程，避免两个流水线在验收时相互更新服务。
其他分支不会自动部署到这个测试环境。

GitLab 变量：
- API_TEST_IMAGE：包含 Go 与 kubectl 的工具镜像。
- KUBE_CONFIG：file 类型，仅限 ecommerce-test 环境。
- `API_TEST_BASE_URL` 和 `API_TEST_HOST` 指定该环境的服务入口。
- `API_TEST_ADMIN_TOKEN` 用于审批测试卖家，需通过受控环境变量提供。
- IMAGE_REPO：构建任务实际发布的业务镜像仓库。

k8s/ci/rbac.yaml 是管理员执行一次的权限引导配置，不包含凭据值。
它授予 ecommerce-ci 更新指定 API Deployment、观察 rollout 和读取 Pod 诊断的权限，
不允许读取 Secret、修改数据库 StatefulSet 或修改其他 Deployment。
受限 kubeconfig 通过 GitLab 测试环境的文件变量提供，不提交到 Git。

工具镜像源码为 scripts/ci-tools.Dockerfile；构建上下文只需已验证的 kubectl 可执行文件。
scripts/deploy-and-test-api.sh 执行发布、版本校验与验收。
测试失败时保留已部署版本和诊断文件，不自动回退，便于判断业务失败原因。
回退应选择上一成功流水线的镜像，并在测试环境重新执行验收。

这个流程只更新 API 镜像，现有基础设施、ConfigMap、Secret 和 PVC 仍由部署清单管理。
仓库的 harbor-local 固定镜像标签是手工部署基线；CI 会使用本次提交的动态镜像。
手工 apply 整个 overlay 前，必须核对镜像标签，避免恢复旧版本。

## 测试边界

现有集成套件未启动 Elasticsearch。完整节点故障与持久化恢复演练也无法从上述用例推出。其他尚未确认的场景见[测试缺口](../gaps.md)。

## 历史实测结果（2026-10-12）

以下记录只描述当时的版本和环境。

- go vet ./...：通过。
- 79 个集成用例：通过，包括 17 个新增回归场景；race 与乱序执行通过。
- MQ 单元测试的 5 个场景：通过，并开启 race。
- JUnit XML：0 failures、0 errors；81 个条目包含 BeforeSuite/AfterSuite 两个生命周期条目。
- KubernetesSmoke：通过。
- KubernetesBusinessFlow：通过，约 61 秒；包含两次真实 MQ 超时。
- 部署镜像：harbor.internal/e-commerce/app:fde25f7-testfix-20261012。
- 四个 Pod 均 Ready，集群与 Harbor overlay 无差异。
- CI YAML 与 Bash 脚本语法：本地检查通过，GitLab pipeline 尚未运行。

失败复现和成功结果保存在忽略目录 tmp/test-results/：
invariants-before.log、mq-before.log、acceptance-before.log、integration.xml、integration.log、acceptance.log。
代码、测试和部署说明按主题拆分为独立 Git 提交。

## CI 基础镜像故障排查

流水线 #39 的自动测试通过，build-image 因 Harbor 代理基础镜像不存在而失败。
本地 Docker 缓存可构建，不代表独立 BuildKit daemon 能从远程仓库拉取。

BUILD_REGISTRY_PREFIX 可以单独指定普通 Harbor 项目的构建镜像前缀；
REGISTRY_PREFIX 继续供 Testcontainers 使用，不随构建镜像路径一起改变。
前缀对应的仓库必须包含 library/golang:1.26-alpine 和 library/alpine:latest。
本次将已验证的 Go 1.26.8 / Alpine 3.24.2 镜像发布至普通 Harbor 项目供 amd64 Runner 使用。
后续升级版本时，也应检查远程 manifest，而非仅验证本地 Docker 缓存。

build-image 不下载测试报告，test-results/ 也被排除在 Docker 构建上下文之外。
