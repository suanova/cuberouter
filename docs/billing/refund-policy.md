# CubeRouter 退费规则说明

> Last Updated: 2026-12-23
>
> 适用范围：CubeRouter API 调用计费（预扣 / 结算 / 退款 / 异步任务）。
> 不涵盖：充值订单退款、优惠券/活动返利、管理员手工调账。

## 0. 一页结论（TL;DR）

| 场景 | 退费结果 | 退多少 | 原因 |
|---|---|---|---|
| 同步请求最终失败（未出流 / 非流式报错，含上游 4xx/5xx） | 退预扣 | 全额 | 请求失败，没有可交付结果；上游明确拒绝通常不产生上游费用 |
| 上游 HTTP 200，但网关解析 / 协议转换 / 安全拦截失败 | 退预扣 | 全额 | 无法得到可信 usage 或可交付结果，保守不计费 |
| 上游成功，但网关后处理失败（如 Studio 输出审核/未提交） | 退预扣 | 全额 | 用户没有拿到可用产物；上游成本由平台承担 |
| 正常成功结束，实际用量 < 预扣 | 退差额 | 预扣 − 实扣 | 按实际 usage 多退少补 |
| 流式已进入处理（上游已接受流式响应）后异常结束（断连 / 空闲超时 / 扫描器错误 / 不完整流，含零分片） | **不退整笔**，部分结算 | 只退预扣 − 已掌握用量（无证据则结算 0） | 上游已开工，按已掌握用量/估算收费，避免平台倒贴 |
| 图片流客户端在上游完成前断开 | 不降档退费 | 按请求 `n` 计费 | 防逃单；上游可能已完成全部生成 |
| 图片流仅 `[DONE]` 写失败，上游已完成 | 按完成张数 | 按 `completedImages` 计费 | 上游已完成，按已完成事件数计费（仅归因改客户端取消） |
| 异步任务失败 / 超时 / 无法轮询 | 退任务预扣 | 全额 | 任务未完成 |
| 异步任务成功，实际 < 预扣（个人任务） | 退差额 | 预扣 − 实扣 | 按实际时长/表达式/重算结果多退少补；组织任务提交时已结算，见 §5.3 限制 |
| Midjourney 构图失败 / 超时 | 退任务预扣 | 全额 | 未产出结果 |
| 组织账本会话崩溃 / 过期孤儿 | 修复退款 | 剩余未结算预扣 | 进程中断或心跳丢失，回收在途预扣 |

**最重要的边界：**

1. **非流式、或流式尚未进入流处理的上游 5xx：整笔退预扣**；**已进入流处理后的异常结束（含尚无任何分片的断开/超时；OpenAI 家族通常对外返回 502/504/499，Gemini 有独立返回路径）：按已掌握用量/估算部分结算，不会全额退预扣**。
2. 同步请求失败退的是**预扣**；若上传到上游但上游明确拒绝，通常无上游成本；若上游已计费（如 Studio 审核失败、上游 200 后网关解析失败），成本由平台承担，不向用户收取。
3. 异步任务**插库成功（durable）后不再同步退款**，后续由任务生命周期结算/退款；插库前失败全额退预扣。
4. 同一请求只建立一份预扣。中间失败尝试不单独扣费或退款。仅在确认未发送，或适配器有明确的未执行且未计费证据时，才允许按原策略重试。

### 重试成本与核对

- `RetryTimes` 是整个请求的重试上限，默认 0。切换分组不重置次数。开启跨组重试时，剩余次数有限会优先留给后续分组。额外付费重试预算固定为 0。
- 本地构建失败或首次建立连接时明确拨号失败可按原策略重试。超时、已收到数据、响应体解析失败、缺少用量、HTTP 429 或 5xx 均不能单独证明未计费。已向客户端写入响应或请求已取消时停止重试。Bedrock SDK 每次调用只允许一次尝试。
- 计费请求禁用自动跟随重定向。带请求体时禁止传输层回放请求体。无请求体时使用一次性 HTTP/1.1 连接，沿用原代理、TLS 校验和超时设置，避免 Go 在复用连接断开或 HTTP/2 流被拒绝后自动重发。
- 按 `request_id` 核对消费日志（类型 2）、错误日志（类型 5）及内部失败记录（类型 8）。管理员查看 `other.admin_info.upstream_attempts`，按 `attempt` 区分同一请求的尝试。多条日志可能包含相同尝试，按请求 ID 与尝试序号去重。用 `channel_id` 和可用的 `upstream_request_id` 查供应商账单。
- `evidence` 记录执行证据。`not_sent` 和 `rejected_unbilled` 表示本次未产生执行成本。`accepted` 只表示任务受理。`partial` 表示流异常结束。供应商给出的数值 `usage.cost` 以原单位记为 `provider_cost`，缺失时为 `null`，不能按零元入账。用户收费以现有账本为准。异步任务后续用量需按任务 ID 核对。
- 监控后端警告 `billing_attempt_review`，并查找 `needs_review=true`。结合供应商执行记录、已有用量与实际扣退结果人工核对。该标记不触发扣款、退款或自动重发。未启用消费或错误日志时相应数据库记录不会生成。
- 记录范围为网关的一次渠道调用。供应商内部重试、代理层行为、客户端重新发起的新请求及后台查询不计入本次请求。未接入可信拒绝证据的适配器保守停止。

---

## 1. 计费模型与通用原则

### 1.1 生命周期：预扣 → 上游 → 结算 / 退款

