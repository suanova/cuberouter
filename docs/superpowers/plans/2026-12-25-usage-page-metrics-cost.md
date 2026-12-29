# 用量页请求口径、费用展示与折扣还原 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 用量页请求/成功/失败数自洽（`请求数 = 成功数 + 失败数`）、消耗分布总计与用量表实际费用一致、费用固定两位小数并新增原始费用/折扣率列，同时修正组织失败任务 quota 不清零的 bug。

**Architecture:** 以 `logs.outcome` + `logs.discount_ratio`（tasks/midjourneys 同步落 `discount_ratio`）为结构化口径，写路径在最终结果显式落值，历史数据由外部 SQL 回填；聚合层继续走现有 SQL GROUP BY（日志）与 Go 聚合（任务/MJ），前端只做展示与格式化。

**Tech Stack:** Go (Gin/GORM, SQLite/MySQL/PostgreSQL + ClickHouse log branch), React 19 + TypeScript + Base UI + Tailwind, i18next, Bun, PostgreSQL（cn/com 生产）。

**Spec:** `docs/superpowers/specs/2026-12-25-usage-page-metrics-cost-design.md`

## Global Constraints

- 所有 JSON 序列化/反序列化必须走 `common.Marshal`/`common.Unmarshal`/`common.MapToJsonStr` 等包装函数，不得直接调用 `encoding/json`（类型除外）。
- 数据库改动必须同时兼容 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6；迁移需 fresh + upgrade 两次启动幂等；不得在启动时做数据回填（外部 SQL 执行）。
- 计费计算不动；禁止用 `int(float)` 等裸转换处理 quota；新转权/归一化用 `common.NormalizeDiscountRatio`。
- 新建源码文件必须带 AGPL 头（`Copyright (C) 2023-2026 QuantumNous` 后紧跟 `Copyright (C) 2026 CubeRouter`）；修改旧文件不加头。
- 前端文本全部走 `useTranslation()`，locale 文件扁平 JSON，英文源串为 key；新增文案同步 en/zh/zh-TW（`bun run i18n:sync` 检查）。
- 用量页费用固定两位小数（`¥12.00`、`¥0.01`、`¥0.00`，tokens 模式保留原回退）；日志详情页继续用 `formatLogQuota`；导出 Excel 的金额格式与列集合不动。
- `type=8`（`LogTypeUsageFailure`）是内部核算行，不进入现有日志列表/详情/导出/日志统计。
- 2026-10-08 前历史、老适配器、违规罚金/auto 池/分组倍率不在范围；`outcome=''` 的旧 consume 文本行按旧语义视为成功。
- 提交规范：每个 Task 结束提交一次；只 `git add` 本 Task 涉及文件，不用 `git add -A`；`.requirements/` 下文档按仓库约定保持本地文件（如需提交按既有做法）。

## Review Focus

- 同一行混多个折扣率（cn 12 月有 29 行）：原始费用必须按笔 `SUM(quota / discount_ratio)` 求和，折扣率用加权 `可折扣实付 / 原价`，不能拿聚合 quota 除以单值。
- 渠道测试日志（com 自动健康检查 5 分钟一次）：不能按 `token_id=0` 排除（playground 日志也是 0）；只排除 `token_id=0 AND token_name='模型测试' AND content='模型测试'` 或新 `usage_source='test'`。
- 重试与错误日志：同一 `request_id` 多条 error 日志或重试后成功（有 consume）不能重复计失败；`AbnormalStreamSettled` 已有 failed consume 时不得再写失败记录；任务已落库/MJ 已落行后不得再写失败记录。
- 回填窗口与滚动发布：`outcome=''` 旧行不能消失；回填后重跑幂等；error 回填不能把新 `type=8` 同 request_id 的 type=5 行再标 failed。
- 组织计费失败任务：退款后 `tasks.quota` 必须清零（含 `billing_context.exact_quota`）；MJ 同理；失败任务费用恒按 0，Key 费用列与用量页一致。

---

### Task 1: Schema 与模型常量（outcome / discount_ratio）

**Files:**
- Modify: `model/log.go`（`Log` struct、`LogType*`、`LogUsageSource*`）
- Modify: `model/task.go`（`Task` struct）
- Modify: `model/midjourney.go`（`Midjourney` struct）
- Create: `common/discount.go` + `common/discount_test.go`
- Create: `model/usage_outcome_migration_test.go`

**Interfaces:**
- Produces:
  - `model.LogTypeUsageFailure = 8`、`model.LogUsageSourceTest = "test"`、`model.UsageOutcomeSuccess = "success"`、`model.UsageOutcomeFailed = "failed"`
  - `Log.Outcome string`（varchar(16) default `''`）、`Log.DiscountRatio float64`（default 0）
  - `Task.DiscountRatio float64`（default 0）、`Midjourney.DiscountRatio float64`（default 0）
  - `common.NormalizeDiscountRatio(ratio float64) float64`：NaN / `<=0` / `>1` 返回 1，否则原样（保留 4 位小数折扣如 0.8575）

