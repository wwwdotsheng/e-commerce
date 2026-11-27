# TASK-009：GitLab CI 日志与测试报告优化

- **状态：** 已推送 a7175e2，GitLab CI #85 全部通过；真实失败 Job 的 Artifact 上传仍未独立验证，尚未合入 master
- **阶段：** IMPLEMENT / Verify
- **关联分支：** `fix/ci-test-reporting`，基线 `447f121`
- **需求来源：** 用户本次 CI 日志与报告优化指令；不变更业务规则、CI Stage、Runner 或构建部署架构

## 1. 目标及已确认事实

- `tests/auth_api_test.go` 的 doLogin 原先向 GinkgoWriter 写入整个响应，包含完整 access_token/refresh_token。GitLab #84 的 integration Job #169 历史控制台实际检出 10 个非空认证字段匹配；未输出或保存值。
- v2.28.1 的 DefaultReporter 在 `--vv` 下输出完整节点事件，在默认级别仍报告失败断言与捕获输出；JUnit reporter 可包含捕获输出，不能只靠控制台降级脱敏。
- #169 的 `test-results/integration.xml` 实际下载和解析成功，127 项、0 failures、0 errors；原始 XML 及解码文本均未匹配到非空认证 JSON 字段，不据此声称所有历史报告都不含凭据。
- 当前 unit 仅列 app/auth/config/order，漏 coupon/model/product/wallet/errno 五个有纯单元测试的包。已检查 internal/pkg 下测试，无 Testcontainers、外部 DB/Redis 初始化或 TestMain 外部依赖。所有容器集成测试仍在 tests 下。
- go.mod 固定 Ginkgo v2.28.1，原 `go install` 在模块内无版本后缀，使用项目选定版本，并非自动升级到 latest。改用项目内 go build，避免全局 CLI 路径/旧二进制干扰，依然以 go.mod/go.sum 为准。
- GOSUMDB=off 从初始 GitLab CI 迁移提交 0507504 已存在，提交说明及仓库文档未解释必要性；未发现明确私有外部模块依赖。本地 GOPRIVATE/GONOSUMDB 为空不代表 Runner 配置相同。

## 2. Plan 与实施范围

1. doLogin 只写 HTTP 状态和业务码，不写正文、请求体、Cookie 或认证 Header；正常返回保持原样。
2. Token 相等/轮换断言改为布尔比较，长度断言只传长度，保留语义及安全的错误说明，避免失败时 Gomega 展开凭据值。
3. 集成测试默认使用标准 reporter，保留 race、randomize-all、JUnit，增加 no-color 和 trace。`CI_GINKGO_VERBOSE=true` 仅添加 -v，默认不用 vv，不接受任意参数串或吞掉退出码。
4. unit 使用 `go test -race ./internal/... ./pkg/...`；保留 go vet ./...，不包含 ./tests 或部署验收包。
5. CLI 使用 `go build -o .cache/bin/ginkgo github.com/onsi/ginkgo/v2/ginkgo` 并显示版本；不修改 go.mod/go.sum 或任何依赖版本。
6. GOSUMDB=off 保留。建议后续在真实 Runner 验证 checksum DB（sum.golang.org 或代理提供的 checksum 服务）可达后恢复公共模块校验；若有私有模块，按具体域配置 GOPRIVATE/GONOSUMDB，不能全局跳过公共校验。go.sum 现有校验不等同于 checksum DB 的独立真实性保证。

## 3. Tasks

- [x] 检查配置、源码、Reporter、实际历史日志和报告；确认问题及覆盖范围。
- [x] 最小修改 CI 参数、包范围、CLI 构建及认证日志；原业务断言保留。
- [x] 本地 CLI 版本、输出/JUnit 成功失败夹具及 CI Lint 校验通过。
- [x] 日志回归在原登录辅助函数上退出码 1（预期失败），恢复修复版后退出码 0；格式、编译、纯单元测试和 go vet 检查通过。
- [x] 修订后真实 Testcontainers/Race CI：用户授权推送后，流水线 #85 的 unit、integration 均通过。
- [ ] 真实失败 Job 的 Artifact 上传验收。本次流水线无失败，不人为弱化断言或制造仓库失败；仅本地失败夹具及配置核验完成。

## 4. 验证记录

