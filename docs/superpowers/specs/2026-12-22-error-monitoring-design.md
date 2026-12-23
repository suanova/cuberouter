# 错误监控（事故定位 + 错误率趋势）— 设计文档

日期：2026-12-22
状态：已确认（2026-12-22）

## 1. 目标与范围

在管理端「模型调用分析」看板增加错误监控，回答两个问题：

1. **事故定位**：错误从几点开始、属于哪类错误（归因到客户端 / 上游 / 网关）、落在哪个渠道/上游、哪个节点、哪个模型；
2. **日常趋势**：按来源拆分的错误数与错误率时间线。

归因模型按「错误来自哪一边」分三源，后续可复用于使用日志、任务日志的错误详情展示（本次只做预留，不改这两处 UI）。

### 非目标 / 范围外

- 告警通知与阈值（下一次的目标，本次不设计）；
- 使用日志（错误日志）详情页、任务日志详情页的 UI 改造；
- 任务异步提交流程与轮询失败进入错误指标（分类器可复用，留待后续）；
- Prometheus 导出新增错误指标（后续可选，不阻塞本次）；
- 修改返回给客户端的错误响应格式；
- 历史错误数据回填（指标从部署后开始积累，历史明细仍在错误日志）。

### 反目标

- 不把客户端自身错误混入服务健康错误率；
- 不通过聚合日志表（logs）实现——日志可能在独立 LOG_DB/ClickHouse，且 `ErrorLogEnabled` 可关闭；
- 不引入外部时序存储；数据沿用主库表 + 内存桶，符合现有 `perf_metrics` / `capacity_metrics` 形态。

## 2. 现状与约束（已核实）

- 「容量（24h）」只展示 RPS、在途峰值、`rejected_503`（仅 `SystemPerformanceCheck` 过载拒绝）、`rejected_429`（仅 `ModelRequestRateLimit`）；桶粒度跟随 `perf_metrics_setting.bucket_time`（默认 hour）。
- 性能健康/渠道明细的成功率来自 `RecordRelaySample` 的 success 布尔值，不区分失败原因。
- 错误日志（`logs` type=5，`model.RecordErrorLog`）只在 `processChannelError` 写入：覆盖渠道尝试失败，`other` 已有 `error_type` / `error_code` / `status_code` / 渠道信息 / `upstream_error` 诊断；不覆盖无可用渠道、鉴权、过载 503、限流 429；没有节点字段；带重试时每次尝试各记一条；`ErrorLogEnabled` 可关；`do_request_failed` 在 `relay/channel/api_request.go` 的 `doRequest` 被 `ErrOptionWithHideErrMsg` 替换为固定文案，原始错误（DNS/超时等）只进了容器日志。
- `common.NodeName` 来自 `NODE_NAME` 环境变量，未配置回退主机名；`docker-compose.yml` 有示例配置，system-info 页对未配置实例有提示。多节点部署需保证各节点 `NODE_NAME` 稳定唯一（rollout 检查项）。
- 所有 relay 路由组都挂了 `middleware.RelayCapacity()`（当前 9 个挂载点），它最先执行并 `defer` 包裹 `c.Next()`，是统一的请求结束观察点；控制器层错误最终由 `controller.Relay` 的 `defer` 写响应。
- 数据库需同时支持 SQLite / MySQL ≥5.7.8 / PostgreSQL ≥9.6；新表迁移按 `model/main.go` 的 AutoMigrate 清单与幂等模式（参考 `PerfMetric` / `CapacityMetric`）。

## 3. 归因模型

### 3.1 三源 + 类别 + 代码

持久化三个稳定字段：`source`、`category`、`code`（字符串枚举，前端用 i18n 映射展示；未知值原样显示）。

| source | category | code | 含义/对应 ErrorCode |
|---|---|---|---|
| `client` | `request` | error_code 或 `http_<status>` | 请求校验/请求体/敏感词：`invalid_request`、`bad_request_body`、`read_request_body_failed`、`sensitive_words_detected` |
| `client` | `auth` | 同左 | 鉴权/权限/模型白名单：`access_denied`、`model_not_found`（用户访问层）、组织成员/模型权限类、401/403 状态兜底 |
| `client` | `quota` | 同左 | 个人/组织额度与预扣：`insufficient_user_quota`、`pre_consume_token_quota_failed`、`insufficient_organization_*` 等 |
| `client` | `cancelled` | 同左 | 客户端断开/取消：`stream_client_disconnected`、`request_cancelled`、context canceled |
| `upstream` | `http` | 上游 HTTP 状态码（如 `500`/`429`） | 收到上游错误响应（带 `Diagnostics`/`UpstreamStatus`）：`bad_response_status_code` |
| `upstream` | `response` | error_code | 上游响应异常：`bad_response`、`bad_response_body`、`empty_response`、`read_response_body_failed`、`prompt_blocked` |
| `upstream` | `stream` | error_code | 上游流中断/异常：`stream_idle_timeout`、`stream_incomplete`、`stream_scanner_error` |
| `gateway` | `transport` | 出站原因：`dns`/`connect`/`timeout`/`tls`/`reset`/`other` | 出站请求失败（未收到上游响应）：`do_request_failed`、`channel:response_time_exceeded`、无 `Diagnostics` 的 `bad_response_status_code`（如 WebSocket 握手失败）等 |
| `gateway` | `channel` | error_code | 渠道选择/配置/密钥：`get_channel_failed`、`channel:*`（`model_not_found` 来自 distributor 无可用渠道时） |
| `gateway` | `internal` | error_code | 网关内部：`count_token_failed`、`model_price_error`、`convert_request_failed`、`json_marshal_failed`、`invalid_api_type`、`query_data_error`、`update_data_error`、`stream_data_handler_error`、`stream_data_handler`、`aws_invoke_error` 等 |
| `gateway` | `overload` | `503` | `SystemPerformanceCheck` 过载拒绝 |
| `gateway` | `rate_limit` | `429` | `ModelRequestRateLimit` 限流拒绝 |