```
请求进入
  │
  ├─ 本地校验 / 定价 / 选择渠道 / 预扣（钱包 / 订阅 / 组织账本）
  │        │  预扣失败（余额不足等）→ 无扣款，无需退款
  │        ▼
  │   调用上游（可跨渠道重试；同一份预扣复用）
  │        │
  │        ├─ 最终失败（未结算）──→ BillingSession.Refund 全额退预扣
  │        ├─ 正常成功 ─────────→ 按实际 usage 结算，多退少补
  │        └─ 流式异常结束 ─────→ 按已掌握 usage/估算部分结算（若资金未结算成功，Controller 退款 defer 仍可能退款）
  │
异步任务：预扣 → 上游提交 → 本地落库（durable barrier）→ 立即结算
  └─ 落库前失败 → 全额退预扣；落库后 → 由异步轮询终态结算/退款
```

### 1.2 三个概念

| 概念 | 含义 | 涉及代码 |
|---|---|---|
| **预扣（PreConsume）** | 请求开始前按估算费用先划扣一笔额度 | `service.PreConsumeBilling` / `BillingSession` |
| **结算（Settle）** | 请求结束按实际用量计算最终费用；实际 < 预扣时退差额，实际 > 预扣时补扣 | `service.SettleBilling` / `service.PostTextConsumeQuota` |
| **退预扣（Refund）** | 请求最终失败时，把尚未结算的整笔预扣退回 | `BillingSession.Refund` |

### 1.3 资金来源与退还范围

| 资金来源 | 正常预扣 | 失败退款 |
|---|---|---|
| 钱包 | `TryReserveUserQuota` 扣用户额度 | `WalletFunding.Refund` 加回用户额度（非幂等，不做自动重试） |
| 订阅 | `PreConsumeUserSubscription` 按 requestId 幂等预扣 | `RefundSubscriptionPreConsume` 按 requestId 幂等退回，最多重试 3 次；额外 pre-reserve 的订阅额度单独回滚 |
| 组织账本 | `OrganizationFunding.PreConsumeWithToken` 在组织账本会话内扣组织额度 + 令牌额度 | `OrganizationFunding.RefundWithToken` 在同一事务里退组织额度与令牌额度，个人钱包/订阅不动 |

令牌额度（Token quota）：
- 有限额令牌在预扣/结算时同步调整；失败退款时退回已扣令牌额度。
- 无限额令牌从未实际扣过额度，不会凭空退；playground 不扣令牌额度；组织计费由组织账本统一退令牌，不再额外走个人令牌退款。

### 1.4 通用规则

- **幂等**：`BillingSession.Refund` 在已结算（`settled`）、已退款（`refunded`）或资金来源已提交（`fundingSettled`）时直接 no-op；不会重复退款。
- **重试只算最终结果**：一次请求换多个渠道重试时，只预扣一次；失败渠道不单独扣费/退款，最终成功按实际结算，最终失败退一次预扣。
- **结算失败保护**：若资金来源已提交但令牌额度调整失败，只记日志，不再调用退款，避免“资金已结算却退回预扣”的双重优惠。
- **违规罚金例外**：特定违规（如 Grok CSAM）即使请求失败退还预扣，仍可能按现有规则额外收取违规罚金（`ChargeViolationFeeIfNeeded`）。
- **预扣失败**：余额不足、预扣参数非法等情况下没有发生扣款，不存在退费。

---

## 2. 同步请求最终失败：整笔退预扣

入口：`controller/relay.go` 的 `Relay` defer（最终 `newAPIError != nil`）→ `relayInfo.Billing.Refund(c)`。

### 2.1 触发条件

#### A. 请求尚未发到上游就失败

- 选渠道失败 / 分组下无可用渠道
- 计费准备失败（如 tiered 计费组准备、billing 初始化异常）
- 请求体读取失败 / 请求体过大
- 客户端在转发前断开（上游未收到请求）

**为什么退**：上游未收到请求，不存在上游成本，不应向用户收费。

#### B. 已发上游但上游失败

- 上游 HTTP 4xx/5xx，且重试耗尽或不可重试
- 出站失败：DNS 解析失败、连接失败、TLS 证书/握手失败、超时、连接重置等
- 上游返回错误响应体（包括 HTTP 200 但 body 是可解析的 provider error 对象）
- 响应读取失败 / 非法响应体
- 流式请求在**进入流处理前**失败（尚未创建流式 scanner / 尚未处理上游流式响应）
- 客户端在进入流处理前断开

**为什么退**：对用户而言请求失败，没有可交付结果；上游明确拒绝通常不向我们的渠道账户计费。即便个别上游对失败请求有最小计费，也由平台承担，不转嫁给用户。

> **注意区分零分片流中断**：一旦已进入流处理（上游已接受并返回 200 流式响应），即使还没有收到任何分片，客户端断开/空闲超时/扫描器错误/不完整流仍按 §4.3 至少按 prompt 估算部分结算，不适用本节全额退款；Gemini 已接受请求后的零分片超时也保留 prompt 估算 usage。

#### C. 上游 HTTP 200，但网关解析 / 协议转换失败

- 上游返回 200，但 JSON/SSE 解析失败
- Responses ↔ Chat、Claude ↔ Responses 等协议转换失败
- 上游返回空候选、安全拦截（如 Gemini `prompt_blocked` / 空 candidates）等无有效结果
- 上游成功后才发生的本地校验/重算失败（罕见分支）

**为什么退**：网关拿不到可信的 usage 或可交付结果，无法准确计费；当前策略是保守全额退预扣。
**注意**：这类是主要“上游可能已计费但平台承担成本”的来源之一。固定单价的图片模型理论上可按次收费，但在没有成功交付/提交时当前同样按失败退款。

#### D. 上游成功，但网关后处理失败

