# Go 电商后端

卖家通过审核后可以直接发布商品。买家下单时扣库存、使用优惠券，用站内余额付款后，金额即时记入卖家钱包。未付款订单到期自动关闭，已付款订单支持异步全额退款。

**[项目总览](docs/overview.md) · [功能与边界](FEATURES.md) · [接口清单](docs/api-inventory.md) · [业务流程](docs/workflows.md)**

## 快速开始

在仓库根目录使用 Docker Compose 启动 API、PostgreSQL、Redis 和 RabbitMQ。需要 Docker、Docker Compose 和 Atlas CLI。

1. 将 [.env.example](.env.example) 复制为 `.env`，填写数据库和 RabbitMQ 密码。Compose 还要求 `APP_AUTH_TOKEN_SECRET` 非空，该变量只用于兼容现有部署配置。
2. 执行 `docker compose up -d --wait postgres` 启动数据库。
3. 将 `DATABASE_URL` 指向刚启动的数据库，按[数据库迁移](docs/design/configuration.md#数据库迁移)执行 Atlas 迁移。
4. 执行 `docker compose up -d --build --wait` 启动其余核心服务。

默认入口为 [http://localhost:10000](http://localhost:10000)。用 [`/health`](http://localhost:10000/health) 查看存活状态，用 [`/ready`](http://localhost:10000/ready) 检查数据库、Redis 和订单超时消费者。接口浏览页位于 [`/swagger`](http://localhost:10000/swagger)，其 OpenAPI 描述和实际路由有[已知差异](docs/gaps.md)。

## 接口与认证

业务前缀为 `/api/v1`。共 28 个有业务处理函数的接口，逐项权限和用途见[接口清单](docs/api-inventory.md)。

- 买家和卖家分别通过 `POST /api/v1/user/register/buyer` 和 `POST /api/v1/user/register/seller` 注册。卖家须通过[管理员审核](docs/requirements/user-registration-review.md)后才能发布商品。
- `POST /api/v1/auth/login` 返回访问令牌和刷新令牌。受保护接口通过 `Authorization: <令牌原值>` 传入相应令牌，不加 `Bearer` 前缀。服务端使用 Redis 校验会话。
- 普通业务响应需同时检查 HTTP 状态和 `code`，业务成功码为 `000000`。下单成功时 `data` 为 `null`，可通过本人订单列表获取订单 ID。

## 代码与文档

| 入口 | 内容 |
|---|---|
| [程序入口](cmd/main.go) · [应用装配与路由](internal/app/bootstrap.go) | 单进程内启动 HTTP 服务、超时消费者和两个后台 Worker |
| [模块与版本](docs/module-inventory.md) · [依赖关系](docs/dependency-map.md) | Go、Gin、GORM、六个业务模块、Redis 会话、RabbitMQ 拓扑和可选搜索 |
| [数据库结构](docs/database.md) · [迁移目录](migrations/) | PostgreSQL 表、字段、约束、数据归属和事务边界 |
| [需求索引](docs/requirements/README.md) · [已知缺口](docs/gaps.md) | 业务规则、已确认差异和未验证风险 |
| [盘点路线与验证记录](docs/REFACTOR-ROADMAP.md) | 当前重构基线、文档范围和本轮检查结果 |

## 配置与可观测性

配置优先级从高到低为进程环境变量、显式指定的 dotenv、YAML、代码默认值。使用 `-c` 或 `CONFIG_PATH` 指定 YAML，使用 `-dotenv` 或 `DOTENV_PATH` 读取 dotenv。`APP_` 环境变量可以覆盖配置字段。

Elasticsearch 搜索和 OpenTelemetry 导出默认关闭。Compose 可选监控栈使用 Tempo、Prometheus、Loki 和 Grafana，Promtail 采集挂载目录中的文件日志。开关与启动方式见[配置与部署](docs/design/configuration.md)。

## 测试与 CI

在仓库根目录运行单元测试。

```bash
go test -count=1 ./internal/... ./pkg/...
```

有可用的 Docker 环境时，可运行集成测试。

```bash
go test -count=1 -timeout=5m ./tests
```

Testcontainers 在套件启动时创建临时 PostgreSQL、Redis 和 RabbitMQ，用例之间清理共享数据，套件结束后释放容器。部署验收会访问指定的服务，运行条件与清理范围见[测试说明](docs/design/testing.md)。

[GitLab CI](.gitlab-ci.yml) 运行静态检查、开启 Race Detector 的单元测试及乱序集成测试。`master` 和 `product` 分支构建镜像，只有 `product` 分支配置了自动部署验收。

## 部署

Kubernetes 清单位于 [k8s](k8s/)，使用 Kustomize 组织。应用启动前须完成数据库迁移。开发环境可使用 `kubectl apply -k k8s`。

[生产环境模板](k8s/overlays/production/)需要按目标环境替换镜像、域名和示例凭据。部署前用 `kubectl diff -k k8s/overlays/production` 检查变更，真实凭据通过集群外部或 Secret 管理系统注入。

## License

MIT
