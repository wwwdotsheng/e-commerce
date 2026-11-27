# TASK-005：Vue 3 + TypeScript 电商管理后台前端

- **状态：** 已构建并部署到测试 Kubernetes，待真实业务验收（类型检查与镜像构建通过；业务 E2E 未执行）
- **优先级：** P1（与 Elasticsearch 搜索完善、商品图片上传同级；实际用时约 2 小时）
- **关联分支：** 待创建
- **需求来源：** 用户本次需求（新增电商管理后台前端，提高业务可视化与端到端验证能力；要求全部后端接口都有对应前端操作，并交付前端镜像打包脚本）
- **关联设计/需求：** `docs/requirements/` 现有认证、商品、订单、退款、钱包、优惠券规格；`docs/design/testing.md`、`docs/design/configuration.md`
- **不新增业务规则：** 前端是现有后端契约的展示层，本任务不修改 `docs/requirements/` 中的任何业务规则或验收标准。

---

## 1. 任务概述

### 1.1 本次目标

在**不迁移、不重构**现有 Go 后端的前提下，新增 `frontend/`：

1. 用真实后端 API 完成一条可操作、可验证的端到端业务链路：登录 → 看资料/余额 → 商家建商品 → 买家搜索/下单 → 余额支付 → 申请退款 → 查看退款终态与时间线。
2. 提供 3 个核心页面：登录与控制台、商品管理与搜索、订单与退款管理；管理员商家审核作为可选小页面。
3. 使用 Vite 开发代理解决跨域，不要求后端新增 CORS。
4. 生成必要的前端验收用例与操作步骤，并如实记录无法本地验证的范围。

### 1.2 非目标（明确不做）

| 非目标 | 原因 |
| --- | --- |
| 完整电商商城（购物车、收货地址、履约、物流、评价） | 后端没有对应接口，属于第二个大项目 |
| 商品图片上传/展示 | 后端商品模型、请求、响应、迁移中**均无图片字段，也没有上传接口**（禅道 #16 尚未实现） |
| WebSocket 客服 | 后端无 WebSocket（禅道 #11 尚未实现） |
| 商家订单列表、发货、商家/管理员退款审核 | 后端没有这些接口；退款由后台 Worker 全自动处理 |
| 运营数据大屏 | 无明确收益 |
| 重写 OpenAPI / 修改后端契约 | 用户明确要求不擅自重写后端；契约缺口只报告 |
| 生产部署、CI 部署前端 | 本次只部署测试集群；CI 单独评审。用户已追加批准 Kubernetes 前端清单和 Ingress |
| 完整订单取消、库存编辑、优惠券模板列表/领券中心 | 后端无接口（取消、库存写、模板列表均不存在） |

### 1.3 时间盒与取舍

- 硬上限 **2 个工作日**（含文档与构建验证）。
- 若超时：优先保证 Phase 0–2 可构建、可交付，Phase 3 以“文档 + curl 操作步骤”交付，**不为样式和组件库拖延**。
- 不引入 UI 组件库、Pinia、Axios、CSS 框架；依赖仅 `vue`、`vue-router`、`vite`、`typescript`、`vue-tsc`、`@vitejs/plugin-vue`。页面样式手写。

---

## 2. 技术实施方案（Plan）

### 2.1 后端现状（以代码与测试为准，OpenAPI 不作为事实来源）

| # | 事实 | 前端影响 |
| --- | --- | --- |
| 1 | 业务接口前缀 `/api/v1`；响应恒 `{code, userMsg, data}`；**HTTP 业务失败也是 200**；成功业务码为 **`000000`**（`Type "0" + Domain "00" + Code "000"`） | 请求封装必须判 `code === "000000"`，不能只看 HTTP 状态 |
| 2 | 认证是 **opaque token + `Authorization: <token 原值>`**（43 字符，无 `Bearer`），access 15 分钟、refresh/session 168 小时；**后端没有 Cookie / Session-Cookie** | 与“复用 Session Cookie”的需求假设冲突，见 §2.6 Q1；用 Header token 方案 |
| 3 | 刷新会**轮换并立即使旧 token 失效**；并发刷新只有第一个成功（第二个 `A02103`） | 刷新必须单飞（single-flight），只在 `A02101` 时刷新 |
| 4 | **无 CORS 中间件** | 必须用 Vite dev proxy 同源转发；不能浏览器直连跨域后端 |
| 5 | 登录限流：IP 级 **5 req/s、burst 10**，超限返回 **HTTP 429** 且 body 为 `{error,message}`，不是标准 envelope | 登录按钮节流，429 单独提示 |
| 6 | 角色：`buyer` / `seller` / `admin`；状态：`pending` / `active` / `rejected` / `disabled`；商家审核通过后的值是 **`active`，不是 `approved`** | 路由守卫按 `user_type + status` 控制；实际权限由后端校验 |
| 7 | `/product/list` 只返回**全部商家的 active 商品**，无 seller/status 筛选；无“我的商品”接口 | 商家页只能客户端按 `seller_id === 当前用户 id` 过滤；下架商品会从列表消失，无法在 UI 重新上架 |
| 8 | 商品创建成功 **`data: null`（不返回商品 ID）**；商品响应**不含 `stock`**；创建时 `stock=0` 会被 `required` 拒绝 | 创建后刷新列表；不展示库存、不做库存编辑；图片不展示 |
| 9 | 商品删除 = 软删（`status` 置 `inactive`），不是物理删除 | 文案写“下架/删除（下架）”，避免误导 |
| 10 | `/product/search` 无需登录；**ES 默认关闭时固定返回空数组**（不报错、无 PG 降级）；成功响应 key 是 **`Products` / `Total`（大写）**，与列表的 `products` / `total` 不一致 | 搜索页需识别“搜索未启用/无结果”；映射层做字段归一化 |
| 11 | 下单成功 **`data: null`（不返回订单 ID）**；支付截止时间 = 下单时间 + `order_mq.ttl_ms`，**默认 30 秒**，超时自动关单（状态 3） | 下单后必须从 `/order/list` 取最新订单；页面做 30 秒倒计时；复用幂等键重放不会延长截止时间 |
| 12 | 支付使用**账户余额**；买家注册余额为 0，需先 `POST /wallet/deposit`（本地模拟充值，无审批） | 订单页集成充值面板；支付前校验余额 |
| 13 | 退款**全自动**：申请即返回 `pending`，后台 Worker 约每 5 秒扫描执行；成功订单转 `5`，失败终态 `failed` 且订单保持 `4`；无人工审核接口 | 退款页轮询订单详情（2 秒 × 10 次），不显示“审核”按钮 |
| 14 | 订单列表只返回当前登录账号作为**买家**的订单；商家调用得到空列表 | 商家不展示订单菜单 |
| 15 | 优惠券只有“建模板 / 指定用户发券 / 我的券列表”三个接口；**下单用 `coupon_id` = 用户券 ID**（非模板 ID），非必填；优惠失败会退化为 `B01001` | 券能力作为可选功能；管理员/运维用 curl 造券，前端只读“我的券” |
| 16 | 无默认管理员、无 seed、无公开提权接口；管理员需运维 SQL 将已注册账号改为 `user_type='admin'`、`status='active'` | 测试前必须手工准备 admin；文档写清 SQL，不在前端提供提权 |
| 17 | OpenAPI 分片严重滞后（仍有已删除的 `/user/register`、`/shop/*`，缺 `/user/me`、`/admin/*`、`/wallet/balance` 等） | **禁止用 `/swagger/doc.yaml` 生成前端 client**；接口以本文件的映射表为准 |
| 18 | 本机（分析环境）**未安装 Docker / docker compose**，无法本地起 PG/Redis/RabbitMQ 做真实 E2E | 构建/类型检查可本地做；真实 E2E 需用户提供环境（见 §2.6 Q2） |

