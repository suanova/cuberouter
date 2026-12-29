# 用量页请求口径、费用展示与折扣还原 — 设计文档

日期：2026-12-25
状态：已确认（2026-12-25）

## 1. 目标与范围

修正个人/组织/「全部」用量页的统计与展示，使页面数字自洽、可解释：

1. 文本模型调用失败进入统计；请求数、成功数、失败数满足恒等式 `请求数 = 成功数 + 失败数`；
2. 消耗分布（Quota Distribution）的「Total」与用量表的实际费用一致；
3. 用量页费用统一固定两位小数；新增原始费用 / 折扣率 / 实际费用三列；
4. 修正组织计费失败任务/MJ 退款后 `task.Quota` 不清零的 bug；
5. 历史数据（outcome 自 2026-10-08，折扣率自 2026-12-01）通过外部 SQL 一次性回填。

### 非目标 / 范围外

- 导出 Excel 的金额精度与列增强（独立 TODO：`.requirements/todo/20261225-usage-export-enhancement.md`，本次只被动跟随成功/失败列）；
- 钱包金额显示对齐固定两位（TODO：`.requirements/todo/20261225-wallet-precision-alignment.md`）；
- 2026-10-08 之前的异常回推、不走 `StreamScannerHandler` 的旧适配器（ollama/coze/tencent/zhipu 等）；
- 违规罚金、auto 池跨分组重试、分组倍率概念（已确认生产未使用 / 计划废弃）；
- 日志详情页保持现有高精度（`formatLogQuota`）不变；成员结算视图不变。

### 反目标

- 不复用 `type=2` 消费日志行记录“失败且 quota=0”的请求（会污染消费日志/对账语义）；
- 不依赖 `ERROR_LOG_ENABLED` 开关来决定用量统计是否完整；
- 不通过前端兜底（如无失败时把成功显示成请求数）掩盖后端口径不一致；
- 不改变实际扣费逻辑（除修正失败退款后清 quota 的 bug 外，计费计算不动）。

## 2. 现状与问题（已核实）

- 文本行聚合只读 `logs` 的 consume/refund（`usage_source IN (text, fee)`），且 `mergeSelfUsageRows` 对所有 consume 行 `SuccessCount += RequestCount`；错误日志（`type=5`）不参与 → 文本失败完全不进统计。
- 流式异常部分结算（`partial_settled`）、上游无计费信息、结算失败（`settle_failed`）也写 consume 日志，被一律算成成功。
- 任务/MJ 的 `RequestCount` 包含非终态行（`NOT_START/SUBMITTED/QUEUED/IN_PROGRESS/空`），`Success/Failed` 只取成功/失败状态 → `请求数 ≠ 成功 + 失败`（示例：15,296 / 15,227 / 36，差 33 为在途/未知）。
- 渠道测试（`controller/channel-test.go:511`）写 `usage_source=text`、`token_name=content='模型测试'` 的 consume 日志，混入测试者/root 个人用量的请求与花费。
- 组织计费失败任务退款走组织账本后提前返回（`service/task_billing.go:243-252`），跳过了 `task.Quota = 0` / `exact_quota` 清理；MJ `RefundMidjourneyQuota` 同样。用量页直接 `SUM(task.quota)`，故障组织任务仍显示花费。
- 用量页费用用 `formatLogQuota`（≥1 最多 4 位、<1 最多 6 位、去尾零），与钱包/普遍金额展示不一致。
- 无原始费用/折扣还原字段；`tasks` 仅在 `private_data.billing_context` 里有倍率，`midjourneys` 行无倍率。

### 生产核实（2026-12-25，cn / com 只读查询）

