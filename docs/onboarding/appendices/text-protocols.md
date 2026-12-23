# 附录 A：文本三协议

> 规范主文见 [供应商准入验收标准](../supplier-onboarding-standard.md)。本附录只展开文本三协议（OpenAI Chat Completions / OpenAI Responses / Anthropic Messages）的端点、必测项、事件、usage/缓存语义与性能档位。

## A.1 端点与鉴权

| 协议 | 端点（按站点实际路由） | 鉴权 | 说明 |
|---|---|---|---|
| OpenAI Chat Completions | `POST /v1/chat/completions` | `Authorization: Bearer <key>` | 流式默认开启；非流式测试需显式声明 |
| OpenAI Responses | `POST /v1/responses`（部分实现为 `/responses`，以站点实际路由与基线为准） | `Authorization: Bearer <key>` | 终态不是 `[DONE]`，见 A.3 |
| Anthropic Messages | `POST /v1/messages` | `x-api-key` + `anthropic-version`（OpenAI 兼容实现可能只支持 Bearer，按基线与契约核实并记录） | 独立的 `messages` 入口；不能与 chat 混用鉴权假设 |

- `model` 占位：`<model>`（客户端可见模型名）；上游模型名经渠道 `model_mapping` 后可能不同，测试对象须冻结两者并在报告中记录。
- 三协议默认思考与参数名不同，按基线/官方契约核验，不能互相外推：
  - Chat：`thinking: {"type": "enabled"|"disabled"}`、`reasoning_effort`；
  - Responses：`reasoning.effort`、`reasoning.summary`；
  - Messages：`thinking`（`budget_tokens` 可能被忽略）、`output_config.effort`。
- 默认思考可能是**开启**（不能把「未传参数」当关闭）；开启思考时 completion tokens 可能被 reasoning 消耗，必须结合 `finish_reason`/reasoning/usage 判断并分别测关闭思考。

## A.2 必测用例域与最小断言

下表对应主文 §4.3 的 11 个用例域，给出文本三协议的最小必测项；默认兼容用例与 probe 矩阵均以此为准。

| 用例域 | 默认兼容用例（必测） | Probe 矩阵（opt-in，需 profile 对比） |
|---|---|---|
| 1. 鉴权与入口 | 每协议 `basic`；负例：`auth-invalid`（错误 Key）、`auth-missing`（缺失鉴权）、`missing-model`、`missing-required`、`invalid-param` | — |
| 2. 参数与边界 | `system-message`/`system`/`instructions`；`response_format`（chat json_object）；`text.format`（responses json_schema）；`seed`；`text.verbosity`；缓存参数被接受：`messages:cache_control`、`responses:prompt_cache_key` | 采样边界：`temperature` 0/2/-0.1/2.1（messages 含 1/1.1）、`top_p` 0/1/1.1/0.5、`stop`/`stop_sequences` 16/17/单值、`logprobs` 0/20/21、`max_completion_tokens: 0`、`max_output_tokens` 0/-1、`max_tokens` 0/-1/上限一侧（如 393216/393217）、`stream: "invalid"`、`stream_options` 无 stream、`user_id`/`user` 512/513/非法字符 |
| 3. 思考/推理控制 | `messages:thinking`；`responses:reasoning`（effort high + summary） | 三协议 effort 枚举（none/low/high/max/minimal/medium/xhigh/ultra/invalid）、默认思考、`thinking` disabled/enabled、`budget_tokens` ignored、`reasoning.summary`、思考+工具限制、chat 历史 `reasoning_content` 带/不带 tools、`reasoning_present` 事实 |
| 4. 流式 | 每协议 `stream-usage`（终态标记 + usage 字段） | 非法 stream 类型、无 stream 的 `stream_options` 等；流式用例默认开启 |
| 5. 工具 | `chat:tool-call` / `responses:tool-call` / `messages:tool-use`（完整闭环：调用→参数 JSON→回传真实调用 ID 与结果→最终收据 `RCPT_91`） | `tool_choice` none/required/named、多工具、tool name 128/129/非法/重名、schema 空/`strict`、thinking+工具、自定义/builtin 工具、`disable_parallel_tool_use`、tool `cache_control`；`tool_call_present` 事实 |
| 6. 错误 | 负例 4xx 且带顶层 `error` 对象（排除 408/429）：auth/missing/invalid 负例 | 参数非法枚举/类型/边界拒绝；429 仅自然观察，不在层 1 主动撞限 |
| 7. 用量回执 | `stream-usage` 的 usage 字段与求和；非流式 usage | usage 缺失/字段类型/求和检查由证据记录；缺失 ≠ 0 |
| 8. 多模态输入 | —（声明支持时纳入） | 视觉探针：内联 PNG/JPEG/GIF/WebP、`detail` low/high/auto/invalid、MIME mismatch、chat `file_data`、responses `developer` role、两图、损坏数据、system/assistant role 负例、responses missing/two sources；`image_answer_ok` 事实（单图 3 / 双图 6 个红方块） |
| 9. 质量 sanity | —（另设小题集） | 算术/逻辑/代码/SQL/抽取/指令遵循小题（非榜单） |
| 10. 异步任务 | 不适用于文本三协议（见附录 C） | — |
| 11. 图像/音频专用契约 | 音频多模态输入见附录 D.3；图像生成见附录 B | — |