- [ ] **Step 1: 写失败测试**
  - `common/discount_test.go` 用 testify 表驱动断言：`NormalizeDiscountRatio(0.8575)==0.8575`、`NormalizeDiscountRatio(0)==1`、`NormalizeDiscountRatio(-0.1)==1`、`NormalizeDiscountRatio(1.2)==1`、`NormalizeDiscountRatio(math.NaN())==1`、`NormalizeDiscountRatio(1)==1`。
  - `model/usage_outcome_migration_test.go`：用 `newBillingTestDB(t)`（或现有三库测试 helper）AutoMigrate `Log`/`Task`/`Midjourney`，断言 `HasColumn` 新列存在，并在二次 AutoMigrate 后仍成功（幂等）；旧行读出的 `DiscountRatio==0`、`Outcome==""`。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./common/ -run TestNormalizeDiscountRatio -v` 与 `go test ./model/ -run TestUsageOutcomeColumns -v`；Expected: 编译/断言失败。
- [ ] **Step 3: 实现字段与 helper**
  - 按 Interfaces 增加常量（不要改变已有 `LogType*` 数值 0-7）、struct 字段与 gorm tag（`Outcome` `gorm:"type:varchar(16);default:''"`；`DiscountRatio` `gorm:"default:0"`；注意默认 0 是“未设置/待回填”，不要设 1）。
  - 新增 `common/discount.go`（带双 copyright 头）实现 `NormalizeDiscountRatio`。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./common/ ./model/ -run 'TestNormalizeDiscountRatio|TestUsageOutcomeColumns' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add model/log.go model/task.go model/midjourney.go common/discount.go common/discount_test.go model/usage_outcome_migration_test.go
  git commit -m "feat(usage): add outcome and discount ratio columns"
  ```

---

### Task 2: 文本/音频/WSS consume 日志写 outcome + discount_ratio

**Files:**
- Modify: `model/log.go`（`RecordConsumeLogParams`、`RecordConsumeLog`）
- Modify: `service/text_quota.go`（`PostTextConsumeQuota`）
- Modify: `service/quota.go`（`PostAudioConsumeQuota`、`PostWssConsumeQuota`）
- Create: `service/usage_outcome.go` + `service/usage_outcome_test.go`

**Interfaces:**
- Consumes: Task 1 的 `model.UsageOutcome*`、`common.NormalizeDiscountRatio`
- Produces:
  - `RecordConsumeLogParams.Outcome string`、`RecordConsumeLogParams.DiscountRatio float64`，写入 `Log.Outcome` / `Log.DiscountRatio`（`RecordConsumeLog` 内归一化 ratio：`common.NormalizeDiscountRatio`）
  - `service.ConsumeOutcome(settleFailed, abnormalSettled, hasBillableUsage bool) string`（返回 failed/success；`reject_reason` 不影响结果 = success）

- [ ] **Step 1: 写失败测试**（`service/usage_outcome_test.go`）
  - 纯函数表测试：`ConsumeOutcome(true,false,true)==model.UsageOutcomeFailed`、`ConsumeOutcome(false,true,true)==failed`、`ConsumeOutcome(false,false,false)==failed`、`ConsumeOutcome(false,false,true)==success`。
  - 使用现有 quota 测试 DB helper（参考 `service/text_quota_test.go`、`service/text_quota_model_discount_test.go`）跑 `PostTextConsumeQuota`：
    1. 正常成功 + `UserModelDiscount=0.8575`：日志 `Outcome='success'`、`DiscountRatio=0.8575`、`quota` 按折扣；
    2. `AbnormalStreamSettled=true`：`Outcome='failed'`、`other` 含 `stream_status.partial_settled=true`；
    3. `!hasBillableUsage()`（零 token）：`Outcome='failed'`、`quota=0`、content 含「上游没有返回计费信息」；
    4. `SettleBilling` 失败（参考现有 settle 失败测试注入）：`Outcome='failed'`、`other` 含 `settle_failed=true`、content 含「结算失败」；
    5. `adminRejectReason` 非空：`Outcome='success'`。
  - 对 `PostAudioConsumeQuota` / `PostWssConsumeQuota` 至少各加一条零 token 用例：`Outcome='failed'`、`content` 含 `（可能是上游超时）`；加一条 settle 失败用例断言 `other.settle_failed=true` 文案。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./service/ -run 'TestConsumeOutcome|TestPost.*Outcome' -v`；Expected: FAIL。
- [ ] **Step 3: 实现**
  - `service/usage_outcome.go` 实现 `ConsumeOutcome` 与校验 `discount_ratio` 取值来源 `relayInfo.PriceData.GroupRatioInfo.UserModelDiscount`（默认 1）。
  - `service/text_quota.go`：`PostTextConsumeQuota` 计算 `settleErr` 后设置 params `Outcome`、`DiscountRatio`；`hasBillableUsage` 用 `summary.hasBillableUsage()`，`usage == nil` 视为无计费；`adminRejectReason` 不影响 outcome。
  - `service/quota.go`：`PostAudioConsumeQuota`、`PostWssConsumeQuota` 增加与文本一致的 settle 失败标记/文案（`other["settle_failed"]=true`、content 追加「结算失败」），并设置 `Outcome`（`totalTokens==0` 或 settle 失败 → failed，否则 success）与 `DiscountRatio`。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./service/ -run 'TestConsumeOutcome|TestPost.*Outcome' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add model/log.go service/text_quota.go service/quota.go service/usage_outcome.go service/usage_outcome_test.go
  git commit -m "feat(usage): record outcome and discount ratio on consume logs"
  ```

