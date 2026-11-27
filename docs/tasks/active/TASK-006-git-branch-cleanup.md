# TASK-006：Git 分支整理

- **状态：** 已批准的小范围本地整理完成；GitLab 实时核查及后续功能隔离暂缓
- **关联分支：** `feat/frontend-console`（原 `feat/refund-jobs`）
- **检查日期：** 2026-11-27

## 1. 任务概述

需求来源为本次用户指令及 `AGENTS.md`、`docs/ai-prompt/develop-agent.md` 的 Git 管理规范。目标是恢复 `master` 为稳定主线，保全现有代码后逐步清理历史分支。本任务不实现业务功能，不将待验收代码当作稳定版本，不调整 CI 架构；未经另行批准不 Commit、Push、Rebase、删除 Worktree 或清理文件。

## 2. 技术实施方案（Plan）

### 已确认事实

- 当前唯一注册 Worktree 为仓库根目录，占用 `feat/refund-jobs`，HEAD 为 `01b7f3897c8559a86eec5ab7c0db98a910a1471f`。
- 原有工作区有 32 个状态条目（默认折叠未跟踪目录），包含暂存、未暂存和未跟踪内容；两个前端 Agent 文档为 AM。Outbox 实现、迁移及测试尚未提交。不可用单个普通 diff 备份代替完整保护。
- 本地 `master=cb9d0fc`，是 `1ada394` 的祖先，相差 27 个提交，可以快进，不需要合并提交。
- GitHub 实时 `ls-remote --heads` 确认：`master=1ada394`、`product=99897df`、`feat/k8s-monitoring=0ed5ecc`，与本地对应远程跟踪记录一致。
- 本地缓存 `gitlab/master=gitlab/feat/refund-jobs=1ada394`；GitLab 实时查询因缺少可信 ED25519 host key 失败，不能断言当前远端仍保持该状态。
- `feat/refund-jobs` 在 `1ada394` 上有 6 个独有前端提交：`975052e`、`8375c77`、`544563e`、`07f0edb`、`c2bc7f6`、`01b7f38`；`git cherry` 均为 `+`。TASK-005 frontend-console 记录构建和部署完成、真实业务 E2E 未完成。
- `feat/k8s-monitoring` 有 3 个不在 `1ada394` 上的提交，`git cherry` 均为 `+`：`7058b54` 监控清单、`dbf9fd7` 实验清单、`0ed5ecc` 钱包竞态演示测试。不能删除或整体合并。
- 本地 `feat/order-payment`、`feat/order-refund`、`fix/payment-error-mapping`、`product` 均为本地 master 的祖先，独有提交数为 0，且没有 Worktree 占用。
- 缓存 GitLab 的 `feat/account-balances`、`feat/order-payment-fields`、`feat/user-registration-review` 及上述支付、退款、错误映射、product 均为 `1ada394` 的祖先；GitHub product 也是其祖先。远端删除资格仍需实时复核和用途确认。
- TASK-001 钱包退款记录已验收；TASK-004 Outbox 待独立验收。文档记录不能代替本次对指定提交的测试。
- `.gitlab-ci.yml` 中 master/product 会构建发布镜像，product 还触发测试环境部署与接口验收。product 具有 CI 用途，不能仅因已合并就删除。
- 仓库存在历史 dangling 对象；这不等同于分支丢失，不进行 gc、prune 或 reflog 清理。

### 推荐步骤及执行边界

1. 执行前再次核对 HEAD、所有分支 SHA、Worktree 和工作区状态，防止其他开发并行修改。GitLab 需由用户提供经可信渠道核对的主机公钥/指纹，配置可信项后只读复查；不关闭 host key 校验，不盲目信任扫描结果。
2. 在批准的备份位置生成 Git bundle（覆盖 refs），验证 bundle；另备份工作区文件、未跟踪文件、原始 index，以及暂存/未暂存二进制补丁，核对清单与哈希。备份可能包含本地敏感文件，只保存在批准的本机位置，不推送。bundle 不包含未提交内容，不可单独充当完整备份。
3. 在 `01b7f38` 创建保全引用；将当前工作分支改名为 `feat/frontend-console`，保留原工作目录、index 和所有修改。改名只改变分支名称，不切换文件，不提交。原工作区中混有前端、Outbox 和规则文档，改名不代表完成了任务隔离；拆分提交需要另行授权。
4. 本地 master 经复核后仅从 `cb9d0fc` 快进至经验证的既有远程 master 基线 `1ada394`，不推进至 `01b7f38`。当前 Worktree 保持功能分支；用核对旧 SHA 的引用更新方式调整未占用的 master，避免在脏工作区 checkout。快进仅同步既有主线，不声明新增验收通过，不推送。若实时远端 SHA 变化，重新评估。
5. 删除确认不再使用的本地 `feat/order-payment`、`feat/order-refund`、`fix/payment-error-mapping` 前，再做祖先、唯一提交、上游及 Worktree 检查，只使用安全删除；若检查拒绝，不强制删除。本地 product 暂保留。
6. 远端分支暂保留。GitLab 恢复只读访问后，另行列明准确 SHA、MR/协作用途和删除清单获得批准，再删除。远端 `feat/refund-jobs` 当前缓存等于 master，仍不能与有 6 个独有提交的本地同名分支混为一谈。
7. 前端 6 个提交先留在功能分支完成业务 E2E；Outbox 混合修改先完成独立验收，再按依赖拆分到独立功能分支。优先保留提交历史，通过验收后合入 master，不建议对共享旧分支做 Rebase 或批量 Cherry-pick。
8. monitoring 保留，后续独立评审监控清单、实验清单与竞态演示测试；本次不擅自丢弃或移入稳定主线。

