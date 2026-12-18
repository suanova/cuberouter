# cuberouter 供应商接入准入验收标准 — 设计文档

日期：2026-12-17
状态：设计稿（待评审）
交付物：标准文档（非代码）。工具映射见附录 E（基于 2026-12-18 版 llm-api-test 的覆盖与剩余 TODO）。

## 1. 背景与目标

### 1.1 现状

cuberouter 接入新上游供应商 / 新模型的依据目前散落在多处：

- `docs/import-models/` 的导入与定价规程、逐模型 e2e quota 验证；
- `llm-api-test`（2026-12-18 版：compatibility 默认 35 用例 + 194 probes/profile 基线对比，latency/throughput/cache/rate/soak 报告）；
- DeepSeek-V4.1-Flash 客户自测与报告工具包（同请求契约 + 基线对比 + 差异整改 + 证据打包）；
- 各供应商自带测试手册（如 fncompute 表 A/表 B、daocloud TTFT 档位表）。

结果是：没有一份对外可发布、对内可判定的统一标准；同款模型不同供应商无法按同一口径横向比较；
供应商不清楚我们会测什么、要交什么。

### 1.2 目标

制定《cuberouter 供应商接入准入验收标准》，作为**准入验收（接入测试）**的统一依据：

- **对内**：给出可复核的「通过 / 有条件通过 / 不通过」判定，判断上游供应商提供模型的指标是否合适；
- **对外**：供应商可据此了解测试范围、口径、前置输入与交付要求，并配合准备；
- **范围**：文本三协议（OpenAI Chat Completions / OpenAI Responses / Anthropic Messages）、图像生成与编辑、视频生成任务、语音/音频（TTS、ASR 及声明支持的音频多模态入口）；
- **两层必做 + 横切计费核验**：
  1. **层 1 一致性与功能验收**：同请求契约 + 基线对比 + 差异/整改/复测 + 证据留档；
  2. **层 2 容量、性能与稳定性验收**：latency / throughput / cache / rate / soak；
  3. **计费与用量核验**：贯穿两层（usage 字段正确性 + e2e 扣费对账 + 异常/失败/退费结算正确）。
- **工具映射**：以 2026-12-18 版 `llm-api-test` 为准，附录 E 写当前工具覆盖（层 1 文本 probe/profile 基线对比 + 层 2 各子命令）与剩余 TODO；不再展开命令级映射。

### 1.3 成功标准

- 新供应商/新模型按标准即可知道要交什么：接入信息表、承诺表、凭据与测试预算；我们按标准产出统一报告与判定。
- 任意两条准入记录可比较：相同指标名、相同口径、相同分母、同一套证据结构。
- 判定能显式区分「硬门槛未过」「承诺值未达」「基线共有现象」「未测/不可比/缺测」。

## 2. 非目标与反目标

### 2.1 非目标

- 不做模型能力榜/智力评测：质量题只做 sanity check，不代表整体能力。
- 不做模型身份鉴定/反作弊：不能仅凭响应证明「原厂直连」。
- 不做生产期持续 SLA 监控（生产侧用 cuberouter `perf_metrics`；OpenRouter 式的 uptime/throughput 持续指标可后续补充）。
- 不替代 `docs/import-models/` 的定价导入步骤，不设计商务谈判流程。
- 本期不做工具实现。

### 2.2 反目标（写出来也算失败）

- 只有指标清单，没有定义/公式/分母/测试条件/阈值，无法据以判定。
- 把「参数被接受」当「语义生效」、把「HTTP 200」当「完整成功」、把「缺字段」当「0」、把「短时测试」当「SLA 承诺」。
- 把基线共有的异常归责供应商。
- 内部评分/权重混入对外版本，导致文档无法外发。

## 3. 约束与已定决策

- **语言与载体**：中文 Markdown，放 `docs/onboarding/`；主标准 1 篇 + 附录 6 篇：
  - `supplier-onboarding-standard.md`（主标准，规范）
  - `appendices/text-protocols.md`（A 文本三协议）
  - `appendices/image.md`（B 图像）
  - `appendices/video.md`（C 视频）
  - `appendices/audio.md`（D 语音/音频）
  - `appendices/tool-mapping.md`（E 工具映射，内部）
  - `appendices/templates.md`（F 模板）
  - 我的决定：主文单独可读、可外发；模态细节放附录便于分模态维护；对外分发时移除标注「内部」的章节。
