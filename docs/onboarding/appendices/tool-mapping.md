# 附录 IA：工具映射（内部）

> 规范主文见 [供应商准入验收标准](../supplier-onboarding-standard.md)。本附录描述工具映射为 CubeRouter 内部测试工具，本附录仅供 cuberouter 内部使用，不随主标准分发。

## IA.1 当前工具覆盖

基于 **2026-12-21** 版 `llm-api-test`（含 `compatibility` / `profile` / `sanity` / `semantics` / `latency` / `throughput` / `cache` / `soak` / `report` / `list`，以及 gate、rate 模式；PR #33–#37）与基线产物：

### 一致性与功能（文本三协议）

- `compatibility` 默认 **53** 条用例：chat 17 / responses 19 / messages 17；含 21 条负例（auth-invalid、auth-missing、missing-model、missing-required、invalid-param、missing-tool-output、orphan-tool-output）、工具完整闭环（真实调用 ID + 结果回传 + 最终收据；multi-tool 多调用 distinct receipts；thinking-tool 思考历史闭环）、多轮记忆（`ALPHA-7`）、截断终态（`*:truncation`）、`stream-usage`（终态标记 + usage 字段/求和）；每模型默认约 65 次请求（12 条用例发第二轮请求）。
- **208** 条 opt-in probes（chat 72 / responses 81 / messages 55 = 44 条采样边界 + 125 条能力参数 + 39 条视觉探针）：
  - 采样边界：`temperature`/`top_p`/`stop`/`stop_sequences`/`logprobs`/`top_logprobs` 边界、`max_tokens` 系边界（含 0/-1/上限 393216/393217）、`stream`/`stream_options` 校验、`user_id`/`user` 长度与非法字符等。
  - 能力参数：`thinking`/`reasoning` effort 枚举与映射值（`minimal`/`medium`/`xhigh`/`ultra`）、默认思考、`budget_tokens` ignored、思考+工具、三协议 reasoning/thinking 历史回传（带/不带 tools、missing 负例）、工具历史续写（`tool-history-continuation`）、`tool_choice`、tool name/schema 边界、`strict` 强制工具参数校验、多工具、自定义/builtin 工具（responses custom `apply_patch`）、结构化输出/JSON 转义、协议兼容/忽略字段等。
  - 视觉探针：内联 base64 PNG/JPEG/GIF/WebP、`detail`、MIME mismatch、`file_data`、`developer` role、两图、损坏数据、角色负例等。
  - 事实记录：`reasoning_present`、`tool_call_present`、`budget_exhausted`、`json_escape_ok`、`tool_args_schema_ok`、`logprobs_present`、`image_answer_ok`；拒绝响应不带事实。
- **`profile` 与基线对比**：`profile` 从基线生成 reviewed 快照（`-o` 必填、per-format 非流式 `basic` 预检、未 review 拒绝、模型名不一致告警），`compatibility --profile` 按 outcome + facts 对比（PASS / FAIL / INCONCLUSIVE / NOT_RUN，profile 外探针为 `NOT_RUN`）；四态判定、intent（positive / negative / probe）、逐交互 evidence（请求体、HTTP 状态、finish/terminal、raw usage 与 `usage_issues`、error 对象、计时、原始响应）。
- **`sanity`**：内置 `sanity-v1` 18 条确定性质量小题（算术/逻辑/代码/SQL/抽取/指令遵循各 3 条）；三协议、非流式、关闭思考、2048 输出上限；标量答案去首尾空白精确匹配、JSON 答案结构化对比；全部通过退出 0，否则退出 1；`-o` 输出逐题 evidence、domains 与结果。
- **`semantics`**：opt-in、仅观察的 `semantics-v1` 套件（每协议每模型 13 次非流式请求）：reasoning effort low/high 同题（固定答案 5268，记录答案正确性、输出/推理 token 及 high_effort more/same/less）、temperature 0 ×3 一致性、temperature 1 ×4 多样性、temperature 1 + `top_p: 0.01` ×4 一致性；采样请求关闭思考、32 输出上限。只记录 facts，不进入 profile 或准入门槛，仅请求失败时退出 1；`report` 识别为观察项，不产生差异行。
- **DeepSeek 基线产物**：`profiles/deepseek-flash.yaml`（208 probes，154 accepted / 54 rejected，reviewed 2026-12-21）、`baselines/deepseek-flash/*.json`（默认 compat 53 条、profile 自检 53+208；latency/cache-groups 保持 2026-12-18 基线）、`baselines/deepseek-flash/official-contract.md`（字段级契约对照；含 2026-12-21 文本补齐、缺失/孤儿工具输出负例实测）；默认兼容用例唯一非 PASS 为已知的 `chat:invalid-param`（官方忽略 `max_completion_tokens`）。

