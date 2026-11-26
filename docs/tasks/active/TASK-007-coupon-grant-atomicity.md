# TASK-007：修复发券失败后模板库存未回滚

- **状态：** 已完成，测试验收 PASS，人工最终验收通过（2026-11-27）；尚未归档
- **优先级：** P1
- **关联分支：** 当前工作区为 `feat/frontend-console`；不自动提交混合修改

## 1. 任务概述

### 需求来源

- 2026-11-27 独立质量审查；用户要求将明确缺陷加入任务。
- 缺陷基线：`01b7f3897c8559a86eec5ab7c0db98a910a1471f` 加审查时未提交工作区。
- 代码证据：`internal/coupon/service.go` 的 `GrantCoupon` 先调用 `DeductRemainingQty`，再调用 `CreateUserCoupon`，未通过外层事务包裹。后一步失败时，前一步库存扣减已经提交。

### 本次目标

一次发券的模板库存扣减与用户券创建一起提交或回滚，避免发券失败消耗库存。

### 非目标

不处理每人限领的并发问题，不调整发券权限、额度、有效期或业务规则。

## 2. 技术实施方案（Plan）

- 拟复用现有 `database.ExecuteTransaction` 和事务上下文，将库存扣减与用户券创建纳入同一事务；不引入依赖、表或迁移。
- 保持现有成功响应和错误语义。
- 修改范围：`internal/coupon/service.go` 及对应测试。
- 最小事务边界为 `DeductRemainingQty` 与 `CreateUserCoupon` 两次写入；两者均须使用回调的事务上下文。模板读取、状态/有效期与每人限领检查维持现状，不声称解决限领并发。
- 事务提交成功后才记录成功日志和成功指标；提交或创建失败返回错误并记录失败指标，不返回已回滚的用户券对象。保持库存不足和创建失败的现有错误语义。
- 失败测试应补充模板 Version 保持不变的断言；成功路径核对一张用户券、库存仅减一及版本仅加一。失败注入清理后验证后续正常发券可恢复。
- 不引入依赖、迁移或新的数据库模型；复用 `database.ExecuteTransaction` 和 `BaseRepo.GetDB` 已有的事务上下文机制。

### 方案审批

- [x] 人工已批准上述最小事务边界调整。2026-11-27 在聊天中说明两步原子提交方案及待审批事项后，用户指示“先进入TASK-007”；按该明确任务及方案范围执行，不扩大至限领并发或发券权限。

## 3. 开发任务（Tasks）

### T1：运行回归用例并确认失败

- [x] 在修复前基线的临时 PostgreSQL 环境执行 `tests/quality_coupon_atomicity_test.go` 中的 `QualityCouponAtomicity`，取得预期失败证据（依据用户最新 VERIFY 报告：旧版 1 项预期失败）。
- [x] 确认创建用户券失败后库存未回滚的旧版缺陷，原目标为用户券数量为 0、库存从 2 变为 1，失败断言为 `stored.RemainingQty == 2`。最新 VERIFY 报告确认此前必要验证项均已有执行证据，历史复现项闭环；具体旧版哈希及断言输出未随报告提供，不补造。

**验证方式：** `go test ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity'`。PowerShell 中须将带点的 Ginkgo 参数整体加引号。注入仅针对该用例模板的 GORM 创建回调，不操作真实业务环境。

### T2：按批准方案实现修复

- [x] 代码实现：复用 ExecuteTransaction，库存扣减和用户券创建使用同一 txCtx；提交失败返回 nil 用户券及错误，成功日志在提交后输出。验证方式：源码与 Git Diff 核对；不代表数据库行为验收通过。
- [x] 发券成功只扣减一次库存、Version 仅加一，并创建一张用户券。数据库断言已通过，依据最新 VERIFY 报告。
- [x] 创建用户券失败时库存、版本及本次用户券写入整体回滚。真实 PostgreSQL 集成测试通过，返回错误及 nil 用户券；依据用户同步的实际验收结果，见第 4 节最新状态。
- [x] 故障解除后同一用户重试发券成功，数据库结果正确，依据最新 VERIFY 报告。

**验证方式：** 复用已有回归测试验证失败路径及现有成功路径。此前按用户指示在已知环境阻塞下实施批准方案；最新 VERIFY 报告已补齐旧版预期失败及修复版通过证据，不再重复补充测试断言。

### T3：完成验证并交付

- [x] 相关普通测试与 Race Detector 通过，实际命令和执行结果已记录于第 4 节；普通与 Race 各 20 项通过、0 失败，退出码均为 0。
- [x] coupon 包 Race 测试通过（用户同步的实际执行结果）。
- [x] Race 集成验证 20 项通过、0 失败（最新 VERIFY 报告；此前 19 项记录已更新）。

T1–T3 均已完成，测试验收结论为 PASS；人工已于 2026-11-27 确认最终验收通过。归档、提交和合并未获授权。

**验证方式：** `go test ./tests -count=1 -timeout=5m -ginkgo.focus='QualityCouponAtomicity|CouponApi'` 及相同范围的 `go test -race`。

## 4. 验证记录