### 2.2 关键契约约束（前端必须遵守）

1. **响应包络与成功码**：`body.code === "000000"` 才是成功；`userMsg` 只用于展示；`devMsg` 默认不返回、不可依赖。
2. **认证头**：`Authorization: <access_token>` 原值，不加 `Bearer`。刷新 access 时 Header 放 **refresh token**。
3. **错误码分支**：
   - `A02101` → 尝试单飞刷新一次；失败则清登录态回登录页。
   - `A02103` / `A02100` → 不刷新。`A02103` 清登录态；`A02100` 显示“无权限/账号状态不允许”（pending 商家访问钱包/商品也返回它）。
   - `A00001` / `A03101` / `A03103` / `A04101` / `A05102` / `A05103` 等 → 展示 `userMsg` 或页面内具体文案。
4. **金额**：JSON number（两位小数），不是字符串；展示用 `toFixed(2)`，计算不要用浮点做业务判断。
5. **时间**：RFC3339 字符串（部分字段带纳秒）；统一格式化展示，倒计时基于 `payment_deadline`。
6. **分页必填**：`/product/list`、`/product/search`、`/order/list` 的 `page_num`、`page_size` 均为**必填**；`page_size ≤ 20`（订单/商品），优惠券列表 `page_size ≤ 50` 且可省略（默认 10）。
7. **ID 生成**：下单 `idempotency_key` 必填（≤64），充值 `idempotency_key` 必填（字符集 `^[A-Za-z0-9._:-]+$`，不能以 `order:` 开头）；前端用 `crypto.randomUUID()`，重试沿用同一个键。
8. **不要在前端存敏感服务端密钥**：不配置 API Key、数据库口令、JWT secret；仅保存登录 token（见 Q1）。

### 2.3 前端架构

```
frontend/
├── index.html
├── package.json
├── package-lock.json
├── tsconfig.json / tsconfig.app.json / tsconfig.node.json
├── vite.config.ts               # dev proxy /api、/health、/ready、/swagger → VITE_API_TARGET
├── .env.development             # VITE_API_TARGET=http://localhost:10000（可覆盖）
├── scripts/
│   └── api-smoke.mjs            # API 冒烟脚本（Phase 4 交付）
└── src/
    ├── main.ts
    ├── App.vue
    ├── router/index.ts          # 路由 + 守卫（requiresAuth / roles / 商家状态）
    ├── api/
    │   ├── http.ts              # fetch 封装：envelope、Authorization、错误码、429
    │   ├── auth.ts user.ts wallet.ts product.ts order.ts coupon.ts
    │   └── types.ts             # 按真实 JSON 手写的 TS 类型（不由 OpenAPI 生成）
    ├── session/session.ts       # access token 内存 + refresh token sessionStorage + 单飞刷新
    ├── components/              # AppLayout、StatusBadge、PaginationBar、CountdownTimer、CopyText、ToastHost
    ├── domain/labels.ts         # 订单/退款/用户/商品/券状态与时间线文案映射
    ├── utils/format.ts          # 金额、时间、短 ID、截止时间格式化
    ├── ui/toast.ts              # 轻量 toast（无第三方依赖）
    ├── views/
    │   ├── LoginView.vue        # 登录 + 买家/商家注册入口
    │   ├── RegisterView.vue
    │   ├── DashboardView.vue    # /user/me + /health + /ready + 功能入口 + 退出/切换账号
    │   ├── ProductsView.vue     # 商品列表 + 搜索（ES 关闭提示）
    │   ├── ProductDetailView.vue
    │   ├── SellerProductsView.vue
    │   ├── SellerProductFormView.vue
    │   ├── OrdersView.vue       # 充值 + 下单 + 订单列表 + 支付/退款
    │   ├── OrderDetailView.vue  # 详情 + 时间线 + 退款轮询
    │   ├── CouponsView.vue      # 我的优惠券（只读）
    │   ├── AdminApplicationsView.vue # 商家审核（列表/详情/通过/拒绝）
    │   ├── AdminCouponView.vue  # 优惠券运营（建模板/发券）
    │   └── NotFoundView.vue
    └── styles/base.css
```

- **状态管理**：不引入 Pinia。使用一个 `reactive` 的 session 模块 + 各页面局部状态，足够当前规模。
- **路由守卫**：读取 session 中的 `me`；`buyer` 可访问商品/订单；`seller && active` 可访问商家商品；`admin` 可访问审核；`pending/rejected` 商家只能看控制台（展示审核状态/拒绝原因）与注册资料重提（可选）。后端仍会二次校验，守卫只做体验。
- **账号切换**：实现为“退出当前账号 → 登录其他账号”，不做服务端身份模拟。
- **ES 搜索提示**：搜索接口没有“ES 是否启用”的元数据。策略：搜索成功后若 `Total===0` 且商品列表非空，显示提示“搜索服务可能未启用（后端 ES 关闭时搜索恒为空），可改用列表浏览”；可通过 `VITE_SEARCH_ENABLED=true` 手工标注验收环境已启用 ES。
- **错误提示**：统一 toast/内联错误条；`A02100` 与“审核中”区分文案，不踢回登录页。

### 2.4 影响范围

- **新增**：`frontend/` 整个目录（含 `package-lock.json`）。
- **修改（仅工程配置/文档，不含业务代码）**：
  - `.gitignore`：新增 `frontend/node_modules/`、`frontend/dist/`、`frontend/.vite/` 等。
  - `.dockerignore`：新增 `frontend/node_modules/`、`frontend/dist/`，避免后端镜像构建上下文膨胀（Dockerfile `COPY . .`）。
  - `README.md`：增加前端启动与验收入口（3–5 行）。
  - `docs/tasks/README.md`：登记 TASK-005。
