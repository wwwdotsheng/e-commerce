# 开发任务

开发前在任务消息中指定当前任务文件。根据[任务模板](TEMPLATE.md)记录本次 Plan、Tasks 和验证结果，并在同一文件更新进度。业务规则与验收条件见[需求规格索引](../requirements/README.md)，长期设计约束见 `docs/design/`。

## 当前规划

- [TASK-010 预期 GORM 未找到记录日志降噪](active/TASK-010-ci-gorm-log-noise.md)。测试专用日志调整已实现，本地回归通过；完整集成/Race 待验证。

- [TASK-009 GitLab CI 日志与测试报告优化](active/TASK-009-ci-test-reporting.md)。已推送 a7175e2，CI #85 的 unit/integration 全部通过，日志和 JUnit 凭据检查通过；未合入 master，真实失败 Job 上传待独立验证。
- [TASK-007 修复发券失败后模板库存未回滚](active/TASK-007-coupon-grant-atomicity.md)。已完成，测试验收 PASS，人工最终验收通过（2026-11-27），待归档决定；旧版 1 项预期失败，修复版定向测试 2 项通过，此前普通与 Race 各 20 项通过；每人限领并发不在范围内。
- [TASK-008 修复商品搜索回查结果缺失时切片越界](active/TASK-008-product-search-result-bounds.md)。P1，待回归测试及修复。
- [TASK-003 复现订单提交成功但超时消息发送失败](active/TASK-003-order-timeout-publish-failure.md)。当前任务，待 Tester Agent 复现。
- [TASK-005 Vue 3 电商管理后台前端](active/TASK-005-frontend-console.md)。实现完成，已构建并部署测试 Kubernetes；`npm run typecheck`/`build` 通过；真实后端业务 E2E 待验收；未修改后端代码。
- [TASK-006 Git 分支整理](active/TASK-006-git-branch-cleanup.md)。已完成批准的小范围本地整理；后续功能隔离及远端清理尚未执行。

## 后续任务

- [TASK-002 支付宝沙箱支付与原路退款](TASK-002-alipay-sandbox.md)。暂缓接入。
- [商家同意退款操作](../requirements/order-refund.md#商家同意退款)。确定审批范围、权限和状态流转后，再建立独立任务。

## 历史任务

- [TASK-004 Outbox 与订单超时关单](archive/TASK-004-order-timeout-outbox.md)。已完成，独立测试及人工最终验收通过（2026-11-27）；专项普通及 Race 各 23 项通过，相关集成 Race 回归 63 项通过，包 Race 与 go vet 通过。已归档（2026-11-27）。
- [TASK-001 站内钱包订单退款原路退回](active/TASK-001-wallet-refund.md)，已完成，待归档决定。

已完成且经人工确认保留的任务归档到 `docs/tasks/archive/`。任务文件保留原有验收记录和交付结果。