判定语义（引用主文 §4.1）：四态 `PASS` / `FAIL` / `INCONCLUSIVE` / `NOT_RUN`；意图 `positive` / `negative` / `probe`（`truncation` 单列）；负例 PASS = 按预期拒绝；无 profile 的 probe 只记录 observed、不判能力通过；profile 对比要求 outcome 与 `reasoning_present`、`tool_call_present`、`logprobs_present`、`image_answer_ok` 等 facts 全部匹配；profile 必须已 review；profile 外探针为 `NOT_RUN`。

默认兼容用例的负例语义：返回 4xx（排除 408/429）且带顶层 `error` 对象，才算负例 PASS；返回 200 视为 FAIL（如某些上游忽略非标准字段）。

## A.3 流式事件与终态

| 协议 | 事件/分片 | 终态标记 | 必须核验 |
|---|---|---|---|
| Chat | `data: {choices[].delta}`（content / reasoning_content / tool_calls）；`usage` 常随 `stream_options.include_usage` 在末块返回 | `[DONE]` 或带非空 `finish_reason` 的 chunk | 正文/思考/工具增量重组；参数 JSON 合法；usage 出现；断流/非法 JSON/错误事件单列；缺终态判 `dropped` |
| Responses | `response.created` → `response.in_progress` → `output_item.added/done` → `content_part.added/done` → `output_text.delta/done`、`reasoning_text.delta/done`、`function_call_arguments.delta/done`、`custom_tool_call_input.delta/done` | `response.completed` / `response.incomplete` / `response.failed`（**无 `[DONE]`**） | `sequence_number` 完整递增；按 `item_id` 重组不混多个工具；终态对象与 usage 完整；`incomplete`/`failed` 不算完成 |
| Messages | `message_start`（含 input usage）→ `content_block_start` → `content_block_delta`（`text_delta` / `thinking_delta` / `input_json_delta`）→ `content_block_stop` → `message_delta`（output usage、`stop_reason`）→ `message_stop` | `message_stop` | 按内容块 index 重组 text/thinking/input_json；usage 跨 `message_start` 与 `message_delta` 合并；错误事件单独记录 |

- 所有协议：首字节（TTFB）≠ 首个正文（TTFT，见主文 §3.3 `lat.ttft`）；纯工具响应无正文，不伪造正文 TTFT。
- 中间断流、错误事件、JSON 非法、终态缺失分别记录为失败/`dropped`，不得算完整成功。

## A.4 usage 与缓存字段语义

| 协议 | 输入/输出字段 | 缓存字段 | total-input 语义与口径 |
|---|---|---|---|
| Chat | `prompt_tokens`、`completion_tokens`、`total_tokens`；可选 `completion_tokens_details.reasoning_tokens` | `prompt_tokens_details.cached_tokens`；DeepSeek 兼容回退 `prompt_cache_hit_tokens` / `prompt_cache_miss_tokens` | **inclusive**：`prompt_tokens` 已含缓存命中 token |
| Responses | `input_tokens`、`output_tokens`、`total_tokens`；可选 `output_tokens_details.reasoning_tokens` | `input_tokens_details.cached_tokens` | **inclusive**：`input_tokens` 已含缓存命中 token |
| Messages | `input_tokens`、`output_tokens`；可选 `cache_creation_input_tokens` | `cache_read_input_tokens`、`cache_creation_input_tokens` | **unconfirmed（默认）**：不计算 token 覆盖率与 token 加权率，只报原始字段与请求级命中率；确认契约后可用 `exclusive`（total = `input_tokens` + `cache_read_input_tokens` + `cache_creation_input_tokens`）或 `inclusive`（total = `input_tokens`） |