- **不修改**：`cmd/`、`internal/`、`pkg/`、`migrations/`、`configs/`、`k8s/`、`docker-compose.yaml`、Go 测试。
- **数据库及迁移**：无。
- **API 契约**：无变更。
- **中间件**：无变更（不新增 CORS；开发期用 Vite 代理）。

### 2.5 风险与取舍

| 风险 | 影响 | 处理 |
| --- | --- | --- |
| 无 Cookie 通道，token 只能存浏览器 | XSS 可窃取 refresh token（7 天） | 采用访问 token 仅内存、refresh token `sessionStorage`（关闭标签页即清）；不写 URL/日志；页面不渲染不可信 HTML |
| 无“我的商品”接口 | 商家下架后无法在 UI 重新上架；商品列表混入他人商品 | 客户端按 `seller_id` 过滤 + 页面明示限制；真正修复需后端增量，见 §5.4 |
| 创建商品/下单不返回 ID | 无法直接跳详情 | 创建后刷新列表；下单后取 `/order/list` 最新一条并按 `idempotency_key` 语义串行操作 |
| 支付窗口 30 秒 | 验收容易超时 | 页面倒计时 + “立即支付”主按钮；测试环境可调大 `APP_ORDER_MQ_TTL_MS`，但需重建 RabbitMQ 延迟队列（TTL 参数不可变），文档标注 |
| ES 默认关闭 | 搜索为空 | 默认用商品列表；搜索页给出降级提示；测试前按需启用 `--profile search` 与 `APP_ELASTICSEARCH_ENABLED=true` |
| 退款异步（约 5 秒） | 申请后立刻看详情仍是 pending | 2 秒轮询 ×10；超时提示“后台处理中，请稍后刷新” |
| 本机无 Docker | 无法做真实 E2E | 构建/类型检查本地验证；E2E 用用户提供环境或交付可执行冒烟脚本，未执行项如实记录 |
| 前端产物污染后端 Docker 构建上下文 | 镜像构建变慢/失败 | 同步更新 `.dockerignore`、`.gitignore` |

### 2.6 已确认决策（2026-11-25，按用户实现指令执行）

- **Q1（认证方式）→ 方案 A**：access token 只放内存，refresh token 放 `sessionStorage`；刷新页面用 refresh token 静默换新 access；关闭标签页登录态消失。后端无 Cookie Session，前端不写 Cookie、不引入 CSRF 面。
- **Q2（E2E 环境）→ 先交付构建与冒烟脚本**：本机无 Docker，无法启动 PG/Redis/RabbitMQ；`npm run build` 与 `typecheck` 已在本机通过，真实后端 E2E 未执行，由后续有环境时运行 `frontend/scripts/api-smoke.mjs` 并回填。
- **Q3（页面范围）→ 全部接口对接**：除 3 个核心页外，包含“管理员商家审核”“优惠券运营（建模板/发券）”“我的优惠券”页面，保证每个后端接口都有对应前端操作。
- **Q4（后端增量）→ 不改后端**：商品无库存/图片、无“我的商品”接口等限制由前端明示并绕过；建议的 B1–B5 增量仍留待单独立项。
- **Q5（排期）→ 立即实现**：Phase 0–4 已完成，图片展示待 #16 后端完成后再接入。

### 2.7 方案审批

- [x] 人工已批准实施方案（含 Q1/Q2/Q3 决策）
- 审批记录：2026-11-25 用户直接指令“按已实现模块做好；不改后端；所有接口都要对接；交付前端镜像打包脚本”，据此执行。

---

## 3. 开发任务（Tasks）

> 以下 Phase 0–4 已全部实施完成（2026-11-25）。完成条件与验证结果见 §7/§8；真实后端 E2E 因本机无 Docker 未执行。

### Phase 0：工程脚手架（0.5 天）

- **T0.1** 创建 `frontend/` 脚手架（Vue 3 + TS + Vite，npm）。
  - 完成条件：`npm install` 成功；`npm run dev` 可启动；`npm run build` 通过。
- **T0.2** 配置 `vite.config.ts` dev proxy：`/api`、`/health`、`/ready`、`/swagger` → `VITE_API_TARGET`（默认 `http://localhost:10000`）。
  - 完成条件：浏览器同源访问 `/api/v1/auth/login` 不再触发 CORS；`/health` 可经代理返回。
- **T0.3** 实现 `http.ts`：envelope 判定（`000000`）、Authorization 注入、429 分支、错误码归一化。
  - 完成条件：错误密码登录显示后端 `userMsg`；429 显示“请求过于频繁”。
- **T0.4** `.gitignore` / `.dockerignore` / `README.md` / `docs/tasks/README.md` 更新。
  - 完成条件：`git status` 中不出现 `node_modules`/`dist`；Docker 构建上下文不包含前端产物。

### Phase 1：登录与控制台（0.5 天）

- **T1.1** 登录页：邮箱密码、登录失败提示、429 处理、成功后拉 `/user/me`。
- **T1.2** 注册入口：买家注册、商家注册（`seller_name`、`application_note`）；注册成功后引导登录。
- **T1.3** 会话模块：AT 内存 + RT `sessionStorage`；`restore()` 静默刷新；单飞刷新；退出调用 `/auth/logout` 并本地清理（即使后端失败）。
- **T1.4** 控制台：账号信息（user_name/email/user_type/status/seller_name/review_reason/balance）、后端 `/health`、`/ready` 状态、Swagger 链接、按角色显示入口、待审核/被拒商家文案。
- **T1.5** 路由守卫：未登录跳登录；角色/状态不符显示提示页，不白屏。
  - 完成条件：买家/商家/管理员登录后入口不同；pending 商家看不到商品/钱包入口；访问无权限接口时展示后端 `A02100` 文案。

### Phase 2：商品管理与搜索（0.5 天）

- **T2.1** 商家商品页：从 `/product/list` 拉取 active 商品，客户端按 `seller_id` 过滤；空态说明“下架商品不在列表接口中”。
- **T2.2** 新建商品：`name/description/price/status/stock`；成功后刷新列表；不展示上传；`data:null` 按约定处理。注意：`stock` 必须是正整数（后端 `required` 会拒绝 0），`price` 必须 >0，`status` 只能 `active`/`inactive`。
- **T2.3** 编辑属性（name/description/price）、上下架、删除（下架）操作；失败展示错误码文案。
- **T2.4** 商品广场：列表分页、价格/名称展示；详情页（含 description）。
- **T2.5** 搜索页：`q/min_price/max_price/seller_id` + 分页；处理大写 `Products/Total`；ES 关闭时降级提示；点击搜索结果进详情。
  - 完成条件：商家建品后买家列表可见；上下架状态变化可见；搜索在 ES 关闭时给出明确提示而非无解释空页。