- **Studio 图片生成/编辑**（配置为 Studio 图片渠道的图片模型）：上游返回 200 和图片，但输出审核失败（`studio_output_review`，422），或执行取消/结果未提交（`studio_result_not_committed`，409）→ handler 返回错误，未进入结算 → 整笔退预扣。
- **异步任务提交**：上游已受理并返回 task_id，但网关在 durable 落库前失败（reserve 加价失败、DB insert 失败、客户端在落库前断开等）→ `executeTaskSubmissionWith` 在 `!durable` 时退预扣。上游可能已创建任务但网关没有记录，平台承担成本。
- **Midjourney（组织计费）**：上游提交成功但本地 `Midjourney` 任务落库失败 → 立即退回组织预扣。个人计费在落库成功后才扣费，提交/落库失败本身没有扣款。

#### E. Midjourney 提交阶段失败

- 组织计费在调用上游前已预扣：`DoMidjourneyHttpRequest` 失败、上游结果非成功（`!billingPrepared`）、任务落库失败时立即 `Billing.Refund`。
- 个人计费不预扣，落库成功后按任务扣费；失败不会产生扣款。

### 2.2 退费内容

- 钱包：已预扣用户额度 + 已扣令牌额度
- 订阅：按 requestId 幂等退订阅预扣 + 额外 reserve 回滚 + 已扣令牌额度
- 组织：组织账本 `RefundWithToken`（组织已用额度 + 令牌额度同一事务回滚；另写组织退款账目）
- 以上均由 `BillingSession.Refund` 异步执行；日志“请求失败，返还预扣费”在后台退款开始前写入，**只证明已发起退款，不代表已到账**。后台资金来源/令牌退款失败只记录系统错误日志，且该会话 `refunded=true` 后同会话再次 `Refund` 不会重试；确认到账需核对实际资金账本/退款记录与系统错误日志。
- 同步请求失败退款**不写 `type=6` 退款日志**（`type=6` 仅用于任务/Midjourney/任务差额退款）；核对同步退款按 `request_id`、上述日志、系统错误日志和资金记录。

### 2.3 边界

- 若请求已经走完部分结算/结算，`Refund` 会因 `settled` 直接 no-op，不会二次退。
- 若 `fundingSettled=true`，资金来源已提交，`Refund` 不会退预扣。
- 重试中间失败不退款，只按最终结果处理。
- 违规罚金例外见 §1.4。

---

## 3. 正常结算差额退（实际 < 预扣）

入口：`SettleBilling` / `BillingSession.Settle` / `PostTextConsumeQuota`。

### 3.1 触发条件

- 普通请求预估按 `prompt + max_tokens × completionRatio` 预扣，实际 usage 更少，差额自动退回（日志“预扣费后返还扣费”）。
- 计费规则导致实际额度低于预扣：
  - tiered_expr 表达式按实际 usage facts 重算
  - 自动时长任务（`duration: -1`）按实际时长折算（个人任务；组织任务完成时不自动折算，见 §5.3）
  - adaptor 在上游返回后调整计费
  - 异步任务按实际 token 重算
- 按次/成功后不需要预扣那么多的场景（按次固定价格差额通常为 0）。

### 3.2 无有效 usage 的结算

若最终响应成功进入 `PostTextConsumeQuota`，但 `hasBillableUsage()==false`（usage 全 0，例如某些协议非流式上游不返回 usage 且本地无回退）：

- `summary.Quota = 0`
- `Settle(0)` 产生负差额，等价整笔退回预扣
- 仍写一条消费日志（`quota=0`，文案“上游没有返回计费信息，无法扣费”）
- 这是结构性全退场景，可能造成“上游已计费但本站记 0”的差异

### 3.3 异步任务成功后的差额

- 任务轮询成功后按下列规则结算：
  - 个人任务：tiered_expr 按成功任务 usage facts 结算、自动时长按实际上游时长折算、adaptor `AdjustBillingOnComplete` 调整、token 重算
  - **组织任务限制**：组织任务在提交落库后已按提交额度完成组织账本结算；完成阶段对组织自动时长任务明确跳过折算，且已结算的组织会话不能以不同金额再次结算（`organization idempotency conflict`）。因此**不能承诺组织任务按完成时实际金额退补**，通常保持提交时的预扣/结算额；对账按提交阶段结算额核对。
- 个人任务 `RecalculateTaskQuota` 计算 `actualQuota - preConsumedQuota`：
  - 负数：退差额，写 `LogTypeRefund` 退款日志（`pre_consumed_quota` / `actual_quota`）
  - 正数：补扣差额，写消费日志
- 失败任务不走该差额结算，按 §5 全额退款。

---

## 4. 流式异常结束与 5xx 特殊规则

### 4.1 先区分：出流前的 5xx vs 出流后的异常结束

| 情况 | 处理 | 是否整笔退预扣 |
|---|---|---|
| 上游在进入流处理前返回 HTTP 4xx/5xx | 普通请求失败，`RelayErrorHandler` 返回错误 | **是** |
| 上游明确拒绝（HTTP ≥ 400 或 body 是 error 对象） | 错误出口 | **是** |
| 已进入流处理（含零分片）后异常结束（断连 / 超时 / 扫描器错误 / 不完整流） | `SettleAbnormalStreamEnd` 进入部分结算后再返回错误 | **否**，只退差额；无证据则结算 0（等价全退）；资金结算失败时仍可能退款 |
| 流式桥内部 `streamErr != nil` 早退（上游 error 对象 / 本地解析失败） | 直接返回错误，未部分结算 | **是**（已知留存差异） |

### 4.2 异常结束的定义与错误码

`StreamScannerHandler` 的 `StreamStatus.EndReason` 及 OpenAI 家族流错误出口的对外映射：

