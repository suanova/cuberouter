# 附录 IA：工具映射（内部）

> 规范主文见 [供应商接入准入验收标准](../supplier-onboarding-standard.md)。本附录描述工具映射为 CubeRouter 内部测试工具，本附录仅供 cuberouter 内部使用，不随主标准分发。

## IA.1 当前工具覆盖

基于 **2026-12-18** 版 `llm-api-test`（含 `compatibility` / `profile` / `latency` / `throughput` / `cache` / `rate` / `soak`）与基线产物：

### 一致性与功能（文本三协议）

- `compatibility` 默认 **35** 条用例：chat 11 / responses 13 / messages 11；含 15 条负例（auth-invalid、auth-missing、missing-model、missing-required、invalid-param）、工具完整闭环（真实调用 ID + 结果回传 + 最终收据）、`stream-usage`（终态标记 + usage 字段/求和）。
- **194** 条 opt-in probes（chat 69 / responses 75 / messages 50 = 44 条采样边界 + 111 条能力参数 + 39 条视觉探针）：
  - 采样边界：`temperature`/`top_p`/`stop`/`stop_sequences`/`logprobs`/`top_logprobs` 边界、`max_tokens` 系边界（含 0/-1/上限）、`stream`/`stream_options` 校验、`user_id`/`user` 长度与非法字符等。
  - 能力参数：`thinking`/`reasoning`/effort 枚举与映射值（`minimal`/`medium`/`xhigh`/`ultra`）、默认思考、`budget_tokens` ignored、思考+工具、历史 `reasoning_content`、`tool_choice`、tool name/schema 边界、`strict`、多工具、自定义/builtin 工具、结构化输出格式、协议兼容/忽略字段等。
  - 视觉探针：内联 base64 PNG/JPEG/GIF/WebP、`detail`、MIME mismatch、`file_data`、`developer` role、两图、损坏数据、角色负例等；事实 `image_answer_ok`。
  - 事实记录：`reasoning_present`、`tool_call_present`、`logprobs_present`、`image_answer_ok`；拒绝响应不带事实。
- **`profile` 与基线对比**：`profile` 从基线生成 reviewed 快照（`-o` 必填、per-format 非流式 `basic` 预检、未 review 拒绝、模型名不一致告警），`compatibility --profile` 按 outcome + facts 对比（PASS / FAIL / INCONCLUSIVE / NOT_RUN，profile 外探针为 `NOT_RUN`）；四态判定、intent（positive / negative / probe）、逐交互 evidence（请求体、HTTP 状态、finish/terminal、raw usage 与 `usage_issues`、error 对象、计时、原始响应）。
- **DeepSeek 基线产物**：`profiles/deepseek-flash.yaml`（reviewed 2026-12-18）、`baselines/deepseek-flash/*.json`（compat / latency / cache-groups / profile 自检）、`baselines/deepseek-flash/official-contract.md`（字段级契约对照）。

### 容量、性能与稳定性（文本三协议）

| 命令 | 覆盖内容 |
|---|---|
| `latency` | 默认 pong 10×5；`--scenario short\|long-input\|long-output\|all`：每协议每场景 20×1 串行、确定性答案断言、`--fresh-connection`（每请求新建连接）；指标 TTFB（首响应体字节）、TTFT（首正文增量，排除 reasoning）、Total、Valid observed/total、Slow（>5s/>10s/>20s，双分母）、nearest-rank 分位数、失败保留在分母 |
| `throughput` | 长输出 3×3 或固定并发；TPOT / TPS（OTPS）/ completion、prompt token / 聚合输入吞吐 / cache 命中；`--input-tokens`（约 N token 填充）、`--prompt-salt`（加盐去缓存）、`--max-output-tokens`、`--reasoning-effort none`（messages 发 `thinking: disabled`） |
| `cache` | 双设计：**session**（8 turns、system+tools+增长历史、三协议，非流式）与 **groups**（8 组 × 4 阶段 prewarm → warm1 → cold → warm2，偶/奇组交换顺序，prewarm 后 cache-wait，流式）；字段 observed/missing（值 0 = observed）；messages total-input 契约 unconfirmed/exclusive/inclusive；token 覆盖率、warm 命中率、cold pollution、warm-vs-cold TTFT 中位数（带符号）、verdict（cache observed / no cache observed / inconclusive） |
| rate 模式 | `--rps` / `--duration` / `--max-in-flight` 开放环；offered/achieved、sent/shed/completed/incomplete、429/5xx 计数、in-flight p50/p90/p99/max；加盐无缓存；禁止自动重试 |
| `soak` | 默认 1h；chat/messages；短/长 turn；空闲探测 1m/5m/10m；stall 看门狗；失败分类（conn/timeout/stall/dropped/http-429/http-5xx/http-4xx/other）；可用率、时延漂移桶、最长连续失败（`soak.max_consecutive_fail`） |

### 证据输出

- `-o report.json`：per-case `evidence`、逐请求 `requests[]`（tpot_ms / otps / tokens / cache / started_at / finished_at / answer_ok 等）、profile 元数据；基线 JSON 产物可复用为对照。
- 当前仍以 JSON 证据 + 人工整理报告为主，尚无标准报告/证据包导出一键产出（见 IA.2）。

## IA.2 仍为 TODO

1. **多模态适配**：图像生成/编辑（`/v1/images/generations`、`/v1/images/edits`）、视频异步任务（提交/状态/轮询/产物）、TTS/ASR（`/v1/audio/speech`、`/v1/audio/transcriptions`）的用例矩阵、指标采集与计费核验工具尚未实现。
2. **计费与用量核验工具化**：e2e 扣费对账、消费日志 quota 校验、失败/429/取消退费、异常结束结算、任务计费单位（按张/按秒/按字符/按次）对账尚未工具化。
3. **标准报告与交付物**：标准准入报告/评分卡/判定记录、差异整改 CSV、证据包（脱敏 + manifest + SHA256）导出尚未工具化。
4. **质量 sanity 与探针缺口**：确定性质量小题集（算术/逻辑/代码/SQL/抽取/指令）尚未内置；探针缺口包括外链图片 URL、Files API `file_id`、图像尺寸/数量上限、语义断言、多轮/上下文契约、Files/prefix/FIM 等（见 `official-contract.md` §9）。
5. **TTFT 门槛场景预设**：daocloud 档位表所需场景（关思考、输出 1000 tokens、稳态、缓存命中稳定、≥100 有效样本、分档并发/RPM）尚无工具预设；当前 `--scenario` 为 20×1 探索口径。
6. **soak 的 responses 支持**：当前 soak 仅支持 chat/messages，responses 会话待补。
7. **参考包机制吸收**：DeepSeek 参考包的 `contract_reviewed` 契约门禁、预算/安全护栏（请求数/费用/输出上限）、复测 work 目录不覆盖、脱敏 ZIP 打包尚未工具化（`profile` 的 reviewed 标记与 JSON evidence 已有部分等价物）。