#### 分类判定顺序（必须按此顺序，避免上游错误被 provider 错误码覆盖）

1. **上游响应优先判定**：`service.RelayErrorHandler` 解析上游错误体时会用 `WithOpenAIError` / `WithClaudeError` 把 `errorCode` 覆盖为上游 provider 的 code（如 `rate_limit_exceeded`、`invalid_request_error`、`unknown_error`），但同函数通过命名返回值 defer 总会把 `Diagnostics`（`StatusCode` = 上游 HTTP 状态码）挂到 `NewAPIError` 上。其他直接解析上游响应的路径（各渠道 adapter / 图片响应解析 / Claude 错误事件等）通过 `WithOpenAIError` / `WithClaudeError` 构造错误时默认携带 `UpstreamStatus=statusCode` 标记来源；上游 2xx 响应体内的错误事件（Claude/OpenAI Responses 流内 error 事件、Yike 任务失败载荷等）显式用 `ErrOptionWithUpstreamStatus(真实上游状态如 200)` 覆盖为真实上游状态，避免本地合成给客户端的 500 被记成 `upstream/http/500`；本地构造的错误（`NewOpenAIError`/`InitOpenAIError`、`relay/common/override.go`、`service/violation_fee.go`）使用 `ErrOptionWithoutUpstreamStatus()` 退出该标记，避免误判为上游。归因按 `Diagnostics` 或 `UpstreamStatus` 优先：上游状态 >=400 → `upstream/http/<上游状态码>`，2xx 响应体错误 → `upstream/response/<error_code>`（`code` 不受渠道 `status_code_mapping` 改写后的 `err.StatusCode` 影响）。
2. **已知 ErrorCode 显式映射**：按上表 switch；映射可同时看 `code` 与最终 HTTP 状态（例如 `model_not_found` + 503 来自 distributor 无可用渠道 → `gateway/channel`，`model_not_found` + 4xx → 按客户端请求处理；`do_request_failed` 按 §3.2 的 `failure_cause` 细分，`canceled` 归 `client/cancelled`）。`bad_response_status_code` 只有在 `UpstreamStatus`/`Diagnostics` 记录上游响应时才归 `upstream/http`；无诊断信息的本地失败（如 WebSocket dial 失败）归 `gateway/transport/other`。
3. **未知/无 code 兜底**：按 HTTP 状态归类，保留原 code（没有则 `http_<status>`）：
   - 401/403 → `client/auth`；其余 4xx（429 除外：`gateway/rate_limit`）→ `client/request`；middleware 里临时的客户端原因 code（如 `origin_task_channel_disabled`、distributor filter kind、task-plugin intent 400）走此分支，不落入服务错误；
   - 503（既有显式 `system_overloaded` 映射之外）与其他 5xx → `gateway/internal`（过载拒绝由 `SystemPerformanceCheck` 显式写 `system_overloaded` context code，不依赖兜底）；
   - 未显式映射的 4xx 一律归客户端，5xx 归网关；新增 ErrorCode 时补上表与单测。

### 3.2 出站失败细分（DNS/连接/超时/TLS/中断）

在 `doRequest` 拿到 `relayClient.Do(req)` 的原始 `err`、尚未 `ErrOptionWithHideErrMsg` 时分类：