通用规则：

- **缺失 ≠ 0**；字段存在且值为 0 记为 observed；缺失记为 missing 并单列数量。
- 求和关系校验（如 `total_tokens = prompt_tokens + completion_tokens` 等是否成立）；不成立时记 `usage_issues`。
- reasoning tokens 计入 completion 时应在 `lat.tpot`/`thru.tokens` 中注明含 reasoning。
- 流式 usage 与非流式 usage 应一致（或差异有合理解释）。
- 缓存字段只进 `cache.req_hit` / `cache.token_cov` 等统计时须带 observed/missing 计数；缺失请求不进入命中率分母。

## A.5 性能档位与门槛

### A.5.1 标准最低门槛：TTFT 与输出速度（初版建议值 / 待校准）

供应商已填 TTFT、OTPS 承诺的，按承诺值判定；未填的，按本节标准最低门槛判定（存在基线时仅作对照参考，不作为判定门槛）。核验场景为主文 §3.2 定义的 **TTFT 门槛场景**：关闭思考、输出固定 1000 tokens、稳态区间、按输入长度档、≥100 有效请求、排除 429 与重试；具体执行参数见 A.5.2。

**缓存条件**：下表数值按前缀缓存命中稳定的场景设定。文本入口必须声明支持前缀缓存，声明不支持的该入口直接判不通过（见主文 7.1）；供应商填写 TTFT 承诺时须注明缓存命中率条件。

| 输入长度档 | TTFT P50 | TTFT P90 | TTFT P99 |
|---|---:|---:|---:|
| < 6K | < 2s | < 5s | < 10s |
| 6–16K | < 3s | < 6s | < 12s |
| 16–32K | < 4s | < 8s | < 15s |
| 32–64K | < 6s | < 12s | < 20s |
| 64–128K | < 10s | < 20s | < 35s |
| 128–256K | < 20s | < 35s | < 60s |

| 指标 | 标准最低门槛 | 说明 |
|---|---|---|
| OTPS（单请求输出速度，`lat.otps`） | P50 ≥ 20 tok/s | 初版建议值，待校准。多数商用模型关闭思考时 P50 在 30 tok/s 以上，20 作为下限 |
| soak 可用率（`soak.ok_rate`） | ≥99% | 见主文 7.1，属准入门槛 |

说明：

- 以上数值为 CubeRouter 依据主流模型服务的常见表现设定的初版下限，不是某一个模型的实测值；评审校准后固化。计时口径见主文 §3.1 与 `lat.ttft`。
- **P99 的样本要求**：按最近秩计算，100 个样本的 P99 就是排序后第 99 个，只比最差的一个好一点，波动很大。P99 需 ≥300 有效请求才用于判定；样本不足时只记录，不据此判定。

### A.5.2 TTFT 门槛场景的执行参数

本节给出 A.5.1 判定场景的默认执行参数。供应商声明的额度低于下表推算值时按规则下调，并在报告中记录实际负载。表中 K 约定为 1000 tokens。

**1. 采样输入长度**：取档位上沿的 90%，并受供应商声明上下文限制。

| 输入长度档 | 采样输入 | 目标 RPM | 在途上限 | 单请求超时 | 单档运行上限 |
|---|---:|---:|---:|---:|---:|
| < 6K | 5.4K | 125 | 172 | 80s | 约 6 分钟 |
| 6–16K | 14.4K | 51 | 72 | 84s | 约 7 分钟 |
| 16–32K | 28.8K | 26 | 38 | 92s | 约 12.5 分钟 |
| 32–64K | 57.6K | 13 | 21 | 108s | 约 24 分钟 |
| 64–128K | 115.2K | 6 | 11 | 140s | 约 51 分钟 |
| 128–256K | 230.4K | 3 | 7 | 200s | 约 101 分钟 |