| 项 | cn | com |
|---|---|---|
| `ERROR_LOG_ENABLED` | true | true |
| 独立日志库 | 无 | 无 |
| `GroupRatio` / `GroupGroupRatio` | 全 1 / 空 | 全 1 / 无 |
| tokens auto / 跨组重试 / auto_groups | 0 | 0 |
| 违规罚金（options/12 月 fee 日志） | 无 / 0 | 无 / 0 |
| Midjourneys 总行数 | 0 | 0 |
| 自动渠道测试 | 未开启（手工测试 13 条） | 开启 5 分钟一次（12 月 5,191 条） |
| `RetryTimes` | 未配置（0） | 1 |
| 12 月文本 consume 日志 | ~68 万 | 54,095 |
| `partial_settled` | 2,134 | 1,111 |
| 无计费信息文案 | 411 | 262 |
| `settle_failed` | 0 | 0 |
| `reject_reason` | 4 | 0 |
| 12 月 error 日志（总数/去重 request_id/同 request_id 有 consume） | 9,192 / 9,192 / 1,693 | 1,152 / 1,151 / 1,115 |
| 12 月任务（成功；失败有 quota） | 166,397；组织失败 27 条 quota=2,917,736（≈¥42.60），个人失败 1,757 条 quota=0 | 3 条全成功 |
| 折扣分布 | 日志 0.4~0.9（18 用户有折扣，29 个用量行混折扣率）；任务 0.6/0.5/1 | 无折扣 |
| playground `token_id=0` 日志 | 73 条（真实请求，保留） | 8 条 |

结论：分组倍率确为 1，折扣即 `other.group_ratio`/`user_model_discount` 与 `billing_context` 折扣；auto/罚金/MJ 可忽略；com 自动渠道测试与重试去重必须处理；不能按 `token_id=0` 排除渠道测试（playground 也是 0）。

## 3. 请求口径

### 3.1 计入请求

**用户通过 API Key 发起的一次模型调用 = 1 条 request**，按网关 `request_id` 计一次；重试多渠道不重复计：

- 同步模型调用（chat / responses / messages / gemini / embeddings / rerank / images / 音频 / 实时 WSS 等）：成功、失败都计；
- 异步任务（`tasks`）与 Midjourney（`midjourneys`）：每条终态任务计 1 条；
- 终态之前（`NOT_START / SUBMITTED / QUEUED / IN_PROGRESS / 空状态`）不计入（方案 A），终态后按提交时间桶出现；
- 提交失败未落任务表但已发出上游调用（有最终失败记录）计 1 条 failed。

### 3.2 恒等式

每行、每日、每接口总计均满足 `request_count = success_count + failure_count`。

### 3.3 结果归类

| 场景 | outcome | 费用（实际） | 原始 | 折扣率 |
|---|---|---|---|---|
| 正常文本/同步成功 consume | success | quota | quota / discount_ratio | 配置折扣（行加权） |
| 流式异常部分结算 consume | failed | 已结算 quota（含 0） | quota / discount_ratio | 正常显示 |
| 无计费信息 / 上游超时 consume | failed | 0 | 0 | — |
| 结算失败 `settle_failed` | failed | 0（虽日志有 quota） | 0 | — |
| `reject_reason`（拒答/内容过滤） | success | 正常计费 | 正常 | 正常 |
| 只有 error log、无 consume 的失败 | failed | 0 | 0 | — |
| `tasks` SUCCESS（含差额结算后终值） | success | 最终 quota | quota / discount_ratio | 正常 |
| `tasks` FAILURE | failed | 0 | 0 | — |
| `midjourneys` SUCCESS | success | 最终 quota | quota / discount_ratio | 正常 |
| `midjourneys` 失败集合 | failed | 0 | 0 | — |

### 3.4 不计入

