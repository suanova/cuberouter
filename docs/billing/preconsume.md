# CubeRouter 预扣费机制

## 预付费准入与结算

普通付费请求在发送前预留额度。即使钱包余额很高或使用无限额 API Key，也要检查资金来源。钱包、有限额订阅和有限额 Key 均不得透支。组织账本继续同时检查组织、成员和 Key 的额度。计费偏好和订阅允许的钱包回退规则保持不变。

例如账户可用 100 元，20 笔并发请求各需预留 20 元。前五笔都尚未结算时，第六笔就会被拒绝。若其中一笔实际只用 11 元，结算后释放 9 元。

### 预算和上游参数

- 按量文本生成在缺省输出上限时使用环境变量 `PREPAID_DEFAULT_MAX_OUTPUT_TOKENS`，默认 8192。管理员可配置正整数，建议按模型能力设置。初步估价和最终预留使用同一个默认上限，客户端明确指定的输出上限优先。显式的零、冲突上限和超出校验范围的值会被拒绝。网关不缩减用户明确传入的上限来迁就余额。
- OpenAI Chat 和 Completions、Responses、Claude Messages、Gemini 生成请求均使用每个候选的输出上限。预留时按候选总输出计价。按量计费仍估算输入，即使关闭可选的 Token 统计。表达式计费复用编译结果，按用量变量的上界计算。时间、请求规则和用量阶梯取各分支中最高的一项，即使当前估价为零也会检查其他分支。支持非负常量、加乘、正数常量除法、`tier`、`min`、`max`、`ceil`、`floor` 和非负操作数的 `abs`。减法、以用量为分母、直接用请求参数作为价格等无法安全估算的表达式会被拒绝。
- Responses 中配置了单价的内置工具需要 `max_tool_calls`，按最高单价和总次数预留。Claude 搜索需要正整数 `max_uses`。Alpha Search 和搜索预览按现有单次附加费预留。Gemini 的一次生成可能触发多次搜索，当前请求协议缺少可执行的次数上限。配置了额外费用的 Google Search 和 Google Search Retrieval 会在发送前被拒绝。若模型基础单价为零，仍需覆盖有单独价格的工具。自定义工具的调用次数不受 `max_tool_calls` 约束，网关会拒绝配置了按次收费的自定义工具。
- GPT-4o 和 GPT-4o mini 的 OpenAI Chat 与 Responses 请求可使用明确指定 `detail: "low"` 的图片。网关按每张 85 或 2833 个输入 token 预留，同时覆盖本地估算值和保底值。图片可能同时计入缓存读写，图片部分会额外覆盖重叠费用。发送前按最终请求体字节数加图片额度复核，必要时先补足预扣。模型映射或参数覆盖使图片计价无法确认时拒绝发送。其他无法确定费用上限的按量媒体仍会被拒绝。
- Ollama 使用 `options.num_predict`，AWS Nova 使用 `inferenceConfig.maxTokens`，旧版百度渠道使用 `max_output_tokens`。这些渠道仅允许单候选，请求体中须有唯一的上限且与预留值相同。Dify、Coze 和非 compact 的 Codex 适配器无法保留可执行的输出上限，不支持按量预付费生成。所有渠道的 `/v1/responses/compact` 也无法强制执行输出上限，仅允许免费或按次定价。即使渠道覆盖补入同名字段也会被拒绝，当前不会自动改选其他渠道。
- 按量计费的 Embedding 和 Rerank 还会用原请求序列化后的字节数作为输入预留的下限。由于无法在发送前核对每个适配器转换后的输入，选中的渠道只要配置了参数覆盖，请求就会被拒绝。免费分组和按次计价不受这项限制。输入和输出的预留会考虑可能适用的图片、音频等单价，实际费用按已确认的用量结算。
- 按倍率预留输入费用时，同一段前缀可能同时产生缓存读取和写入费用，因此会将两项倍率相加后与其他输入倍率取最大值。预留可能增加，最终仍按实际用量结算。
- 按量生成请求在完成协议转换和渠道参数覆盖后，仍须能确定输入上限。Responses 的 `previous_response_id`、`conversation`、存储模板 `prompt` 和 Gemini 的 `cachedContent` 可能引用本地不可见的内容，发送前会拒绝这类引用。Completions 的普通文本 `prompt` 不受影响。
- 网关在协议转换、渠道参数覆盖后再次检查输出和工具上限。透传原文缺少可验证上限、按量实时会话、按量语音转录或翻译、未定价的媒体输入、仅引用历史对话 ID 的请求等无法确定预算的请求会被拒绝。文本输入按本地估计、保底值和最终请求体字节数中的最大值预留，渠道添加系统提示等导致预算增大时先补足。这个保守估计会暂时占用更多余额。按次定价不强加文本输出上限。按次图片生成和编辑使用预留时的图片数，发送前再次检查 JSON、multipart 或 Yike 查询参数中的数量。若覆盖后的数量不符、数量含糊或无法验证，则拒绝发送。免费分组切换到付费分组时先建立预扣，再发送。更贵的分组或异步任务重试须先补足差额。