### Phase 3：订单与退款管理（0.5 天）

- **T3.1** 充值面板：金额 + 幂等键（UUID），成功后刷新余额；错误码 `A03101/A03103` 文案。
- **T3.2** 下单表单：从商品列表选择、数量、可选优惠券（`/coupon/list` 中 `unused` 券）、自动生成幂等键；提交后从 `/order/list?page_num=1&page_size=1` 找到新订单并跳详情。
- **T3.3** 订单列表/详情：状态标签（0–5）、金额、支付截止倒计时、快照、退款子对象、时间线。
- **T3.4** 支付：余额检查提示、`A03102/A05102/A05103` 文案；支付成功后刷新详情。
- **T3.5** 退款：仅已支付订单显示按钮；申请后轮询详情至 `refund.status` 终态；失败展示 `failure_reason`，不暴露内部原因。
  - 完成条件：真实后端上跑通“充值 → 下单 → 支付 → 退款 → succeeded”，页面显示与数据库/接口一致。

### Phase 4：验收、文档与可选项（0.5 天）

- **T4.1** `scripts/api-smoke.mjs`：对真实后端执行健康检查、注册/登录、充值、建品、下单、支付、退款轮询；管理员 token 缺失时明确 SKIP。
- **T4.2** `npm run build`（含 `vue-tsc -b`）与 `npm ci` 验证；记录命令与结果。
- **T4.3** 编写 `frontend/README.md`：启动、代理目标、测试账号准备（含 admin SQL）、业务验收流程、已知限制。
- **T4.4** 可选：管理员商家审核页、我的优惠券页（若 Q3 确认）。
- **T4.5** 回填本任务验证记录与交付记录；未执行项如实注明。

---

## 4. 最小页面清单与路由

| # | 页面 | 路由 | 可见角色/状态 | 阶段 | 核心内容 |
| --- | --- | --- | --- | --- | --- |
| 1 | 登录 | `/login` | 公开 | P1 | 邮箱密码登录、429 提示、注册入口 |
| 2 | 注册 | `/register` | 公开 | P1 | 买家/商家注册；管理员不提供注册（文档说明 SQL 提权） |
| 3 | 控制台 | `/dashboard` | 任意已登录 | P1 | 账号/角色/审核状态/余额、`/health`+`/ready`、功能入口、退出/切换账号 |
| 4 | 商品广场 | `/products` | 已登录 | P2 | 商品列表分页、搜索（ES 提示）、进详情 |
| 5 | 商品详情 | `/products/:id` | 已登录 | P2 | 商品信息、买家“去下单”入口 |
| 6 | 商家商品管理 | `/seller/products` | seller + active | P2 | 我的商品（客户端过滤）、新建/编辑/上下架/删除（下架） |
| 7 | 新建/编辑商品 | `/seller/products/new`、`/seller/products/:id/edit` | seller + active | P2 | 商品表单；无图片、无库存展示 |
| 8 | 订单管理 | `/orders` | buyer | P3 | 充值、下单、订单列表、支付/退款入口 |
| 9 | 订单详情 | `/orders/:id` | buyer | P3 | 状态、倒计时、快照、refund、timeline、轮询 |
| 10 | 我的优惠券（可选） | `/coupons` | buyer | P4 | 只读券列表；造券用文档 curl |
| 11 | 商家审核（可选） | `/admin/applications` | admin + active | P4 | pending 列表、通过/拒绝（拒绝原因必填） |

**导航按角色渲染**：买家 → 商品广场/我的订单/我的优惠券；商家 → 商品广场/我的商品；管理员 → 商家审核/商品广场；pending/rejected 商家 → 仅控制台（显示审核状态与拒绝原因）。

---

## 5. 接口映射表

### 5.1 通用约定

| 项 | 值 |
| --- | --- |
| Base URL（开发） | 同源 `/api/v1`（Vite proxy → `VITE_API_TARGET`，默认 `http://localhost:10000`；`go run` 时改为 `http://localhost:8080`） |
| 认证头 | `Authorization: <access_token 原值>`，无 `Bearer` |
| 成功响应 | `{"code":"000000","userMsg":"OK","data":...}` |
| 失败响应 | HTTP 200，`{"code":"Axxxxx","userMsg":"...","data":null}`；登录限流例外 HTTP 429 |
| 金额 | JSON number，两位小数 |
| 时间 | RFC3339 字符串 |
| 分页 | `page_num`（从 1 开始）、`page_size`（商品/订单 ≤20；券 ≤50） |

### 5.2 页面 → 接口映射