- **结构**：方案 A（用户已选）——一份主标准 + 分模态附录；内部评分作为主文末尾的「内部评审规则」章节，显式标注，对外版剔除。
- **指标口径**：与 cuberouter 生产指标对齐（`pkg/perf_metrics`：延迟 P50/P95/P99、TTFT、成功率、TPS；容量：RPS、in-flight、503 拒绝率；见 `docs/superpowers/specs/2026-09-03-perf-trend-capacity-design.md`），并补齐测试专用口径（TTFB、TPOT、OTPS、缓存命中率、soak 失败分类）。
- **参考来源（informative，注明查阅日期 2026-12-17）**：
  - `llm-api-test`（2026-12-18 版）的 README/design、基线产物（`profiles/`、`baselines/`）与报告示例；
  - DeepSeek-V4.1-Flash 测试包的 `测试口径与边界.md`、`官方详细测试口径.md`、`使用与交付流程.md`、`交付验收.md`；
  - 阿里百炼限流与错误码文档、火山方舟错误码文档、OpenRouter Provider Routing 文档。
- **阈值政策**：
  - 布尔型硬门槛定死（P1 差异=0、usage 完整、quota 对账差值=0 等）。
  - 数值阈值两层：供应商承诺值（填报并经复测固化，参考 fncompute 表 A/表 B 流程）+ 标准最低准入门槛（初版建议值，标注待评审校准）。
  - 文本 TTFT 档位表直接采用行业手册口径（daocloud 第 5 章，按输出 1000 tokens 计）作为初版：<6K P90<5s / P50<2s / avg<2s；6–16K 5s / 2.5s / 4s；16–32K 8s / 4s / 6s；32–64K 15s / 8s / 8s；64–128K 35s / 15s / 15s；128–256K 70s / 30s / 30s。
  - **TTFT 门槛场景**（仅此场景套用上表）：关闭思考、输出固定 1000 tokens、稳态区间、缓存命中稳定、按输入长度档、≥100 有效请求、排除 429 与重试（并发/RPM 用 daocloud 推荐矩阵）。加盐无缓存、100:1 输入输出、容量/soak 等测量单列报告，不套用该表。
  - 图像/视频/语音首版给建议起点并标「待校准」；核心为承诺值核验 + 布尔硬门槛。
  - 内部评分/权重仅用于内部横向参考（同模型多供应商比较与优先级），不影响正式判定；对外不发布。
- **承诺表缺失规则**：承诺表核心项必填（各声明入口端点、上下文/最大输出、限流维度、价格与计费单位、缓存声明）；缺任一核心项 → 该模型不得判「通过」，最高「有条件通过（待补）」。性能承诺（TTFT/TPOT/OTPS/可用性等）可留空，留空项按标准最低门槛判定；已填项必须复测达标。
- **多入口判定规则**：每个声明入口（协议/模态）独立判定；模型/渠道级按「按入口限定范围」汇总——部分入口通过时整体「有条件通过（限定范围）」，仅通过入口可准入，失败入口不准入；无入口通过则「不通过」。
- **重试政策**：所有测量类阶段（latency / throughput / cache / rate / soak）禁止自动重试；每次尝试都计入发送/尝试分母，429/5xx 单列计数并计入失败分类；重试仅用于诊断复现且不计入统计；指数退避仅作为生产客户端建议与 429 错误体核验，不是测量流程。
- **内部与外发**：单一源文件；显式标注「内部」的章节 = 内部评审规则（评分/权重/横向对比）、附录 E 工具映射、计费核验中的站内价目表达式/日志与 quota 细节（对外只说明「会做计费核验及判定」）。对外分发时按标记剔除，本期不另出独立文件。
- **时间与版本**：证据时间按 UTC 保存，报告可另显示北京时间；标准带版本（首版 v0.1 草案）、生效日期、修订记录。
- 不涉及代码改动。

## 4. 方案选择