旧版 Midjourney 和换脸接口也在提交前预留个人钱包和 Key，组织请求沿用组织账本。旧版任务没有订阅退款标识，仅允许订阅的个人账户不能提交付费任务。

### 资金、缓存和异常处理

个人 Midjourney 或换脸任务写入后，如果数据库提交回执丢失，网关按任务主键回查并核对归属。确认任务已写入时由任务负责后续退款，确认不存在时由请求退回预扣。无法查明时保留预扣，按服务日志 `Midjourney commit requires reconciliation` 中的请求、用户和任务编号核对，避免重复退款。

遇到可能收取违规费的错误，网关先等待该请求的预扣退回，再按余额限制扣费。客户端断开不取消退款。若退款失败或状态不明，暂停扣费并按服务日志 `violation fee pending refund reconciliation` 核对。普通请求失败仍异步退款。

个人钱包或订阅与对应 Key 在同一个数据库事务里增减。余额和 Key 的扣减使用条件更新，订阅在事务内检查剩余额度。Redis 是缓存，预留、追加和结算不依赖异步批量刷盘。启用批量统计仍可减少用量统计的写入。升级时应先排空旧节点尚未落库的余额增量，再统一切换节点，避免旧版本继续从缓存放行。

结算按实际用量退差。实际应收超过预留并且余额不足时，保留原预扣，并在系统日志 `预付费结算待核对` 的 `other.admin_info` 中记录 `request_id`、资金来源、订阅和 Key 标识、原预留 `reserved`、最终应收 `actual` 和带符号的差额 `delta`。这条记录不依赖消费日志开关。若日志库不可用，需同时排查服务错误日志。每笔按请求 ID 核对，数据库提交结果不明时禁止直接重放扣款。异步任务获上游受理后，即便客户端断开，也会在独立的 30 秒时限内尝试完成入库和结算。提交时报价上涨且追加失败时，保留原有预扣，并在任务的 `billing_context.unfunded_submit_quote` 保存未获足额预留的**完整报价**，供人工核对。不得将报价直接当作已收金额。

**个人同步请求如何核对差额**

1. 使用运维权限按时间段读取 `GET /api/log/?type=4&p=1&page_size=100`，加上秒级时间戳 `start_timestamp` 和 `end_timestamp`，按需加 `username`。逐页检查 `data.items` 中内容为“预付费结算待核对”的系统日志。日志库独立部署时也通过该接口查询。
2. 将每条记录的 `other` 解析为 JSON，确认 `admin_info.prepaid_settlement_pending` 为真。用 `admin_info.request_id` 关联原请求。系统日志的顶层 `request_id` 是日志自身的编号，直接用原请求编号筛选可能漏掉这笔差额。
3. 用用户、原请求编号、资金来源、订阅及 Key 标识与流水逐项核对。例如预留 80、应收 95、差额 15，只有确认此前实扣 80 且未调账时，才有 15 待收。差额为负时核对未退回的预扣。若提交结果不明、缺少原请求编号或流水不完整，保留待核对状态，禁止重放扣款或退款。
4. 按已有调账审批流程处理确认的差额，留存原请求编号、凭据、处理金额和流水编号。系统日志记录的是失败当时的状态，后续复查先排除已有处理凭据的记录，避免重复调账。

对已成功的按次任务，若缺少可信的最终用量结算计划，网关将 `pending_submit_reconciliation` 与终态一同落库。即时成功和轮询成功走同一规则。对象中的 `quoted` 为完整报价，`reserved` 为原预留，`shortfall` 为二者的差额。失败任务走正常退款流程。人工核对时应按任务 ID 与实际用量、支付流水和既有调账记录比对。该标记用于核对，不构成扣款授权，也不会启动自动补扣。

以下查询只读，适用于 SQLite（含 JSON 函数）和 MySQL。结果不含完整的任务私有数据。

```sql
SELECT id, task_id, user_id, quota,
       json_extract(private_data, '$.billing_context.pending_submit_reconciliation') AS review
FROM tasks
WHERE status = 'SUCCESS' AND NOT settlement_pending
  AND json_extract(private_data, '$.billing_context.pending_submit_reconciliation') IS NOT NULL;
```