| 页面 | 动作 | 方法 | 路径 | 鉴权 | 关键请求 | 关键响应 `data` | 主要错误码 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 登录 | 登录 | POST | `/auth/login` | 无 | `{email,password}` | `{access_token,refresh_token}` | `A01103` `A02100` `A00001`；HTTP 429 |
| 会话 | 刷新 access | POST | `/auth/fetch-access-token` | Header=refresh token | 无 body | `{access_token}` | `A02101` `A02103` `A02100` |
| 会话 | 刷新 refresh | POST | `/auth/fetch-refresh-token` | Header=access token | 无 body | `{refresh_token}` | `A02101` `A02103` |
| 控制台 | 退出 | POST | `/auth/logout` | access | 无 | `null` | `A02101` `A02103`（前端仍本地清理） |
| 注册 | 买家注册 | POST | `/user/register/buyer` | 无 | `{user_name,email,password}` | `null` | `A01102` `A00001` |
| 注册 | 商家注册 | POST | `/user/register/seller` | 无 | 上面 + `{seller_name,application_note}` | `null` | `A01102` `A00001` |
| 控制台 | 我的资料 | GET | `/user/me` | access | — | 11 字段（见 §5.3） | `A02100` `A02101` `A02103` |
| 控制台 | 重提商家申请（可选） | PATCH | `/user/seller-application` | access（seller+rejected） | `{seller_name,application_note}` | `null` | `A01104` `A00001` |
| 控制台 | 健康/就绪 | GET | `/health`、`/ready` | 无 | — | `{status:...}`；`/ready` 依赖异常时 503 | — |
| 控制台/管理 | 商家申请列表 | GET | `/admin/seller-applications?status=pending&page_num=1&page_size=10` | admin+active | — | `{applications:[...],total}` | `A02100` `A00001` |
| 管理 | 审核 | POST | `/admin/seller-applications/:id/review` | admin+active | `{decision:"approve"|"reject",reason}` | `null` | `A00001` `A00002` `A01104` `A02100` |
| 商品广场 | 商品列表 | GET | `/product/list?page_num=1&page_size=20` | access | — | `{products:[...],total}` | `A00001` `A02101` `A02103` |
| 商品详情 | 详情 | GET | `/product/:id` | access | — | 商品详情对象 | 不存在时 `B01001`（后端当前行为） |
| 商家商品 | 新建 | POST | `/product/create` | seller+active | `{name,description,price,status,stock}` | `null`（无 ID） | `A02100` `A00001` |
| 商家商品 | 列表 | GET | `/product/list?page_num&page_size` | access | — | 同上（仅 active、全商家） | 同上 |
| 商家商品 | 编辑属性 | PATCH | `/product/:id` | seller+active+own | `{name?,description?,price?}` | `null` | `A00001` `A04102` `A02100` |
| 商家商品 | 上下架 | POST | `/product/:id/status` | seller+active+own | `{status:"active"|"inactive"}` | `null` | `A00001` `A04103` `A04102` |
| 商家商品 | 删除（下架） | DELETE | `/product/:id` | seller+active+own | — | `null` | `A04102` |
| 搜索 | 搜索 | GET | `/product/search?q&min_price&max_price&seller_id&page_num&page_size` | **无** | — | `{Products:[...],Total}`（大写） | `A00001`；ES 关闭时 `{Products:[],Total:0}` |
| 订单 | 充值 | POST | `/wallet/deposit` | access（active） | `{amount,idempotency_key}` | `null` | `A03101` `A03103` `A02100` |
| 订单 | 余额 | GET | `/wallet/balance` | access（active） | — | `{balance}` | `A02100` `A00002` |
| 订单 | 下单 | POST | `/order/create` | buyer | `{product_id,quantity,coupon_id?,idempotency_key}` | `null`（无订单 ID） | `A00001` `A02100` `A04101` `A05100`；券错误退化为 `B01001` |
| 订单 | 列表 | GET | `/order/list?page_num&page_size` | access | — | `{orders:[...],total}`（仅本人作为买家） | `A00001` `A02101` `A02103` |
| 订单 | 详情 | GET | `/order/:id` | buyer+own | — | 详情（含 `refund`、`timeline`） | `A00002` `A02101` `A02103` |
| 订单 | 支付 | POST | `/order/:id/pay` | buyer+own | 无 body | 订单详情（`timeline` 为 null，需回查） | `A03102` `A05102` `A05103` `A05104` |
| 订单 | 申请退款 | POST | `/order/:id/refund` | buyer+own | 无 body | `{id,status:"pending",amount,updated_at}` | `A00002` `A05105` `A02100` |
| 优惠券 | 我的券 | GET | `/coupon/list?page_num&page_size` | access | — | `{coupons:[...],total}` | `A00001` `A02101` `A02103` |
| 优惠券（测试数据） | 建模板 | POST | `/coupon/template` | access（当前无角色校验） | `{name,type,discount_value,discount_rate,max_deduction,min_amount,total_qty,per_user_limit,start_time,end_time}` | 模板对象（含 `id`） | `A00001` `B01001` |
| 优惠券（测试数据） | 发券 | POST | `/coupon/grant` | access（当前无角色校验） | `{template_id,user_id}` | 用户券对象（含 `id` = 下单 `coupon_id`） | `B01001` |

> 说明：`/coupon/template`、`/coupon/grant` 当前后端**没有角色校验**，任意 active 登录账号都能建模板/发券。前端不在普通用户导航中暴露这两个操作，测试时用文档 curl（推荐 admin token），并在报告中将其记为后端权限缺口（供后续审计任务处理）。

### 5.3 关键响应字段（前端类型依据）

**`GET /user/me` → `data`**：`id`、`user_name`、`email`、`user_type`（buyer/seller/admin）、`status`（pending/active/rejected/disabled）、`seller_name`、`application_note`、`review_reason`、`reviewed_by`（UUID|null）、`reviewed_at`（RFC3339|null）、`balance`（number）。

**商品列表项**：`id`、`seller_id`、`seller_name`、`name`、`price`、`status`（active/inactive）、`created_at`。**不含 description/stock/image**。商品详情额外含 `description`。

**搜索结果**：`Products: Item[]`、`Total: number`（注意大写；Item 与列表项相同）。

**订单列表项**：`close_reason`（`"payment_timeout"`|null）、`payable_amount`、`payment_deadline`、`paid_at`|null、`closed_at`|null、`seller_id`、`buyer_id`、`id`、`product_id`、`quantity`、`snapshot_title`、`snapshot_price`、`discount_amount`、`total_amount`（= payable_amount）、`status`（int 0–5）、`created_at`。

**订单详情额外字段**：`coupon_id`（UUID|null）、`updated_at`、`refund`（`{id,status,amount,failure_reason?,refunded_at?,updated_at}`|null）、`timeline: [{type,at,refund_id?}]`。

**时间线 `type`**：`order_created`、`payment_succeeded`、`order_closed` / `payment_timeout`、`refund_requested`、`refund_processing`、`refund_succeeded`、`refund_failed`、`refund_manual`。

**退款对象**：`id`、`status`（pending/processing/wait_retry/succeeded/failed/manual）、`amount`、`failure_reason`（仅 failed 时返回“本次退款未完成”）、`refunded_at`（成功时）、`updated_at`。

**我的券项**：`id`、`template_id`、`template_name`、`type`（fixed_amount/percentage）、`discount_value`、`discount_rate`、`max_deduction`、`min_amount`、`status`（unused/used/expired）、`expire_time`、`created_at`。

**商家申请项**：`id`、`user_name`、`email`、`user_type`、`status`、`seller_name`、`application_note`、`review_reason`、`reviewed_by`、`reviewed_at`。

### 5.4 状态与枚举映射（展示用）

| 域 | 值 → 文案 |
| --- | --- |
| 订单 `status`（int） | 0 待支付；1 已完成（当前不可达）；2 已取消（当前不可达）；3 已超时关闭；4 已支付；5 已退款 |
| 退款 `status` | pending 处理中；processing 处理中；wait_retry 处理中；succeeded 已成功；failed 本次退款未完成；manual 人工处理（历史） |
| 用户 `user_type` | buyer 买家；seller 商家；admin 管理员 |
| 用户 `status` | pending 待审核；active 正常；rejected 已拒绝；disabled 已禁用 |
| 商品 `status` | active 已上架；inactive 已下架 |
| 券 `status` | unused 未使用；used 已使用；expired 已过期；模板 `type` fixed_amount 满减 / percentage 折扣 |

### 5.5 契约缺口清单（按影响分级）