- `client_gone`：客户端断开（OpenAI 家族 `openAIStreamResultError` 映射 499，`ping_fail` 同）
- `timeout`：流空闲超时（`STREAMING_TIMEOUT`，默认 300 秒）→ OpenAI 家族通常对外 504
- `scanner_error` / `panic`：扫描器或 handler 异常 → OpenAI 家族对外 502
- `incomplete`：干净 EOF 但未收到结束标记（无 `[DONE]` / `finish_reason` / `response.completed` 等）→ OpenAI 家族对外 502
- `handler_stop`：数据处理 handler 停止 → OpenAI 家族对外 500

> **Gemini 例外**：Gemini 零分片空闲超时在 `geminiStreamHandler` 中会标记异常并按 prompt 估算 usage，但返回 `nil` error；`GeminiChatStreamHandler` 随后生成最终响应而不是返回 504。客服不能用 504 反查所有 Gemini 超时请求，应结合日志、`StreamStatus` 和 usage 判断。

以上异常结束时：
1. 先用已掌握 usage 计算（优先上游流中给的 usage，如 Claude `message_delta`、Gemini `usageMetadata`、OpenAI 最后分片；否则 `ResponseText2Usage`：请求期 prompt 估算 + 已收文本/工具估算）；
2. 调 `SettleAbnormalStreamEnd` 进入部分结算：设置 `RelayInfo.AbnormalStreamSettled = true`，消费日志写 `other.stream_status.partial_settled = true`，再调用 `PostTextConsumeQuota` / `SettleBilling`；
3. 这些标记**只表示走了部分结算路径，不能证明资金结算成功**：
   - 若资金来源结算失败，`settled` / `fundingSettled` 可能仍未设置，controller 的错误退款 defer 仍可能执行退款（取决于 `needsRefundLocked`），最终结果可能是退款；
   - 若资金来源已提交、仅令牌额度调整失败，会话已标记结算，defer 不再退款，资金已实际扣减；
   - `other.settle_failed=true` 只在文本结算路径记录，并非所有结算路径都有该标记。
   对账/客服确认必须结合资金账本、退款结果及系统错误日志，不能仅凭 `partial_settled` 或 `settle_failed` 判断扣款/退款结果。

**所以会出现“客户端看到 502/504/499 等错误，但账号已扣部分费用”**：这是为了覆盖上游已开工产生的成本，不是按成功请求收费。

### 4.3 零分片策略（采纳方案 A）

先区分两个时点：
- **尚未进入流处理**（上游未收到流式处理请求，或客户端在进入流处理前断开）：适用 §2 整笔退预扣。
- **已进入流处理**（上游已接受并返回 200 流式响应）后、尚无任何分片即异常结束（客户端断开 / 空闲超时 / 连接中断 / 不完整流）：即使 0 个分片，仍至少按 prompt 估算收费（避免长思考模型还没吐字客户端断开导致完全免单）。Gemini 已接受请求后的零分片超时同样保留 prompt 估算 usage（返回形式见 §4.2）。
- 上游明确拒绝（HTTP ≥ 400 或 body 是可解析 error 对象）：仍退款，避免配置错误/模型不存在类请求被误收。
- 若零分片且 `CountToken` 关闭导致 prompt 估算为 0，则会结算 0（资金结果等价全退，但仍留一条 quota=0 的消费日志）；有输出分片时会话仍可能产生 completion 估算。

### 4.4 图片流特殊规则

- **客户端在上游完成前断开**：故意保留请求的 `n` 计费（不按已完成的少量图片降档），防止客户端付 1 张的钱却拿 n 张；若已完成事件数大于记录 `n`，按更高的实际完成数计费。
- **仅末尾 `[DONE]` 写给客户端失败，上游已完成**：不降为请求 `n`，按上游已完成的 `completedImages` 调整计费（例如请求 `n=3`、上游完成 2 张、`[DONE]` 写失败 → 计 2 张）；归因仍为客户端取消。
- **上游 error 事件但正常 EOF/`[DONE]`**：结算不变，但显式记录 `upstream/stream/stream_scanner_error`，不再被当作成功请求。

### 4.5 例：流式超时

假设某请求预扣 1000 quota，流式中途空闲超时（OpenAI 家族对外 504；Gemini 按 §4.2 返回最终响应），已收到部分文本、本地估算 prompt+completion = 200 quota：

- `SettleAbnormalStreamEnd` 结算 200 quota；
- 预扣 1000 → 实扣 200，差额 800 退回；
- 消费日志 `partial_settled=true`，不会整笔退回 1000；
- 客户端收到流错误/504（已出流时可能是 SSE error 事件）。

---

## 5. 异步任务退款

### 5.1 提交阶段：durable 之前失败

`executeTaskSubmissionWith`（`controller/relay.go`）：

- 预扣发生在调用上游之前（`PreConsumeBilling`）。
- 普通组织任务在上游请求期间续租。插入前先锁定账本会话，已退款的会话不能再绑定新任务。渠道初始用量和任务一同写入，后续结算只计差额。插件直接返回 `SUCCESS` 时，插入时保存按提交额度结算的计划。直接返回无用量的 `FAILURE` 时，保留实际预扣并写入全额退款决定。两条路径在提交中断后都能由重试任务接管。
- 任务成功插入 DB 前（`durable=false`）任何失败都会在 defer 中执行 `Billing.Refund`：
  - 选渠道失败、请求体读取失败
  - 上游提交失败 / 重试耗尽
  - 客户端在 reserve / insert 前断开
  - 提交后需要加价但 `Reserve` 额度不足
  - 任务 DB 插入失败
- 任务成功落库并 `durable=true` 后，不再同步退款；即使随后结算或协议返回失败，也由任务记录承担后续生命周期。

### 5.2 任务终态失败：全额退任务预扣

入口：`RefundTaskQuota`。