PostgreSQL 可按同样条件筛查。

```sql
SELECT id, task_id, user_id, quota,
       private_data -> 'billing_context' -> 'pending_submit_reconciliation' AS review
FROM tasks
WHERE status = 'SUCCESS' AND NOT settlement_pending
  AND private_data -> 'billing_context' -> 'pending_submit_reconciliation' IS NOT NULL;
```

输入 Token、本地估算与供应商计数可能有偏差。动态计价表达式、供应商自行追加的费用和任务完成时的实际用量也可能偏离估价。额度保护不能保证供应商费用均可收回。重点监控结算失败、任务报价差异和数据库错误。个人钱包退款没有跨重启的独立幂等凭据，遇到提交结果未知时应先核账。

<details>
<summary>历史机制与旧版配置说明（2026-09-30，供升级排查）</summary>

以下说明涵盖旧版信任免扣、Redis 余额准入和允许透支的补扣策略，不适用于上述现行预付费流程。


## 一、预扣费机制全景

### 1.1 要解决的问题

LLM 中继的费用在请求开始时未知（输出 token 数、流式时长未发生），但"付得起吗"必须在转发前判断。不预扣则余额 1 分的用户可发起百元消费的请求。

预扣 = 转发前按**预估费用**预先划扣，结束后按**实际费用**多退少补，失败时全额退还。

### 1.2 估价（`relay/helper/price.go` `ModelPriceHelper`）

| 模式 | 预扣额 |
| :--- | :--- |
| 按量（ratio） | `(promptTokens + max_tokens × completionRatio) × modelRatio × groupRatio`，`max_tokens`（补全份额）缺省按 `defaultPreConsumeMaxTokens=8192` 兜底（落点 `relay/helper/price.go:133-141`）；`PreConsumedQuota=500` 仍是 prompt 份额的下限（`common/constants.go:143`） |
| 按次（price） | `modelPrice × QuotaPerUnit × groupRatio` + `BillingRatios`（经 `AddOtherRatio` 拒绝非正/NaN） |
| 表达式估价（tiered_expr）| 客户端未传 max_tokens 时用 `defaultPreConsumeMaxTokens=8192` 兜底（`relay/helper/price.go:43`，tiered 用法 `:342`）|
| 免费模型（ratio/price 为 0）| 在 `EnableFreeModelPreConsume` 关闭时估价为 0 并跳过预扣（`controller/relay.go:166-173`）。换算全部走 `QuotaFromFloatStrict`/`QuotaRoundStrict` 饱和转换。|

### 1.3 编排：`BillingSession`（`service/billing_session.go`）

入口 `service.PreConsumeBilling`（`service/billing.go:20`）两道防御：
- `QuotaClamp` 非空（估价已饱和）→ 400；
- 预扣额为负 → 400。随后 `NewBillingSession`（`:357`）按用户计费偏好选**资金来源**：

- 钱包 `WalletFunding` / 订阅 `SubscriptionFunding`（`service/funding_source.go`）；
- `wallet_first`：钱包不足 → 回退订阅；`subscription_first`（默认）：订阅不足且允许 overflow → 回退钱包；
- 钱包前置检查：`userQuota <= 0` 或 `userQuota - preConsumedQuota < 0` → 403（`:370-381`）。

**信任旁路**（`shouldTrust`，`:297`）：非异步任务、阈值 $10（`common/quota.go:3`）、令牌额度（或 unlimited）> $10、钱包 > $10 → `effectiveQuota=0` 跳过预扣；结算无条件扣、余额可为负（`:246-250` 注释）。订阅永不旁路（订阅预扣依赖 `amount>0` 的 requestId 幂等记录锁定订阅）。

**顺序与回滚**（`preConsume`，`:187`）：先扣令牌 → 再扣资金来源；资金来源失败回滚令牌；钱包不足映射 `ErrInsufficientWalletQuota` → `ErrorCodeInsufficientUserQuota`（偏好回退赖此生效）。

### 1.4 原子核心（`model/quota_reserve.go`）

`TryReserveUserQuota` / `TryReserveTokenQuota` 三态结果 OK / Insufficient / Miss：