### 风险与取舍

- 推荐渐进整理：先保全、改名及同步已存在的主线，再删除明确无用的本地分支；比直接将整个 refund-jobs 合入 master 更易隔离待验收代码。
- master 的远程身份不等于全部业务已验收；当前仅有部分任务验收记录。不得称已运行新一轮稳定性测试。
- 工作区修改混杂，迁移文件与 atlas.sum 需一起保留；自动 stash、reset、clean、强制切换可能漏掉未跟踪内容或破坏暂存状态，本方案不采用。
- GitHub/GitLab 使用方式和主远程尚未确认；不可默认将两个远程互相覆盖。GitLab host key 与 product CI 用途是远端清理前置条件。

### 待确认与审批

- [x] 人工批准备份、当前本地分支改名、仅快进本地 master，以及删除上述 3 个本地历史分支。审批来源：用户在说明渐进整理范围后回复“小范围整理一下”。
- 备份位置需确认或执行时给出明确本机目录；创建的保全引用和 bundle 在人工确认前保留。
- GitLab 是否为主远程、GitHub 是否为镜像？请提供 GitLab 可信主机指纹/公钥以恢复核查。
- product 暂保留；如要退役，需另行批准 CI 用途迁移。
- 本轮不包含远端删除、任何推送、业务合并、代码提交或混合工作区拆分。

## 3. 任务（Tasks）

| 任务 | 完成条件 | 验证方式 |
| --- | --- | --- |
| T1 本地及 GitHub 只读盘点 | [x] 核对祖先、独有提交、Worktree、工作区、GitHub 实时 SHA | status、branch、log、merge-base、rev-list、cherry、worktree、ls-remote |
| T2 GitLab 实时核查 | [ ] 可信 host key 配置完成且实时 refs 已复核 | 严格校验下 ls-remote，对比缓存 SHA |
| T3 审批与保全 | [x] 获批准，bundle/文件/index 备份通过完整性核验；未进行实际恢复演练 | bundle verify、309 个文件哈希、index 哈希及状态清单 |
| T4 本地调整 | [x] 当前分支改名，master 仅快进，原修改完整保留 | 前后 refs、HEAD、index、工作区哈希均已核对 |
| T5 本地清理 | [x] 仅删除批准且复核安全的 3 个本地历史分支 | 祖先及唯一 Worktree 复查，branch -d 成功 |
| T6 后续验收及远端整理 | [ ] 另行批准后执行；未验收功能继续隔离 | 指定提交测试与 Race、业务验收、实时 refs、协作用途复核 |

## 4. 验证记录

- 已执行 status --short --branch、branch -avv、log --graph --oneline --decorate --all、worktree list --porcelain、remote -v。
- 已执行每个本地/缓存远程分支相对 master 与 gitlab/master 的 rev-list --left-right --count，及 merge-base --is-ancestor；两条有独有提交的分支执行 cherry -v 与提交清单检查。
- GitHub ls-remote --heads：成功，3 个分支 SHA 与缓存一致。GitLab：严格主机校验失败，未绕过。
- fsck --connectivity-only --no-reflogs：报告历史 dangling 对象；不清理对象。
- fsck --connectivity-only --no-reflogs --no-dangling：退出码 0，无连通性错误；不代表未提交文件已备份或已完成业务验收。
- 本轮只读 Git 规划，不运行业务测试或 Race Detector，未新增“通过验收”的结论。

## 5. 交付记录

### 小范围实施结果（2026-11-27）