触发：
1. **上游任务失败**：Suno/视频等轮询/批量更新到终态 FAILURE（`UpdateSunoTasks` / `UpdateVideoTasks` / `failTaskFromPoll`）
2. **轮询失败达到阈值**：
   - 单次轮询 404/410：直接判失败并退款
   - 401/403（auth）、429/5xx（transient）、传输错误、解析/识别失败、hook 错误等：累计 `PollFailures`；连续达到 `TASK_POLL_MAX_FAILURES`（默认 20，`<=0` 关闭）后置 FAILURE 并退款；成功收到非终态状态会清零计数
3. **任务超时清扫**：
   - `TASK_TIMEOUT_MINUTES` 默认 **1440 分钟（24 小时）**；`<=0` 表示关闭（清扫时间按配置值，不固定为 24 小时）
   - 每次任务轮询前清扫：`progress != "100%"`、状态非 success/failure、`submit_time < now - TASK_TIMEOUT_MINUTES` → 置 FAILURE 并退款
   - 注意：`TASK_TIMEOUT_MINUTES<=0` 且 `TASK_POLL_MAX_FAILURES<=0` 时，超时清扫与连续轮询失败截止都关闭，任务不会因这两个机制自动失败退款
4. **缺少上游任务 ID**：无法继续查询的任务 → 置 FAILURE 并退款
5. **其他终态失败**：轮询适配器/插件返回失败状态

退费内容（个人任务）：
- 全额 `task.Quota`：
  - 钱包/订阅资金来源退回
  - 令牌额度退回
  - 回减用户累计用量和渠道累计用量
  - 写 `LogTypeRefund`（type=6）退款日志（含 `task_id`、`reason`）
  - 成功后把 `task.Quota` 清 0（失败则保留，供重试/对账）
  - 通过状态 CAS 保证至多退一次

组织任务：
- 走组织账本 `RefundTaskOrganizationQuota`：有账本会话走 `RefundWithToken`（写组织账本退款记录），无会话走负额 post-consume 反向记账；个人钱包/令牌不动。
- 组织退款路径在个人 `type=6` 退款日志与个人 `task.Quota=0` 更新之前返回，**不写个人任务退款日志、不走个人 `task.Quota=0` 更新**；核对以组织账本退款记录/`organization_billing_records` 为准。

旧系统遗留任务例外：
- `TaskRefundLegacyCutoff = 1771718400`（2026-02-22 00:00:00 UTC）。
- 仅超时清扫和“缺少上游任务 ID”这两条补偿路径会判断：`SubmitTime < cutoff` 的任务标记失败但**不退款**，并清掉 `quota` 避免可再次退款。

### 5.3 任务成功：差额退/补

个人任务成功依次可能：
- tiered_expr 任务：按最终 `UsageFacts` 重算
- 自动时长（`duration: -1`）：按上游实际时长折算
- adaptor `AdjustBillingOnComplete`
- token 重算

`RecalculateTaskQuota` 负差额写退款日志（type=6），正差额补扣。

轮询拿到成功结果后，在写入 `SUCCESS` 的同一次条件更新中保存结算计划和待结算标记。计划包含目标额度、精确值可用性、用量和饱和信息。固定价格等无需调整的任务直接保留预扣。零预扣任务如有实际费用，也会进入结算。

首次结算与后台重试使用同一份计划。进程中断或数据库写入失败时，`async_refund_retry` 可在租约释放或过期后接管，无需重新请求上游或读取最新价格。成功任务只处理差额，不能进入失败任务的整笔退款流程。历史上没有待结算标记的成功任务不会被批量重新扣费。

旧版失败任务可能带有待结算标记但没有计费计划。重试者取得租约后先重新读取任务，在扣退之前单独保存缺失的计划。即使后续账务事务回滚或模型价格改变，再次接管仍使用首次保存的决定。

资金、令牌、渠道用量和任务状态在同一事务提交。使用主库记录差额日志时，日志写入失败也会回滚该事务。独立日志库沿用提交后写入方式，单独的日志写入失败不会触发重复扣退。使用组织会话时以组织账本为准。

**组织任务限制**：组织任务在提交落库后已按提交时额度完成组织账本结算。完成阶段对组织自动时长任务明确跳过折算（`IsOrganizationBilling` 分支），且已结算的组织会话不能以不同金额再次结算（`organization idempotency conflict`；tiered/adaptor 调整若金额不同也可能失败并保留原结算）。因此**不能承诺组织任务按实际用量退补**，对账按提交阶段的组织结算额核对。

### 5.4 Midjourney 任务

- 提交阶段：组织计费预扣在 HTTP 失败/落库失败/上游非成功时立即退；个人计费落库成功后扣费。
- 异步构图阶段（`controller/midjourney.go`）：
  - 上游任务超过 1 小时且进度未到 100%，或上游标记失败（`FAILURE/FAILED/CANCEL/TIMEOUT/UNKNOWN` 等）；
  - 进度 100% 且状态为失败；
  - 若 `task.Quota != 0`，CAS 推进终态成功后调用 `RefundMidjourneyQuota` 全额退。
- 个人任务退款：退回钱包额度、令牌额度，回减用户/渠道用量，写 `type=6` 退款日志；成功后清 `Quota=0`。
- 组织任务退款：走组织账本 `RefundMidjourneyOrganizationQuota`（有会话 `RefundWithToken` 写组织账本退款记录；无会话负额 post-consume 反向记账），个人钱包/令牌不动；在个人 `type=6` 退款日志及个人 `Quota=0` 更新之前返回，不以个人任务退款日志作为到账依据。

---

## 6. 组织账本超时 / 崩溃修复退款