---

### Task 3: 上游尝试标记、最终失败记录、渠道测试来源、任务/MJ 折扣率落库

**Files:**
- Modify: `constant/context_key.go`
- Modify: `relay/channel/api_request.go`
- Modify: `service/midjourney.go`（`DoMidjourneyHttpRequest` 设置 upstream attempted）
- Modify: `model/log.go`（`RecordUsageFailureLog`）
- Modify: `controller/relay.go`（`Relay`、`RelayTask`、`RelayMidjourney`；任务创建写 `DiscountRatio`）
- Modify: `controller/channel-test.go`
- Modify: `relay/mjproxy_handler.go`（MJ task persisted 标记；两处 MJ 行写入 `DiscountRatio`）
- Create: `model/usage_failure_log_test.go`、`controller/relay_usage_failure_test.go`

**Interfaces:**
- Produces:
  - context keys：`constant.ContextKeyUpstreamAttempted`、`constant.ContextKeyTaskPersisted`、`constant.ContextKeyMidjourneyTaskPersisted`
  - `model.RecordUsageFailureLog(c *gin.Context, userId int, params RecordConsumeLogParams)`：写 `type=LogTypeUsageFailure`、`usage_source=text`、`outcome=failed`、`quota=0`、prompt/completion/cache tokens=0、`discount_ratio` 归一化、完整 scope/归属/model/token 字段；受 `common.LogConsumeEnabled` 门控（与 consume 日志一致），**不受** `ERROR_LOG_ENABLED` 门控；不写 `data_export`。
  - 任务提交落库 `Task.DiscountRatio = common.NormalizeDiscountRatio(relayInfo.PriceData.GroupRatioInfo.UserModelDiscount)`；MJ `RelaySwapFace`/`RelayMidjourneySubmit` 两处建行时 `Midjourney.DiscountRatio = common.NormalizeDiscountRatio(priceData.GroupRatioInfo.UserModelDiscount)`。

- [ ] **Step 1: 写失败测试**
  - `model/usage_failure_log_test.go`：断言 `RecordUsageFailureLog` 写入的行字段（type=8、usage_source=text、outcome=failed、quota=0、scope 保留组织/责任人、`LogConsumeEnabled=false` 时不写）。
  - `controller/relay_usage_failure_test.go`：
    1. 预扣前失败/未发出上游请求（`ContextKeyUpstreamAttempted` 未设置）不写失败记录；
    2. `upstreamAttempted=true` + 最终失败写 1 条 type=8；
    3. `relayInfo.AbnormalStreamSettled=true` 不写（consume 已 failed）；
    4. 任务提交 `durable=false` 写 1 条、`ContextKeyTaskPersisted=true` 不写；
    5. MJ submit/swap-face `upstreamAttempted && !midjourneyPersisted` 写，fetch/notify 模式不写；
    6. 任务提交落库行的 `DiscountRatio` 取 `UserModelDiscount`（含 0.8575 / 未折扣 1）；MJ 行同样（可用现有 MJ submit/swap-face 测试 fixture 或抽取 helper 验证）。
    用最小构造的 gin.Context + `RelayConsumeLogParams` 或抽出的纯 hook helper 测试，避免真实上游调用。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./model/ -run TestRecordUsageFailureLog -v && go test ./controller/ -run TestRecordUsageFailure -v`；Expected: FAIL。
- [ ] **Step 3: 实现**
  - `relay/channel/api_request.go`：`doRequest` 在调用 `relayClient.Do(req)` 前执行 `common.SetContextKey(c, constant.ContextKeyUpstreamAttempted, true)`（nil 安全）；`service/midjourney.go` 的 `DoMidjourneyHttpRequest` 同样设置。
  - `controller/relay.go`：抽 `recordRelayUsageFailure(c, relayInfo, ...)`（model/token/group 从 context 或 relayInfo 取）；`Relay` 在 retry 循环结束后 `newAPIError != nil && upstreamAttempted && !(relayInfo != nil && relayInfo.AbnormalStreamSettled)` 时调用一次。
  - `executeTaskSubmissionWith` 在 `model.InitTask` 后设置 `task.DiscountRatio = common.NormalizeDiscountRatio(relayInfo.PriceData.GroupRatioInfo.UserModelDiscount)`；在 `task.InsertWithContext` 成功后设置 `ContextKeyTaskPersisted=true`；`RelayTask` 的 `taskErr != nil` 分支若 `upstreamAttempted && !taskPersisted` 调 `recordRelayUsageFailure`。
  - `RelayMidjourney`：仅 `RelayModeSwapFace` 或默认 submit 分支、`mjErr != nil && upstreamAttempted && !midjourneyPersisted` 时写失败记录；`relay/mjproxy_handler.go` 两处 `midjourneyTask.Insert()` 成功后设置标记；两处建行时按 Interfaces 设置 `DiscountRatio`。
  - `controller/channel-test.go`：`RecordConsumeLog` 参数加 `UsageSource: model.LogUsageSourceTest`。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./model/ -run TestRecordUsageFailureLog -v && go test ./controller/ -run 'TestRecordUsageFailure|TestRelay|TestMidjourney' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add constant/context_key.go relay/channel/api_request.go service/midjourney.go model/log.go controller/relay.go controller/channel-test.go relay/mjproxy_handler.go model/usage_failure_log_test.go controller/relay_usage_failure_test.go
  git commit -m "feat(usage): record final failed requests, task discounts and channel test source"
  ```