| 方案 | 内容 | 取舍 | 结论 |
|---|---|---|---|
| A 一份主标准 + 分模态附录 | 主文定共用口径与判定；附录按模态；内部评分单列 | 单一事实源；内外共用；模态门槛改动不影响主文；内部节需显式标注 | **选中** |
| B 对外手册 + 内部评分卡两份 | 对外只讲测试；内部分开讲权重/例外 | 内部分数不暴露；两份同步维护成本高 | 拒绝（A 的内部节可剥离，已覆盖收益） |
| C schema-first，标准即配置 | 指标/公式/门槛为 YAML/JSON，工具直接产出标准报告 | 最可复现；须先做工具与多模态适配 | 暂不采用；列为工具增强阶段的后续方向 |

## 5. 主标准章节结构（规范内容大纲）

### 0 文档信息

版本、状态、适用范围、修订记录、对外分发说明（哪些章节为内部）。

### 1 术语与总则

定义：供应商（上游）、渠道、模型（客户端可见名）、上游模型名、被测渠道、指定基线（官方直连或双方约定的参考渠道，不按地址外观判断身份）、请求契约、基线对比、差异、整改、复测、证据、准入验收、承诺值、硬门槛、内部评分。

总则：

- 同协议、同请求、同预算/思考/鉴权条件对比；跨协议不机械比较；
- 未测 ≠ 通过；缺测单列；缺失 ≠ 0；
- 差异先归因（基线共有 / 适配差异 / 供应商缺陷）；
- 每个结论附证据；短时测试不承诺高峰 SLA；
- 角色：供应商（信息/承诺表/凭据/预算/整改）、cuberouter 技术对接（冻结对象/执行/证据/报告）、业务负责人（承诺确认/准入决议/例外批准）。

### 2 准入流程

1. **前置输入与对象冻结**：
   - 接入信息表（附录 F-1）：模型 ID、各协议/模态端点与鉴权、支持范围、上下文/最大输出/默认思考、参数限制、异步任务接口（提交/查询/产物）、媒体规格、价格与计费单位、限流维度（RPM/TPM/TPD/并发/IPM 等）、缓存机制与承诺、错误码清单、测试凭据（环境变量）、测试预算、联系人。
   - 供应商承诺表（附录 F-2）：模型级承诺值（上下文/最大输出、TTFT/TPOT/OTPS、稳定 RPM/TPM/并发、缓存命中率、可用性、限流维度、计费口径与价格）；**核心项必填**（各声明入口端点、上下文/最大输出、限流维度、价格与计费单位、缓存声明），缺核心项不得判「通过」（最高「有条件通过（待补）」）；性能承诺可留空、留空项按标准最低门槛判，已填项必须复测达标。复测后承诺值固化，不达标按实测修正（参考 fncompute 填报与验收流程）；承诺值变更触发复测。
   - 唯一基线：由 cuberouter 指定（官方直连或 cuberouter/双方认可的参考渠道）；基线凭据由 cuberouter 提供，基线调用计入 cuberouter 基线预算、不占供应商测试预算；可复用已归档且配置/用例版本/缓存条件一致的基线，否则重测或标 NOT_COMPARABLE；无基线标 NO_BASELINE，不得声称与官方一致。
   - 护栏：单渠道最大请求数、单请求超时、输出 token 上限、估算费用上限；不测超预算/极限/付费平台工具；401/402/429 记录证据并停止有效鉴权调用；凭据只进环境变量不进报告。
   - 契约核验：核对当前官方文档（模型、端点、字段、默认思考、媒体限制），记录来源 URL、日期、关键变更；契约核验通过前不得全量执行。
2. **顺序**：层 1 → 层 2 + 计费核验（可并行执行，两项都必做）→ 汇总判定 → 差异整改与复测 → 归档与准入决议。
3. **复测触发**：模型版本/别名、上游后端、端点/鉴权、价格/计费单位、承诺值变更、重大事故、周期复检。

### 3 指标字典（核心章节）

每个指标给：指标 ID、名称、定义、公式/口径、分母与缺失规则、数据来源、备注/边界。分组与要点：