组织计费的所有预扣都是 `organization_billing_sessions` 账本会话；正常请求失败退款走 `OrganizationFunding.RefundWithToken`：
- 把尚未结算的会话整笔退回组织；
- 退回组织已用额度与令牌额度（同事务）；
- 写组织退款账目记录（继承结算时的价格锚定与汇率时间）；
- `RefundedQuota` 幂等，重复调用只退剩余差额；令牌退款由 `TokenRefunded` 保证只退一次。

崩溃/超时由 `organization_billing_repair_task` 每分钟回收：
- `pre_consumed` / `failed` 且 `expires_at` 已到期的会话；
- `repairing` 但 `last_heartbeat_at` 超过 60 秒租约的会话；
- 认领后按会话、普通异步任务（`model.Task`）的顺序加锁复核。普通任务仍在执行或等待结算时跳过退款，由任务轮询、超时处理或结算重试接管。没有关联普通任务的过期会话仍可退款，退款失败标记 `failed` 并保留重试。
- 此检查不查询 `model.Midjourney`。如果 Midjourney 任务插入后、提交结算前进程中断，即使任务仍在运行，过期修复也可能退回预扣。遇到这种情况应按会话和任务 ID 核对组织账本。
- 成功轮询按相同顺序加锁并保存终态。若提交时的组织结算被中断，即使是固定价格任务也会保存原额度等待结算。已结算会话沿用原账本金额。
- 已退款会话晚到的成功结果仍保留 `SUCCESS`，任务净扣费记为 0，并在 `billing_context.organization_session_refunded` 留下核账标记。只有与任务同时记入渠道用量、带有 `channel_quota_recorded` 标记的任务，才在同一事务冲回对应额度。旧任务无法仅凭预扣证明渠道已入账，需人工核对。

会话 TTL 为 `2 × StreamingTimeout`：默认 `STREAMING_TIMEOUT=300s` → 600s；仅当 `2 × StreamingTimeout <= 0`（如设为 0 或负数）时回退 60 秒，**没有 60 秒下限**（例如 `STREAMING_TIMEOUT=1` 时 TTL 为 2 秒）。长流、非流式和异步任务有各自心跳续租（长任务轮询时也 touch 会话），正常请求不会因单次心跳抖动被当孤儿退款。

---

## 7. 不退费 / 不整笔退的情况清单

| 情况 | 行为 | 原因 |
|---|---|---|
| 正常成功结束 | 不退（只有实际 < 预扣退差额） | 已按实际用量结算 |
| 预扣阶段失败（余额不足/参数非法） | 无扣款，无需退款 | 未产生预扣 |
| 换渠道重试中单次失败 | 不单独退/扣 | 一份预扣复用，按最终结果结算/退款 |
| 流式已出流后异常结束 | 部分结算，不退整笔 | 上游已开工，防平台倒贴 |
| 客户端在上游完成前断开（图片流） | 保留请求 `n` 计费，不降档退 | 防逃单 |
| 图片流仅 `[DONE]` 写失败、上游已完成 | 按已完成图片数计费 | 上游已完成；仅客户端归因取消 |
| 异步任务已 durable 落库 | 不立即退款 | 任务已受理，由异步生命周期处理 |
| 旧任务（< 2026-02-22）在超时/缺任务 ID 补偿路径 | 不退款，仅清 quota | 历史数据策略 |
| 已结算 / fundingSettled / 已退款 | 不再重复退 | 幂等保护 |
| 资金来源已结算但令牌调整失败 | 不再退资金，仅日志 | 防止资金双退 |
| `streamErr != nil` 流式桥早退（error 对象/本地解析失败） | 仍全额退（当前留存差异） | 与上游可能已计费之间存在缺口 |
| 上游明确 4xx/5xx（出流前） | 全额退 | 失败请求，通常无上游成本 |
| 非流式成功但 usage 全 0 | 结算 0 → 全额退，留 quota=0 消费日志 | 无计费信息，结构性全退 |
| 违规罚金 | 失败可退预扣，但罚金仍可能收 | 违规处罚独立计费 |

---

## 8. 客服沟通口径

### 8.1 常见问题

**Q1：上游 5xx 报错，用户会被扣费吗？**
- 非流式、或流式尚未进入流处理的上游 4xx/5xx：不会，预扣全额退回。
- 流式已进入处理（上游已接受 200 流式响应）后异常结束（客户端断开、空闲超时、上游流截断等，含尚无任何分片的零分片中断）：按已掌握用量/估算部分结算（零分片至少 prompt 估算），剩余预扣退回；用户会在账单看到实际部分用量。这是为了覆盖上游已经产生的成本，按“已使用部分”收费；详见 §4.3。

**Q2：为什么用户看到 504/502 错误还有扣费？**
- 504 空闲超时、502 扫描器/不完整流、499 客户端断开等是 OpenAI 家族流错误出口的映射码；此时上游通常已开工并产生费用，我们按已掌握 usage 或本地估算结算，不整笔免单；详见 §4。
- 注意协议差异：Gemini 零分片空闲超时仍按 prompt 估算并标记异常，但返回 `nil` error 生成最终响应，不返回 504；不要用 504 反查所有 Gemini 超时。

**Q3：为什么请求失败退款了，但上游说已经计费？**
- 对用户按“是否拿到可交付结果”退费；平台承担上游已经发生但用户未获得服务的成本。上游账单由平台另行对账，不向用户二次收费。

**Q4：异步任务多久算超时？**
- 默认 `TASK_TIMEOUT_MINUTES=1440`（24 小时）；`<=0` 可关闭超时清扫。
- 连续轮询失败达到 `TASK_POLL_MAX_FAILURES`（默认 20 次；`<=0` 关闭）也会提前失败并退款。
- 注意配置条件：若 `TASK_TIMEOUT_MINUTES<=0`，超时清扫关闭；若同时 `TASK_POLL_MAX_FAILURES<=0`，连续失败截止也关闭，任务不会因这两个机制自动失败退款（仍可能因上游明确失败/404 等终态失败）。修改 `TASK_TIMEOUT_MINUTES` 后清扫时间按配置值计算，不一定是 24 小时。
- Midjourney 单独按 1 小时超时处理。