- `RelayErrorHandler` 的 `Diagnostics` 上游响应已优先归 `upstream/http`（见 §3.1 顺序），这里只处理没有上游响应的出站错误；
- **客户端取消优先**：`doRequest` 的 `Do` 使用 `c.Request.Context()`，客户端在拿到响应前断开会让 `Do` 返回 `context.Canceled` / `req.Context().Err() != nil` → 记 `failure_cause=canceled`，分类为 `client/cancelled`（`code=request_cancelled`），不计入服务错误率；判定放在出站原因分类之前；
- `errors.As(*net.DNSError)` 或含 `lookup` → `dns`；
- `errors.Is(context.DeadlineExceeded)` / `net.Error.Timeout()` / 含 `i/o timeout`/`Client.Timeout`（且非客户端 context 取消）→ `timeout`；
- 含 `tls:`/`x509` → `tls`；
- 含 `connection refused` → `connect`；
- `io.EOF` / `connection reset` / `broken pipe` → `reset`；
- 其余 → `other`。

结果通过新增的 `ErrOptionWithTransportCause(cause)` 挂到 `NewAPIError`（`relaykit/types` 与根 `types` 的镜像结构同步加字段/getter；纯函数分类器放在 `relaykit` 内独立小包，不依赖 gin/DB，供 relay 与后续 task 复用）。

### 3.3 计数口径

- **按请求最终结果计数**：每个失败请求记 1 次，归因取最终 `NewAPIError`（或非 Relay handler 的显式归因）的分类；重试中被换掉但最终成功的上游失败不计入错误率（明细仍在错误日志，且错误日志将带归因字段）。
- **统计范围 = 所有经过 `RelayCapacity` 的请求**（attempts 与错误同一集合，保证错误率分母一致）：覆盖 `/v1/*`、`/v1beta/*`、`/pg`、`/pg/video`、`/mj`、`/:mode/mj`、plugin 动态路由、task-plugin 协议路由（`openai_responses.create`、`openai_video.create`）。未挂 `RelayCapacity` 的路由（如 `/v1/video/generations`、`/kling/v1/*`、`/jimeng`、`/v1/tasks/:key`）不进入 attempts 也不进入错误指标。任务异步轮询（后台 goroutine）不经 HTTP 路由，不计入。
- 计入条件：最终失败（HTTP 状态 ≥400，或流已开始但 handler 返回非空 `NewAPIError`，如流中途失败）；panic 也计入（见 §3.4）。中间件拒绝（鉴权、distributor、过载 503、限流 429）计入，按 §3.4 兜底/显式归因。
- 分母：`RelayCapacity` 观察到的请求数（按 1 分钟 × 节点单独计数），用于错误率 = 错误数 / attempts；**服务错误率 = (上游 + 网关) / attempts**，客户端错误单列不计入服务错误率。
- 非 `controller.Relay` 的 RelayCapacity 路由显式打归因：`RelayMidjourney` 失败（`mjErr != nil`）按本地验证/配额/网关/传输/上游异常细分（`code==30` 的饱和 429 记 `gateway/overload`；带 `FromUpstream` 标记的解析上游响应记 `upstream/http/<上游状态码>` 或 `upstream/response/<归一化 code>`，上游错误状态下的 body 读取/解析失败也保留该标记；无 `FromUpstream` 的本地 `read_response_body_failed` 且 `TransportCause=canceled` 记 `client/cancelled`；已知描述枚举之外的 `Description` 归一化为 `midjourney_error`，避免动态错误字符串成为高基数聚合键）；直接写出上游响应的 MJ handler 对上游错误响应写入 `upstream/http` / `upstream/response` 归因；`respondTaskSubmissionError` / `respondTaskError` 用 `TaskError.LocalError` 与 code/status 走共享分类器（本地错误按 code/status 归 client/gateway，否则 `upstream/http`，code=status）。其余直接写响应的 handler 走状态兜底。Midjourney 出站 submit/swap-face 请求使用独立 timeout context（不随入站客户端断开取消），确保上游已受理的变更仍能完成本地落库与结算；上游响应中仅成功的 submit/queue（1/21/22）与 upload 的空 code 视作成功，其余归 `upstream/response`。

### 3.4 中间件拒绝与 panic 的兜底

- `abortWithOpenAiMessage` 把传入的 error code 写入 gin context（新增 context key）；`SystemPerformanceCheck`（过载 503，code `system_overloaded`）与 `ModelRequestRateLimit`（429，code `rate_limit_exceeded`）也写入该 context key。
- 未设置归因的失败（中间件拒绝、未显式打点的 handler）由 `RelayCapacity` 的 defer 按 §3.1 规则 3 兜底：context error code → 分类器；无 code → HTTP 状态。此类请求 model 为空、channel=0（未解析/未选渠道）。响应头提交后的 stream 写失败（图片 JSON-as-stream / SSE 含末尾 `[DONE]` 写出失败、Responses 转换桥写出失败）由 handler 显式归因为 `client/cancelled/stream_client_disconnected`，不依赖状态码兜底；Responses 转换桥（chat→responses、claude→responses）写失败时先按已掌握 usage 做部分结算（`AbnormalStreamSettled`、`SkipRetry`）再返回错误，避免客户端断连被后端退款。图片 SSE 在正常 EOF/`[DONE]` 前收到上游 error 事件（`HasErrors`）时仍按正常结算，但显式记 `upstream/stream/stream_scanner_error`，不再被当成成功请求；仅末尾 `[DONE]` 写失败时保留上游已完成状态用于图片计费（按已完成事件数而非请求 n），仅归因改为客户端断开。
- **panic**：`RelayCapacity` 的 defer 用 `recover()` 观察 panic，记 `gateway/internal`、`code=panic`，随后原样 re-panic，交给外层 gin Recovery 照常写 500（不改变现有恢复/500 行为）。否则 panic 展开时 writer 状态仍是 200，会漏记且只消耗 attempts。