---

### Task 4: 日志聚合 SQL（outcome / 原价 / 渠道测试排除 / 旧行兼容）

**Files:**
- Modify: `model/usage_self_log.go`、`model/usage_organization_log.go`（如存在则同改；实际函数在 `model/usage_organization.go`）
- Modify: `model/usage_site_log.go`
- Modify: `model/usage_self_log.go` 中 `applyUsageLogRowConditions`（被 token summary 共用）
- Tests: `model/usage_self_log_test.go`、`model/usage_organization_test.go`

**Interfaces:**
- Produces（`SelfUsageLogRow` 新增字段）：
  - `SuccessCount int`、`FailureCount int`、`OriginalQuota float64`、`DiscountableQuota int`（`RequestCount = SuccessCount + FailureCount` 保留供旧调用）
- 聚合规则（SQL 别名与字段名一致）：
  - 纳入 `usage_source IN ('text','fee')` 且：`type IN (2,6)` 或 `(type IN (5,8) AND outcome='failed')`；排除 `model_name='swap_face'`、`model_name LIKE 'mj!_%'`、legacy task 标记（保持现有）。
  - 排除渠道测试：`NOT (logs.token_id = 0 AND logs.token_name = '模型测试' AND logs.content = '模型测试')`（新 `usage_source='test'` 已被 source 过滤）。
  - `success_count = SUM(CASE WHEN usage_source='text' AND type=2 AND (outcome='' OR outcome='success') THEN 1 ELSE 0 END)`
  - `failure_count = SUM(CASE WHEN usage_source='text' AND outcome='failed' AND type IN (2,5,8) THEN 1 ELSE 0 END)`
  - `request_count = success_count + failure_count`
  - `discountable_quota = SUM(CASE WHEN usage_source='text' AND type=2 AND COALESCE(other,'') NOT LIKE '%"settle_failed":true%' THEN quota ELSE 0 END)`
  - `original_quota = SUM(CASE WHEN usage_source='text' AND type=2 AND COALESCE(other,'') NOT LIKE '%"settle_failed":true%' THEN quota * 1.0 / (CASE WHEN discount_ratio > 0 THEN discount_ratio ELSE 1 END) ELSE 0 END)`
  - `quota = SUM(CASE WHEN type=2 AND usage_source='text' AND COALESCE(other,'') LIKE '%"settle_failed":true%' THEN 0 WHEN type=2 THEN quota WHEN type=6 THEN -quota ELSE 0 END)`（fee 行计入花费；失败记录 quota=0）
  - tokens/cache 求和维持仅 `type=2`（fee 行 token 为 0；保持现有条件）。

- [ ] **Step 1: 写失败测试**（扩展 `model/usage_self_log_test.go` / `usage_organization_test.go`，沿用其 SQLite fixture）
  用例：
  1. consume 正常（ratio 1、ratio 0.8）+ failed consume（partial_settled）+ error-only 失败（type=5 outcome=failed）+ type=8 failed + fee 行 + refund 行 + 渠道测试行（token_id=0, token_name/content='模型测试'）→ 断言 `SuccessCount/FailureCount/RequestCount/Quota/DiscountableQuota/OriginalQuota` 精确值；渠道测试被排除；fee 进 quota 不进 original/discountable。
  2. `outcome=''` 旧 consume 行按 success 计。
  3. 同 request_id 的 type=5 outcome='' 不计数，outcome='failed' 计 1 条失败且 quota=0。
  4. `discount_ratio=0` 按 1 还原；`discount_ratio=0.8575` 原价为 `quota/0.8575`；`settle_failed` 行 quota/original 均 0。
  5. 保留现有 `TestSelfUsageLogRowsNetsRefundsAndExcludesTaskAndMJ` 语义并更新期望（按新字段）。
  6. 补充 `TestSelfUsageLogRowsConfiguredDatabases` 在同包覆盖 SQLite/MySQL/PG（沿用现有环境变量测试模式）。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./model/ -run 'TestSelfUsageLogRows|TestGetOrganizationUsageLogRows' -v`；Expected: FAIL。
- [ ] **Step 3: 实现**
  - `applyUsageLogRowConditions` 增加 type/outcome 与渠道测试排除；确认 `applyTokenUsageSummaryLogRowConditions` 共用后 Key 费用查询也自动排除渠道测试、失败记录 quota 0 自然无影响。
  - 在 `model/usage_self_log.go` 提取共享 SELECT 聚合表达式函数/常量（供 self/org/site 三处复用，避免漂移），更新三个 `Get*UsageLogRowsByBucket` 的 SELECT/GROUP BY（group key 不变）。
  - 处理 SQLite `float` 除法返回小数：使用 `quota * 1.0 / ...`，在 SQLite/MySQL/PG 验证（ClickHouse 分支如命中需核对语法/测试）。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./model/ -run 'TestSelfUsageLogRows|TestGetOrganizationUsageLogRows' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add model/usage_self_log.go model/usage_site_log.go model/usage_organization.go model/usage_self_log_test.go model/usage_organization_test.go
  git commit -m "feat(usage): aggregate request outcome and original cost from logs"
  ```