### 容量、性能与稳定性（文本三协议）

| 命令 | 覆盖内容 |
|---|---|
| `latency` | 默认 pong 10×5；`--scenario short\|long-input\|long-output\|all`：每协议每场景 20×1 串行、确定性答案断言；opt-in `reasoning` 场景（多段算术 prompt、固定答案校验，不并入 `all`；latency 20×1 / throughput 3×1）；`--scenario gate` TTFT 门槛：六档输入长度（lt6k…128-256k）、关思考、输出 1000、共享前缀缓存 + 唯一尾缀、warmup + steady、≥100 有效样本（`--p99` 300）、≥5 分钟稳态、按 A.5.1 标准阈值判定，`--tier`/`--declared-*`/`--messages-total-input`；`--fresh-connection`（每请求新建连接）；指标 TTFB（首响应体字节）、TTFT（首正文增量，排除 reasoning）、Total、Valid observed/total、Slow（>5s/>10s/>20s，双分母）、nearest-rank 分位数、失败保留在分母 |
| `throughput` | 长输出 3×3 或固定并发；TPOT / TPS（OTPS）/ completion、prompt token / 聚合输入吞吐 / cache 命中；`--input-tokens`（约 N token 填充）、`--prompt-salt`（加盐去缓存）、`--max-output-tokens`、`--reasoning-effort none`（messages 发 `thinking: disabled`）；`--scenario reasoning` reasoning-load 预设（吞吐/时延） |
| 连接观测 | benchmark 与 soak 接入 `httptrace` `GotConn`：`reused` / `new` / `was_idle` / `idle_ms` / `attempts` / `retried`（`attempts > 1` 表示 net/http 在陈旧连接后重试）；benchmark `requests[].conn` + `Conn: reused A/B, new C, retried D`，soak `conn: reused X/N turns, new Y, retried Z` 与 idle-probe/failure 连接标签；`--fresh-connection` 应显示 `reused 0/N, new N` |
| `cache` | 三设计：**session**（8 turns、system+tools+增长历史、三协议，非流式）、**groups**（8 组 × 4 阶段 prewarm → warm1 → cold → warm2，偶/奇组交换顺序，prewarm 后 cache-wait，流式）、**ttl**（`--design ttl --ttl-wait <声明 TTL>`：prewarm → 等待 cache-wait → warm 命中确认 → 空闲等待 ttl-wait → 重发同前缀 `after`；verdict `cache expired` / `cache retained` / `inconclusive`，仅 `cache expired` 退出 0）；字段 observed/missing（值 0 = observed）；messages total-input 契约 unconfirmed/exclusive/inclusive；token 覆盖率、warm 命中率、cold pollution、warm-vs-cold TTFT 中位数（带符号）、verdict（cache observed / no cache observed / inconclusive） |
| rate 模式 | `--rps` / `--duration` / `--max-in-flight` 开放环；offered/achieved、sent/shed/completed/incomplete、429/5xx 计数、in-flight p50/p90/p99/max；加盐无缓存；禁止自动重试 |
| `soak` | 默认 1h；chat / responses / messages；短/长 turn；空闲探测 1m/5m/10m；stall 看门狗；失败分类（conn/timeout/stall/dropped/http-429/http-5xx/http-4xx/other）；可用率、失败时间线/分类计数、时延漂移桶、空闲探测；连接复用/重试观测（`conn: reused/new/retried`，idle probe/failure `conn` 明细）；`soak.max_consecutive_fail` 可通过失败时间线派生，报告尚未直接输出 |

### 证据输出与标准交付物

