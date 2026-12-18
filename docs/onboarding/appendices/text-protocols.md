# 附录 A：文本三协议

> 规范主文见 [../supplier-onboarding-standard.md](../supplier-onboarding-standard.md)。本附录只展开文本三协议（OpenAI Chat Completions / OpenAI Responses / Anthropic Messages）的端点、必测项、事件、usage/缓存语义与性能档位。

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

### A.5.1 TTFT 门槛表（初版沿用 daocloud 手册口径）

下表仅适用于主文 §3.2 定义的 **TTFT 门槛场景**：关闭思考、输出固定 1000 tokens、稳态区间、缓存命中稳定、按输入长度档、≥100 有效请求、排除 429 与重试（并发/RPM 按推荐矩阵）。

| 输入长度档 | TTFT P90 | TTFT P50 | TTFT 平均值 |
|---|---:|---:|---:|
| < 6K | < 5s | < 2s | < 2s |
| 6–16K | < 5s | < 2.5s | < 4s |
| 16–32K | < 8s | < 4s | < 6s |
| 32–64K | < 15s | < 8s | < 8s |
| 64–128K | < 35s | < 15s | < 15s |
| 128–256K | < 70s | < 30s | < 30s |

注：来源于 daocloud《Kimi K3 模型服务客户测试指导手册》第 5 章，作为初版标准门槛；正式准入前可按模型评审校准。计时口径见主文 §3.1 与 `lat.ttft`。

### A.5.2 观察档位（单列报告，不套用 TTFT 门槛表）

| 档位 | 负载与条件 | 指标与口径 |
|---|---|---|
| 时延三场景 | `short`（短输入短答案）、`long-input`（长前缀）、`long-output`（长输出，如 JSON 数组 1..100）；每协议每场景默认 20×1 串行；可加 fresh-connection（每请求新建 TCP/TLS）；确定性答案断言 | `lat.ttfb`、`lat.ttft`、`lat.total`、`stat.slow`；分位数用 **nearest-rank**；记录 Valid observed/total；判定口径 ≥100 有效请求 |
| 吞吐 | 长输出 3×3 或固定并发；输入:输出 ≈100:1（确定性填充 prompt 指定输入规模与输出上限）；加盐去缓存（每请求唯一前缀，避免缓存命中）；关闭思考（reasoning_effort=none） | `lat.tpot`、`lat.otps`、`thru.output_tps`、`thru.input_tps`、`thru.tokens`；注明 completion 是否含 reasoning；识别「reasoning 吃光 cap、正文为空」 |
| 缓存 session | 稳定前缀（system + tools） + 增长历史；默认 8 turns；chat/responses 自动前缀缓存、messages `cache_control: ephemeral` 断点；非流式 | `cache.req_hit`、`cache.session_hit`、`cache.warm_hit`、`cache.field_presence`、`cache.verdict` |
| 缓存 groups | 默认 8 组 × 4 阶段：prewarm → warm1 → cold → warm2（偶数组）/ prewarm → cold → warm1 → warm2（奇数组）；prewarm 后 cache-wait（默认 3s）；每组独立 warm/cold 前缀；流式 | `cache.req_hit`、`cache.token_cov`、`cache.cold_pollution`、`cache.ttft_delta`、`cache.verdict`；messages 受 total-input 契约限制 |
| 容量/限流 | 开放环 offered rate；档位按输入长度 × 速率/并发；加盐无缓存；禁止自动重试 | `cap.offered`、`cap.achieved`、`cap.errors`（429/5xx）、`cap.shed_incomplete`、`cap.inflight`、`cap.point`；429 错误码与限流维度对齐 |
| 稳定性 soak | 默认 1h，短/长 turn 混合（如每 10 个 long turn）；空闲探测 1m/5m/10m；stall 看门狗 | `soak.turns`、`soak.classes`、`soak.ok_rate`（初版 ≥99%，分母为执行 turns）、`soak.max_consecutive_fail`、`soak.idle_probe`、`soak.drift`；当前工具支持 chat/messages |

重试政策：所有测量类阶段禁止自动重试；每次尝试计入尝试/发送分母；429/5xx 单列并计入失败分类；指数退避仅作为生产客户端建议。

## A.6 文本承诺表样例

供应商在 F-2 中按声明入口填报；**核心项**与可选性能承诺区分如下（示例值仅占位，请以实际模型/报价填写）：

| 字段 | 示例/说明 | 核心项 | 留空处理 |
|---|---|---|---|
| 声明入口端点（chat / responses / messages） | 例：`https://upstream.example/v1/chat/completions` 等 | 是 | 缺任一核心项 → 该入口最高「有条件通过（待补）」 |
| 上下文窗口 / 最大输出 | 例：`1M / 393216 tokens`（含思考） | 是 | 同上 |
| 限流维度（RPM / TPM / 并发，必要时 IPM/TPD） | 例：`RPM 1200 / TPM 54,000,000 / 并发 64` | 是 | 同上 |
| 价格与计费单位 | 输入/输出/缓存读取/缓存写入/峰谷/其他费率；币种 | 是 | 同上 |
| 缓存声明 | 是否支持缓存、机制（自动前缀 / 显式断点）、写入/读取语义 | 是 | 同上 |
| TTFT P50 / P90（按门槛场景或输入档） | 例：`P50 2.0s / P90 5.0s @ <6K` | 否（性能承诺） | 留空仅按观察记录；TTFT 门槛场景另按 A.5.1 标准门槛判 |
| TPOT P50 / P90、OTPS P50/P90/P99 | 例：`OTPS 45/27/14 tok/s` | 否 | 留空仅按观察记录，不设标准门槛 |
| 稳定 RPM / TPM / 并发（服务承诺） | 例：`1200 RPM / 54M TPM` | 否 | 留空仅按观察记录，不设标准门槛 |
| 可用性 / SLA | 例：`≥99%`（测试窗内） | 否 | 留空按 soak 可用率标准门槛判（§7.1） |
| 模型/版本、声明入口范围、签署人/日期 | 冻结对象 | 是（随表） | — |

说明：已填承诺必须复测达标；不达标按实测修正或整改复测；复测后承诺值固化；承诺值变更触发复测。