## 4. 数据模型

### 4.1 `error_metrics`（新表）

一行一个（分钟桶 × 维度）错误计数：

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | 自增主键 | 与 `PerfMetric` 同模式 |
| `bucket_ts` | int64 | 1 分钟对齐的桶起点（Unix 秒） |
| `node_name` | varchar(64), default '' | `common.NodeName` |
| `channel_id` | int64, default 0 | 选中的渠道（未选为 0） |
| `channel_name` | varchar(128) | flush 时经渠道缓存反查，改名不追溯 |
| `model_name` | varchar(255), default '' | 请求模型（未解析为空；与模型名 255 字节上限一致） |
| `source` | varchar(16) | `client` / `upstream` / `gateway` |
| `category` | varchar(32) | 见 §3.1 |
| `code` | varchar(64) | 上游状态码 / error_code / 出站原因 |
| `writer_id` | varchar(64), default '' | 进程级写入者 UUID（启动时生成），区分同名节点/截断碰撞的多个进程 |
| `error_count` | int64, default 0 | 该桶错误计数（幂等替换） |

唯一索引 `idx_error_metric_key (bucket_ts, node_name, channel_id, model_name, source, category, code, writer_id)`；写采用 `clause.OnConflict` 冲突时替换为该桶精确 `error_count`（每键单一桶写入者，重放幂等，避免提交结果不确定时重复累加；冲突列与唯一索引逐一对应）。MySQL 默认排序规则大小写不敏感，且 `_bin` 排序规则为 PAD SPACE（忽略末尾空格），与 Go map key 的字节精确语义不一致，因此 MySQL 上两张表中参与唯一键/节点与模型过滤的字符串列（`node_name`/`model_name`/`source`/`category`/`code`/`writer_id`）在 AutoMigrate 后幂等迁移为 NO PAD 二进制排序规则 `utf8mb4_0900_bin`（MySQL 8+；旧版无该排序规则时回退 `utf8mb4_bin`），SQL 过滤在 MySQL 上使用 `CAST(... AS BINARY)` 精确匹配（SQLite/PostgreSQL 默认即按字节区分大小写与末尾空格）。

### 4.2 `error_metric_attempts`（新表）

| 列 | 说明 |
|---|---|
| `id` | 自增主键 |
| `bucket_ts` | 1 分钟桶 |
| `node_name` | 节点（截断到 64 字符） |
| `writer_id` | 进程级写入者 UUID |
| `attempts` | 该分钟该节点进入 relay 路由组的请求数，冲突时幂等替换 |

唯一索引 `(bucket_ts, node_name, writer_id)`；多进程同名节点各自落行，查询按 `(bucket_ts, node)` 聚合求和。用于错误率分母；与 `capacity_metrics.attempts` 语义一致但粒度为 1 分钟 + 节点维度，不改动现有 capacity 表。

**行数**：每个活跃节点分钟都落 attempts 行（包括无错误的分钟），与错误桶在同一次 flush 事务中写入。跨分钟/跨节点按 step 聚合时，零错误分钟的成功请求仍计入分母，错误率才能按区间准确计算（不能只保留有错误的分钟，否则区间错误率会被放大）。

### 4.3 迁移与保留

- `model/main.go` 的两处表清单加入 `&ErrorMetric{}`、`&ErrorMetricAttempts{}`（照 `CapacityMetric` 的位置），由 Go 启动时 AutoMigrate 建两表与唯一索引：只建两张空表，不 `ALTER` 任何现有表，耗时毫秒级；旧版本代码忽略新表。生产现网是逐台升级，不存在三节点并发建表问题，无需停服，也不需要外部预建脚本。
- 保留清理：`cleanupExpiredMetrics` 同时删除两张新表；沿用 `perf_metrics_setting.retention_days`（默认 0 = 不清理，运维需配置；文档注明）。
- `perf_metrics_setting.Enabled=false` 时与现有 perf/capacity 一致：记录入口直接跳过、flush 与清理暂停。
- MySQL 排序规则：`ensureErrorMetricMySQLBinaryCollation` 在 `migrateDB`/`migrateDBFast` 的 AutoMigrate 之后执行，检测并选择 `utf8mb4_0900_bin`（NO PAD），只对新建的两张表做幂等 `ALTER ... MODIFY COLUMN ... COLLATE ...`，已为所选排序规则时跳过；SQLite/PostgreSQL 为空操作。
- 需在 SQLite / MySQL / PostgreSQL 验证全新库建表、从最新发布库升级、重复启动幂等、幂等替换 upsert、大小写敏感维度/过滤与并发写。