---

### Task 5: 任务/MJ 终态聚合、Key 费用列同步、DTO 与图表恒等式

**Files:**
- Modify: `model/usage_self_async.go`
- Modify: `model/usage_token_summary.go`（Key 费用列）
- Modify: `service/usage_self.go`、`service/usage_site.go`、`service/organization_usage.go`
- Modify: `dto/usage_self.go`、`dto/usage_site.go`
- Tests: `model/usage_self_async_test.go`、`model/usage_token_summary_test.go`、`service/usage_self_test.go`、`service/usage_site_test.go`、`controller/organization_usage_test.go`

**Interfaces:**
- `SelfUsageAsyncRow` 新增 `OriginalQuota float64`；`usageRow` 新增 `SuccessCount/FailureCount/OriginalQuota/DiscountableQuota`。
- `dto.SelfUsageRow` 新增 `OriginalQuota float64 \`json:"original_quota"\``、`DiscountRate float64 \`json:"discount_rate"\``；`DiscountRate = DiscountableQuota / OriginalQuota`（OriginalQuota>0 时，否则 0；无折扣时为 1，前端显示 `—`）。
- 任务聚合：`getUsageTaskRowsByBucket` 只取 `status IN ('SUCCESS','FAILURE')`；`aggregateUsageTasksInto`：`RequestCount++`、SUCCESS `SuccessCount++` 且 `Quota += task.Quota`、`DiscountableQuota += task.Quota`、`OriginalQuota += task.Quota / ratio`；FAILURE `FailureCount++` 且费用/原价 0（不再加 task.Quota）。`discount_ratio` 取 `COALESCE(NULLIF(discount_ratio,0),?1)`。
- MJ 聚合：`aggregateUsageJourneysInto` 用 `midjourneyUsageStatusBucket`，非终态（success=false && failure=false）整行跳过；SUCCESS 同上计 quota/original；失败集费用 0；取 `discount_ratio` 列（<=0 按 1）。
- Key 费用列：`SumTokenTaskUsageQuota` 改为 `SUM(CASE WHEN status='SUCCESS' THEN quota ELSE 0 END)` 且 `WHERE status='SUCCESS'`；`SumTokenMidjourneyUsageQuota` 只聚合 SUCCESS 状态；日志部分沿用 Task 4 的共享条件；保证与用量页实际费用一致。
- `service.mergeSelfUsageRows`：日志行使用 `item.SuccessCount/item.FailureCount/item.OriginalQuota/item.DiscountableQuota`（不再 `SuccessCount += RequestCount`）；任务/MJ 行同步累加；`sumSelfUsageTotals` 仍累加 Request/Success/Failure/quota/tokens。
- `buildSelfUsageChartPoints` 不改公式（只聚合 `row.Quota`）。