### 最新验收状态（2026-11-27）

证据来源：用户在本聊天提供的 TASK-007 VERIFY 报告；本轮仅同步结果，未重新执行测试。实际验证版本为当前修复版，报告确认业务文件及测试文件哈希在执行前后保持不变。此前报告确认远端目录 `/root/workspace/projects/e-commerce` 与本地业务实现、补充测试内容哈希一致。

报告提供的测试 SHA256：`d9566965f83761c1af66bbbfa5b23b4da9df294e5706a72eceaef0debabe422c`。本轮执行 `Get-FileHash tests/quality_coupon_atomicity_test.go`，本地 SHA256 与报告一致；本轮未重新核对远端业务源码哈希。

最新报告中的实际执行命令：

```bash
APP_OTEL_ENABLED=false go test -v ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity'
```

本轮修复版 2 项通过，当前修复版无失败；旧版 1 项预期失败。此前必要验证项均已有执行证据，无未执行项。未发现阻塞交付问题，测试验收结论 PASS，最终验收由人工决定。

此前普通及 Race 回归的实际执行命令：

```bash
APP_OTEL_ENABLED=false go test -v ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity|CouponApi'
APP_OTEL_ENABLED=false go test -race -v ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity|CouponApi'
```

普通与 Race 各 20 项通过、0 失败，退出码均为 0。失败测试：无。具体日志文件路径未提供，不补造。下方旧环境错误及 19 项结果属于前序历史，以本节最新结果为准。

| 项目 | 当前状态 |
| --- | --- |
| 技术方案审批 | 已批准 |
| 事务原子性实现 | 已完成，静态核对符合批准方案 |
| 包内单元测试、go vet、格式检查 | 已有通过记录；另已通过 coupon 包 Race 测试 |
| 修复前预期失败复现 | 已完成：旧版 1 项预期失败，依据最新 VERIFY 报告 |
| 创建用户券失败后的回滚 | PASS：真实 PostgreSQL 集成测试通过，库存、Version 不变，无用户券写入，返回错误及 nil |
| 正常发券 | PASS：只创建一张用户券，库存减一、Version 加一，数据库断言通过 |
| 故障解除后恢复发券 | PASS：同一用户可重试成功，数据库结果正确 |
| 普通集成验证 | PASS：20 项通过，0 失败，退出码 0 |
| Race 集成验证 | PASS：20 项通过，0 失败，退出码 0 |
| 本轮定向回归 | PASS：修复版 2 项通过，无失败 |
| 测试验收 | PASS，无阻塞交付问题；最终验收由人工决定 |
| 人工最终验收 | 已通过：2026-11-27 用户在聊天中明确回复“通过” |
| 范围限制 | 仅限 TASK-007 批准范围，不包含每人限领并发问题 |

### 前序历史记录（已由上述最新状态补充）

- 2026-11-27 已新增回归测试并尝试执行；当前环境找不到 Go、Docker 命令，测试未编译、未运行，不能标记为预期失败或通过。
- 当前结论来自源码中的提交顺序；运行复现及修复后验证待完成。

### 2026-11-27 开始实施后的实际检查

- Go 1.27.4 已可通过 `C:\Program Files\Go\bin\go.exe` 使用；此前“没有 Go”的描述为旧环境记录。当前 shell PATH 尚未刷新。
- 初次未引用的 `-ginkgo.focus=QualityCouponAtomicity` 参数被 PowerShell 拆分，测试二进制报告 `flag provided but not defined: -ginkgo`；该结果属于命令错误，随后已修正，不作为缺陷复现。
- 实际命令：`& 'C:\Program Files\Go\bin\go.exe' test ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity'`。编译成功、筛选到目标用例，但 BeforeSuite 启动 PostgreSQL 容器时 panic：`rootless Docker is not supported on Windows`；实际运行 0/146 Specs，退出码 1，未到达库存回滚断言。当前未发现 Docker CLI、默认 docker_engine 管道或可用 Docker 配置，不能记为业务缺陷的预期失败。
- 同次 AfterSuite 还出现已有清理逻辑的 nil logger panic（`tests/tests_suite_test.go:265`），不是本次发券断言失败；本任务未擅自修改公共套件。
- 实际 Race 命令：`& 'C:\Program Files\Go\bin\go.exe' test -race ./tests -count=1 -timeout=5m '-ginkgo.focus=QualityCouponAtomicity|CouponApi'`。退出码 1：`go: -race requires cgo; enable cgo by setting CGO_ENABLED=1`。当前 CGO_ENABLED=0，未找到 gcc；不能标为通过。
- 回归用例补充失败时返回 nil 用户券、模板 Version 不变断言，保留原库存及用户券数量断言；`gofmt -l tests/quality_coupon_atomicity_test.go` 无输出，格式检查通过。
- 按先确认预期失败再修改实现的要求，暂停业务修改。需要可用的隔离 Docker 测试环境（推荐项目既有 Ubuntu + Docker），以及 Race 所需 C 工具链；不以环境失败替代 T1。

### 开发机核查