- **渠道测试 / 自动健康检查**：整行排除（请求、token、花费）。识别：历史按 `token_id=0 AND token_name='模型测试' AND content='模型测试'`（或 `content='模型测试'` + token 名），新写入使用专用 `usage_source='test'`（新增常量）。**不得仅按 `token_id=0` 排除**（playground 日志也是 0，属真实调用）。
- **违规罚金**：`usage_source='fee'` 只计花费，不计请求（现状保持）。
- **refund 日志**：只冲减花费，不计请求；`usage_source=task/mj` 的行继续排除出文本行。
- **预扣前的本地拒绝**（鉴权、参数校验、敏感词、余额不足、限流、无可用渠道）：不进用量（无上游调用）。
- **非终态任务/MJ**：不进统计。

### 3.5 最终失败记录

- **触发条件（“已发出上游调用”）**：在共享出站请求入口（`relay/channel/api_request.go` 的 `DoRequest/doRequest`，覆盖同步/任务/MJ；旧自建 adaptor 不在范围）打一个请求级标记 `upstreamAttempted`。只有该标记为真、且最终结果失败的请求才写失败记录：
  - 有渠道选中但尚未发出上游请求就失败的过程（参数转换失败、tiered 准备失败、读 body 失败、选渠道失败、预扣失败、或上游请求发出前客户端取消）**不写**；
  - 上游请求已发出后失败（含上游错误、超时、断连、上游返回后客户端取消、提交后本地落库/结算失败）**写**。
- **新写路径**：请求最终出口检查 `upstreamAttempted && final failure && 无 consume 日志`（`AbnormalStreamSettled` 的失败已写 consume，不重复写），写一条专用失败记录，**不依赖 `ERROR_LOG_ENABLED`**：不复用 `type=2` 消费行；新增日志类型 `LogTypeUsageFailure`（暂定值 8，`usage_source='text'`，`outcome='failed'`，quota=0、tokens=0，带完整作用域/归属/model/token 字段）。
  - 覆盖的出口：`controller.Relay`（同步/流式/多格式最终错误出口，覆盖 WSS）、`executeTaskSubmissionWith`（任务提交最终失败，仅当**未落库** `durable=false`；已落库的任务由 tasks 表终态统计）、`RelayMidjourney`（MJ 提交/swap-face 最终错误，仅当未创建 `midjourneys` 记录）。重试只按最终结果写一条。
  - 错误诊断日志（`type=5`）保持原逻辑不动。
- **可见性**：`LogTypeUsageFailure` 是内部核算行，**不进入**现有使用日志列表/详情/导出/日志统计（列表查询始终排除 type=8，即使显式传 `type=8` 也不返回；错误日志页仍只看 type=5）。后续如需在日志页展示，另行设计。
- 历史上仅有 error log 的失败：外部 SQL 按 `request_id` 去重后给其中一条 `type=5` 行标 `outcome='failed'`；用量聚合同样纳入这类行（只计请求与失败，无 token/quota）。

## 4. 费用与展示

### 4.1 三列定义（表格）

- **实际费用**：当前口径的折后实扣（原「费用」列改名）：文本 consume − refund 净额；任务/MJ 最终 quota（失败为 0）；fee 仍计入花费。
- **原始费用**：模型刊例价 = `quota / discount_ratio`（按笔还原后求和；分组倍率已废弃，折扣率即用户×模型折扣，无折扣为 1）。
- **折扣率**：`实际 / 原始 × 100%`，最多两位小数、去尾零（`85%`、`85.75%`）；无折扣（=1）显示 `—`；同一行混合折扣率时显示加权值（按原价/实付加权计算）。内部折扣支持 4 位小数（如 0.8575）。
- 行级原始费用必须**按笔**计算：日志按 `SUM(quota / discount_ratio)`，任务/MJ 单行 `quota / discount_ratio`；不能拿行聚合 quota 除以某个单一倍率（生产存在混折扣行）。
- fee 行的原始/折扣显示 `—`，实际费用按现状计 quota。

### 4.2 精度与范围