## 5. 采集管道

### 5.1 内存桶 + flush

- 固定 1 分钟桶，独立于 `perf_metrics_setting.bucket_time`（避免改动既有 perf/capacity 粒度与基数）。
- 内存结构参照 `capacity.go`：互斥锁保护的当前分钟 map + 跨桶时滚入 pending 列表，避免跨界请求落入已 drain 桶丢失；键为 `(bucketTs, node, channelId, model, source, category, code)`，值为原子计数。记录/落库前按列宽截断维度标签（node 64、model 255、source 16、category 32、code 64、channel_name 128 字符），防止调用方超长模型名等无效维度使整分钟桶事务失败；另维护 `errorBucketFloorTs`，跨分钟延迟 record 会落到当前分钟，不会在 flush 后重新打开旧分钟桶。
- 独立 1 分钟 ticker flush 已完结桶（不受 `flush_interval` 5 分钟默认值影响）：drain 后在单个事务里批量 upsert（只写非空桶），成功后清零；DB 失败保留原值下轮重试（同 `drainCapacityBucket` 语义；upsert 使用幂等替换语义，提交确认丢失后的重试不会重复计数）。attempts 按节点在内存中始终累计，flush 时对所有活跃节点（attempts > 0）写入 attempts 行（见 §4.2）。
- 查询时合并 DB 行 + 本进程内存桶（当前分钟与 pending 待 flush 的桶）。查询与本地 flush 通过 `errorFlushMu` 串行化：持有该锁完成热桶快照与 DB 一致性快照读取，保证错误与 attempts 来自同一桶版本（flush 进行中查询等待其完成，commit 后走 DB、失败回 pending 后仍走热桶，无空窗）；热桶按精确错误键含 `writer_id` 跳过已被本进程热桶覆盖的 DB 错误行（attempts 按 `(bucket_ts, node, writer_id)`），不误伤同节点分钟其他维度或其他进程的行；查询聚合时跨 writer 求和。本节点数据实时可见；其他节点最多滞后一个 1 分钟 flush 周期。
- 不增加 Redis 活跃桶镜像（与 capacity 一致）；进程崩溃会丢失所有尚未成功落库的桶，包括因 DB 失败在 pending 中重试积压的旧桶（一分钟 flush 周期不限定该丢失窗口）。pending 重试桶按 `ts` 排序并只保留最新 720（12 小时），超出丢弃最旧桶并记录系统错误日志，防止长时 DB 故障耗尽内存且避免回队乱序误删新桶。

### 5.2 记录点

1. **控制器最终失败**（`controller/relay.go` 的 `Relay` defer，`newAPIError != nil`）：用 §3.1 规则（含 `Diagnostics` 上游优先、§3.2 出站原因）计算 `(source, category, code)`，写入 gin context（不在此处直接落指标，保证单点记录）。
2. **`RelayCapacity` defer**（`middleware/relay_capacity.go`，所有 relay 组的统一出口）：读到 context 归因则按最终结果记 1 条错误样本；无归因且 `c.Writer.Status() >= 400` 走 §3.4 兜底；panic 按 §3.4 记录后 re-panic；同时对每次请求记 1 次分钟 attempts（含 panic 情形，`RelayRequestEnd` 的 defer 照常执行）。样本带上 `common.NodeName`、`channel_id`（最后选中的渠道，未选为 0）、`model_name`（`relayInfo` 可用时取 OriginModelName，否则空）。
3. **非 Relay handler 显式归因**：`RelayMidjourney` 失败分支、直接写出上游响应的 MJ handler（上游错误响应）、`respondTaskSubmissionError` / `respondTaskError` 在写响应前按 §3.3 末条写入 context 归因；其余直接写响应的 handler 留给状态兜底。
4. **错误日志归因字段**（`processChannelError`）：在错误日志 `other` 中增量写入 `error_source`、`error_category`，出站失败另写 `failure_cause`；不改表结构、不改错误日志写入时机/粒度（仍每次尝试一条）。
5. 不在 `processChannelError` 处写错误指标，避免与最终结果重复计数（见 §3.3）。

## 6. 查询 API

`GET /api/error-metrics?hours=&node=&channel_id=&model=`（AdminAuth，挂后台管理路由，仿 `capacity-metrics`）：