- **统计口径**：样本量 n、有效观测（Valid observed/total）、缺失数；失败保留在尝试分母；无正文失败不计入首字样本但保留在全部请求分母；>5/10/20s 慢请求比例同时给有效首字分母与全部请求分母；分位数 P50/P90/P95/P99 采用最近秩（nearest-rank，与 `pkg/perf_metrics` 保守口径一致；引用线性插值口径的数据时注明来源）；记录 started_at/finished_at 与测试时间窗，UTC 保存。
- **延迟**：TTFB（首个响应体字节）、TTFT（首个正文内容增量/完整正文 SSE 事件：chat `content`、responses `response.output_text.delta`、messages `text_delta`，排除 reasoning/thinking 增量；≠首字节、≠思考首字）、Total/E2E（到终态）、TPOT（= (Total−TTFT)/completion_tokens，口径注明是否含 reasoning）、OTPS/TPS；非流式不报 TTFB/TTFT/TPOT。
- **吞吐**：输出 tok/s、输入 tok/s、completion tokens（含/不含 reasoning 分开）、可见正文 vs 仅思考、TPOT。
- **容量/限流**：offered 与 achieved 的 RPS/RPM/TPM；sent/shed/completed/incomplete；429/5xx 计数与比例；in-flight p50/p90/p99/max；容量点（满足 SLO 的最大可持续速率的定义）；限流维度（RPM/TPM/并发/IPM/TPD）与 429 错误码分类。
- **缓存**：请求命中率（命中 token>0 请求数 / 有有效命中字段请求数）；token 覆盖率（同语义分母下 sum(hit)/sum(total input)，Chat/Responses 用 inclusive 分母；messages 的 total-input 契约默认 unconfirmed，确认后按 exclusive（total=input+cache_read+cache_creation）或 inclusive 计算，未确认只报原始字段与请求级命中率、不算覆盖率）；session 命中率与 warm 命中率；groups 设计 4 阶段（prewarm/warm1/cold/warm2，偶/奇组交换 warm1 与 cold 顺序）、warm-vs-cold TTFT 中位数（带符号）、cold pollution 计数；字段 observed/missing 分开（字段存在且值 0 = observed，缺失 ≠ 0）；cache_write；verdict（cache observed / no cache observed / inconclusive）；TTL 与污染说明。
- **稳定性**：soak 计划/执行 turn 数、ok/failed、失败分类（conn / timeout / stall / dropped / http-429 / http-5xx / http-4xx / other）、可用率、空闲探测结果、时延漂移桶、最长连续失败。
- **一致性与功能**：四态判定 PASS / FAIL / INCONCLUSIVE（无能力结论：无 HTTP 响应或完成前读错/超时）/ NOT_RUN（basic 门禁跳过或 profile 无条目）；意图 positive / negative（预期 4xx 且带 error 对象，排除 408/429）/ probe（观察，不判能力通过）；profile 对比要求 outcome 与 facts（`reasoning_present` / `tool_call_present` / `logprobs_present` / `image_answer_ok`）全匹配；用例通过率（按协议/类别/意图）；truncation 单列；覆盖（已执行/跳过原因/未测）；比较状态 NO_OBSERVED_DIFFERENCE / DIFFERENCE / NO_BASELINE / NOT_COMPARABLE / NOT_RUN；差异分级 P1/P2；工具闭环率；流式完整性；错误码一致性；usage 完整性（含 `usage_issues`）与逐交互 evidence。
- **用量与计费**：usage 字段完整率与求和一致性；缓存读写字段语义；网关记录 vs 上游回执；e2e quota 对账差值；流式/非流式计费一致性；预扣/结算/异常结束结算；失败/429/取消的退费或不计费；任务计费单位（张/秒/字符/次/credit）与倍率核验。
- **任务（异步）**：提交成功率与提交响应时延、任务成功率、提交→终态成功时延 P50/P90、轮询成功/失败、产物获取成功率/时延、状态机正确性、并发任务容量、任务配额。
- **判定术语**：硬门槛 / 承诺值核验 / 观测分档。

### 4 第 1 层：一致性与功能验收