1. Redis 命中：Lua 原子"校验条目（Id/CacheSchema/字段存在）→ 余额不足返回 0 → `HINCRBY` 扣减返回 1"（`:20-55`）。脚本单线程执行，并发不可能同时通过检查后双双扣负。
2. Miss： hydration（`GetUserCache` / `GetTokenByKey(key, true)`）后**重试一次**。
3. Redis 异常/ hydration失败：降级 DB 条件更新 `reserveUserQuotaDB`（`WHERE id=? AND quota >= ?` + `quota - ?`，`:144-160`），可用性优先。
4. 扣减成功后**同一路径**立即持久化增量：批量模式入队、直写模式 UPDATE（`persistUserQuotaDelta`/`persistTokenQuotaDelta`，`:108-142`）——增量在**预扣时刻**即脱离 Redis。
5. 持久化失败 → **补偿**：`cacheApplyUserQuotaDelta` 把缓存刚扣的加回去，请求失败（`:191-197`）。缓存与 DB 永不单向漂移。

unlimited 令牌跳过余额判定但记账照走；playground 不扣令牌。

\* Hydration

缓存术语：缓存条目缺失（冷/过期/丢失）时，**从 DB 事实源读取快照回填缓存**的标准路径。关键词是**按需重建**——缓存条目全部可从 DB 推导，丢失不需要任何专门恢复逻辑，下一次用到它的请求顺手重建，与日常缓存过期走同一条代码路径。

- 用户：`model/user_cache.go:88` `GetUserCache`——miss/读失败 → `GetUserById` → `populateUserCache` 回填。附加防护：auth version fence（`:102-106`），DB 快照比缓存已记录版本还旧时不允许 hydration，防止把过期快照灌回"复活"本该被限制的用户。
- 令牌：`model/token.go:279` `GetTokenByKey`——miss → DB `First` → `cacheInitToken` 回填。守卫（`:293-295` 注释）：**只在条目不存在时初始化；已存在的 hash 只刷新 TTL，绝不用 DB 快照覆盖**——已存在的余额可能刚被 Lua 原子预扣，覆盖等于把刚扣的钱变回来。 hydration是"只填空、不覆写"。

\* 批量模式

配额变更**不逐笔同步写 DB，先在应用内存累积，由后台协程定期汇总落库**。开关 `BATCH_UPDATE_ENABLED=true`（`main.go:160-164`，默认关），周期 `BATCH_UPDATE_INTERVAL`（默认 5s，`common/init.go:112`）。

- 队列：`model/utils.go:28-36` 按类型分的 8 张 map（用户余额、令牌余额、已用额度、渠道消耗、请求数、prompt/completion/cache tokens 统计），`addNewRecord`（`:47`）锁内累加。
- 落库：`InitBatchUpdater`（`:38-45`）每周期 `batchUpdate()`（`:68`）——先整体换出 map（双缓冲），再把每对 `(id, 净增量)` 写成一条 `quota = quota + ?`。
- 安全前提：**权威余额在 Redis 缓存**（扣减即时 `HINCRBY`），批量只延迟 DB 账本追平。恒等式：`缓存余额 = DB 余额 − 未落库增量`。
- 代价：DB 视图滞后 ≤ 周期；应用崩溃丢队列（未落库增量消失，余额在 hydration时"凭空退回"，方向利用户）；`batchUpdate` 落库失败不重试只记 SysLog（`:103`）。
- 逃生口：`IncreaseUserQuota(id, quota, db bool)` 的 `db=true` 强制直写（充值等必须立刻到账的场景）。


### 1.5 追加预扣 `Reserve`（幂等上调，`:153-179`）

- 分层计费换组：`PrepareTieredBillingForSelectedGroup`（`service/tiered_settle.go:125`）——已有 session 补差，免费组切付费组补建 session；
- 异步任务按上游真实报价补差：`controller/relay.go:755`（`Billing.Reserve`），刻意放在任务落库屏障前（插入失败仍全额可退）。

钱包路径用**无条件全额扣**（不足记欠费不中断），保证日志预扣额与余额实际变动对账一致。订阅追加量单独记 `extraReserved`（退款单独回滚）。

### 1.6 结算与退款

- `SettleBilling`（`service/billing.go:51`）：`delta = actualQuota - preConsumed`，正补扣/负退还/零不动；`Settle` **两阶段提交**（`billing_session.go:42-80`）——先资金后令牌，令牌失败只记日志并标记 settled 防 Refund 误退已提交资金。tiered 求值失败回退按 `FinalPreConsumedQuota` 结算。结算后按剩余额度发预警通知。
- `Refund`（`:83`）：`controller/relay.go:175-184` defer 兜底，幂等、异步；钱包 `IncreaseUserQuota` **非幂等不重试**（多退即资损），订阅 `RefundSubscriptionPreConsume(requestId)` 幂等可重试 3 次。
- 结算/退款侧写路径与预扣对称（`model/user.go:1343+`、`model/token.go:376+`）：缓存 `HINCRBY` + DB 增量入队/直写；token 侧守卫"hash 不存在时跳过"；钱包回充有 `MaxWalletQuota` 上限（`user.go:1372`）。