- `hours` 默认 24，上限 720（复用 `parseHoursParam`）；`step_seconds` 自适应：`hours <= 24` 用 60s；更长窗口按 5 分钟倍数取整使序列点 ≤ ~1440（如 7 天 → 300s/420s）。
- 过滤语义：
  - `node` / `channel_id` / `model` 过滤 `series` 的三源计数和各 `breakdown`；
  - 后端不区分来源过滤；来源过滤由前端切换（`series` 始终含三源计数）。
  - `attempts` 只有分钟 × 节点维度且对所有活跃节点分钟落行，仅在有 `hours`、`node` 过滤时返回；当设置了 `channel_id` 或 `model` 过滤时，后端返回 `attempts=0`（无法按渠道/模型拆分分母，避免把节点级分母与过滤后的错误数混算成误导性错误率）；前端在选择了渠道或模型过滤时隐藏错误率折线（只显示错误数），仅无过滤或只按节点过滤时显示服务错误率 `(upstream + gateway) / attempts`（来源开关不影响折线，因为它用的是未隐藏的三源计数）。无错误的活跃桶服务错误率按 0% 绘制。
  - 查询为 AdminAuth 低频管理接口，`hours` 上限 720；按 `idx_error_bucket_ts` 范围读取后在 Go 聚合（保留跨三库一致的 `first_ts`/`last_ts`/`top_*` 语义，避免方言相关的 SQL GROUP BY/窗口函数）；原始行已是 1 分钟 × 维度聚合结果，生产错误量级下远小于 `logs`，暂不做 SQL 侧预聚合。
- 响应：

```json
{
  "success": true,
  "data": {
    "hours": 24,
    "step_seconds": 60,
    "series": [
      {"ts": 1766400000, "client": 1, "upstream": 0, "gateway": 5, "attempts": 120}
    ],
    "breakdown": {
      "by_category": [
        {"source": "gateway", "category": "transport", "code": "dns", "count": 968, "first_ts": 1766398320, "last_ts": 1766405520}
      ],
      "by_node": [{"node_name": "cuberouter-node-1", "count": 968, "first_ts": 0, "last_ts": 0, "top_source": "gateway", "top_category": "transport", "top_code": "dns"}],
      "by_channel": [{"channel_id": 29, "channel_name": "...", "count": 120, "first_ts": 0, "last_ts": 0, "top_source": "upstream", "top_category": "http", "top_code": "500"}],
      "by_model": [{"model_name": "deepseek-v4.1-flash", "count": 120, "first_ts": 0, "last_ts": 0, "top_source": "gateway", "top_category": "transport", "top_code": "dns"}]
    }
  }
}
```

`first_ts`/`last_ts` 为出现该维度的最早/最晚桶起点（分钟精度），用于直接回答「从几点开始」；`top_source`/`top_category`/`top_code` 为该维度下计数最高的错误类型（并列时按 source/category/code 字典序取首个保证稳定），供明细表「主要错误类型」列使用。

## 7. 前端看板

- 位置：管理端仪表盘「模型调用分析」页（`web/src/features/dashboard/index.tsx`），容量/渠道卡片旁新增管理端卡片 `ErrorOverviewCard`（lazy 加载，`user.role >= ROLE.ADMIN` 才渲染）。
- 卡片内容：
  - 头部：标题「错误监控」、时间范围切换（1 小时 / 6 小时 / 24 小时 / 7 天，默认 24 小时）、来源过滤（全部 / 上游 / 网关 / 客户端）。
  - 主图：按来源堆叠的分钟级柱/面积图（客户端 / 上游 / 网关），叠加服务错误率折线（(上游 + 网关) / attempts；无错误桶按 0%，有错误必有 attempts；选择渠道/模型过滤时隐藏折线，因为 attempts 只有节点维度）；工具提示显示各来源次数、attempts、错误率。
  - 明细区：按维度切换（来源/类型、节点、渠道、模型）的表格或分组行，列为维度名、错误数、占比、首次出现时间、最近出现时间、主要错误类型（来自 API 的 `top_*` 字段）；节点/渠道行可点击切换过滤。
  - 口径提示文案：按请求最终结果计数；客户端错误单列，不计入服务错误率。
- 状态：加载骨架、无数据空态、接口失败提示；全部文案走 i18n（en/zh 至少，遵循 `web/AGENTS.md` 与 flat JSON locale 约定）。
- 复用 `ChartContainer` / recharts 现有封装与 `performance-metrics/api.ts` 风格；`category`/`source` 标签用稳定 slug → i18n key 映射，未知值回退原样显示。

## 8. 与使用日志 / 任务日志的衔接（本次只预留）