- 原则与判定语义：PASS / FAIL / INCONCLUSIVE / 负例 PASS；比较状态；P1（阻断类：入口/协议 basic 失败、正文或结构错、工具闭环断、流不完整、usage 缺失、图像缺失、任务不能完成、产物不可读等）/ P2（兼容适配类：可选字段差异、错误码映射、忽略参数、额外字段等）；基线共有不归责。
- 用例域（每域的最小必测清单；模态细节见附录）：
  1. 鉴权与入口：有效/缺失/错误凭据、路径、不存在模型/无权限；声明协议 basic。
  2. 参数与边界：必填/缺失/类型/范围/边界、多轮、system/instructions、stop、max tokens（截断）、temperature/top_p、结构化输出（json_object/json_schema）、seed 等。
  3. 思考/推理控制：默认档位、有效/非法枚举、关闭、预算含思考、思考与工具限制、返回分块/字段。
  4. 流式：SSE 分片、UTF-8 跨块、正文/思考/工具增量重组、终态标记（`[DONE]` / response.completed / message_stop）、流内错误、usage 回执、中断判定。
  5. 工具：单/多调用、参数 JSON 合法、调用 ID 关联、结果回传闭环、tool_choice、并行调用、思考历史回传、自定义工具。
  6. 错误：HTTP 状态、error 结构与 code/type/param、负例预期拒绝、错误分类与基线对齐；429 自然观察不主动撞限。
  7. 用量回执：usage 必有字段、求和、缓存字段、reasoning 计数、缺失≠0。
  8. 多模态输入（声明入口）：角色/格式/base64/URL/尺寸/数量/detail 与负例。
  9. 质量 sanity：算术/逻辑/代码/SQL/抽取/指令遵循小题（非能力榜）。
  10. 异步任务（视频等）：提交契约、状态机、查询、终态错误、产物可读、规格（时长/分辨率/帧率/音频）、续作/remix（若声明）。
  11. 图像/音频专用契约（附录 B/D）。
- 证据：每条差异附脱敏请求/响应/SSE/时间/usage/断言及基线证据路径；不得伪造基线；保留失败分母。

### 5 第 2 层：容量、性能与稳定性验收

通用测试条件必须记录：协议、模式（思考开/关）、输入长度档、输入:输出比例（≈100:1）、加盐无缓存 vs 缓存两组分开、并发/速率、预热、时长、样本量、客户端位置、测试窗口（高峰/闲时）。**重试政策**：测量类阶段禁止自动重试，每次尝试计入发送/尝试分母，429/5xx 单列计数并计入失败分类；重试仅用于诊断复现且不计入统计；性能统计不使用重试样本。**TTFT 门槛场景**严格按第 3 节定义（关闭思考、输出 1000 tokens、稳态、缓存命中稳定、≥100 有效样本、排除 429/重试）；其他测量单列报告，不套用门槛表。

- **5.1 时延**：短输入（≤1K、短输出）、长输入（按上下文档）、长输出；串行/低并发（工具 `--scenario all`：每协议每场景 20×1 串行，可加 `--fresh-connection`，带答案断言）；TTFT（首正文）、TTFB、Total、慢请求比例；每协议每场景默认 20 样本（探索口径）或 ≥100 有效样本（判定口径）。TTFT 门槛场景另按第 3 节定义（工具预设待补，见附录 E）。
- **5.2 吞吐**：长输出（3×3 或固定并发）；TPOT、TPS/OTPS、输入/输出吞吐、可见正文比例；默认思考吃预算导致无正文的陷阱需显式记录并关思考复测（`--reasoning-effort none`）。
- **5.3 缓存**：会话形态（session：system + tools + 增长历史，8 turns）或受控组（groups：8 组 × 4 阶段 prewarm/warm1/cold/warm2，偶/奇组交换 warm1 与 cold 顺序，prewarm 后等待 cache-wait）；请求命中率与 token 覆盖率分别报；messages 须先确认 total-input 契约（unconfirmed 默认不计算覆盖率）；cold 仍命中记 cold pollution；warm-vs-cold TTFT 中位数为带符号测量值；字段缺失与值为 0 分开；不以提速当命中证据。
- **5.4 容量与限流**：开放环 offered rate（工具 rate 模式 `--rps --duration --max-in-flight`，加盐无缓存，禁止自动重试）；档位（输入长度 × 速率/并发）；指标 offered/achieved/shed/incomplete/429/5xx/in-flight/TTFT；容量点定义；识别「不返回 429、靠排队吸收」的过载；按承诺 RPM/TPM/并发验证；429 错误码与限流维度对齐；指数退避仅作为生产客户端建议与 429 错误体核验。
- **5.5 稳定性 soak**：默认 1h（6–24h 可扩展）；短/长 turn 混合；空闲探测 1m/5m/10m；stall 检测；失败分类；可用率；时延漂移；多协议并行；不把 1h 当 24h SLA（当前工具支持 chat/messages，responses 待补，见附录 E）。
- **5.6 多模态性能**：按附录 B/C/D 的专用指标执行（图像生成时延与成功率、视频提交→完成时延与任务成功率、语音首包与 RTF 等）。