- PASS：GitLab project CI Lint API 对最终 YAML 返回 valid=true、errors=[]、warnings=[]；未创建流水线。
- PASS：`go build -o tmp/ginkgo.exe github.com/onsi/ginkgo/v2/ginkgo`、`tmp/ginkgo.exe version` 及 `go version -m tmp/ginkgo.exe`，确认 v2.28.1。
- PASS：`go test ./internal/... ./pkg/... -count=1`，九个有测试的包通过；无外部服务依赖。`go test ./tests -run '^$'` 编译通过，不声称执行了集成用例。`go vet ./...` 退出码 0。
- PASS：`go test ./tests -run '^TestLoginDiagnosticsDoNotExposeCredentials$' -count=1`，实际 doLogin 通过 stub router 取得 Token，捕获输出不含五种合成 access/refresh/password/cookie/Authorization 值，保留状态诊断。临时使用 HEAD 版辅助函数运行同一测试退出码 1（预期失败），finally 恢复修复文件后重跑退出码 0（0.087s），旧版捕获日志仅含合成数据并留在忽略的 tmp/auth-logging-before.log。
- PASS：忽略目录 tmp/reporter-probe 的 Ginkgo 夹具用实际 CLI 执行 randomize-all、no-color、trace、JUnit/output-dir，默认成功、失败及 -v 成功三次验证：各 XML 有一项，失败 XML failures=1、进程退出码 1，失败日志有断言与 Full Stack Trace，成功有耗时和统计。控制台/JUnit 无合成 sentinel Token。该夹具不代替项目集成验证。
- 保留 artifacts.when=always、paths=test-results/、reports.junit=test-results/integration.xml。历史真实成功 Job 的报告可下载；修订后真实失败 Job 上传未执行，不以本地生成报告替代 GitLab 上传结果。编译/进程被强杀等尚无报告的失败仍可能没有 XML，未改变原有行为。
- 本地 CGO/Docker 不满足完整 Race/Testcontainers 条件，沿用已知环境限制，不重复折腾，不跳过或降低 CI 中的测试。

## 5. 风险与交付

- 历史控制台已出现认证凭据；本次涉及临时容器测试账号，未确认存在仍有效的真实环境凭据。建议人工按保留策略清理历史 Job trace/Artifact；若发现真实且仍有效的会话/密码，应撤销会话或轮换对应凭据。不擅自删除 GitLab 数据或修改凭据。
- 当前请求日志只记录路径/查询等请求元数据，不打印认证 Header/Cookie/请求体；现有测试通过 Header 传 Token，未发现直接记录 DB 密码的测试辅助函数。任意新业务错误日志/SQL 未来仍需避免输出敏感数据，本次不引入全局日志重构。
- `.gitlab-ci.yml`、tests/auth_api_test.go、tests/opaque_auth_test.go、tests/auth_logging_test.go 为实际改动；本任务文档及任务索引记录进度。
- Go 缓存、两个独立测试 Job、Rootless BuildKit、Harbor 变量注入、master/product 构建规则及 product Kubernetes API 验收均保留，未改构建或部署脚本。
- 初次实施未 Commit、Push、Merge；后经用户明确要求推送，提交并推送到 fix/ci-test-reporting，未合入 master，未改生产配置，原混合工作区保留。

## 6. GitLab 实际执行结果

- 提交 a7175e2c394e7f768396439e7cf71e6b8a6a9294，流水线 https://gitlab.internal/root/e-commerce/-/pipelines/85 为 success。
- unit：扩展后的 internal/pkg 全范围 Race 测试及 go vet 成功。integration：Ginkgo 2.28.1，125/125 Specs 通过，0 失败，执行约 80.509 秒。
- 实际下载 test-results/integration.xml，127 项（含 Suite 生命周期条目）、0 failures、0 errors，路径及成功 Job 上传已验证。
- 仅在内存中扫描实际日志和报告，unit/integration 控制台非空 access_token/refresh_token JSON 字段匹配均为 0；JUnit 解码文本匹配为 0；集成日志 BeforeEach/AfterEach 节点行匹配为 0。不输出或保存凭据值。
- 当前为功能分支，仅触发测试，没有 build-image 或 product API 部署任务；构建发布规则未变，不用本流水线证明修改后镜像构建/部署已执行。
- 这份执行结果和 Checklist 更新保留在本地工作区，未追加提交以免仅为记录结果再触发一轮 CI。真实失败上传及可选 verbose 变量的完整流水线执行仍未验证。