**Q5：任务提交失败为什么有时上游已经有任务 ID？**
- 上游已受理但网关在 durable 落库前失败（DB/额度 reserve/客户端取消），对用户全额退款；上游孤儿任务由平台侧处理，不影响用户。

**Q6：图片流断开为什么没有按实际完成张数退款？**
- 上游完成前客户端断开时，故意保留请求 `n` 计费防止逃单；只有上游已完成、仅最终 `[DONE]` 写失败时，才按 `completedImages` 实际完成张数计费（例如 n=3 完成 2 → 计 2）。

**Q7：为什么任务失败有的退款、有的只退差额？**
- 失败任务全额退预扣；个人成功任务按最终实际时长/表达式/token 重算，只有实际小于预扣时退差额。
- 组织任务在提交时已按提交额度结算，完成阶段通常不按实际重算/退补（见 §5.3）；不要把个人任务的差额规则套到组织任务。

**Q8：怎么核对一笔退费？**
- **同步请求失败退款**：不写 `type=6`；按 `request_id`、日志“请求失败，返还预扣费”、系统错误日志及实际资金/订阅/组织账本记录核对。该日志只证明后台退款已发起，不代表已完成；后台退款失败时系统错误日志有记录且不会对同一会话自动重试。
- **个人任务/Midjourney 退款**：看 `type=6` 退款日志（含 `task_id`、`reason` 或 `pre_consumed_quota`/`actual_quota`）；退款失败保留 `task.Quota`，需重试或人工对账。
- **组织任务/Midjourney 退款**：不写个人 `type=6`，也不走个人 `task.Quota=0` 更新；按组织账本退款记录（`organization_billing_records`）核对。
- 正常消费看 `type=2`；错误日志 `type=5` 带错误来源/类别字段。`stream_status.partial_settled=true` 只表示走了流式部分结算路径，`other.settle_failed=true` 只覆盖文本结算路径，均不能单独证明扣款/退款实际成功；需结合实际资金账本、退款结果和系统错误日志。
- 提供请求 `request_id`、模型、时间、渠道/任务 ID 可定位对应日志。

### 8.2 对外表述建议

- 使用“**按最终实际用量计费，失败退预扣，流式异常按已掌握用量部分结算**”作为统一口径，避免“出错就全额退”的绝对表述。
- 对上游成本：表述为“平台承担上游已发生但未向用户计费的成本”，不要说“上游不收钱”或“上游必然退款”。
- 对超时/轮询失败：明确区分“任务失败退款”和“请求级错误退款”，二者入口和退款记录不同（个人任务 type=6、同步请求/组织账本见 §8.1 Q8）。

---

## 9. 上游 / 对账沟通要点

CubeRouter 的用户侧退费规则独立于上游发票；但为了对账和减少平台承担成本，需要和上游确认以下口径：

### 9.1 建议向每家上游确认的问题

1. **失败请求是否计费**：HTTP 4xx/5xx、鉴权失败、参数错误、限流请求是否产生费用？
2. **客户端断开/超时**：流式响应已开始后客户端断开或空闲超时，上游是否继续生成并计费？能否在中途/错误事件中提供累计 `usage`？
3. **流式 usage 位置**：usage 是否固定在最后事件，还是可能出现在 `message_delta` / `usageMetadata` / error 事件中？
4. **任务模型**：
   - 提交成功后任务失败/取消/超时是否退款？
   - 任务失败状态与原因是否稳定返回（便于我们判断终态退款）？
   - 同一请求重复提交是否幂等，能否按客户参考 ID 查询/取消？
5. **对账字段**：是否提供 `request_id` / `upstream_request_id`、模型、用量、计费金额、任务 ID、错误码、时间窗口。
6. **部分流/中断计费**：如果上游已返回部分内容后中断，是否按实际生成 token 计费？是否有最小计费单位？

### 9.2 场景对照表

| 场景 | CubeRouter 用户侧处理 | 需要上游提供/确认 |
|---|---|---|
| 上游明确 4xx/5xx（未出流） | 整笔退用户预扣 | HTTP 状态与 JSON 错误体、request id；确认不向渠道计费 |
| 上游 200 但 body 错误/解析失败 | 整笔退用户预扣（平台承担） | 返回结构稳定、错误码/usage；是否能避免 200+错误体混用 |
| 流式已进入处理后断开/超时（含零分片） | 部分结算，退差额；`partial_settled` | 断连后是否计费；流中 usage 字段 |
| 流式 error 事件（上游 200） | 部分结算或退款按路径 | error 事件是否带 usage/能否统一 HTTP 状态 |
| 异步任务失败/超时 | 全额退任务预扣 | 终态失败原因、是否退款、对账字段 |
| 任务已受理但网关落库失败 | 全额退用户预扣（平台承担/孤儿任务） | 幂等提交、按客户参考 ID 查询/取消能力 |
| 任务成功实际 < 预扣（个人任务） | 退差额 | 实际时长/用量事实字段（tiered/时长计费）；组织任务提交时已结算，不自动按实际差退补（§5.3） |

### 9.3 对账/沟通材料建议

每次对账提供：
- 我方 `request_id` 与上游 `request_id`
- 时间（UTC/北京时间）、模型、渠道/上游账号、计费来源
- 请求状态（成功/失败/部分结算/退款）、`quota`、日志类型（个人消费 type=2 / 个人任务及差额退款 type=6 / 错误 type=5）；同步请求退款无 type=6，组织退款按组织账本记录
- 流式标记：`partial_settled`、`end_reason`、usage 来源（标记不等于资金结算成功，需结合资金账本/退款结果）
- 任务：`task_id`、状态、失败原因、是否 duplicate/孤儿；组织任务另取组织账本记录

