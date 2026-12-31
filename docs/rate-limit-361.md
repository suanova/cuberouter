# 用户与模型限流

[Issue #361](https://github.com/suanova/cuberouter/issues/361) 的[维护者确认方案](https://github.com/suanova/cuberouter/issues/361#issuecomment-8206976816)和本地验证记录。基线为 `suanova/cuberouter@c006bf5a11c5137d1f35b30f6adb740609839f4f`。本次复用现有系统选项，无新表、列、索引或数据迁移。

## 配置与回退

管理界面由配套的前端 PR 提供。先升级后端，再升级前端。两者就绪后，管理员在系统设置的限流页面启用「用户和模型限流」，填写用户 ID、对外模型名或两者，选择请求数或 token 数、窗口秒数和上限。输入用户和模型可预览保存后全部生效的限制，预览不消耗额度，也不显示实时余额。只授予原有 `/api/option/` 的 RootAuth 权限。GET 在选项列表外返回 `supports_model_rate_limit_policy: true`，即使首次使用还没有保存规则也返回该标记。缺少标记时管理界面仅开放旧分组设置。PUT 写入 `key=ModelRateLimitPolicy`，其 `value` 为整份 JSON 的字符串。以下示例为解码后的值。

```json
{
  "mode": "rules",
  "output_budget": 256,
  "rules": [
    {"id": 1, "user_id": 7, "metric": "requests", "window_seconds": 60, "limit": 10, "enabled": true},
    {"id": 2, "model": "chat", "metric": "tokens", "window_seconds": 60, "limit": 5000, "enabled": true},
    {"id": 3, "user_id": 7, "model": "chat", "metric": "requests", "window_seconds": 300, "limit": 20, "enabled": true}
  ]
}
```

用户 7 请求 chat 须同时满足以上三条。其他用户仅共享第 2 条，用户 7 访问其他模型仅受第 1 条限制。未匹配的请求不限。用户来自鉴权后的 ActorUserId，组织 Key 计入责任人。组织和项目只预留类型。模型使用上游映射前的名称。group 不参与匹配和桶标识。模型可见性、路由、计费和独立接口防护沿用原规则。

- 规则 ID 唯一且为正。用户和模型至少指定一个。窗口为 1 至 86400 秒，限额为 1 至 2^40。含 TPM 的策略须配置 1 至 1073741823 的每候选默认输出上限。策略最多 60000 字节。
- 未设置策略或 `mode=legacy` 时只运行原限流器，原开关默认关闭。升级时保留旧开关及 group 配置。所有节点均支持新策略后再切换。即使新规则为空，`mode=rules` 也不会执行旧限流。
- 关闭新模式并保存可回退，旧计数按原窗口自然过期。两种模式使用独立计数，切换不清零、不回填、不按 group 成员生成规则。修改限额时同 ID、维度、指标和窗口的桶保留已用量。新建独立规则应使用新 ID。
- 未配置 Redis 的单机使用进程内存，重启后计数清空。启用 Redis 时用 Lua 跨桶原子更新，规则经 Redis 发布以覆盖数据库同步间隔。先用唯一标记占用策略键，再持久化。写库失败尝试恢复旧值，写库成功后按标记发布。写标记失败不写库。标记存在时并发保存被拒，经限流中间件的请求可能短暂返回 503。发布未确认时核对各节点同步，有效写入者每 max(60, SyncFrequency) 秒按唯一标记续期。最后一次续期后 3 × max(60, SyncFrequency) 秒过期。若进程长时间挂起或 Redis 故障超过租期，仍需核对数据库和共享策略，旧写入者不能覆盖其他写入者的标记。只有成功读取且共享策略键不存在时才使用本机同步的选项。读取出错时无法判断哪些请求应受限，经过该中间件的请求返回 503，其他管理选项仍可读取。能读取策略但无法执行共享计数时，命中规则的请求返回 503。两种错误都不转入本地计数。

## 准入和结算

1. 原中间件早于 Distribute。新模式在该处固定策略快照，在解析公开模型后匹配。普通 Relay 校验请求后、计费预扣前一次申请所有 RPM 和 TPM。计费关闭 token 估算时仍为 TPM 单独估算输入。预留量为输入估算加各候选输出上限之和。向量和重排不预留生成输出。
   命中 TPM 的 Chat、Completions、Responses、Claude Messages 和 Gemini 生成请求未指定上限时，将默认值写入解析后的请求和可重放的原始请求体。上例中若有两个候选，预留输出为 512，每个候选上限为 256，长回答可能因此截断。内容审核仅预留输入量。命中 TPM 的 OpenAI 生成请求若同时指定 `max_tokens` 和 `max_completion_tokens`，两者必须相等，否则返回 400。显式参数保留原值，不把零改写成默认值。命中 TPM 的生成请求必须有正数上限，零值会被拒绝。Claude 只提供 max_tokens_to_sample 时，也把该上限写入 max_tokens，避免适配器另填默认值。只命中 RPM 或未命中的请求不会补入上限。嵌套 requests 的 Gemini 批量生成暂不支持逐条估算，命中 TPM 时返回 400，批量向量接口不变。部署前需核对渠道参数覆盖和供应商对相应字段的支持。
2. 每个桶按 Unix 秒对齐固定窗口。拒绝不写入任何桶，返回 429、超限的维度、指标、规则 ID 和最长剩余窗口秒数 Retry-After。复用容量 rejected_429 和错误归因，日志记录用户、公开模型和规则。固定窗口边界允许相邻窗口的突发流量。
3. 单次尝试内按累计 usage 补记，只对超过预留或先前累计值的增量增加占用。结束时按可信实际值校正。重复帧、倒退帧和本地估算不能提前释放预留。实际量超限影响后续请求。跨窗口只更新尚有效的原始桶，不复活过期桶。
4. 未发出请求释放本次预留。共享 HTTP 链路用写入请求头或收到响应作为发送证据，发送后保留一次 RPM。错误响应的完整 usage 可以校正 TPM，显式双零释放 TPM。只有部分或无可信数据时保留预留和已观察的更高用量。重试沿用原 RPM 和窗口，为已发送的每次尝试分别留出 TPM。任一原始 TPM 窗口已过期或 Redis 丢失仍应有效的预留时，返回 503 并停止重试，不在新窗口补扣。限流结算独立于计费退款。
5. 对没有可靠输出上限的生成路径，命中 TPM 时直接返回 400 并提示改用可设置上限的接口。包括 Realtime（在 WebSocket 升级前拒绝）、Responses 压缩、音频、图片生成及异步生成任务。单个供应商可能接受私有参数，但这些接口无法统一执行输出上限。仅 RPM、未匹配及旧模式不受此限制。向量、重排及独立搜索不需要生成上限。
6. Claude 本地计数和视频任务查询只检查请求数，不占输出预算。已用完的用户次数会拦截查询，未向上游发送时退回本次名额。计费尝试标记不作为发送证据。Bedrock 调用沿请求上下文跟踪写入，共享 WebSocket、讯飞和火山 TTS 跟踪握手请求写入和响应。Dify、Replicate 附件上传写出请求头或收到响应后，即使上传失败也保留一次 RPM。多次上传、生成和重试共用该名额。仅上传附件不会消耗生成预算。未安装模型限流中间件的原生视频与插件任务提交入口也读取一次新策略，沿用已绑定快照，不新增旧分组检查。异步生成任务只在提交时检查，未接入终态回调。

渠道也会影响上限。首次调用在计价前检查，重试改选渠道后再次检查。命中 TPM 时，Codex、Coze、Dify、腾讯旧版和智谱旧版生成适配器会移除或无法映射上限，返回 400。旧版百度把 1 提高到 2，所以上限小于 2 时也拒绝。Cohere 会将零替换为 4000，Claude、Ollama 等也可能忽略零。网关在转换前统一拒绝零上限。考虑到公开模型名可被映射到 Nova，命中 TPM 的 AWS Chat 需要 max_tokens 且开启请求转换。仅提供 max_completion_tokens 或透传 Chat 原始请求体会返回 400，可能同时限制非 Nova 的 AWS Chat。仅 RPM 不受影响。

## 验证记录

Windows 11、Git Bash、Go 1.27.3 windows/amd64、Bun 1.5.0。测试使用临时本地缓存、隔离数据库、回环 HTTP 服务和独立 Redis 进程。以下命令中的外部 Redis 变量只可指向专用空实例。

```bash
pattern='^Test(MatchReturns|DisabledRules|RulePreview|InvalidRule|RejectInvalidLimits|RelayCapacity|Redis(IPRateLimiter|UserRateLimiter|EmailVerificationRateLimiter|FixedWindow|FailurePolicies)|SearchRateLimit|RelayRejectsBeforeBilling|RateLimitSharesActor|StreamCumulative|RuleAdmission|ContendedLastSlot|PolicyRejects|SaveAndReloadRate|RetryKeepsOne|ModelRedisRate|RateLimitHTTP)'
# 设置 CUBEROUTER_TEST_RATE_REDIS 为专用回环实例的地址和端口
CGO_ENABLED=0 go test -count=1 -run "$pattern" -v ./controller ./middleware ./service ./pkg/ratelimit
CGO_ENABLED=1 go test -race -count=1 -run "$pattern" -v ./controller ./middleware ./service ./pkg/ratelimit
go build ./...
go vet ./...
(cd relaykit && GOWORK=off go build ./...)
```

原方案两轮定向测试各通过 30 个顶层测试，均无跳过。构建、vet 和 relaykit 独立构建通过。

### 默认输出上限与 Redis 故障复测

增加默认输出上限与共享 Redis 故障保护后，使用上面的命令复测。普通模式与竞态检测（GCC 16.2.0）各通过 42 个顶层测试，无跳过。重新执行构建、vet 和 relaykit 独立构建通过。

- 回环 HTTP 上游分别在常规转换和原始请求转发模式收到 `max_tokens=40`。验证 Chat、推理模型、Responses、Claude、Gemini 的字段选择、重放、显式值及零值、两个候选、仅 RPM 和向量请求。另验 Codex Responses 默认与显式上限、Claude 两种零值、Chat 转 Claude、Cohere、百度、Ollama 的零上限、百度的上限 1 和 Dify 不能映射的上限均被拒绝，拒绝后仍有完整的 RPM 和 TPM。验证了重选渠道时对同一请求的判断，未做跨供应商切换实测。未请求真实供应商。
- 模拟 Redis 读取错误及本地策略缺失，确认返回 503，恢复读取后放行。单机未启用 Redis 时继续使用本地规则。策略读取故障期间，管理接口保留其他选项，限流编辑器将不可读的策略锁定。
- 在 web 下执行 `bun run typecheck`、`bun run test src/features/system-settings --maxWorkers=4`（28 个文件、206 项通过）、变更组件和测试的 oxfmt、oxlint、`bun run build`。三库持久化记录为原方案验证，本轮未改表结构或读写选项的数据库操作，新增测试使用 SQLite。

### 专项检查

| 场景 | 观察结果 |
| --- | --- |
| 内存、miniredis、Redis 5.0.14.1 | 两个并发申请各 60、上限 100 时恰好放行一个。Redis 使用两个客户端。拒绝无部分写入，跨窗口原桶校正不污染新桶。真实 Redis 跨窗口用例使用注入时钟。 |
| Gin、SSE、miniredis | 预留 60，先收到 61，再以多行 SSE 事件累计到 65 时再申请 36 被拒。359 秒开始、361 秒校正到 32。新短窗口仍可用 100，原长窗口可用 68。两桶均满返回 Retry-After 239。Realtime 在升级前即可拒绝。 |
| HTTP、重试 | 发送前取消全退，502 中的实际 23、显式零、超额 75、部分、异常和估算值分别验证。重试两次实际 12 和 25 共占 37 与一次 RPM。两个候选输出的边界及整数溢出拒绝均通过。 |
| 旧版与回退 | 基线 overlay 上 vip=[0,1]，模拟失败后再次请求，旧内存返回 502、429，旧 miniredis 返回 502、200。新旧模式反复切换验证旧组名额和新用户桶独立保留。 |
| 管理员配置 | SQLite 3.50.4 上调用 PUT、GET 处理器验证保存与跨节点读取。另在 SQLite 3.50.4、MySQL 8.0.36、PostgreSQL 16.4 复用同一持久化用例，保存、重载、非法更新拒绝和回退后旧配置保留均通过。 |
| 前端（拆分前的历史结果） | 在 web 执行 bun run typecheck、bun run test src/features/system-settings/request-limits、变更 TSX 的 oxfmt 和 oxlint、bun run build 均通过。2 个测试文件共 6 项，覆盖新增、校验、匹配预览、停用、删除和损坏配置。 |

三库命令为 `go test -count=1 -v -overlay=.tmp-361/overlay.json -run '^Test(Issue361LocalEngines|SaveAndReloadRateLimitPolicy|PolicyRejectsAmbiguousOrUnboundedConfiguration)$' ./service`。临时 overlay 仅增加测试入口，分别在新建的 MySQL 库和隔离 PostgreSQL 实例用 GORM 打开连接、读取 version() 并调用 `testRatePolicyPersistence`。SQLite 使用内存库并读取 sqlite_version()。测试初始化现有 Option 表，预置旧 vip 配置。仓库保留 SQLite 用例和共享断言，临时实例和 overlay 在验证后清理。

### 私有渠道发送失败复测

在 RPM 为 1 时，本机回环服务读完 Dify 附件后断开连接，或接收 Replicate 附件后返回 502。两种情况下都在生成前结束请求，修复前下一次请求返回 200，修复后返回 429。写出前取消则退回名额。内存、miniredis 和 Redis 5.0.14.1 均验证仅上传后重试仍可复用预留，结束后全部 TPM 可用，RPM 已使用。Bedrock SDK 使用测试凭据调用回环 HTTP 服务，普通和流式请求收到 400 时都保留 RPM 和 TPM，额外一次 60 的预留不能通过总额为 100 的窗口。

使用上文选择器，普通及竞态各 44 项通过，无跳过。主项目构建、vet 和 relaykit 独立构建通过。下方九包命令追加 `./relay/channel/dify ./relay/channel/replicate ./relay/channel/aws ./relay/channel/volcengine ./relay/channel/xunfei`，本轮 3551 通过、34 失败、35 跳过。用 Go overlay 还原修复前的 `80ea1ea8b`，3545 通过、34 失败、35 跳过。失败清单完全相同，含 31 项 Windows 临时文件占用、HTTP/2 重试、传输错误分类和渠道亲和性各一项。此次未调用真实供应商。新增独立传输仍须在发送处提供写入或响应证据，否则失败时可能漏计。

### 重试、候选数量和用量证据

- 跨组重试会重置组内计数。网关独立记录本次请求是否发起过尝试，并在后续尝试前重新校验渠道和预算。命中 TPM 时，Bedrock 的普通和流式调用均由网关负责重试，关闭 SDK 内部重试。
- Gemini 和 Vertex 实时查询任务时，插件向供应商发出请求就保留一次 RPM。纯本地查询退回名额。后台轮询不使用用户请求的名额。
- 命中 TPM 时，拒绝重复或大小写不一致的输出上限和候选数量字段。Completions 按提示词数乘以 n 和 best_of 中较大者预留，避免转为透传时漏算。单个 token ID 数组属于一个提示词。
- Claude 分开报告未缓存输入、缓存读取和写入。按总输入校正，已包含缓存的输入不重复累加。Responses 流缺少用量时，本地补算只能增加已用量，不能据此提前退回预留。

### 回归基线和未覆盖项

`go test -count=1 -json ./pkg/ratelimit ./controller ./middleware ./service ./relay ./relay/helper ./relay/channel ./relay/channel/openai ./router` 在未设置外部服务测试变量时，含子测试 3543 通过、33 失败、35 跳过。原版用 git show 和 Go overlay 还原同一基线、去掉新增包，3458 通过、35 失败、34 跳过。33 项失败均在基线复现，31 项为 Windows 临时数据库文件占用，另有传输错误分类及一项渠道亲和性断言。基线多一项渠道亲和性和一项 HTTP/2 回环重试失败。新增的外部 Redis 跳过项已在专用实例测试中执行。

中间回归曾出现两个额外的 HTTP/2 回环连接中断。用 `go test -count=25 -run '^TestUpstreamGetBody_HTTP2(CannotRetryWithoutGetBody|RetryAfterGracefulGoAway_PassThrough)$' ./relay/channel` 分别复测，原版两项各失败 1、2 次，当前代码各失败 2、3 次。两项都直接使用测试客户端，不经过限流器。保留原有断言。

原先在 WebSocket 每轮结束后才校正。隔离复现表明，在 TPM 100、预留 40 时，模拟上游单轮能返回 110，事后断开已无法阻止超额。补充确认后改为准入前拒绝。真实回环握手验证剩余 TPM 充足时也返回 400，未升级连接，未占用叠加的 RPM。另验正常 Relay 在 100 的窗口内连续三次预留 40 加输入，按每次实际 12 校正。前端系统设置共 206 项通过，包含模型名 UTF-8 长度边界（255 字节接受，256 字节拒绝）、加载与失败时禁止编辑、旧模式表单独立提交、无法解析时保留旧配置入口及无启用规则时二次确认。

未运行真实供应商、全链路音频 WebSocket、全部适配器、异步任务终态、Redis 故障切换、混合版本集群或管理员限流配置的浏览器端到端测试。未在本机跑全仓测试。没有数据库结构变更，未执行发行版数据库升级或独立日志库迁移。