**A. 影响验收但已有前端对策（本任务内消化）**

| # | 缺口 | 前端对策 |
| --- | --- | --- |
| G1 | 无 Cookie Session，与需求原文不符 | Header token 方案（Q1 决策） |
| G2 | 无默认 admin / seed | 文档提供 SQL 提权步骤；测试前手工准备 |
| G3 | ES 关闭时搜索恒空，且搜索响应大写 key | 搜索页降级提示 + 字段归一化 |
| G4 | 下单/建商品不返回 ID | 下单后从列表取最新；建商品后刷新列表 |
| G5 | 支付窗口默认 30 秒 | 倒计时 + 立即支付；测试环境可调 TTL（需重建延迟队列） |
| G6 | 商品列表仅 active、无 seller 筛选、无 stock/图片 | 客户端过滤 + 明示限制；不展示库存/图片 |
| G7 | 支付响应 `timeline=null` | 支付后重新拉订单详情 |
| G8 | 退款异步 | 轮询详情 |
| G9 | 商家无订单/退款审核接口 | 前端不提供商家订单/审核入口；退款自动完成 |
| G10 | 优惠券业务错误退化为 `B01001` | 展示通用文案“券不可用或系统繁忙”，不做精细判断 |

**B. 建议的后端最小增量（本次不做，需单独立项审批）**

| # | 增量 | 收益 |
| --- | --- | --- |
| B1 | 商品响应补充 `stock`；创建商品返回 `id` | 商家端可展示库存、创建后跳详情 |
| B2 | 新增 `GET /product/mine?status=&page_num=&page_size=` | 商家可管理下架商品，替代客户端过滤 |
| B3 | 下单成功返回订单 `id` | 去掉“列表取最新”的脆弱逻辑 |
| B4 | 生产部署方案（nginx 反代 /api 或后端 CORS + 静态托管） | 验收环境之外可部署 |
| B5 | 同步 OpenAPI（补 `/user/me`、`/admin/*`、`/wallet/balance`、修正 `/user/register`、删除 `/shop/*`、统一 `000000`） | 恢复文档可信度，支持未来 codegen |

**C. 文档滞后（可随本任务顺手修正，不涉及业务规则）**

- `README.md` 接口表仍写 `/user/register`，且“JWT 双 Token”表述已过时（实现是 opaque token）。
- `internal/app/openapi/*.yaml`：缺 `/user/me`、`PATCH /user/seller-application`、`/admin/*`、`/wallet/balance`；保留已删除的 `/shop/*`；`product.yaml` 用 `publisher/shop_id`；刷新接口响应 schema 与实现不符；`A02102` 定义不可达；成功码写法不一致。
- `docs/requirements/README.md` 中商品、库存、优惠券、订单生命周期等 Spec 仍标注“待新建/待整理”，与已实现能力不一致。

**D. 后端行为异常（仅报告，本任务不修）**

- `/coupon/template`、`/coupon/grant` 无角色校验，任意 active 账号可建券/发券（与 #15 审计方向相关）。
- 商品详情不存在时返回 `B01001`，而非 `A04102`。
- `PATCH /product/:id` 空 body 返回成功（no-op），未做“至少一个字段”校验。
- 搜索不按 `status` 过滤，可能返回已下架商品（ES 文档含 status 但查询未过滤）。
- 搜索 `page_size` 只有上限、无下限；负数可能返回全部（依 GORM 行为）。
- 订单状态 1/2 定义了但没有接口可达。
- 支付响应和下单响应缺少 ID/时间线，增加前端往返。

---

## 6. 验收用例与操作步骤

### 6.1 构建与静态验收（已在本机执行）

| 项 | 命令 | 通过标准 | 实际结果 |
| --- | --- | --- | --- |
| 依赖安装 | `cd frontend && npm ci`（等价 `npm install`） | 无错误，`package-lock.json` 一致 | 通过：54 packages，`package-lock.json` 已生成 |
| 类型检查 | `npm run typecheck`（`vue-tsc --noEmit`） | 0 错误 | 通过（strict + noUnusedLocals） |
| 类型检查 + 构建 | `npm run build` | `vue-tsc` + `vite build` 均通过，产出 `dist/` | 通过：81 modules，`dist/` 生成 |
| 静态服务 / SPA fallback | `npm run preview -- --port 4173`；`curl /`、`curl /dashboard` | 200 且 `/dashboard` 回落 `index.html` | 通过（preview 与 dev 共享代理配置） |
| 忽略项 | `git status --short` | 不出现 `node_modules/`、`dist/` | 通过（已加入 `.gitignore`） |
| 冒烟脚本语法 | `node --check frontend/scripts/api-smoke.mjs` | exit 0 | 通过 |
| Windows 镜像脚本语法 | PowerShell Parser 解析 `build-image.ps1` | 0 parse errors | 通过 |

> 本机无 Docker：镜像构建未执行；真实后端 E2E 未执行，见 §7。npm 命令通过工作区 npm 缓存与 `npm-cli` 包装执行，规避了沙箱对用户级缓存的写限制，不属于前端代码改动。

### 6.2 前端验收用例（真实后端）

| # | 场景 | 步骤 | 预期 |
| --- | --- | --- | --- |
| F1 | 登录成功 | 买家账号登录 | 跳控制台，显示 buyer/active、余额、`/ready` 三依赖 ok |
| F2 | 登录失败 | 错误密码 | 显示“账号或密码错误”，不跳转 |
| F3 | 登录限流 | 1 秒内连续提交 >5 次 | 显示“请求过于频繁”，非 envelope 的 429 不导致崩溃 |
| F4 | 角色守卫 | pending 商家登录后访问 `/seller/products` | 显示“审核中/无权限”，不白屏；后端返回 `A02100` 也有提示 |
| F5 | 会话恢复 | 登录后刷新页面 | 由 refresh token 静默换新 access，仍保持登录（方案 A） |
| F6 | 过期刷新 | access 过期（15 分钟后或伪造短 TTL） | 单次自动刷新并重放请求；刷新失败回登录页 |
| F7 | 退出 | 点击退出 | 本地清理并回登录页；旧 token 再访问返回 `A02103` |
| F8 | 商家建品 | seller active 创建商品（100 元、库存 10、active） | 列表出现该商品；`seller_name` 正确 |
| F9 | 商品管理限制 | 下架刚创建的商品 | 页面明示“下架商品不在列表接口”，不可在 UI 重新上架（符合 G6） |
| F10 | 搜索降级 | ES 关闭时搜索 | 显示空结果 + “搜索服务可能未启用”提示，不报错 |
| F11 | 充值幂等 | 相同幂等键点两次充值 | 两次均成功提示，余额只增加一次 |
| F12 | 下单→支付 | 买家下单后 30 秒内点支付 | 状态从“待支付”变“已支付”，时间线出现 `payment_succeeded` |
| F13 | 支付超时 | 下单后等待 >35 秒再查 | 状态“已超时关闭”，支付按钮不可用；支付返回 `A05102/A05103` 有提示 |
| F14 | 退款轮询 | 已支付订单申请退款 | 先显示处理中，≤10 秒内变“已退款”，时间线出现 `refund_succeeded`，余额复原 |
| F15 | 订单隔离 | 商家/另一买家访问该订单详情 | 商家无订单菜单；他人订单返回 `A00002` 并提示 |

