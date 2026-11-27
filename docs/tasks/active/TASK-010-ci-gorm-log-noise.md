# TASK-010：抑制集成测试中预期的 GORM 未找到记录日志

- **状态：** IMPLEMENT，测试专用修复完成，相关本地回归通过；完整集成及 Race 未验证
- **关联分支：** fix/ci-gorm-log-noise（基线 a7175e2）
- **来源：** 用户要求继续处理 CI record not found 噪声；先建立任务再实现代码。

## 1. 目标与范围

仅在 Testcontainers 测试数据库初始化处抑制预期 ErrRecordNotFound 的 SQL 日志；业务错误返回和生产 Logger 不变。保留真实数据库错误，检查 SQL 参数泄露，不使用全局 Silent，不重构日志系统。

## 2. Plan

### 已确认事实

APP_DATABASE_LOG_LEVEL 经 config schema BindEnv 绑定 database.log_level，BeforeSuite 将 config.Database.LogLevel 传给 dbconn.Init；后者调用 logger.Default.LogMode(parseLevel)。级别绑定有效，但 GORM v1.31.1 默认 IgnoreRecordNotFoundError=false，ErrRecordNotFound 本来就在 Error 级别输出，因此 error 不能消除此类日志。

测试套件复用生产 dbconn.Init，没有单独 gorm.Open；未发现 db.Debug() 或其他业务 Logger 覆盖。订单按幂等键查询首次为空是 Service 明确处理的正常路径，后续才创建订单；查询不存在或他人订单也是错误用例的预期路径。用户提到的 repository.go:164 随版本变动，应按查询语义判断，不按行号盲改。

### 最小方案

在 dbconn.Init 成功后、测试迁移和 Service 初始化前，使用测试专用 GORM Session Logger：IgnoreRecordNotFoundError=true、ParameterizedQueries=true；按同一 config.Database.LogLevel 初始化，级别映射与现有 dbconn.parseLevel 一致，不强制 Error。参数化 SQL 日志避免输出绑定值，但不保证第三方数据库错误文本自身不含敏感信息。

复用 GORM 原生 logger.New/logger.Config，不引入日志框架或包装体系。生产初始化文件不修改。

### 风险与审批

本次为用户已明确授权的局部测试日志修复，不改架构、事务、需求或依赖。真实 SQL 错误必须保留；错误文本仍可能包含服务端回显，测试只用合成敏感值验证，不输出真实凭据。完整 PostgreSQL/CI 动态行为如无法执行则明确记录未验证，不自动提交或推送。

## 3. Tasks

- [x] T1：补充小范围回归，旧默认 Logger 可复现缺失记录日志；错误返回仍为 ErrRecordNotFound，真实 DB 错误保留。
- [x] T2：仅修改测试初始化及其辅助函数，保留生产配置和业务处理。验证配置 error 仍过滤普通 SQL、记录真实错误。
- [x] T3a：GORM DryRun 实际查询回调/ParamsFilter、Trace 及日志差异回归，格式、测试编译执行和 vet 通过。
- [ ] T3b：完整 PostgreSQL/Testcontainers 和 Race 验证；未自动推送 CI，不标通过。

## 4. 验证记录

- 旧配置：`go test ./tests -run '^TestGORMTestLogger' -count=1` 退出码 1，未找到记录日志断言失败，真实错误路径及 info 路径的 SQL 参数泄漏断言失败。错误输出未打印合成参数值。
- 修复后：`go test ./tests -run '^TestGORMTestLogger|^TestLoginDiagnosticsDoNotExposeCredentials$' -count=1` 退出码 0，最终输出 ok e-commerce/tests 1.461s。覆盖环境绑定、error/info 级别、包装 ErrRecordNotFound 的返回与静默日志、真实错误保留、SQL $1 占位符与参数不泄露。
- `go vet ./tests` 退出码 0；gofmt、git diff --check 通过。
- `go test -race ./tests -run '^TestGORMTestLogger' -count=1` 退出码 1，`go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`。这是环境阻塞，不是业务用例失败，未反复重试。
- 使用 GORM DryRun 和受控回调注入错误，不依赖数据库服务，验证真实 GORM 查询构建、Logger.Trace 及 ParamsFilter 路径，不声称真实 PostgreSQL 或完整 CI 已通过。
- 修改前：Error 级别仍打印 record not found 及带绑定值的 SQL。修改后：CI Error 级别预期未找到记录的 Trace 无输出；真实错误保留，SQL 显示占位符；业务查询返回的错误未被吞掉。

## 5. 交付记录

本任务文档先于代码修改建立。TASK-009 已在 a7175e2 提交且流水线 #85 通过；本目录为真实 Git Worktree，已移出 tmp。原 feat/frontend-console 工作区保持不变。未提交或推送 TASK-010。

### 实施交付

- 修改 tests/tests_suite_test.go，在 dbconn.Init 成功后、迁移及服务初始化前为测试 DB 设置 Session Logger；新 tests/gorm_logging_test.go 提供仅测试使用的 Logger 和针对性回归。不修改生产 pkg/dbconn 或订单 Service/Repository。
- 原始误差来源是 GORM 默认 IgnoreRecordNotFoundError=false，不是环境绑定失效。测试中没有另一次 gorm.Open 服务连接初始化，也未发现业务 Debug 或 Logger 覆盖。
- ParameterizedQueries=true 过滤 SQL 的绑定值；原始 Raw SQL 内嵌常量及数据库错误文本自身可能携带数据，此选项不保证擦除这些内容。本次不扩展为全局错误脱敏系统。
- TASK-009 与 TASK-010 的规范路径是本 Worktree 的 docs/tasks/active；父目录位于同级 e-commerce-ci-test-reporting，不再放在 tmp。TASK-009 的已提交版本为 a7175e2，原目录 feat/frontend-console 未包含该提交，不能以原分支目录判断文件未跟踪。
- TASK-009 已有未提交的 CI 结果记录保留。本任务尚未提交、推送或合并，不自动改变既有 Git 流程。原混合工作区保持不变。