### 2.7 异步任务

任务类提交前 `ForcePreConsume=true` + 全额预扣（`relay/relay_task.go:341`），禁用信任旁路；轮询完成后 `service/task_billing.go` 结差额，失败全额退。

### 2.8 固化的不变式

| 不变式 | 落点 |
| :--- | :--- |
| 检查与扣减原子，并发不超扣 | Lua / DB 条件更新 |
| 负数、饱和预扣入口即拒 | `PreConsumeBilling` 防御 + model 层 `quota<0` 拒绝 |
| 每步失败必有回滚/补偿 | funding 滚令牌、persist 补缓存、Reserve 互滚、Settle 两阶段、Refund 幂等 |
| 钱包永不溢出 | `MaxWalletQuota` 条件更新 |
| 订阅预扣/退款幂等 | `SubscriptionPreConsumeRecord`（requestId） |
| 全程可审计 | `FinalPreConsumedQuota`/`pre_consumed_quota` 进 consume log；饱和进 `admin_info.quota_saturation` |

## 二、管理员配置手册

### 2.1 配置清单

```
系统设置 → 安全 → 速率限制：
  ModelRequestRateLimitEnabled  = true        # 关键！默认关
  ModelRequestRateLimitDurationMinutes = 1
  ModelRequestRateLimitCount    = 60          # 总请求数/分钟（含失败）必须设，见 6.2
  ModelRequestRateLimitSuccessCount = 60      # 成功数/分钟——信任授信敞口的旋钮
  ModelRequestRateLimitGroup    = {"default":[60,60], "vip":[600,300]}

环境变量：
  RELAY_TIMEOUT=600                   # 单请求总时长上限（http.Client.Timeout，含流式响应体）；默认 0=不限制；不宜过短（§10.5）
  RELAY_RESPONSE_HEADER_TIMEOUT=1800  # 等待上游响应头的上限（默认 1800s，0=无限等）；与 RELAY_TIMEOUT 是两个旋钮
  STREAMING_TIMEOUT=300               # 保持默认：块间空闲超时（每 chunk 即 Reset，不封总时长）
  BATCH_UPDATE_INTERVAL=5             # DB 滞后界：决定 §3.5 ①②③ 窗口的量级（不只是通道②）
  SYNC_FREQUENCY=60                   # 保持默认：= 用户/令牌配额缓存的 TTL，调大直接放大 §3.5-① 的窗口时长
```

**前置条件**：`BATCH_UPDATE_ENABLED=true` 必须配 Redis——代码不校验（`main.go:164-168`），配错会让超扣窗口变常态。

**分组策略**：低余额/低信任分组只放行 CR≈1、输出窗口 ≤8192 的模型（令牌 `model_limits` + 分组渠道白名单），高 CR 大窗口模型留给 VIP。

**限流取值口径**：取值按"不挡正常用量 + 封信任授信"定：

| 分组 | 面向 | 建议 [总数, 成功] | 信任授信敞口（≈ 限流量/分 × 平均时长 × 单笔成本） |
| :--- | :--- | :--- | :--- |
| default | 正常付费 | **[60,60]** | 最坏数十在途 ≈ $6~12，典型明显更低 |
| vip | 重度/团队 | [600,300]（保持） | 设计内 |
| 低信任/新人（示例组） | 试用 | [10,10]（即旧口径） | ≈ $1~2 |

总请求数是含失败的硬帽，重试敏感场景可放宽到 120 而保持成功数 60——**成功数才是敞口旋钮**（失败不产生实际成本）。

### 2.2 观测与告警

| 信号 | 含义 | 动作 |
| :--- | :--- | :--- |
| 日志 `user quota cache reserve unavailable, falling back to database`（`model/quota_reserve.go:184`） | Redis 不可达、预扣正降级走 DB 门——§3.5-② 窗口正在发生 | 出现即关注；持续数秒以上应告警（敞口随降级时长线性放大） |
| 批量落库 `SysError` | DB 写失败、增量已回填等下轮 | 持续出现告警；长期不消说明 DB 写路径有系统性问题 |
| `admin_info.quota_saturation` 日志 | 估价饱和被夹紧，防御生效 | 抽查对应请求的 max_tokens 与参数 |
| 负余额名单 | §4 的应收欠费显性信号 | 定期拉取、追缴或封停（余额 ≤0 自动 403 已内建） |

</details>