- **共享分类器**：纯函数，入参为 `error_code` / `status_code` / `failure_cause` / `http_status`，输出 `(source, category, code)`，不依赖 gin/NewAPIError/DB；本次由指标与错误日志消费，后续使用日志、任务日志直接复用。
- **错误日志（使用日志）**：本次已在 `other` 写入 `error_source` / `error_category` / `failure_cause`（字段加法，无 schema 变更；历史日志无此字段，UI 需容错）。后续详情对话框只需读取 `other` 渲染来源徽章/筛选，无需再改后端写路径。
- **任务日志**：`dto.TaskError` 已有 `Code`/`StatusCode`/`LocalError`（提交阶段已区分本地/上游），但任务表只存 `fail_reason` 字符串。后续支持方式：在任务创建/失败落库时用同一分类器算出归因并持久化到任务记录（结构化字段或私有数据 JSON），任务日志详情即可展示来源；异步轮询失败需从上游失败载荷映射。本次不改任务流程，仅保证分类器入参不绑定 relay 类型、可复用。
- **客户端响应**：不改响应格式；既有 `error.type`/`code` 已区分 `new_api_error` 与透传上游错误，管理端归因只在看板/日志侧展示。

## 9. 配置与运维

- 不新增设置键：复用 `perf_metrics_setting.enabled`、`retention_days`；错误桶固定 1 分钟、错误 flush 固定 1 分钟，不受 `bucket_time` / `flush_interval` 影响（文档注明）。
- 部署检查：确认 cn/com 各节点 `NODE_NAME` 稳定且唯一（未配置时回退主机名，容器重建可能变化导致节点维度漂移）；system-info 页已有未配置提示。
- 上线后指标从零开始，不回填历史；事故复盘可用错误日志（存量）+ 新指标（增量）。

### 9.1 cn 生产实测与代价评估（2026-12-22 只读探测）

**拓扑与数据规模**

- 3 节点（`cuberouter-node-1/2/3`，`NODE_NAME` 均已设置且稳定），共享 PostgreSQL 16.2（192.168.16.129）与 Redis；无 `LOG_SQL_DSN`，`logs` 与主库同库。
- 主库 7.6GB：`logs` 5.3GB / 2.55M 行（其中错误日志 type=5 约 218 条/天、7 天 1529 条），`perf_metrics` 5.8MB / 11,026 行（约 200 行/天，小时桶），`capacity_metrics` 272KB / 2,317 行。磁盘 77GB 空闲；容器 CPU 0.37%、内存 115MB；PG 活跃连接 8。
- 流量：近 24h 消费日志 55,406 条 → 平均 38 请求/分钟（约 0.6 rps），峰值 404 请求/分钟（约 6.7 rps）。
- 生产 `perf_metrics_setting` 未改配置，实际为默认：`enabled=true`、`bucket_time=hour`、`flush_interval=5`、`retention_days=0`（`perf_metrics` 桶确认为整点小时桶）→ 错误监控用固定 1 分钟桶、与现有设置解耦是必要的。

**新表与写入代价**

- `error_metrics`：按现有错误量（~218 次失败/天，事故时短期约数百~千次/分钟），分钟 × 维度聚合后常态每天几十~几百行，事故日数千行；保留 0 默认下约 10MB/年级别（类比 `perf_metrics` 11k 行 5.8MB）。
- `error_metric_attempts`：每个活跃分钟 × 节点一行（见 §4.2），最坏 1440×3=4,320 行/天（约 1.5M 行/年、百 MB 级），仍远小于现有 5.3GB `logs`；建议配置 `retention_days`。
- 写路径：每请求仅在 `RelayCapacity` defer 做一次内存原子计数（现有 `RelayRequestEnd` 已在做同类原子操作）；错误计数仅在失败出口；不引入请求内 DB 写。DB 只在 1 分钟 ticker 批量 upsert 非空桶，常态几分钟才 1 行，事故时每分钟几十~几百行，PG 16.2 空闲连接 8 个，余量充足。
- 错误日志 `other` 增量字段只影响现有少量错误日志行（~218 行/天），不改日志表结构，不产生 DDL。
- 查询：新表 + 热桶合并后聚合，24h 窗口数据量在千行以内；管理端仅打开「模型调用分析」页时请求一次。

**迁移与不停服**