- [ ] **Step 1: 写失败测试**
  - `model/usage_self_async_test.go` 扩展：任务 SUCCESS/FAILURE/IN_PROGRESS/NOT_START + discount_ratio 0.6/0/1；断言只终态进入，请求=成功+失败，FAILURE quota 0、原价按 quota/ratio、in-progress 不出现在任何计数。MJ 同理（SUCCESS/FAILURE/CANCELED/IN_PROGRESS/空状态）。
  - `model/usage_token_summary_test.go` 扩展：in-progress 任务、FAILURE 任务（quota 保留）、渠道测试日志、fee 日志不计/计入规则——Key 费用与用量页实际费用一致（只 SUCCESS 任务 quota、MJ SUCCESS、日志净额含 fee、排除渠道测试、settle_failed 0）。
  - `service/usage_self_test.go`：merge 后行 `RequestCount==SuccessCount+FailureCount`；`OriginalQuota/DiscountRate`（单折扣、混折扣加权、无折扣、失败 0）；`sum(charts.quota)==totals.quota`（按天 + 单日小时）；更新现有 fixture 新字段。
  - `service/usage_site_test.go`、`controller/organization_usage_test.go` 同步断言恒等式与图表总计。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./model/ ./service/ ./controller/ -run 'Usage|Chart' -v`（聚焦相关测试）；Expected: FAIL。
- [ ] **Step 3: 实现** 按 Interfaces 修改聚合、DTO、merge 与转换函数（`toSelfUsageDTO`/`toSiteUsageDTO`/org 复用）。检查 `dto.SelfUsageTotals` 不变。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./model/ ./service/ ./controller/ -run 'Usage|Chart' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add model/usage_self_async.go model/usage_token_summary.go service/usage_self.go service/usage_site.go service/organization_usage.go dto/usage_self.go dto/usage_site.go model/usage_self_async_test.go model/usage_token_summary_test.go service/usage_self_test.go service/usage_site_test.go controller/organization_usage_test.go
  git commit -m "feat(usage): self-consistent counts, original cost and chart invariant"
  ```

---

### Task 6: 组织失败任务/MJ 退款清 quota bug 修复

**Files:**
- Modify: `service/task_billing.go`（`RefundTaskQuota`）
- Modify: `service/midjourney.go`（`RefundMidjourneyQuota`）
- Tests: `service/organization_async_billing_test.go`、`service/midjourney_test.go`（或新增 `service/organization_refund_quota_test.go`）

**Interfaces:**
- `RefundTaskQuota` 行为变化：组织退款成功后（`handled && err==nil`）也清 `task.Quota=0`、`billing_context.ExactQuota=""` 并 `UpdateQuotaAndPrivateData()`；仍不写 refund 日志、不动个人/令牌；`UpdateQuotaAndPrivateData` 失败时记录 `logger.LogError`（与个人路径一致）。
- `RefundMidjourneyQuota`：组织退款成功后执行 `task.Quota=0` + `UpdateBillingState()`（失败记 LogError），再返回 true。

- [ ] **Step 1: 写失败测试**
  - `TestOrganizationTaskRefundReturnsQuotaToOrganizationAndToken` 增加：重新读库 `storedTask.Quota==0`、`billing_context.ExactQuota==""`（若原 fixture 设了）；第二轮调用 `RefundTaskQuota` 幂等返回 true 不再写额外账本记录。
  - session 版测试同样断言 task.Quota 清零且账本仍为 pre_consume + refund 两条。
  - 新增 MJ 组织退款测试：调用 `RefundMidjourneyQuota` 后 `task.Quota==0`（并持久化）、组织账本/个人侧不变。
- [ ] **Step 2: 运行测试确认失败**
  Run: `go test ./service/ -run 'TestOrganizationTask.*Refund|TestRefundMidjourney.*Organization' -v`；Expected: FAIL。