### 6 计费与用量核验（横切必做）

- 用量字段正确性复核（缓存命中/未命中/写入、reasoning、截断、流式/非流式）。
- **e2e 扣费对账**：按站点当前价目（ModelRatio/CompletionRatio/CacheRatio/CreateCacheRatio/tiered_expr/ImagePrice/VideoPrice/ModelPrice）计算期望 quota，与实际消费日志 quota 比对；逐计价模式至少覆盖一正例 + 一边界；差值要求 0。（站内价目表达式、日志与 quota 字段细节标注「内部」，对外版本只说明会做计费核验及判定。）
- 计费语义：流式 vs 非流式一致；预扣与结算差额；异常结束部分结算/零分片兜底不产生错扣；失败/429/取消不计费或正确退费；任务失败退费。
- 任务计费单位核验：图像按张/分辨率、视频按秒×分辨率×时长（含音频开关）、TTS 按字符（汉字计 2 等）、按次、extend/续作补差。
- 证据：请求、响应/SSE、消费日志 quota、账单/退费记录。

### 7 判定规则

- **7.0 判定粒度**：按「供应商渠道 × 模型 × 声明入口（协议/模态）」逐入口判定；模型级与渠道级按「按入口限定范围」汇总。硬门槛、承诺值核验、必测覆盖都在入口内评估；未测项不参与通过。
- **7.1 硬门槛**（任一不过 → 该入口不通过；具体数值以主文表 + 附录表为准）：
  - 层 1：声明入口 basic 通过；凭据/模型权限正常；必测类别执行且断言通过；P1 差异=0；流式终态完整；工具闭环；usage 必需字段完整且求和一致；任务可达 SUCCESS 且产物可读。
  - 层 2/计费：承诺速率内 0 429/5xx、0 shed/incomplete、achieved/offered ≥95%；soak 可用率≥99%（初版建议）且无系统性 stall/dropped/conn；TTFT 门槛场景达标；e2e quota 差值=0；失败/429 不计费或正确退费；流式/非流式计费一致。
- **7.2 承诺值核验**：已填承诺实测不得劣于承诺（时延/限速）或不得低于承诺（吞吐/缓存/可用性）；不达标按实测修正或整改复测。核心项缺项 → 该入口不得判「通过」（最高「有条件通过（待补）」）；留空性能承诺按标准最低门槛判。
- **7.3 入口判定**：
  - **通过**：适用硬门槛全过；必测类别全覆盖执行且断言通过；已填承诺全部达标；无未闭合 P1；计费核验通过。
  - **有条件通过**：硬门槛全过，但存在以下之一：已填承诺未达并按实测修正/限定范围；核心承诺缺项待补；存在未闭合 P2 差异（附整改/使用限制）；非红线必测项 INCONCLUSIVE/NOT_RUN（待补测）。必须写明限制范围与复测条件。
  - **不通过**：任一硬门槛失败；或红线必测项未测（无法确认红线）。
- **7.4 模型/渠道级汇总（按入口限定范围）**：
  - 所有声明入口通过 → 通过；
  - 部分入口通过、部分为有条件通过/不通过 → **有条件通过（限定范围）**：仅通过的入口/范围可准入，失败入口不准入并在判定记录列明；
  - 没有入口通过 → 不通过；
  - 渠道级同理按模型汇总，并列出可准入范围。