- 用量页相关金额统一**固定两位小数**（`¥12.00`、`¥0.01`、`¥0.00`）：用量表三列、底部合计（实际费用）、个人/组织概览卡 Cost、消耗分布图的 Total 与 tooltip。tokens 显示模式保留原回退。
- 日志详情页继续使用 `formatLogQuota` 高精度；导出 Excel 金额不动（下一个 PR）。
- 舍入：折扣率与原始费用按显示计算，保证行内可解释；合计按原始值求和后取两位（接受与可见行相加 1~2 分差）；<¥0.005 显示 `¥0.00`。

### 4.3 图表恒等式（硬约束）

- 消耗分布 `Total` = 用量表「实际费用」：两者必须来自同一份过滤后的用量行（`buildSelfUsageChartPoints` 对 `filtered` / 单日小时重聚合的同口径行），只聚合实际费用 `quota`，不混入原始费用；使用同一两位小数格式化。
- 后端测试断言：self 与 site 两个接口、按天与单日小时两种粒度下 `sum(charts.quota) == totals.quota`；前端断言图表 Total 文本与表格底部合计一致。

### 4.4 组织失败任务 bug 修复

- `RefundTaskQuota` 组织分支退款成功后同样执行清理：`task.Quota = 0`、`billing_context.ExactQuota` 清空并持久化（不写 refund 日志、不动个人钱包/订阅/令牌、保留组织账本 refund 记录）；`RefundMidjourneyQuota` 同理。
- 回归测试：组织退款成功后 `task.Quota == 0`，组织账本记录不变，个人侧不变。
- 聚合侧兜底：`tasks`/`midjourneys` 的 FAILURE 行费用恒为 0（不依赖存量数据已清零）。
- 历史清理：12 月 cn 27 条组织失败任务通过外部 SQL 清 `tasks.quota`（及 `exact_quota` 若存在）；账本保持权威。
- Key 费用列：因其读 `tasks.quota` 且 spec 声明与用量页一致，数据清零 + 聚合口径统一后自然一致，无需特判。

## 5. 数据结构与写入

### 5.1 新列

| 表 | 列 | 类型/默认 | 说明 |
|---|---|---|---|
| `logs` | `outcome` | varchar(16) default `''` | `success` / `failed`；非用量/未回填为空 |
| `logs` | `discount_ratio` | float/decimal **默认 0（未设置）** | 有效用户×模型折扣率；写入时显式写 1 或折扣值（>0）；读路径 `<=0` 视为 1 |
| `tasks` | `discount_ratio` | 同上（默认 0） | 折扣率快照，新写入显式落值 |
| `midjourneys` | `discount_ratio` | 同上（默认 0） | 折扣率快照（两边当前 0 行，保留代码路径） |

- **默认值必须是 0 而不是 1**：升级旧行得到 0，表示“未设置/待回填”，回填条件用 `discount_ratio <= 0` 才能选中旧行；新写入显式写正值（无折扣也写 1），回填过的行不会再次被选中。读路径统一 `<=0 → 1`。
- 迁移需覆盖 SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6 三库，并覆盖独立日志库/ClickHouse 分支（当前生产均为共享 PG）。

### 5.2 写入点

- **文本/音频/WSS consume 日志**（`PostTextConsumeQuota`、`PostAudioConsumeQuota`、`PostWssConsumeQuota`）：
  - `discount_ratio` = `PriceData.GroupRatioInfo.UserModelDiscount`（归一化：`<=0` 或 `>1` 按 1，其余原样，含 4 位小数如 0.8575）；
  - `outcome`：`SettleBilling` 失败、`AbnormalStreamSettled`、无计费信息（`usage == nil`、`!hasBillableUsage()` 或 totalTokens==0 分支）→ `failed`；其余（含 `reject_reason`）→ `success`；
  - `PostAudioConsumeQuota` / `PostWssConsumeQuota` 也补齐 `other.settle_failed=true` 与中性「结算失败」文案（与文本路径一致），并在该分支 outcome=failed、费用按 0；
  - 所有路径都不依赖 `ERROR_LOG_ENABLED`（消费日志仍受 `LogConsumeEnabled` 约束，沿用既有已知限制）。
