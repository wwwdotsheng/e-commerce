# 问题与已知缺口

[项目总览](overview.md) · [实际路由](api-inventory.md) · [本轮验证范围](REFACTOR-ROADMAP.md)

以下结论限定在 `6024096`。代码能直接说明的行为、需要业务判断的规则和未做运行验证的风险分开列出。本轮没有改动业务实现或验收标准。

## 可以直接从仓库确认的差异

### OpenAPI 和路由

对照 [SetupRouter](../internal/app/bootstrap.go) 和 [OpenAPI 索引](../internal/app/openapi.yaml)引用的各模块路径，按 HTTP 方法和路径统计，统一将 `{id}` 记成 `:id`。只比较有业务处理函数的接口，不含系统路由和 `/user/good`。

| 比对结果 | 数量 | 涉及接口（省略 `/api/v1`） |
|---|---:|---|
| 路由与 OpenAPI 都有 | 20 | 认证 4、商品 7、优惠券 3、订单 5、钱包充值 1。路径一致不代表参数和响应都一致 |
| 已注册，OpenAPI 缺少 | 8 | `POST /user/register/buyer`、`POST /user/register/seller`、`GET /user/me`、`PATCH /user/seller-application`、`GET /admin/seller-applications`、`GET /admin/seller-applications/:id`、`POST /admin/seller-applications/:id/review`、`GET /wallet/balance` |
| OpenAPI 仍列出，当前没有路由 | 4 | `POST /user/register`、`POST /shop/create`、`GET /shop/list`、`GET /shop/:id` |

- [商品分片](../internal/app/openapi/product.yaml)把搜索筛选字段写成 `shop_id`，实际[请求结构](../internal/product/request.go)读取 `seller_id`。搜索返回 `Products/Total`，列表返回 `products/total`，分片却共用列表响应。
- [订单分片](../internal/app/openapi/order.yaml)与[超时需求](requirements/order-timeout.md)写的是同键更换参数返回 `A00101`。[订单服务](../internal/order/service.go)返回 `ErrInvalidParam`，按[错误码定义](../pkg/errno/code.go)实际为 `A00001`。[集成断言](../tests/order_invariants_test.go)引用同一错误常量。这里保留原需求，未自行改定契约。
- `GET /api/v1/user/good` 只挂了访问令牌中间件，未注册业务处理函数。
- [OpenAPI 测试](../internal/app/openapi_test.go)检查 YAML、引用和部分条目，不能证明路径、权限和响应与全部实际路由一致。

### 代码中的行为与边界

| 位置 | 已确认的行为 | 影响或仍待确认的规则 |
|---|---|---|
| [商品服务](../internal/product/service.go) · [库存操作](../internal/product/repository.go) | 列表只查 `active`，详情和下单锁商品只查 ID，扣库存检查剩余数量。状态修改不更新索引，`DELETE` 会尝试删索引 | 下架后从列表消失，不能据此断定详情、搜索或已知 ID 的下单都会被拦截。未见统一的下架可见性和交易规则 |
| [优惠券接口](../internal/coupon/handler.go) · [路由](../internal/app/bootstrap.go) | 创建模板和发券只要求有效访问令牌及启用状态，注释中的“运营”没有对应角色检查 | 允许哪些角色发券尚无明确的专门规则 |
| [充值服务](../internal/wallet/service.go) · [钱包流水](../internal/wallet/repository.go) | 全表唯一的流水键冲突时按成功返回，不检查原账号和金额。订单重放会比较账号及参数 | 同键更换账号或金额时可能收到成功响应但余额不变。应将这一行为与相同请求的幂等重放区分开 |
| [发券与核销](../internal/coupon/service.go) · [下单](../internal/order/service.go) | 下单直接调用优惠券 Repository，在订单包中判断门槛、计算优惠并核销。优惠券 Service 也存在相近逻辑 | 排查下单抵扣时要读订单服务，单看 `coupon.Service.UseCoupon` 会遗漏实际调用路径 |
| [返券](../internal/coupon/repository.go) · [退款处理](../internal/order/refund_worker.go) | 原订单与券的占用关系不匹配时，关单回滚，退款允许忽略 `ErrCouponAlreadyUsed` | 两条路径对“没有返到券”的处理不同。是否应统一需要业务判断 |

### 数据结构与运行资料

- [迁移与模型](database.md)存在商品、退款状态列类型差异，以及 `FrozenStock` 检查标签写错列名的情况。SQL 已单独检查冻结库存非负。接口要求下单数量至少 1，数据库允许 0。
- 目前只有审核相关的三处数据库外键。`shops`、`products.shop_id` 及 `frozen_stock` 仍存在，但不参与当前订单库存处理。模型中的完成、取消状态不能作为已提供对应功能的依据。
- [本地验收脚本](../scripts/test-api.sh)没有向 Docker 容器传入 `API_TEST_ADMIN_TOKEN`。[完整业务验收](../tests/acceptance/api_test.go)在创建测试账号前要求该变量。只读检查不受此限制，完整验收的直接运行方式见[测试说明](design/testing.md)。
- 旧支付审计针对单独的历史提交。当前代码已限制充值键使用 `order:` 前缀，并将历史订单流水冲突映射为 `A05104`。旧文档中“尚未实现支付、钱包退款或 Outbox”的描述已在本轮相关入口修正。

## 从代码推断的风险与测试边界

| 场景 | 现有证据 | 还不能确认什么 |
|---|---|---|
| 商品搜索命中与数据库回查数量不同 | [搜索排序](../internal/product/service.go)以数据库返回数分配结果切片，却按 Elasticsearch 原始位置写入。若命中 A、B，只查回 B，则长度是 1，B 的位置是 1 | 该问题已在集成测试的 `ProductSearchBounds` 中实际复现。首个命中和中间命中都出现 stale hit，测试结果分别为 `[A,B] -> [B]`。当前仅记录问题，尚未修改业务实现 |
| 同一用户并发领取同一模板 | [发券服务](../internal/coupon/service.go)在事务前统计领取数，事务内检查模板余量。[原子性测试](../tests/quality_coupon_atomicity_test.go)验证写券失败时回滚余量 | 未见“余量充足、每人限 1、同一用户并发领取”的直接断言，不能把余量回滚等同于并发限领保证 |
| 并发轮换令牌 | [双击刷新用例](../tests/auth_api_test.go)发出两个请求，但只断言一个 HTTP 状态。[会话测试](../tests/opaque_auth_test.go)覆盖正常轮换、过期和登出 | HTTP 200 也可能包含业务错误。该并发用例未同时断言两个业务码和最终有效令牌数 |
| 充值键复用 | [钱包测试](../tests/wallet_api_test.go)和[并发用例](../tests/order_invariants_test.go)覆盖同请求重复充值 | 未见不同账号或不同金额复用同键时对双方余额与返回码的完整断言 |

## 已核清的几个疑点

- 延迟队列仍声明、新订单到期后直投消费队列，符合[超时设计](design/order-timeout-outbox.md)。发布确认与业务完成是两个不同的时间点。
- 已支付订单退款成功不返库存，符合[退款需求](requirements/order-refund.md)。超时关单才恢复库存。
- Go 模块、构建工具和测试镜像的[版本声明](module-inventory.md)用途不同。单凭标签差异不能判断某次流水线失败的原因。