---

## 10. 已知差异与后续改进项

这些是当前策略下的“平台可能承担上游成本”或已知留存差异，供商务/上游沟通时说明：

1. **流式桥 `streamErr != nil` 早退**：部分 Responses/Gemini 桥在上游 error 对象或本地解析失败时直接返回错误，仍走全额退款，没有按已掌握 usage 部分结算。
2. **非流式 usage 缺失**：Claude/Responses 某些非流式路径没有估算回退，usage 全 0 → `Settle(0)` 全额退；上游可能已计费。
3. **非流式成功后才失败的罕见分支**：响应 remarshal/二次解析失败在结算前报错 → 全额退。
4. **上游 HTTP 200 但解析/转换/审核失败**：目前保守整笔退；部分固定单价场景理论上可按次计费，但未交付时仍按失败处理。
5. **Studio 输出审核失败 / 未提交**：上游已生成但用户无交付，平台承担。
6. **异步任务上游已受理但网关落库失败**：用户退款，上游可能产生孤儿任务，需平台另行对账/清理。
7. **图片流断开按请求 `n`**：是防逃单策略，可能高于实际完成数；属于产品口径选择。
8. **旧任务 cutoff 例外**：2026-02-22 前的历史任务在超时/缺任务 ID 补偿路径不退费。

> 变更记录：2026-10-08 流式异常结束改为按已掌握用量部分结算（PR #134）；2026-12-23 图片流终端 `[DONE]` 写失败按已完成图片数计费并保留客户端取消归因。

---

## 11. 配置与实现索引（内部参考）

### 11.1 关键配置/常量

| 名称 | 默认值 | 说明 |
|---|---|---|
| `STREAMING_TIMEOUT` | `300` 秒 | 流式空闲超时；组织会话 TTL = `2 × StreamingTimeout`（≤0 时回退 60s） |
| `TASK_TIMEOUT_MINUTES` | `1440`（24h） | 异步任务超时清扫；`<=0` 禁用（此时无超时清扫兜底；若轮询失败阈值也关闭则二者都不自动触发） |
| `TASK_POLL_MAX_FAILURES` | `20` | 连续轮询失败阈值；`<=0` 禁用（仅当 `TASK_TIMEOUT_MINUTES>0` 时仍有超时清扫兜底；两者都关闭时无这两个自动兜底） |
| `TaskRefundLegacyCutoff` | `1771718400`（2026-02-22 00:00 UTC） | 旧系统遗留任务在超时/缺任务 ID 路径不退款 |
| 组织账本修复租约 | 60 秒 | `OrganizationBillingRepairLeaseSeconds` |
| 组织账本修复周期 | 1 分钟 | `organization_billing_repair_task.go` |
| 会话 TTL | `2 × StreamingTimeout`；仅 `2×StreamingTimeout <= 0` 时回退 60s | 默认 `STREAMING_TIMEOUT=300` → 600s；无 60s 下限（如 `STREAMING_TIMEOUT=1` → 2s）；支持心跳续租 |
| `quota` 换算 | `1 USD = 500,000 quota`（默认值） | `QuotaPerUnit` 可通过系统配置修改，对账前先核对实际配置值 |

### 11.2 关键文件/函数

| 路径 | 职责 |
|---|---|
| `controller/relay.go` | Relay 最终失败退款 defer；任务提交 `!durable` 退款；任务插件协议 |
| `service/billing.go` / `service/billing_session.go` | `PreConsumeBilling` / `SettleBilling` / `BillingSession.Refund` |
| `service/funding_source.go` | 钱包/订阅资金源预扣与退款 |
| `service/organization_billing.go` / `organization_billing_repair_task.go` | 组织账本预扣/结算/退款/过期修复 |
| `service/stream_abnormal_settle.go` | `SettleAbnormalStreamEnd` 流异常部分结算 |
| `service/text_quota.go` | `PostTextConsumeQuota`，实际用量多退少补 |
| `service/task_billing.go` / `service/async_billing.go` | `RefundTaskQuota`、`RecalculateTaskQuota`、组织任务退款 |
| `service/task_polling.go` | 任务轮询、超时清扫、失败退款触发 |
| `service/midjourney.go` / `controller/midjourney.go` | Midjourney 提交计费与构图失败退款 |
| `relay/image_handler.go` / `service/studio_image_review.go` | Studio 图片审核/提交失败路径 |
| `relay/channel/openai/*` / `claude/*` / `gemini/*` | 流式异常结算、图片流计费、协议桥错误退款 |

### 11.3 日志标记

| 日志 | 含义 |
|---|---|
| `type=2` Consume | 消费日志，`quota` 为实际结算金额 |
| `type=6` Refund | 退款日志（任务/MJ/任务差额退款；不含同步请求 `Refund()` 的预扣退还，组织退款看组织账本记录） |
| `type=5` Error | 错误日志，`other.error_source/category/failure_cause` 标注来源 |
| `stream_status.partial_settled=true` | 流式异常结束进入部分结算路径的消费日志标记；**不代表资金结算成功**，需结合资金账本/退款结果/系统错误日志核对 |
| `other.settle_failed=true` | 文本结算路径记录的结算失败标记（钱可能未实际扣减，需对账）；并非所有结算路径都有此标记 |
| 任务退款 `other.task_id` / `reason` / `pre_consumed_quota` / `actual_quota` | 个人任务退款与差额对账凭证 |
| `organization_billing_records` 组织账本退款/结算记录 | 组织任务/Midjourney/请求退款、差额结算的对账依据（不写个人 `type=6`） |
