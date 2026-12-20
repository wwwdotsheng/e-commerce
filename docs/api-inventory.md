# HTTP 接口清单

[项目总览](overview.md) · [功能边界](../FEATURES.md) · [业务流程](workflows.md)

[SetupRouter](../internal/app/bootstrap.go) 注册了 **28 个有业务处理函数的接口**和 **4 个系统接口**。另外还有 1 条没有业务处理函数的路由，单独列在末尾。下表使用完整路径，`:id` 为资源 UUID。

## 调用约定

- 请求头使用 `Authorization: <令牌原值>`，不加 `Bearer`。下表的「访问令牌」指 Access Token，「刷新令牌」指 Refresh Token。访问条件中的买家、卖家、管理员都要求有效访问令牌和 `active` 账号。
- [认证中间件](../internal/middleware/auth.go) 对普通受保护接口要求 `active`。`/api/v1/auth/` 和 `/api/v1/user/` 下的访问令牌路由允许待审核或被拒绝的卖家进入，具体操作还要满足业务条件。`disabled` 账号在[登录和校验令牌](../internal/auth/service.go)时被拒绝。
- [统一响应](../internal/pkg/response/response.go)通常返回 HTTP 200，读取 `code`、`userMsg` 和 `data` 判断结果。`000000` 表示成功，`A00001` 表示参数非法，`A02100` 表示无权限，`A02103` 表示令牌非法。登录限流直接返回 HTTP 429。完整定义见[错误码](../pkg/errno/code.go)。

## 认证 · 4 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/auth/login` | 公开，按 IP 限流 | 用邮箱和密码登录，返回两种令牌 |
| POST | `/api/v1/auth/fetch-access-token` | 刷新令牌 | 替换当前会话的访问令牌，返回 `access_token` |
| POST | `/api/v1/auth/fetch-refresh-token` | 访问令牌 | 替换当前会话的刷新令牌，返回 `refresh_token` |
| POST | `/api/v1/auth/logout` | 访问令牌 | 撤销当前会话及其两种令牌 |

## 用户与卖家审核 · 7 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/user/register/buyer` | 公开 | 创建已启用的买家和零余额钱包 |
| POST | `/api/v1/user/register/seller` | 公开 | 提交卖家名称、申请说明，创建待审核账号和钱包 |
| GET | `/api/v1/user/me` | 访问令牌 | 查询本人资料、角色、审核状态、原因和余额 |
| PATCH | `/api/v1/user/seller-application` | 访问令牌，已被拒绝的卖家 | 更新申请资料并重新进入待审核状态 |
| GET | `/api/v1/admin/seller-applications` | 管理员 | 按状态分页查询卖家，默认查 `pending` |
| GET | `/api/v1/admin/seller-applications/:id` | 管理员 | 按卖家账号 ID 查询资料和审核信息，不含余额 |
| POST | `/api/v1/admin/seller-applications/:id/review` | 管理员 | 批准或拒绝待审核申请，拒绝时填写原因 |

## 钱包 · 2 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/wallet/deposit` | 访问令牌 | 给本人模拟充值，传 `amount` 和 `idempotency_key` |
| GET | `/api/v1/wallet/balance` | 访问令牌 | 返回本人 `balance` |

## 商品 · 7 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/product/create` | 卖家 | 以登录卖家为归属创建商品，设置价格、库存和状态 |
| GET | `/api/v1/product/list` | 访问令牌 | 分页查询 `active` 商品，附卖家名称 |
| GET | `/api/v1/product/:id` | 访问令牌 | 按 ID 查详情，未按商品状态过滤 |
| PATCH | `/api/v1/product/:id` | 卖家 | 修改本人商品的名称、描述或价格 |
| POST | `/api/v1/product/:id/status` | 卖家 | 将本人商品设为 `active` 或 `inactive` |
| DELETE | `/api/v1/product/:id` | 卖家 | 将本人商品设为 `inactive`，启用搜索时异步删除索引文档 |
| GET | `/api/v1/product/search` | 公开 | 按关键词、价格区间、卖家筛选并分页，搜索关闭时返回空结果 |

列表和搜索都要求 `page_num`、`page_size`。搜索可传 `q`、`min_price`、`max_price`、`seller_id`。搜索的 `data` 使用 `Products` 和 `Total`，列表使用 `products` 和 `total`，见[搜索结构](../internal/product/params.go)和[列表结构](../internal/product/response.go)。

## 优惠券 · 3 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/coupon/template` | 访问令牌 | 创建固定金额券或比例抵扣券模板，返回模板信息 |
| POST | `/api/v1/coupon/grant` | 访问令牌 | 按 `template_id` 给指定 `user_id` 发券，返回用户券 |
| GET | `/api/v1/coupon/list` | 访问令牌 | 分页查本人的券和对应模板信息，默认第 1 页、每页 10 条 |

模板创建和发券均未限定管理员角色。权限要求是否需要收紧属于[尚未确定的业务规则](gaps.md)。

## 订单 · 5 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| POST | `/api/v1/order/create` | 买家 | 单商品下单，传 `product_id`、`quantity`、`idempotency_key`，可带用户券 `coupon_id`。成功时 `data` 为 `null` |
| GET | `/api/v1/order/list` | 访问令牌 | 按当前账号的 `user_id` 分页查询，传 `page_num`、`page_size`。不按卖家身份查销售订单 |
| GET | `/api/v1/order/:id` | 买家 | 查询本人订单、退款信息和时间线 |
| POST | `/api/v1/order/:id/pay` | 买家 | 支付本人订单并返回订单信息，重复支付已支付订单不再扣款 |
| POST | `/api/v1/order/:id/refund` | 买家 | 申请本人已支付订单的全额退款，首次返回 `pending`，重复申请返回原记录 |

[订单 Handler](../internal/order/handler.go) 只在详情查询时组合退款和时间线。下单后可从本人订单列表读取订单 ID，退款结果通过详情查询。

## 系统 · 4 个

| 方法 | 路径 | 访问条件 | 作用 |
|---|---|---|---|
| GET | `/health` | 公开 | 存活检查，返回 HTTP 200 |
| GET | `/ready` | 公开 | 检查数据库、Redis 和 RabbitMQ 消费者订阅状态，全部就绪返回 200，否则返回 503 |
| GET | `/swagger` | 公开 | 使用 Scalar 展示 OpenAPI 的接口浏览页 |
| GET | `/swagger/doc.yaml` | 公开 | 返回由仓库内 YAML 分片组装的 OpenAPI 文档 |

## 单独记录的路由

`GET /api/v1/user/good` 挂载了访问令牌中间件，但注册时没有传业务处理函数，因此不计入 28 个业务接口。[OpenAPI 索引](../internal/app/openapi.yaml)也和路由有差异，详见[已知缺口](gaps.md)。