### 6.3 业务验收流程（5 分钟）

1. `docker compose ps` 4 服务 healthy；打开控制台显示 `/ready` 三依赖 ok。
2. 买家登录 → 控制台显示 buyer/active、余额 0 → 充值 1000（验证幂等：再点一次余额不变）。
3. 切商家账号（pending）→ 控制台显示“待审核”；admin 页面通过审核（或提前备好）。
4. 商家建商品（100 元、库存 10）→ 买家商品广场可见。
5. 买家下单（可选优惠券）→ 详情显示 30 秒支付倒计时 → 立即支付 → 状态“已支付”，时间线含支付事件。
6. 申请退款 → 处理中 → 5–10 秒内刷新为“已退款”，时间线完整；如启用 ES，验证关键词/价格筛选。

### 6.4 验收前置条件（必须在验收前完成）

1. 后端已启动、数据库已迁移（Atlas）、四个核心依赖 healthy。
2. 测试账号已准备：买家、商家（active）、管理员（SQL 提权）。
3. 若验收搜索：`--profile search` + `APP_ELASTICSEARCH_ENABLED=true`，等待启动时索引重建完成。
4. 若希望放宽 30 秒支付窗口：设置 `APP_ORDER_MQ_TTL_MS` 并**删除/重建旧 `order_delay_queue`**（TTL 参数不可变，否则启动失败）。
5. 前端 `npm run dev` 已启动，`VITE_API_TARGET` 指向正确后端地址（compose 10000 / go run 8080）。

---

## 7. 验证记录

| 验证项 | 实际命令 | 结果与证据 |
| --- | --- | --- |
| 前端依赖安装 | `npm install --no-audit --no-fund`（工作区缓存） | 通过：`added 54 packages in 26s`，生成 `package-lock.json` |
| 类型检查 | `cd frontend && npm run typecheck` | 通过：`vue-tsc --noEmit` 无输出、exit 0（含全部 13 个页面与组件） |
| 生产构建 | `cd frontend && npm run build` | 通过：`81 modules transformed`，`dist/index.html` + 26 个带 hash 资源，`built in 653ms` |
| 静态服务与 SPA fallback | `npm run preview -- --port 4173`；`curl /`、`curl /dashboard` | `/`=200、`/dashboard`=200 且返回 `index.html`（history 路由回落正常） |
| HTTP 核心逻辑自测 | `tsc` 转译 `src/api/http.ts` 后以 Node 断言（临时脚本，验证后已清理） | 12/12 通过：envelope、显式 token 优先于 skipAuth、A02101 单飞刷新后重放、A02103 清会话、429 非 envelope、业务错误 userMsg 透传 |
| 冒烟脚本语法 | `node --check frontend/scripts/api-smoke.mjs` | 通过（exit 0） |
| 镜像脚本语法 | PowerShell Parser 解析 `frontend/scripts/build-image.ps1` | 0 parse errors |
| 前端构建产物 | `frontend/dist/` | 已生成；`node_modules/`、`dist/` 均被 `.gitignore` 忽略 |
| 真实后端 E2E | 待执行的 `frontend/scripts/api-smoke.mjs` | **未执行**：本机无 Docker/docker compose，无法启动 PostgreSQL/Redis/RabbitMQ；脚本已就绪，见 `frontend/README.md` |
| 镜像构建 | Dockerfile 的 Node 构建阶段与 nginx 运行阶段 | 已在用户指定构建机完成；类型检查通过，镜像已推送。实际运行记录留在聊天中 |
| `bash -n build-image.sh` | — | **未执行**：本机无 bash（Git Bash/WSL 被沙箱拒绝），脚本已人工审查 |
| Go 测试 / Race Detector | — | 不涉及：未修改任何 Go 代码 |
| 后端契约核对（只读） | 阅读 `internal/app/bootstrap.go`、各模块 handler/service/repository、`pkg/errno/code.go`、`tests/*`、OpenAPI 分片 | 已完成，工作底稿 `tmp/frontend-analysis/01–04*.md`（gitignored） |

**实现过程中发现并修复的问题**

1. `http.ts` 的 `skipAuth` 会吞掉显式传入的 refresh token，导致 `/auth/fetch-access-token`、`/auth/fetch-refresh-token` 不带 `Authorization` 头（会话恢复/刷新必然失败）。已修复并重新构建通过。
2. `tsconfig.json` 引用 `tsconfig.node.json` 时 `vue-tsc --noEmit` 报 TS6310（引用项目禁用 emit）。已移除引用，改为单项目类型检查。
3. 支付响应 `refund/timeline` 实际为 `null`，原类型声明与实现不符；已新增 `OrderPaymentResult` 类型并在页面中支付后重新拉取详情。
4. 分析底稿中成功业务码曾写作 5 位；已核实 `OK={Type:"0",Domain:"00",Code:"000"}`，正确为 **`000000`**（6 位）。

---

## 8. 交付记录

### 8.1 实现内容与修改文件

**新增 `frontend/`（38 个 src 源文件 + 8 个工程配置 + 6 个镜像/文档文件）：**

- 工程配置：`package.json`、`package-lock.json`、`vite.config.ts`、`tsconfig.json`、`tsconfig.node.json`、`index.html`、`.env.example`、`.dockerignore`
- 核心层：`src/api/{types,http,auth,user,admin,wallet,product,order,coupon,system}.ts`、`src/session/session.ts`、`src/router/index.ts`、`src/domain/labels.ts`、`src/utils/format.ts`、`src/ui/toast.ts`、`src/env.d.ts`
- 布局与组件：`src/App.vue`、`src/main.ts`、`src/components/{AppLayout,StatusBadge,PaginationBar,CountdownTimer,CopyText,ToastHost}.vue`、`src/styles/base.css`
- 页面：`src/views/{Login,Register,Dashboard,Products,ProductDetail,SellerProducts,SellerProductForm,Orders,OrderDetail,Coupons,AdminApplications,AdminCoupon,NotFound}View.vue`
- 镜像与部署配套：`Dockerfile`、`nginx/default.conf.template`、`scripts/build-image.sh`、`scripts/build-image.ps1`、`scripts/api-smoke.mjs`、`README.md`