- 采样输入 = min（档位上沿 × 0.9，（声明上下文 − 1000）× 0.9）。结果低于档位下沿的档位记 N/A，不测。
- 按 usage 返回的实际 prompt tokens 核对采样输入。实际值落出本档的请求不计入该档样本，数量单列；落出本档的请求超过 10% 时，该档记 `INCONCLUSIVE`。
- 目标 RPM = floor（800,000 ÷（采样输入 + K））。800K TPM 是常见 1M TPM 企业额度的约 80%。
- 供应商声明额度较低时下调：声明 TPM 低于 1M 的，目标 RPM 改用 floor（声明 TPM × 0.8 ÷（采样输入 + K））；声明 RPM 低于公式值的，目标 RPM 取两者中较小者的 80%；下调后 RPM 为 0 的档位记 N/A。
- 在途上限 = ceil（1.5 × RPM ÷ 60 ×（该档 P90 门槛 + 50 秒））。50 秒是按 K 个 tokens、20 tok/s 估算的生成时间；在途请求数取决于整个请求的时长，不能只按 TTFT 估算。声明并发低于该值的，在途上限取声明并发，目标 RPM 同时下调为 floor（声明并发 × 60 ÷（该档 P90 门槛 + 50 秒））。
- 单请求超时 = 4 × 该档 P90 门槛 + 60 秒，60 秒留给 K 个 tokens 的生成。
- 单档运行上限 = 预热时长 + max（5 分钟，3 × 100 ÷ RPM）。

**2. 稳态区间**：先以目标速率预热，预热时长取 60 秒和 3 个请求中较长者，预热样本不计入；之后持续运行，同时满足 ≥100 有效请求和 ≥5 分钟才结束。不做渐进加压。需要判定 P99 的档位（供应商承诺了 P99，或按标准最低门槛判 P99），运行到 ≥300 有效请求，单档运行上限中的 100 相应改为 300。

**3. 缓存命中稳定**：

- 前缀构造：固定共享前缀 + 每个请求不超过 300 tokens 的唯一尾缀，使采样输入达到上表长度；Messages 在共享前缀与尾缀的边界加 `cache_control: ephemeral`。
- 按 A.4 的字段逐请求记录命中情况，同时满足以下三条才算「命中稳定」（分母均为稳态阶段的有效请求）：命中字段有观测的请求占 ≥95%；逐请求 token 覆盖率的中位数 ≥80%；稳态前半段与后半段的覆盖率中位数相差不超过 10 个百分点。
- 命中字段均有观测、但 warm 阶段命中全为 0（`cache.verdict` 为 `no cache observed`）的，与「支持前缀缓存」的声明不符，该入口判不通过。
- 因命中字段缺失、覆盖率不稳定或 Messages 总输入口径未确认（A.4）而无法判定的，该档记 `INCONCLUSIVE`，不判通过也不判不通过。命中字段缺失按缺失记录，不按 0 计。

**4. 输出固定 K 个 tokens**：输出上限设为 1000，prompt 要求长输出。字段按协议填写：Chat 用 `max_tokens`（DeepSeek 会忽略 `max_completion_tokens`，按契约核验供应商支持哪个字段）；Responses 用 `max_output_tokens`；Messages 用 `max_tokens`。逐请求记录实际输出 tokens：实际输出不在 900–1000 范围内的请求不计入该档 TTFT 样本，数量单列；过滤后有效样本不足 100 的，该档场景条件未成立，记 `INCONCLUSIVE`。

**5. 有效请求**：返回 2xx、到达协议终态、且有正文增量（TTFT 可观测）的请求。429 不计入有效请求，数量单列；5xx、超时、断流计为失败，计入请求总数；全程不重试。

**6. 结论规则**：

- 出现 429 或被在途上限丢弃（shed）的请求，说明没有在目标速率下完成测量。先按公式复核在途上限；上限无误仍出现的，该档记 `INCONCLUSIVE`，并作为容量风险记录。
- 到单档运行上限时有效请求不足 100，该档记 `INCONCLUSIVE`，不算通过。

### A.5.3 观察档位（单列报告，不套用 TTFT 门槛场景）