- **7.5 内部评分（仅内部参考）**：维度（一致性/功能/时延/吞吐/容量/缓存/稳定/计费）、权重、等级（A/B/C）、加权汇总、多供应商横向对比；只用于内部分级/优先级，不改变正式判定；标注「内部，对外分发时移除」。
- **7.6 例外与不可归责**：例外/豁免需负责人批准并留痕；基线共有异常不归责供应商；外部媒体 URL 不可达单列；INCONCLUSIVE 不计通过。

### 8 交付物、报告与留档

- 交付物：接入信息表、承诺表、冻结清单/测试计划、层 1 报告（覆盖 + 断言 + 差异整改）、层 2 报告（JSON + 摘要）、计费对账表、证据包（脱敏 + manifest + SHA256）、判定记录。
- 报告必含：测试对象、冻结配置、时间窗（UTC/北京时间）、基线实际数据、供应商数据、缺测/不可比标记、指标口径版本。
- 留档：原始证据不删；复测用新 work 目录不覆盖旧证据；Key/内部信息脱敏。

### 9 复测与变更

单项复测按用例 ID；复测仍先做预检；定向复测不得写成全量复测；整改验收条件逐项确认；证据追加保留。

### 10 参考资料

链接与查阅日期（llm-api-test、DeepSeek 测试包、阿里百炼、火山方舟、OpenRouter、cuberouter perf spec）。

### 内部评审规则（标注「内部，对外分发时移除」）

- 内部评分仅作横向参考，不改变正式判定；维度/权重/等级（A/B/C）给出初版供内部评审校准。
- 对外分发时按章节标记剔除：本节、附录 E、计费核验中的站内价目表达式/日志与 quota 字段细节。本期不另出独立外发文件。

## 6. 附录内容

### 附录 A：文本三协议

- 端点与鉴权（`/v1/chat/completions`、`/responses` 或 `/v1/responses`、`/v1/messages` 按站点实际），model 占位；默认思考与参数差异；
- 必测用例域与最小断言（映射主文第 4 节）；
- SSE 事件与终态（三种协议各自）；
- usage / cache 字段语义（Chat/Responses inclusive，Anthropic 需确认）；
- 性能档位：TTFT 表（初版采用 daocloud 档位表）、吞吐/缓存/容量/soak 参数与样本量；
- 文本承诺表样例（上下文/最大输出/限速/TTFT/TPOT/OTPS/缓存）。

### 附录 B：图像

- 端点：`/v1/images/generations`、`/v1/images/edits`（若声明）；参数与规格（prompt、size/分辨率/比例、n 上限、格式、参考图、响应 url/b64_json）；
- 必测：生成/编辑成功、参数边界与负例、格式与尺寸核验、响应结构、错误码、usage/计费；
- 指标：成功时延 P50/P90、成功率、规格符合率、按张吞吐与并发/IPM、按张/分辨率计费对账；
- 初版建议门槛标注待校准。

### 附录 C：视频

- 异步任务链路：提交（插件原生路由或 `/v1/tasks/:pluginKey`）→ 轮询状态 → 产物（artifacts/content）；参数（模型、prompt、首帧/参考图、时长、分辨率/比例、音频开关、seed）；
- 必测：提交参数校验、状态机（queued/running/success/failure）、轮询契约与幂等、终态错误、产物可读取/规格（时长/分辨率/帧率/音频）、续作/remix/extend（若声明）；
- 指标：提交成功率/提交响应时延、任务成功率、提交→成功时延 P50/P90（可分辨排队 vs 生成则分列）、轮询成功率/时延、产物获取成功率/时延、并发任务容量、计费（按秒×分辨率×时长、音频开关、失败退费）。

### 附录 D：语音/音频

- TTS：`/v1/audio/speech`，流式/非流式、voice/voice_id、格式/采样率/码率、输入字符上限；指标：首音频字节时延、总时延、RTF（音频时长/生成耗时）、成功率、格式有效、字符计费对账（汉字计 2 等口径）、并发/RPM；
- ASR/转写：`/v1/audio/transcriptions`（multipart、格式、语言、时间戳/响应格式、长音频）；指标：成功率、时延/RTF、文本合理性、时长 usage 与计费；
- 音频多模态输入：并入文本三协议的多模态输入用例。