- 执行前重查发现 `docs/tasks/README.md`、TASK-007、TASK-008 等额外用户修改，按最新工作区一并保护，未覆盖。
- 本地备份目录：`tmp/git-cleanup-20261127-014804/`（被 tmp 忽略规则覆盖，不进入版本库）。包含 repository.bundle、309 个已跟踪/未忽略的未跟踪文件、manifest.json、原始 index、staged.patch、unstaged.patch、refs/status/worktrees 清单。忽略文件未复制，本次未执行任何触及这些文件的操作。bundle verify 通过，备份文件与原文件 SHA256 核对通过，未进行实际恢复演练。
- 保全标签：`backup/git-cleanup-20261127-014804` 指向 `01b7f38`。
- 本地 `feat/refund-jobs` 改名为 `feat/frontend-console`，HEAD 保持 `01b7f38`，清除继承的旧 refund-jobs upstream，尚未设置新 upstream。
- 本地 master 经祖先验证，使用带旧 SHA 校验的 update-ref 从 `cb9d0fc` 快进到 `1ada394`；未切换工作区，未将前端提交或 Outbox 修改带入 master。
- `git branch -d` 成功删除本地 feat/order-payment、feat/order-refund、fix/payment-error-mapping；product 和 feat/k8s-monitoring 保留。远端分支全部保留。
- `tmp/git-cleanup-backup.ps1`、`tmp/git-cleanup-execute.ps1` 为本次本机辅助脚本，均位于忽略目录。未创建业务提交，未执行 Push、Fetch、Merge、Rebase、stash、reset、clean、gc 或 Worktree 移除。
- 分支操作后，309 个原文件哈希、原始 index 哈希、完整 porcelain 状态均与备份前一致；随后仅更新本任务交付记录。
- 未执行业务测试或 Race：本次仅调整本地引用，无业务实现变化；不声明稳定版本获得新的验收结论。
- 本次保留混合工作区，分支改名不代表完成前端与 Outbox 隔离。T2、T6 未完成，不将其标为通过。后续拆分需独立处理任务依赖及用户修改，未经批准不自动提交。

## 6. 第二轮整理建议（待批准）

### 最新事实

- 当前本地 feat/frontend-console 为 b657c09，远端该分支为 b737fe8。master 仍为 1ada394。
- master 之后有 6 个前端提交、TASK-007 的 b737fe8，以及公共任务文档 b657c09。后两项沿用当前分支提交，文件范围虽然独立，但任务分支隔离未完成。
- GitLab 流水线 #80（b737fe8）实时查询为 success，unit #159 和 integration #160 均 success。该结果针对混合分支基线；抽取到 master 基线后需重新跑 CI，不能直接沿用。
- 当前唯一 Worktree 占用 feat/frontend-console，仍有 Outbox、Agent 规范及前端部署等未提交修改，原有两个前端 Agent 文档也有暂存内容。

### 推荐执行范围

1. 重新备份最新 refs、工作区和 index，保留当前分支与已推送历史，不强推、Rebase 或删除引用。
2. 从 master=1ada394 创建 fix/coupon-grant-atomicity，在隔离 Worktree 中只抽取 b737fe8 的 TASK-007 改动；检查它在主线基线上的编译、测试及依赖。使用新分支保留原提交，原工作区不切换、不 stash。
3. 从 master 创建 docs/task-records，抽取 b657c09 的文档内容，处理任务索引与前端文档的基线差异，检查提交后树中的本地链接完整。TASK-007 文档已在 fix 分支，公共索引的相关链接需按分支依赖组织或随后集成，不能只核对混合工作区。
4. feat/frontend-console 暂时保留现有历史，前端 6 个提交的边界已确定。TASK-007 后续经独立分支 CI 验证并合入主线后，再同步前端分支；不为了立即净化名称改写共享历史。
5. Outbox 未提交修改仍保留当前工作区，后续专门隔离到 feat/order-timeout-outbox；此次不擅自提交、验收或合并它们。
6. product 与 monitoring 保留。远端旧分支清理及 master 合并不纳入本轮默认操作，按明确批准范围执行。

### 风险与审批

- TASK-007 验收针对混合工作区，抽取后缺少 Outbox 改动是基线差异，需独立 CI 证明，不直接推入 master。
- b657c09 文档依赖先前前端文档及 TASK-007，不能无检查地逐提交搬运。
- [x] 人工批准新建隔离分支/Worktree、选择性迁移上述提交，并推送新分支运行 CI。2026-11-27 用户回复「行，就这样整理吧」；master 合并及远端删除另行批准。
- 本轮截至此记录仅只读核查和更新本任务方案，未实施上述分支迁移。


### 第二轮实施记录

- 已重新备份至原仓库 tmp/git-cleanup-20261127-112231，bundle verify 及 309 个文件与 index 哈希检查通过。
- 管理工具无法识别已存在基线，改用 Git 原生 worktree add，在原仓库忽略目录 tmp 下创建 task007-isolated 和 task-docs-isolated。
- fix/coupon-grant-atomicity 从 master=1ada394 提取 b737fe8，形成 6c1bf63，仅含 3 个 TASK-007 文件；原提交和前端分支均保留。
- docs/task-records 从同一 master 提取公共文档，并包含前端设计/任务和 TASK-007 文档副本，保证链接完整，不包含业务实现。本文为本次整理的进度记录。
- GitLab 实时 refs 复查完成，通过 HTTPS 校验证书连接，无需绕过 SSH 主机校验。原 Worktree 未切换、不 stash、不清理。master、product、monitoring 及远端历史分支均未改动。
- 两条独立分支准备推送运行 CI；结果以对应 SHA 的流水线为准，本记录不提前标记 CI 通过。