- 本次只新增两张空表及唯一索引，不 `ALTER` 任何现有表（尤其不动 5.3GB 的 `logs` 与 `users`/`tokens` 等）；旧版本代码完全忽略新表，混合版本窗口安全。
- 当前 3 节点均未设置 `NODE_TYPE`（`common.IsMasterNode` 为 true → 三节点启动都跑 `migrateDB`）；现网启动耗时 9.5~15s，**主要耗在既有 `prepareOrganizationScopeMigration` 对 `logs` 的全表扫描慢 SQL**（node-1 一条 `SELECT ... FROM logs` 8.97s + 585ms UPDATE），与本次无关；新增两模型的 AutoMigrate 只有 `HasTable` 探测 + 新建两张空表，毫秒级。
- **建表方式**：直接用 Go AutoMigrate 建新表即可（ms 级，见 §4.3）；现网逐台升级，旧节点不感知新表，新节点启动后即可写入。无需停服。
- **既有 logs 回填慢 SQL 与作用域归一化缺失（拆分为独立 PR）**：cn 现网 255 万行 `logs` 中只有 342 行仍命中回填条件（type 1/2/3/6/7，为 12/18 重启后新写入但未做归一化的个人日志；其中 305 条退款日志缺 `actor_user_id`），加上 `tokens` 5~6 行（`AddToken`/`Token.Insert` 未调用 `NormalizeTokenScope`，新建个人 Key 缺 `scope_id`/`creator_user_id`/`responsible_user_id`）；其余 `tasks`/`midjourneys`/`quota_data` 为 0。旧回填每次启动都白白全表扫描并重复 UPDATE 这几百行。独立 PR 处理：① 补齐写入口归一化（`Token.Insert`/`AddToken` 调 `NormalizeTokenScope`；`NormalizeLogScope` 补 `ActorUserId`；`createLog`/`createConsumeLog` 统一调 `NormalizeLogScope` 覆盖所有日志入口）；② 现网缺失行用一次性 SQL 清理；③ 移除启动时的 `prepareOrganizationScopeMigration`。该 PR 与错误监控 PR 无代码/上线依赖，可同时合并后一次逐台滚动发布；清理 SQL 应在三节点全部升级完成后执行（滚动期间旧节点仍会写出未归一化行）。
- 回滚：旧镜像不读写新表，直接回滚镜像即可；新表留存无副作用（可后续手工 drop）。

## 10. 测试与验证

- 分类器表驱动单测：全部 ErrorCode 映射、上游响应优先（provider 错误体覆盖 errorCode 的 `WithOpenAIError` + `Diagnostics` 仍判 `upstream/http`，code 取上游状态码而非映射后状态码）、本地 `WithOpenAIError` 不误判、状态兜底（含未知 4xx 归 client、未知 5xx 归 gateway、`model_not_found`+503 归 gateway/channel）、传输原因分类（用 `net.DNSError`、`context.DeadlineExceeded`、`net.OpError` 等包装错误验证 `errors.As/Is` 路径，含客户端取消 → `client/cancelled`）、未知 code 兜底。
- 内存桶：跨界滚桶、并发累加、flush 失败保留原值重试、flush/查询交接无空窗无重复、DB+热桶合并、attempts 覆盖所有活跃节点分钟（含零错误分钟）。
- 中间件/出口：`RelayCapacity` 兜底归因、panic 记录后仍 re-panic、attempts 与错误同集合、MJ/task 响应显式归因。
- model 层：幂等替换 upsert（含并发/重放幂等）、按时间范围查询、清理。
- 迁移与三库：SQLite/MySQL/PostgreSQL 全新库建表、从最新发布库升级、重复启动两次幂等；记录版本与命令结果到 PR。
- API/router：hours 默认与上限、过滤参数、AdminAuth、响应形状；仿 `capacity_router_test.go` / `capacity_metrics_test.go` 风格。
- 错误日志：`other` 新字段存在性（含 `failure_cause`）。
- 前端：时间对齐/roll-up、错误率计算、标签映射等纯函数单测；遵循 `web/AGENTS.md` 的测试与构建检查。
- 本地端到端：mock 上游返回 500/429 → upstream/http 按状态码；不可解析域名/拒连端口 → gateway/transport 对应原因；过载开关 → overload；限流 → rate_limit；额度/参数错 → client；看板过滤与时间线显示。

## 11. 关键文件

| 文件 | 改动 |
|---|---|
| `relaykit/errattribution`（新包） | 三源分类器、传输错误原因分类 |
| `relaykit/types/error.go` / `types/error.go` | `NewAPIError` 增加 transport cause 字段/getter 与 option（镜像同步） |
| `relay/channel/api_request.go` | `doRequest` 失败路径附加传输原因 |
| `pkg/perf_metrics/error_record.go`（新） | 错误/attempts 内存桶、1 分钟 flush、查询合并 |
| `model/error_metric.go`（新） | `ErrorMetric`、`ErrorMetricAttempts`、upsert/查询/清理 |
| `model/main.go` | 新表注册、清理挂接 |
| `controller/relay.go` | 最终失败写归因到 context；`processChannelError` 错误日志 `other` 增字段；`RelayMidjourney` / `respondTaskSubmissionError` / `respondTaskError` 显式归因 |
| `middleware/relay_capacity.go` | 统一记录错误样本与分钟 attempts；兜底归因；panic 观察与 re-panic |
| `middleware/utils.go`、`middleware/performance.go`、`middleware/model-rate-limit.go` | 中间件 error code 写 context |
| `controller/error_metrics.go`（新） | 查询 handler |
| `router/api-router.go` | `/api/error-metrics` 路由 |
| `web/src/features/performance-metrics/api.ts` / `types.ts` | 错误指标 API 与类型 |
| `web/src/features/dashboard/components/errors/error-overview-card.tsx`（新） | 看板卡片 |
| `web/src/features/dashboard/index.tsx` | 挂载卡片（admin） |
| `web/src/i18n/locales/*.json` | 文案 |