- **最终失败记录**（§3.5）：在最终错误出口写 `LogTypeUsageFailure`；`AbnormalStreamSettled` 已有 failed consume 时不写；重试仅按最终结果写一条。
- **渠道测试**：`controller/channel-test.go` 写日志时设 `usage_source='test'`。
- **tasks**：提交时写 `discount_ratio`（来自 BillingContext 的用户折扣，默认 1）；差额结算/退款不改 ratio（原价随最终 quota 动态算）。
- **midjourneys**：提交/swap-face 写 `discount_ratio`（来自 PriceData 用户折扣，默认 1）。
- **fee 日志**：`usage_source='fee'`，不计请求；可写 `discount_ratio` 但不用于原始列显示（显示 `—`）。
- **refund 日志**：保持现状（`usage_source=task/mj`，被文本聚合排除）；如将来出现 text refund，按现有净额规则处理（当前两站无）。

### 5.3 聚合与 DTO

- `logs` 聚合（`service/usage_self.go`、`usage_site.go`、`usage_organization.go` 共用的条件）：
  - 纳入：`usage_source='text'` 且 `type=2` consume（含 `outcome=''` 的未回填/旧行）或 `outcome='failed'` 的失败记录（`type=8` 新行 / 历史 `type=5` 行）；`outcome='success'` 的 type=2 行；**旧/未回填 consume 行（`outcome=''`）按旧语义视为 success**，保证 10-08 前历史与滚动发布/回填窗口内数据不消失（10-08 前文本失败仍按旧规则缺失，属范围外）；`outcome=''` 的 error 行不计入；
  - 排除渠道测试（历史 `token_id=0 AND token_name='模型测试' AND content='模型测试'`；新 `usage_source='test'` 已自然排除）；`type=8` 不进入日志列表/导出/日志统计，只进用量聚合；
  - `request_count` = success + failed 行数；`success_count` = success 行数；`failure_count` = failed 行数；
  - 实际费用 `quota`：文本 consume 正常/部分结算保留（`settle_failed` 行按 0）+ fee − refund；失败记录/fee 规则如上；
  - 原始费用：只对 `usage_source='text'` 的有效计费 consume 行按笔求和 `quota / discount_ratio`（`discount_ratio<=0` 按 1；`settle_failed` 行、失败零费用行、fee 行不贡献）；**fee 行不进入原价/折扣率分子分母**，避免混 fee 的行出现 >100% 折扣率；纯 fee 行原始/折扣显示 `—`；
  - 行折扣率 = 参与原价计算的实际费用合计 / 原价合计（原价合计为 0 时为无数据 → `—`）；失败零费用行不进入分母，部分结算 failed 行正常参与；
  - token 求和仅来自 type=2 consume；错误/失败记录 tokens=0。
- 任务/MJ 聚合（`model/usage_self_async.go`）：
  - 只加载终态行：tasks `status IN ('SUCCESS','FAILURE')`；MJ `SUCCESS` 或失败状态集合；其余不进入任何计数/费用；
  - 费用只计 SUCCESS 的 quota（FAILURE 恒 0）；原始费用 = SUCCESS quota / discount_ratio；
  - 折扣率行加权 = 总实付 / 总原价（无折/原价 0 → 展示 `—`）。
- DTO（`dto/usage_self.go`、`dto/usage_site.go`）：
  - `SelfUsageRow` 增加 `original_quota`（数值，可为小数 quota）与 `discount_rate`（0~1，0 表示无数据）；
  - `SelfUsageTotals` 不强制加原始/折扣（底部合计只显示实际费用），若后续需要再加；
  - 排序/合并键不变（行仍按日期/类型/账单归属/成员/Key/模型聚合；混折扣行用加权折扣率）。