| 档位 | 负载与条件 | 指标与口径 |
|---|---|---|
| 时延三场景 | `short`（短输入短答案）、`long-input`（长前缀）、`long-output`（长输出，如 JSON 数组 1..100）；每协议每场景默认 20×1 串行；可加 fresh-connection（每请求新建 TCP/TLS）；确定性答案断言 | `lat.ttfb`、`lat.ttft`、`lat.total`、`stat.slow`；分位数用 **nearest-rank**；记录 Valid observed/total；判定口径 ≥100 有效请求 |
| 吞吐 | 长输出 3×3 或固定并发；输入:输出 ≈100:1（确定性填充 prompt 指定输入规模与输出上限）；加盐去缓存（每请求唯一前缀，避免缓存命中）；关闭思考（reasoning_effort=none） | `lat.tpot`、`lat.otps`、`thru.output_tps`、`thru.input_tps`、`thru.tokens`；注明 completion 是否含 reasoning；识别「reasoning 吃光 cap、正文为空」 |
| 缓存 session | 稳定前缀（system + tools） + 增长历史；默认 8 turns；chat/responses 自动前缀缓存、messages `cache_control: ephemeral` 断点；非流式 | `cache.req_hit`、`cache.session_hit`、`cache.warm_hit`、`cache.field_presence`、`cache.verdict` |
| 缓存 groups | 默认 8 组 × 4 阶段：prewarm → warm1 → cold → warm2（偶数组）/ prewarm → cold → warm1 → warm2（奇数组）；prewarm 后 cache-wait（默认 3s）；每组独立 warm/cold 前缀；流式 | `cache.req_hit`、`cache.token_cov`、`cache.cold_pollution`、`cache.ttft_delta`、`cache.verdict`；messages 受 total-input 契约限制 |
| 容量/限流 | 开放环 offered rate；档位按输入长度 × 速率/并发；加盐无缓存；禁止自动重试 | `cap.offered`、`cap.achieved`、`cap.errors`（429/5xx）、`cap.shed_incomplete`、`cap.inflight`、`cap.point`；429 错误码与限流维度对齐 |
| 稳定性 soak | 默认 1h，短/长 turn 混合（如每 10 个 long turn）；空闲探测 1m/5m/10m；stall 看门狗 | `soak.turns`、`soak.classes`、`soak.ok_rate`（初版 ≥99%，分母为执行 turns）、`soak.max_consecutive_fail`、`soak.idle_probe`、`soak.drift`；当前工具支持 chat/responses/messages，并记录连接复用/重试观测 |

重试政策：所有测量类阶段禁止自动重试；每次尝试计入尝试/发送分母；429/5xx 单列并计入失败分类；指数退避仅作为生产客户端建议。

## A.6 文本承诺表样例

供应商在 E-2 中按声明入口填报；**核心项**与可选性能承诺区分如下（示例值仅占位，请以实际模型/报价填写）。文本入口的核心项除下表标注的外，还包括 TTFT P50/P90：

| 字段 | 示例/说明 | 核心项 | 留空处理 |
|---|---|---|---|
| 声明入口端点（chat / responses / messages） | 例：`https://upstream.example/v1/chat/completions` 等 | 是 | 缺任一核心项 → 该入口不通过（例外需业务负责人签字） |
| 上下文窗口 / 最大输出 | 例：`1M / 393216 tokens`（含思考） | 是 | 同上 |
| 限流维度（RPM / TPM / 并发，必要时 IPM/TPD） | 例：`RPM 1200 / TPM 54,000,000 / 并发 64` | 是 | 同上 |
| 价格与计费单位 | 输入/输出/缓存读取/缓存写入/峰谷/其他费率；币种 | 是 | 同上 |
| 缓存声明 | 是否支持缓存、机制（自动前缀 / 显式断点）、写入/读取语义 | 是 | 同上；文本入口声明不支持前缀缓存即判不通过 |
| TTFT P50 / P90（按输入长度档） | 例：`P50 2.0s / P90 5.0s @ <6K`；标准最低门槛见 A.5.1 | 是（文本入口） | 同上 |
| TPOT P50 / P90、OTPS P50/P90/P99 | 例：`OTPS 45/27/14 tok/s` | 否 | 留空按标准最低门槛判；未设标准最低门槛时仅按观察记录 |
| 稳定 RPM / TPM / 并发（服务承诺） | 例：`1200 RPM / 54M TPM` | 否 | 同上 |
| 可用性 / SLA | 例：`≥99%`（测试窗内） | 否 | 留空按 soak 可用率标准门槛判（§7.1） |
| 模型/版本、声明入口范围、签署人/日期 | 冻结对象 | 是（随表） | — |

说明：已填承诺必须复测达标；不达标按实测修正或整改复测；复测后承诺值固化；承诺值变更触发复测。