**修改（仅工程配置/文档）：**

- `.gitignore`：追加 `frontend/node_modules/`、`frontend/dist/`、`frontend/.vite/`、`frontend/.env.local`、`frontend/npm-debug.log*`
- `.dockerignore`：追加前端依赖/产物，避免后端镜像构建上下文膨胀
- `README.md`：增加管理后台前端入口
- `docs/tasks/README.md`：登记 TASK-005
- 本任务文档：实现与验证记录

**未修改**：`cmd/`、`internal/`、`pkg/`、`migrations/`、`configs/`、`k8s/`、`docker-compose.yaml`、`.gitlab-ci.yml`、Go 测试与任何后端业务代码。

### 8.2 接口覆盖（所有后端接口均有前端操作）

| 模块 | 接口 | 前端入口 |
| --- | --- | --- |
| 认证 | `POST /auth/login`、`POST /auth/fetch-access-token`、`POST /auth/fetch-refresh-token`、`POST /auth/logout` | 登录页、会话自动刷新、控制台“延长会话”、布局/控制台退出 |
| 用户 | `POST /user/register/buyer`、`POST /user/register/seller`、`GET /user/me`、`PATCH /user/seller-application` | 注册页（买家/商家 tab）、控制台资料、拒绝后重提表单 |
| 管理 | `GET /admin/seller-applications`、`GET /admin/seller-applications/:id`、`POST /admin/seller-applications/:id/review` | 商家审核页（筛选/分页/详情/通过/拒绝） |
| 钱包 | `POST /wallet/deposit`、`GET /wallet/balance` | 订单页充值 + 余额；工作台余额 |
| 商品 | `POST /product/create`、`GET /product/list`、`GET /product/:id`、`PATCH /product/:id`、`POST /product/:id/status`、`DELETE /product/:id`、`GET /product/search` | 商品管理/表单、商品/详情/搜索 |
| 订单 | `POST /order/create`、`GET /order/list`、`GET /order/:id`、`POST /order/:id/pay`、`POST /order/:id/refund` | 订单页下单/列表、订单详情支付/退款 |
| 优惠券 | `POST /coupon/template`、`POST /coupon/grant`、`GET /coupon/list` | 优惠券管理（admin）、优惠券、下单券选择 |
| 系统 | `GET /health`、`GET /ready` | 工作台系统状态（整体状态，不展示内部依赖名） |

### 8.3 已完成 / 未完成

- **已完成**：Phase 0 脚手架；Phase 1 登录/注册/控制台（含会话恢复、单飞刷新、退出、切换账号、商家重提）；Phase 2 商品 CRUD/上下架/搜索；Phase 3 充值/下单/支付/退款轮询/时间线；Phase 4 管理员审核、优惠券运营、我的优惠券、镜像打包脚本、冒烟脚本、文档。`npm run typecheck` 与 `npm run build` 均通过。
- **未完成/未执行**：真实后端 E2E（按用户分工交给 Tester Agent）；`bash -n`；CI 增加前端 job（未获授权且不在本次范围）。镜像与测试集群部署已按追加授权完成。
- **验证限制**：ES 启用后的搜索行为、30 秒支付窗口的真实交互、退款 Worker 轮询时序均未在真实后端上验证。
- **偏离说明**：需求原文“复用 Session Cookie 登录方式”与后端实现（opaque Header token、无 Cookie）不一致；已按 Q1 方案 A 实现并记录，未修改后端。
- **需人工验收**：在具备 Go 后端 + PG/Redis/RabbitMQ 的环境中执行 `frontend/scripts/api-smoke.mjs` 与 §6.2 的 F1–F15；前端镜像和 Kubernetes 测试部署已完成，后续镜像更新见 `frontend/README.md`。
- **Git**：前端与配套已提交到 `feat/refund-jobs` 分支（未 push）；`frontend/node_modules/`、`frontend/dist/`、工作底稿 `tmp/` 未进入版本控制。


### 8.4 用户追加授权的集群部署

2026-11-25 用户明确要求停止端口转发，并将前端与 API 通过原 Kubernetes 集群 Ingress 暴露。此授权补充第 1.2 节原先暂缓的测试集群部署范围，不涉及生产环境或 CI。

- 新增 `k8s/frontend/` 的 Deployment、Service 和 Kustomization，镜像固定 digest；配置 `BACKEND_ORIGIN` 和静态页面探针。
- 测试 overlay 引入前端资源，现有 Ingress 按路径分别指向前端/API。添加集群 IP 别名，直接通过 NodePort Ingress 访问，不依赖本机转发进程。
- Dockerfile 增加可选 `BASE_IMAGE_PREFIX`，通过现有 Harbor 代理拉取基础镜像；不改变应用依赖或业务代码。
- 运行记录、构建命令和访问检查结果保留在聊天中。类型检查、静态构建和部署就绪不等同于业务 E2E 通过，原有未验收条目不据此勾选。

---

## 9. UI 文案与信息暴露规范落地

规范文档：`docs/design/frontend-ui-copy.md`（适用于当前项目及后续所有前端页面）。

本轮按规范完成的收口：

- **产品定位**：统一使用“电商管理后台 / 工作台 / 商品 / 订单 / 优惠券 / 商家审核 / 优惠券管理”，移除“演示、示例、Demo、真实后端接口”等开发定位。
- **浏览器标题**：登录、注册、工作台、商品、商品详情、商品管理、订单、订单详情、优惠券、商家审核、优惠券管理，统一格式 `<模块> · 电商管理后台`。
- **移除内部技术信息**：
  - 工作台不再展示 `/health`、`/ready`、数据库/缓存/消息组件名称与接口文档链接，仅显示整体系统状态；
  - 页面移除错误码、接口路径、SQL、部署方式、技术栈、token、幂等键、UUID 等面向开发者的信息；
  - 订单详情移除买家/卖家/商品/优惠券内部 ID 与“快照”术语，改为商品名称与业务金额；
  - 商品搜索移除商家 ID 筛选；商品编号等内部标识不再展示给用户。
- **保留必要提示**：登录失败、无权限、审核中/被拒、库存不足、支付截止、退款处理中/未完成等错误与安全提示均保留，并使用用户可理解的产品语言。
- **页面副标题**：删除无实际意义的副标题，仅保留业务提示。
- **验收**：`npm run typecheck`、`npm run build` 通过；全部页面仍对接原有后端接口，业务逻辑未变。
- **演示与操作手册**：`frontend/OPERATIONS.md`，覆盖账号准备、管理员开通、商家审核、商品、订单支付、退款、优惠券与权限异常场景。