- 前端：
  - `usage-columns.tsx`：原 Cost 列改为「实际费用」，新增「原始费用」「折扣率」；金额用新的固定两位小数格式化；
  - `usage-row.ts`：删除 `usageSuccessValue` 的兜底，直接返回 `success_count`；`usageFailureValue` 返回 `failure_count`；
  - `usage-table.tsx` 底部合计、`usage-overview.tsx`/`usage-organization-card.tsx` 概览卡、`usage-charts.tsx`（Total/tooltip）统一两位小数格式化；
  - i18n 新增列名/格式文案（en/zh/zh-TW 等按项目流程 `bun run i18n:sync`）；
  - 导出 `usage-export.ts` 仅成功/失败 helper 跟随，金额与列集合不动。

## 6. 历史回填（外部 SQL，幂等）

- 执行时机：全部节点升级完成后（保证新写入与新列就绪）；执行前备份相关表或快照，准备回滚 SQL。
- **outcome（2026-10-08 起至部署前 cutoff）**：
  - `type=2 AND usage_source='text'`：`other LIKE '%"partial_settled":true%'` 或 `LIKE '%"settle_failed":true%'` 或 `content LIKE '%上游没有返回计费信息%'` / `'%上游无计费信息%'` / `'%（可能是上游超时）%'`（覆盖文本/音频/WSS 的零 token 分支）→ `failed`；其余 → `success`（`reject_reason` 按 success；渠道测试行可标 `excluded` 或保持不计入，按最终实现统一）。
  - error 失败：在 `created_at BETWEEN outcome_start AND rollout_cutoff_ts`（`outcome_start` 起至 `rollout_cutoff_ts`，含端点；`rollout_cutoff_ts` 在全部节点升级完成后、回填开始前捕获）范围内，对每个非空 `request_id`：若不存在同 `request_id` 且 `outcome IN ('success','failed')` 的任意行（包括新写 `type=8` 失败记录与 consume 行）、不存在同 `request_id` 的任意 text consume 行（`type=2 AND usage_source='text'`，含 `outcome=''`）、不存在同 `request_id` 的 task/MJ 非 fee 计费行（`type IN (2,6) AND usage_source IN ('task','mj')`）且不存在同 `request_id` 的 `tasks`/`midjourneys` 行，取一条 `type=5` 行（如 MIN(id)）标 `failed`，同时把 `usage_source` 置为 `'text'`（历史 `mj_*`/`swap_face` error-only 行可能已被 Go 回填标为 `mj`，不改回 `text` 会被用量聚合排除；已有 tasks/midjourneys 行或计费行的请求已由上述排除条件跳过）；多条重试只标一条；已有结果（consume/task/MJ 计费行或任务/MJ 表行）的 error 行不标。`rollout_cutoff_ts` 防止回填把新部署后已带 outcome 的请求再标一次，重复执行幂等。
  - 限制：WSS/音频历史 `SettleBilling` 失败没有标记（新写入会补 `settle_failed`），历史无法区分，按现状成功处理。
- **discount_ratio（2026-12-01 起）**：
  - logs：text consume 取 `other->>'group_ratio'`（已验证与用户折扣一致；PG 需先 `NULLIF(...,'')::numeric` 再 `NULLIF(...,0)`/`COALESCE(...,1)`；缺失/0 按 1）；条件 `discount_ratio <= 0`（新列默认 0，新写入已显式落正值，回填过的行不再命中）；
  - tasks：取 `private_data->'billing_context'->>'user_model_discount'`（12 月 100% 有 BillingContext；缺失/0 按 1，PG 同样先转 numeric 再 `NULLIF(...,0)`/`COALESCE(...,1)`）；条件 `discount_ratio <= 0`；
  - midjourneys：12 月无数据；如有则从 MJ 计费日志按 `request_id` 关联 `group_ratio`。
  - 12-01 之前不补（已对账；新列默认 0 读路径按 1，旧区间原始费用退化为=实际，符合范围）。