- `-o report.json`：per-case `evidence`、逐请求 `requests[]`（tpot_ms / otps / tokens / cache / started_at / finished_at / answer_ok / `conn` 等）、profile 元数据；基线 JSON 产物可复用为对照。
- **`report` 标准交付物导出**（无网络）：`report --out-dir <新目录>`（必须不存在，复测使用新 work 目录，不覆盖旧证据；拒绝已有目录），自动识别输入 `compatibility` / `sanity` / `semantics` / `benchmark` / `cache-session` / `cache-groups` / `cache-ttl` / `gate` / `soak`；`--baseline` 按 format + case ID 对比 compat/sanity 并标记 `基线共有`。输出：
  - `scorecard.json`（兼容性/质量/semantics 观察/gate/cache-soak-benchmark 汇总、差异计数、`cache_ttl_not_expired` 等）；
  - `report.md`（E-5 准入报告草稿：测试对象/冻结配置/时间窗/各层结果/缺测标记/差异摘要/证据索引）；
  - `decision-record.md`（E-6 判定记录草稿：逐入口初判、P1/P2、gate/cache 事实、基线共有、计费/例外/签署占位）；
  - `diffs.csv`（E-4 整改表：用例 ID、协议/模态、基线/供应商结果、差异、P1/P2、业务影响、整改建议、验收条件、状态、证据路径）；
  - `evidence/`：`layers/`（脱敏输入报告与 scorecard）、`requests/`（逐用例脱敏请求/响应/流式证据）、`diffs/diffs.csv`、`manifest.json`（排序后的 path/bytes/sha256）；
  - `evidence.zip` + `evidence.zip.sha256`（确定性 ZIP：交付物 + `evidence/`，固定 mtime；打包前扫描凭据样模式，命中则拒绝；sidecar 为 `sha256sum` 兼容格式）。
  - 脱敏：敏感 JSON key（`api_key`/`authorization`/`x-api-key`/`secret` 等）、`Bearer` token、`sk-...`、URL 凭据与敏感 query 参数递归替换；markdown/元数据同样脱敏。`semantics` 仅作观察项不产生差异行；cache TTL 的 `inconclusive` 须单列人工复核，不当作确认缺陷（不记入确认 P1）；其余非 `cache expired` 结果生成 `cache:ttl:<format>:<model>` P1 差异行。
  - E-1/E-2/E-3 声明、承诺核验、计费对账、例外豁免与最终签署仍由人工补齐；`INCONCLUSIVE` / `NOT_RUN` / `NO_BASELINE` 不得写成通过。

### 流程门禁与安全护栏

- **契约门禁**：配置文件必须显式 `contract_reviewed: true` 并记录 `contract_review_note`（来源、日期、关键变更）；`compatibility` / `profile` / `sanity` / `semantics` / `latency` / `throughput` / `cache` / `soak` 在未通过门禁时退出 2，不发任何请求；`report` / `list` / `version` 不发请求、不受此门禁限制。
- **预算/安全护栏**（可选 `limits` 配置，HTTP 客户端层统一执行）：`max_requests`（整次运行最大请求数）、`timeout_seconds`（单请求超时 1–600s）、`max_output_tokens`（拒绝显式输出上限超限的请求）、`max_input_bytes`（请求体上限）、`max_estimated_cost` + `input_cost_per_million`/`output_cost_per_million`（按请求体字节上界与输出上限做保守累计费用预留）；拒绝发生在 HTTP 调用前并带 `guard:` 错误，已收集证据保留。
- **不覆盖**：`-o` 输出默认拒绝覆盖已有文件（除非显式 `--force`）；`report --out-dir` 必须为新目录；复测使用新 work 目录、不覆盖旧证据。凭据建议仅通过环境变量（`OPENAI_API_KEY` 等）提供，证据/报告导出前脱敏。

## IA.2 仍为 TODO

1. **多模态适配**：图像生成/编辑（`/v1/images/generations`、`/v1/images/edits`）、视频异步任务（提交/状态/轮询/产物）、TTS/ASR（`/v1/audio/speech`、`/v1/audio/transcriptions`）的用例矩阵、指标采集与计费核验工具尚未实现。
2. **计费与用量核验工具化**：e2e 扣费对账、消费日志 quota 校验、失败/429/取消退费、异常结束结算、任务计费单位（按张/按秒/按字符/按次）对账尚未工具化。
3. **剩余探针/声明与协议缺口**（非通用文本准入门槛的按需项；见 `official-contract.md` §9）：
   - 视觉/声明项（归 #1/供应商声明）：外链图片 URL、Files API `file_id`、图像尺寸/数量上限、document/音视频输入、视觉质量评分；
   - 协议扩展/厂商特有项：messages 不支持的 content block 类型、流式 custom tool call（responses `apply_patch`）、mid-conversation system/tool 插入；
   - 端点/模型：prefix/FIM（需 `/beta` base_url）、Files API、unknown model 映射、1M 上下文档位；
   - 语义断言：已提供 opt-in `semantics` 观察（只记录 facts，不入 profile/准入硬门槛）；如需转为硬门槛需单独评审；
   - `soak.max_consecutive_fail` 报告尚未直接输出（可由 failures 时间线派生）；`httptrace` 连接观测已接入 benchmark/soak，cache/gate 尚未接入。
4. **性能/容量与可选探测基线补齐**：DeepSeek 基线当前归档 compatibility/profile（2026-12-21）与 latency/cache-groups（2026-12-18）；`throughput`、`soak`、`cache --design ttl`（需按声明 TTL 等待）、`semantics` 观察与 `--scenario reasoning` 结果尚未归档基线，按准入需要补测并标注条件/日期。
5. **其他 future work**：缓存探针中的 tool-call 往返、per-protocol cache 字段路径配置；soak 长 turn 节奏/idle-gap 扫描 preset；夜间调度与报告 diff（编排/CI 层）；工具映射文档随新能力持续同步。