- 用户提供 192.168.1.107 开发机访问授权后，已通过严格 SSH 主机校验连接，确认 Go 1.26.8、Docker 29.8.1、gcc 可用，CGO_ENABLED=1。
- `/root/workspace/projects/e-commerce` 的 go.mod、go.sum、coupon/service.go 哈希与本地一致，但未包含本次 quality_coupon_atomicity_test.go，不能用既有目录声称完成本次回归。
- 新建隔离目录 `/root/workspace/task007-6KT0EG5l`，尚未传入源码、运行测试或修改既有项目；未操作 Kubernetes。
- 本地准备 `tmp/task007-source.tgz`，仅已跟踪及未忽略文件，额外排除 .claude；不包含 .git、忽略的本地 .env/私钥/secret.local 或依赖产物。归档 SHA256：`6D7BBA4224015A14E256FFC2A11A37C411E3F57A658A654C663364EE98784146`。
- SCP 上传被自动审批拒绝：仓库归档可能包含内部代码或配置，要求明确授权该归档向该目标传输。未重试绕过，未上传；待用户明确确认传输范围后继续复现。访问凭据未写入文件。

## 5. 交付记录

- 前序阶段修改当前任务文档和 `tests/quality_coupon_atomicity_test.go`，未取得业务断言运行结果；记录见上文。
- 当前仍在 `feat/frontend-console` 的混合工作区；未 Commit、Push、Merge 或覆盖其他已有修改，未偏离批准的业务范围。

### 按新版开发规范继续 IMPLEMENT

- 已重新阅读用户更新的 `docs/ai-prompt/develop-agent.md`。新版允许环境受阻且方案明确时继续实现，与 AGENTS.md 的先复现要求存在差异；本轮按用户最新明确指令继续，不改业务验收标准，不将环境失败记为缺陷复现。
- 修改 `internal/coupon/service.go`：将 DeductRemainingQty 与 CreateUserCoupon 放入同一个 ExecuteTransaction 回调，两次调用均传 txCtx，由 BaseRepo.GetDB 获取同一个事务连接。
- 回调错误或提交错误通过具名 err 返回，用户券返回 nil，失败指标沿用原机制；成功日志和成功返回发生在事务成功结束后。库存不足及创建失败错误包装保持原状。
- 模板/有效期/每人限领检查维持现状，不解决每人限领并发，不新增依赖、数据库迁移或接口变更。
- 本轮不修改测试文件、不重跑已知受阻的 Docker/Race 命令、不上传源码或修改远端环境。继续复用已有 QualityCouponAtomicity 和 CouponApi，由独立测试 Agent 完成数据库回滚及成功路径复验。
- 已执行 `gofmt -w internal/coupon/service.go` 及 `git diff --check -- internal/coupon/service.go`，差异检查退出码 0。
- PASS：`& 'C:\Program Files\Go\bin\go.exe' test ./internal/coupon -count=1`，输出 `ok e-commerce/internal/coupon 1.488s`；只覆盖包内已有单元测试，不包含数据库发券原子性验证。
- PASS：`& 'C:\Program Files\Go\bin\go.exe' vet ./internal/coupon`，退出码 0，无输出；`gofmt -l internal/coupon/service.go` 无输出。
- BLOCKED：QualityCouponAtomicity/CouponApi 数据库集成回归、Race；沿用上文已知环境记录，本轮未重复执行。T1、T2 的动态行为验收项及 T3 仍未完成。
- 最终 Git HEAD `01b7f38`，分支 feat/frontend-console；本轮仅修改 coupon/service.go 和本任务文档，其余先前未提交修改保留。不新增提交，不推送，不宣称独立验收通过。

### 前次验收状态同步（PARTIAL 历史记录）

- 根据用户最新 VERIFY 报告，正常发券数据库断言、失败回滚、故障解除后同一用户恢复发券均已通过；普通与 Race 各 20 项通过、0 失败。T2、T3 勾选完成，仅 T1 保留未完成。
- 剩余风险：尚缺远端可核对的旧版本基线，未执行修复前版本的预期失败复现；不影响当前修复已通过的数据库行为结论，也不据此免除历史复现项。
- 上文“BLOCKED”是前序本地自测历史，不能再作为最新总体结论。本轮仅修改本任务记录及任务索引，未修改业务代码或测试，未重跑测试，未将 TASK-007 整体标记完成。

### 最终测试报告同步

- 用户最新 VERIFY 报告确认旧版 1 项预期失败、修复版定向测试 2 项通过；此前普通与 Race 回归各 20 项通过。此前列出的必要验证项均已有执行证据，T1 历史复现项闭环，测试验收由 PARTIAL 更新为 PASS。
- 本轮仅更新任务记录与索引，不修改业务代码或测试，不重跑测试，不提交、推送、合并或归档。最终验收由人工决定；每人限领并发不在本任务结论范围。

### 人工最终验收

- [x] 2026-11-27 用户在最终测试报告同步后回复“通过”，确认 TASK-007 人工最终验收通过。
- 项目任务状态与索引已同步为已完成。每人限领并发仍不在本任务范围内；代码提交、推送、合并及任务归档待另行安排，当前不执行。