### 附录 E：工具映射（标注内部，基于 2026-12-18 版 llm-api-test）

**当前工具已覆盖（文本三协议）**：
- **层 1**：`compatibility` 默认 35 用例（chat 11 / responses 13 / messages 11；含 15 条负例、工具闭环、stream-usage、auth/missing/invalid）；194 条 opt-in probe（chat 69 / responses 75 / messages 50：44 采样边界 + 111 能力 + 39 视觉，facts：`reasoning_present` / `tool_call_present` / `logprobs_present` / `image_answer_ok`）；`profile` 从基线生成 reviewed 快照，`compatibility --profile` 按 outcome+facts 对比（PASS/FAIL/INCONCLUSIVE/NOT_RUN，profile 未 review 拒绝、模型名不一致仅告警）；四态判定、intent、逐交互 evidence（request/HTTP status/finish/terminal/usage+usage_issues/error/timing/response）。DeepSeek 基线产物：`profiles/deepseek-flash.yaml`、`baselines/deepseek-flash/*.json`、`official-contract.md`。
- **层 2**：latency（pong 10×5；`--scenario short|long-input|long-output|all` 20×1 串行 + `--fresh-connection` + 答案断言）；throughput（TPOT/TPS/tokens/input tok/s/cache，`--input-tokens/--prompt-salt/--max-output-tokens/--reasoning-effort none`）；cache（session 与 groups 双设计；groups=8 组×4 阶段、总输入契约、warm-vs-cold TTFT、cold pollution、verdict）；rate 模式（开放环 `--rps/--duration/--max-in-flight`：offered/achieved、sent/shed/completed/incomplete、429/5xx、in-flight）；soak（1h，chat/messages，失败分类、空闲探测、时延漂移）；指标语义对齐（TTFB/首正文 TTFT/Valid/Slow/nearest-rank 分位/失败分母）。
- **证据 JSON**：`-o` 输出含 per-case evidence、`requests[]`（tpot_ms/otps/tokens/cache/started_at/finished_at/answer_ok 等）。

**仍为 TODO（工具未覆盖，待后续增强或手工执行）**：
1. 多模态（图像/视频/音频任务渠道）适配：图像生成/编辑、视频异步任务（提交/状态/轮询/产物）、TTS/ASR 的用例矩阵与指标采集。
2. 计费 e2e 对账、消费日志 quota 校验、失败/退费/异常结束结算核验。
3. 标准报告/评分卡/准入判定记录、差异整改 CSV、证据包（manifest/SHA256）导出（当前为 JSON 证据 + 手工整理）。
4. 质量 sanity 用例集（算术/逻辑/代码/SQL/抽取/指令）及探针缺口（外链图片、Files API `file_id`、图像尺寸上限、语义断言、Files/prefix/FIM 等，见 `official-contract.md` §9）。
5. TTFT 门槛场景预设（关思考、输出 1000 tokens、稳态缓存、≥100 有效样本、分档并发/RPM）；当前 scenario 套件为 20×1 探索口径。
6. soak 的 responses 格式支持。
7. 参考包机制中尚未工具化的部分：contract_reviewed 门禁、预算护栏（请求数/费用/输出上限）、复测 work 目录不覆盖/脱敏 ZIP（`profile` 的 reviewed 标记与 JSON evidence 已有部分等价物）。

### 附录 F：模板

- F-1 接入信息表字段
- F-2 供应商承诺表字段
- F-3 对象冻结清单 / 测试计划
- F-4 差异与整改表（列：用例 ID、协议/模态、基线结果、供应商结果、差异、优先级 P1/P2、影响、整改建议、验收条件、状态）
- F-5 报告字段与证据清单（manifest/SHA256、脱敏）
- F-6 准入判定记录

## 7. 留给实现者

- 按主文与附录大纲撰写标准正文与表格，保证指标字典中的每个指标 ID 在门槛/报告章节被引用且定义唯一；
- 附录 A–D 的端点/参数/用例清单需落到可直接执行的粒度（不含工具命令）；
- 模板字段与流程章节对齐；
- 初版数值门槛标注「初版建议值 / 待校准」并注明来源（行业手册口径 vs 本项目建议）；
- 保持对外可分发版本中不含「内部」章节。