- **组织失败任务清理**：cn 12 月 27 条（quota 2,917,736 ≈¥42.60）把 `tasks.quota` 置 0；若存在 `billing_context.exact_quota` 同步清空。
- 幂等：`WHERE outcome=''` / `discount_ratio<=0` 条件；执行后跑校验查询（§7）。

## 7. 验收与测试

- 后端单元测试（SQLite/MySQL/PG 三库覆盖聚合与迁移，含 fresh + upgrade 两次启动幂等）：
  - outcome/成功/失败计数与 `request = success + failed` 恒等式（文本、任务、MJ、渠道测试排除、fee/refund）；
  - 原始费用/折扣率（单折扣、混折扣加权、无折扣、失败/退款 0 行、settle_failed 不计费）；
  - 任务/MJ 非终态排除、FAILURE 费用 0；
  - 组织任务/MJ 退款后 quota 清零 + 账本记录不变；
  - `sum(charts.quota) == totals.quota`（self/site、天/小时）；
  - 历史回填 SQL 的等价测试或 migration 验证（含新 type=8 行不会让 error 回填重复标 failed、WSS/音频超时文案归 failed）；
  - 兼容性：`outcome=''` 的旧 consume 行按 success 显示；`discount_ratio<=0` 按 1；`type=8` 不出现在日志列表/导出/日志统计；
  - 失败记录出口：仅 `upstreamAttempted` 为真的最终失败写一条（同步/任务/MJ），`durable=true` 任务与已落 MJ 行不重复写。
- 前端测试：三列展示、两位小数格式化（固定补零）、折扣率 `85%`/`85.75%`/`—`、移除兜底后的成功/失败显示、图表 Total 与表底一致、导出金额格式未变。
- 上线后校验（cn/com）：
  - 12 月页面 `请求数=成功数+失败数`（全行/合计）；
  - 消耗分布 Total == 表格实际费用；
  - 12 月预期变化：cn 渠道测试 13 条移除、组织失败任务 -¥42.60；com 渠道测试 5,191 条移除（约-¥0.54）；文本 partial/no-billing/error-only 从成功/缺失转入失败（cn ~1 万 / com ~1.4 千量级）；余额不变。

## 8. 上线顺序与回滚

1. 后端上线（含 schema 新列 + 新写入路径 + 聚合/前端接口；注意混合版本期间旧节点写入的 outcome 为空/默认 ratio，最终回填覆盖）；
2. 确认所有节点就绪后执行外部 SQL 回填（outcome / discount_ratio / 组织失败任务清理），幂等可重跑；
3. 前端上线（三列/两位小数/图表总格式）；
4. 验收上述恒等式；回滚：前端可回退，后端新列向后兼容；回填 SQL 备份可恢复（或按 `outcome` 空值/回填前快照回滚）。

## 9. 方案取舍（备选）

- 非终态任务：A 只计终态（选中） / B 加「进行中」列（`请求=成功+失败+进行中`，UI 改动大） / C 维持现状（不自洽）。
- 结果存储：显式新列（选中，SQL 可聚合、跨库稳定、O(1) 查询） vs 查询时解析 `other` JSON（跨四方言、慢、混合倍率无法单值聚合）。
- 原始费用存储：`discount_ratio` 列（选中，任务差额/退款后原价动态推导） vs `original_quota` 列（需随 quota 调整同步维护、整数取整误差）。
- 组织失败任务：修退款根因（选中，清 quota） vs 仅在用量页做特判（Key 费用列需同步、治标）。
- 历史回填：外部 SQL（选中，沿用 #255 流程） vs Go 程序（多一套代码）。

## 10. 相关 TODO

- 钱包金额显示对齐固定两位：`.requirements/todo/20261225-wallet-precision-alignment.md`
- 导出 Excel 精度与列增强：`.requirements/todo/20261225-usage-export-enhancement.md`