- [ ] **Step 3: 实现** 抽共享清理 helper 或调整分支顺序，确保组织/个人两条路径最终都执行清理（仅个人路径写 refund 日志、退钱包/令牌/用量）。
- [ ] **Step 4: 运行测试确认通过**
  Run: `go test ./service/ -run 'TestRefund|TestOrganizationTask' -v`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add service/task_billing.go service/midjourney.go service/organization_async_billing_test.go service/midjourney_test.go
  git commit -m "fix(billing): clear task and midjourney quota after org refund"
  ```

---

### Task 7: 前端格式化、类型与表格列

**Files:**
- Create: `web/src/features/usage/lib/format.ts`（+ `__tests__/format.test.ts`）
- Modify: `web/src/features/usage/types.ts`
- Modify: `web/src/features/usage/lib/usage-row.ts`
- Modify: `web/src/features/usage/components/usage-columns.tsx`、`usage-table.tsx`
- Modify: `web/src/features/usage/lib/usage-export.ts`（仅沿用 helper，不改金额格式/列）
- Tests: `usage-columns.test.tsx`、`usage-table.test.tsx`、`usage-row` 相关测试、`usage-export.test.ts`、`usage-page.test.tsx` fixture
- i18n: `web/src/i18n/locales/*.json`

**Interfaces:**
- `formatUsageCost(quota: number): string`：currency/custom 模式固定两位小数（复用 `formatQuotaToCents` 语义）；`meta.kind==='tokens'` 回退 `formatLogQuota(quota)`。
- `formatDiscountRate(rate: number): string`：`rate<=0 || rate>=1` 返回 `—`；否则 `rate*100` 保留最多 2 位小数去尾零 + `%`（0.8575→`85.75%`、0.85→`85%`）。
- `SelfUsageRow` TS 类型加 `original_quota: number`、`discount_rate: number`。
- `usageSuccessValue(row)` 改为直接返回 `row.success_count`；`usageFailureValue` 返回 `row.failure_count`。

- [ ] **Step 1: 写失败测试**
  - `format.test.ts`：currency 模式断言固定两位（用 mock/已有 currency store 测试写法）：`500000→¥7.30`（汇率 7.3 时）、`500→¥0.01`、`0→¥0.00`、`<半分→¥0.00`；`formatDiscountRate(0.8575)=='85.75%'`、`0.85=='85%'`、`1=='—'`、`0=='—'`、`0.9=='90%'`。
  - `usage-columns.test.tsx`：三列（Original Cost / Discount Rate / Actual Cost）渲染；成功/失败无兜底（row request=3 success=2 failure=1 显示 2/1；failure=0 且 request=2 success=2 显示 2/—）。
  - `usage-table.test.tsx`：底部合计 Cost 两位小数格式化。
  - `usage-export.test.ts`：更新「无失败时成功=请求数」旧断言为新口径（导出金额格式仍 `#,##0.0000` 且列不变）。
  - 更新所有 usage fixture 补齐 `original_quota`/`discount_rate`。
- [ ] **Step 2: 运行测试确认失败**
  Run: `cd web && bun run test src/features/usage`；Expected: FAIL。
- [ ] **Step 3: 实现**
  - 新增 `format.ts`（带双 copyright 头）；更新 `usage-row.ts`、`types.ts`、`usage-columns.tsx`（原 Cost 列改为 Actual Cost 并加 Original Cost/Discount Rate；i18n keys `Original Cost`、`Discount Rate`、`Actual Cost`）、`usage-table.tsx` 用 `formatUsageCost`；导出金额 `MONEY_FORMAT` 保持 `#,##0.0000`，列不变。
  - 更新 en/zh/zh-TW 等 locale（`bun run i18n:sync` 检查）。
- [ ] **Step 4: 运行测试确认通过**
  Run: `cd web && bun run test src/features/usage`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add web/src/features/usage web/src/i18n
  git commit -m "feat(web): usage cost columns, discount rate and two-decimal formatting"
  ```

---

### Task 8: 前端概览卡、图表总计与整体页面

**Files:**
- Modify: `web/src/features/usage/components/usage-overview.tsx`、`usage-organization-card.tsx`、`usage-charts.tsx`
- Tests: `usage-overview.test.tsx`、`usage-charts.test.tsx`、`usage-page.test.tsx`、`organization-usage-section.test.tsx`

**Interfaces:**
- Consumes: `formatUsageCost`（Task 7）
- `UsageCharts` 传 `formatQuota={formatUsageCost}`；概览卡与组织卡 Cost 用 `formatUsageCost`；表格底部合计已由 Task 7 改。

- [ ] **Step 1: 写失败测试**
  - `usage-overview.test.tsx` / `organization` fixture：概览卡费用固定两位（`¥12.00`）。
  - `usage-charts.test.tsx`：传递 `formatQuota` 被调用/渲染 Total 使用两位格式；补一条测试保证图表数据点合计（`sum(quota)`）与表格总计输入一致（mock 同一 selfData：图表 points 与 totals 同源生成，断言 Total 文本 == 表格合计文本）。
  - `usage-page.test.tsx`：整体渲染 fixture 通过新字段/新列。
- [ ] **Step 2: 运行测试确认失败**
  Run: `cd web && bun run test src/features/usage src/features/organization`；Expected: FAIL。
- [ ] **Step 3: 实现** 修改组件格式化调用，修复类型/测试 fixture 与断言。
- [ ] **Step 4: 运行测试确认通过**
  Run: `cd web && bun run test src/features/usage src/features/organization`；Expected: PASS。
- [ ] **Step 5: Commit**
  ```bash
  git add web/src/features/usage web/src/features/organization
  git commit -m "feat(web): unify usage overview and chart total formatting"
  ```

---

### Task 9: 历史回填 SQL Runbook 与校验查询

**Files:**
- Create: `.requirements/todo/20261225-usage-metrics-backfill.md`（工作区运维 runbook，含 SQL 与验收；仓库约定 `.requirements/` 不入库，如需随 PR 可放 `docs/superpowers/plans/` 附件，按现有习惯）

**Interfaces:**
- 参数：`@rollout_cutoff_ts`（全部节点升级完成后、回填开始前的 Unix 秒）、`@outcome_start=2026-10-08 00:00 +08`、`@dec_start=2026-12-01 00:00 +08`、`@dec_cutoff` 当前部署/回填时间。
- 回填 SQL（PG 主版本；附 SQLite/MySQL 说明）：
  1. `logs` outcome consume：`type=2 AND usage_source='text' AND created_at BETWEEN @outcome_start AND @rollout_cutoff_ts AND outcome=''`；failed 条件 `other LIKE '%"partial_settled":true%' OR other LIKE '%"settle_failed":true%' OR content LIKE '%上游没有返回计费信息%' OR content LIKE '%上游无计费信息%' OR content LIKE '%（可能是上游超时）%'`；其余 success；渠道测试行按最终实现（可标 excluded 或留空，但必须被排除条件命中）。
  2. `logs` outcome error-only：`type=5 AND created_at BETWEEN @outcome_start AND @rollout_cutoff_ts AND outcome='' AND request_id <> ''`；对每个 `request_id`，只有同时满足以下条件才选 `MIN(id)` 标 `outcome='failed'` 并置 `usage_source='text'`：不存在同 `request_id` 且 `outcome IN ('success','failed')` 的任意行；不存在同 `request_id` 的 text consume 行（`type=2 AND usage_source='text'`，含 `outcome=''`）；不存在同 `request_id` 的 task/MJ 非 fee 计费行（`type IN (2,6) AND usage_source IN ('task','mj')`）；不存在同 `request_id` 的 `tasks`/`midjourneys` 行。历史 `mj_*`/`swap_face` error-only 行可能已被 Go 回填为 `usage_source='mj'`，不改回 `text` 会被聚合排除；重跑幂等。
  3. `logs.discount_ratio`（>= @dec_start 且 < @rollout_cutoff_ts）：`type=2 AND usage_source='text' AND discount_ratio <= 0` → `COALESCE(NULLIF(NULLIF(other::jsonb->>'group_ratio', '')::numeric, 0), 1)`（PG 中 `->>` 返回 text，必须先转 numeric 再 `NULLIF(...,0)`/`COALESCE(...,1)`）。
  4. `tasks.discount_ratio`（>= @dec_start）：`discount_ratio <= 0` → `COALESCE(NULLIF(NULLIF(private_data->'billing_context'->>'user_model_discount', '')::numeric, 0), 1)`（缺失/0 → 1）。
  5. `tasks.quota` 组织失败清理：`status='FAILURE' AND billing_account_type='organization' AND quota > 0 AND submit_time/created_at >= @dec_start AND < @rollout_cutoff_ts` → `quota=0`，并清 `private_data->'billing_context'->>'exact_quota'`（如存在；PG `jsonb_set`/移除键）。
  6. `midjourneys`：12 月无数据；如需，按 `request_id` 关联 MJ 计费日志补 `discount_ratio`，失败行 quota 清零规则同 tasks。
- 验收查询：12 月 `logs` outcome 分布、error-with-consume 去重、重试后已有 `tasks`/`midjourneys` 行的 error-only 请求不额外标 failed、渠道测试排除、`tasks` 失败 quota=0、每行 `request=success+failure` 抽样校验。

- [ ] **Step 1: 写 runbook 文件**：包含备份命令（`CREATE TABLE ..._backup_20261225 AS SELECT ...` 或 pg_dump）、幂等执行顺序、回滚 SQL、上线后验证查询。
- [ ] **Step 2: 在本地测试库验证 SQL 语法与幂等**（SQLite 用 sqlite3 或 Go 测试 fixture 模拟转化；若有本地 PG 则用 psql 实测；记录结果）。Expected: 第二次执行影响 0 行，抽样计数符合预期。
- [ ] **Step 3: Commit**（若 runbook 在 `.requirements/` 被忽略则无需 commit；确认 `git status` 不包含它）
  ```bash
  git add docs/superpowers/specs/2026-12-25-usage-page-metrics-cost-design.md
  git commit -m "docs(usage): add usage page metrics and cost design"
  ```

---

### Task 10: 全量验证与三库矩阵

**Files:** 无新增代码；执行验证。

- [ ] **Step 1: 聚焦测试**
  - `GOWORK=off go test ./model/ ./service/ ./controller/ ./router/ -count=1`
  - `cd web && bun run test src/features/usage src/features/organization && bun run typecheck`（或项目实际脚本名，查看 `web/package.json`）
- [ ] **Step 2: 三库验证**：按 `AGENTS.md` 用真实 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6 跑 affected model 测试（沿用 `model/*_test.go` 中 configured database 的 DSN 环境变量/本地实例）；验证 fresh + upgrade 二次 AutoMigrate 幂等、new columns、聚合 SQL 结果一致；记录 exact DB versions/commands/results。
- [ ] **Step 3: CI 等价全量 Go 测试（bash 包一层）**
  ```bash
  bash -c 'root_module=$(GOWORK=off go list -m); root_packages=$(GOWORK=off go list -e ./... | grep -vxF "$root_module"); GOWORK=off go test -race -count=1 $root_packages'
  ```
  （如受 WSL 127.0.0.1:1 超时影响，按内存 runbook 处理并如实记录。）
- [ ] **Step 4: relaykit 独立验证**：`cd relaykit && GOWORK=off go test -race -count=1 ./... && GOWORK=off go build ./...`
- [ ] **Step 5: 前端检查**：`cd web && bun run lint`（或项目脚本）与 `bun run build`（若耗时/既有问题则记录）；确认 `bun run copyright` 不跑全仓（新文件手动带头）。
- [ ] **Step 6: 最终提交（如仍有未提交变更）** + 准备 PR summary（含数据库验证矩阵与回填说明）。

---

## Execution Handoff

Plan complete and saved to `docs/superpowers/plans/2026-12-25-usage-page-metrics-cost.md`（待用户 review 后按选择的执行方式开始）。
