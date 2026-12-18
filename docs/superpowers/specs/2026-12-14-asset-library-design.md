# 素材库（Asset Library）v1：火山素材接入与跨客户隔离（设计）

日期：2026-12-14
状态：草案（接口契约待评审）
涉及：新增 `router/asset-router.go`、`controller/asset.go`、`service/asset.go`、`service/asset_queue.go`、`model/asset.go`、`pkg/arkasset/`、`middleware/asset_guard.go`、`setting/asset.go`；改 `model/main.go`、`router/main.go`、`router/video-router.go`、`router/task-plugin-protocol-router.go`、`middleware/task_plugin.go`。不改 `relaykit/`
需求来源：`算丰素材提交审核接口需求-v1.md`（下称"需求书"）

## 1. 背景与目标

火山方舟的私域虚拟人像素材库按**项目**隔离：同一个 ProjectName 下所有推理 Key 共享全部素材，火山侧没有"这个素材是谁传的"概念。而 `asset://<id>` 一旦被模型接受就直接出片。所以把素材能力开放给多客户时，**客户间隔离只能由网关实现**，这是需求书 §五 点名的验收阻断项。

现状：`/doubao/api/v3/*` 是 JS 插件的声明式路由，`asset://` 在 `content` 里是**裸透传**（`plugins/doubao_native_content_test.go` 明确断言原样上行），网关没有任何素材归属概念。

目标（对应需求书 §八 五条验收）：

1. 客户只用 cuberouter Key 就能建组、提交、查状态、列表、删除，不接触火山控制台与 AK/SK。
2. 归属唯一真相在网关 DB：A 的素材对 B 不可见、不可引用、不可删除。
3. 视频生成入口硬校验引用：非本人或未 `active` 的 `asset://` 在转发前拒绝。
4. 账号级限流（约 10 QPS，随权益档位）被网关吸收：排队分发 + 429 兜底，不外溢成客户可见的随机失败。
5. 三库兼容（SQLite / MySQL ≥5.7.8 / PostgreSQL ≥9.6），迁移幂等。

非目标：

- 不做控制台页面，v1 只做 API。
- 不接第二家上游（可灵主体库 / 阿里数字人形象库 / Sora 角色库）。适配层接口按多上游预留，但 v1 只有一个实现。
- 不做素材文件托管：客户传公网 URL，沿用需求书 §三.4"CreateAsset 仅支持 URL"。
- 素材不参与计费，不写 `Task`、不写 `logs`。
- 不做人工审核环节：审核由火山入库自带，授权材料只是存证字段。

## 2. 关键决策

1. **全部用 Go 实现，不走 js plugin。** 插件路由只有 submit/query/dynamic 三类，`submit` 必然进 `RelayTask` 建 `Task` 行 + 预扣计费——素材不是任务，走这条路会给素材凭空记账。且归属与状态必须落 GORM，插件沙箱里没有 DB。插件的定位仍是"无状态、纯转发"的任务协议转换。
2. **对外 id 直接用火山 asset id。** 需求书 §四.3 要求 `id` 与 `asset_uri: "asset://asset-xxx"` 同时出现，等于上游 id 本来就要暴露；单上游阶段再套一层自有 id 只会增加一次映射且没有收益。接第二家上游时再引入映射层（新表 `asset_bindings`，`asset_uri` 语义不变，v1 客户端不受影响）。
3. **归属主体是 `user_id`，不是 `token_id`。** 依据需求书 §五.4"客户 Key 在算丰侧有唯一用户标识，映射表以该标识为归属主体"。同一用户下的多个 Key 互相可见（素材是长期资产，Key 可轮换/吊销，挂 token 会产生孤儿）。需求书 §四.4"只返回当前 Key 名下素材"按此口径解释。预留 `owner_scope` 字段（`user` / `token`），默认 `user`，用于将来按 Key 隔离。
4. **"素材组"是网关的逻辑概念，v1 一比一映射到火山 AssetGroup。** 火山是唯一有真实组的厂商（`GroupType` 目前只有 `AIGC`），预留为将来"其他上游无组"时不改对外语义。
5. **DB 是归属与状态的唯一真相。** `ListAssets` / `ListAssetGroups` 一律不透传：火山侧按项目返回全量，直传等于把全平台素材目录公开。上游列表只留作运维对账。
6. **提交是同步调用、失败即不落库。** 先调 `CreateAsset` 拿 id，成功才写库并返回 `{id, status:"submitted"}`；调用失败直接返回官方错误。这样不存在"库里有行、上游没素材"的脏数据；反向残留（上游建成但我们超时）由对账兜底，见 §10。
7. **查询走快照 + 最小刷新间隔（2s）。** `GetAsset` 是 100 QPS 账号级，客户高频轮询必须节流，否则 10 个客户各 1 QPS 就顶到上限。
8. **管控面调用统一排队。** 需求书 §三.4 明确"多客户并发提交必须做排队分发"，故排队是需求项而非优化项。
9. **素材渠道由系统设置显式指定。** 素材接口请求体没有 `model` 字段，`middleware.Distribute()` 选不出渠道，拿不到 AK/SK。新增系统设置 `AssetProviderChannels` 显式绑定渠道。
10. **v1 只注册 `/doubao/api/v3/assets*`。** 遵循需求书 §四"挂在 /doubao/api/v3 下，风格与现有任务接口一致"。不额外注册中性路径（`/v1/assets`），避免两套语义并存；等接第二家上游时再抽。

## 3. 对外接口契约

Base：`/doubao/api/v3/assets`
鉴权：`middleware.TokenAuth()`，**不挂 `Distribute()`**（素材请求无模型，选渠道靠设置）。
响应：普通 JSON，非 SSE。

### 3.1 创建素材组

`POST /doubao/api/v3/assets/groups`

```json
请求: { "name": "my_figures" }
响应: { "id": "group-xxx", "name": "my_figures", "created_at": 1765689600 }
```

`name` 必填、≤64 字符。`group_id` 在提交素材时可选，缺省时自动建一个以用户 id 命名的组（火山要求 asset 必须属于组）。

### 3.2 提交素材

`POST /doubao/api/v3/assets`

```json
请求: {
  "group_id": "group-xxx",          // 可选
  "url": "https://...",             // 必填，公网可达，不支持 Base64
  "asset_type": "image",            // image / video / audio
  "name": "optional",
  "auth_material": {                // 可选存证，不参与流程
    "authorization_url": "https://...",
    "declarer": "肖像权人姓名/主体",
    "usage_scope": "授权范围与有效期"
  }
}
响应 200: { "id": "asset-xxx", "status": "submitted", "asset_uri": "asset://asset-xxx" }
```

提交前校验（只做能做的，不自定义标准）：

- `url` 必须是 `http/https`；`asset_type` 必须在三枚举内；`group_id` 必须属于本人（否则 404）。
- 对 `url` 发 HEAD：`Content-Type` 与 `asset_type` 匹配（image/video/audio 白名单）、`Content-Length` 不超上限（图 30MB / 视频 200MB / 音频 15MB）。HEAD 失败或上游不返回长度时**不拦截**，交由上游判定。
- 宽高比、时长、帧率、编码这些需要读字节的规格**不做本地校验**，靠上游 `Error.Code` 回填（`FormatUnsupported` 等）。

### 3.3 查询素材

`GET /doubao/api/v3/assets/{id}`

```json
响应: {
  "id": "asset-xxx",
  "status": "active",              // submitted / uploading / active / failed
  "asset_uri": "asset://asset-xxx",
  "asset_type": "image",
  "group_id": "group-xxx",
  "fail_code": "",                 // 火山 Error.Code 原样
  "fail_reason": "",               // 火山 Error.Message 原样
  "created_at": 1765689600,
  "updated_at": 1765689700
}
```

`fail_code` 是在需求书字段外新增的：需求书 §三.2 要求把 `Error.Code` 透传并给出映射表，单靠 `fail_reason` 会逼客户端解析文案。

### 3.4 列表

`GET /doubao/api/v3/assets?status=active&group_id=group-xxx&asset_type=image&max_results=20&next_token=...`

```json
响应: { "total": 37, "items": [ /* 与 3.3 同形 */ ], "next_token": "asset-yyy" }
```

- 以 DB 为准分页，`total` 是当前过滤条件下的总数。
- `max_results` 默认 20、上限 100；`next_token` 是上一页最后一条的 `id`，DB 侧按主键游标翻页（不用 offset，避免深翻页变慢）。
- 只返回本人素材；`group_id` 非本人时返回空列表而非 404（避免探测）。

### 3.5 删除素材

`DELETE /doubao/api/v3/assets/{id}`

```json
响应 200: { "id": "asset-xxx", "deleted": true }
```

流程：查归属（非本人 → 404）→ 上游 `DeleteAsset` → 上游返回 409 时原样映射 `InvalidAction.RunningTaskDeletion`（素材正被生成任务引用）→ 成功则本地置删除态，此后查询/列表均不可见。

### 3.6 错误契约

所有错误复用 `types.OpenAIError`，直出 `{"error":{"code","type","param","message"}}`，四字段齐全、无外层包装、不追加 Request id（需求书 §七）。上游 `ResponseMetadata.RequestId` 只进日志。

| HTTP | code | 场景 |
|---|---|---|
| 404 | `AssetNotFound` | id 不存在、非本人、已删除（三者同响应，不泄露存在性） |
| 404 | `AssetGroupNotFound` | 组不存在或非本人 |
| 400 | `InvalidParameter` | `url` 非 http(s)、`asset_type` 非法、`group_id` 格式错误 |
| 400 | `AssetNotReady` | 生成请求引用了非 `active` 的素材 |
| 400 | `AssetReferenceInPrompt` | prompt 内出现 `asset://`（应改用"图片N"指代） |
| 400 | `UnsupportedMedia` | HEAD 预检的 `Content-Type`/`Content-Length` 不合规 |
| 409 | `InvalidAction.RunningTaskDeletion` | 删除被生成任务引用的素材 |
| 429 | `RateLimitExceeded` | 排队超时（见 §7.3） |
| 502 | `UpstreamUnavailable` | 上游 5xx / 签名失败 / 网络错误 |

火山业务失败码（`FaceMismatch`、`ContentRestricted`、`DownloadFailed`、`FormatUnsupported`、`TypeMismatch` 等）不占用 HTTP 错误位，它们是 `GET` 成功响应里的 `status=failed` + `fail_code`/`fail_reason`。需求书 §三.2 的映射表按此生成文档。

## 4. 数据模型

两张新表，沿用项目既有 `int64` 时间戳与自增主键惯例（见 `model/task.go`）。

```go
type AssetGroup struct {
	ID              int64  `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt       int64  `json:"created_at" gorm:"index"`
	UpdatedAt       int64  `json:"updated_at"`
	UserId          int    `json:"user_id" gorm:"index"`
	Provider        string `json:"provider" gorm:"type:varchar(32);index"`
	ProviderGroupId string `json:"provider_group_id" gorm:"type:varchar(191);uniqueIndex:uni_asset_group_provider_id"`
	Name            string `json:"name" gorm:"type:varchar(191)"`
	GroupType       string `json:"group_type" gorm:"type:varchar(32)"`
	ProjectName     string `json:"project_name" gorm:"type:varchar(191)"`
	ChannelId       int    `json:"channel_id" gorm:"index"`
	DeletedAt       int64  `json:"deleted_at" gorm:"index"`
}

type Asset struct {
	ID              int64  `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt       int64  `json:"created_at" gorm:"index"`
	UpdatedAt       int64  `json:"updated_at"`
	UserId          int    `json:"user_id" gorm:"index"`
	CreatedTokenId  int    `json:"created_token_id" gorm:"index"`
	OwnerScope      string `json:"owner_scope" gorm:"type:varchar(16)"`   // user（默认）/ token
	Provider        string `json:"provider" gorm:"type:varchar(32);index"`
	ProviderAssetId string `json:"provider_asset_id" gorm:"type:varchar(191);uniqueIndex:uni_asset_provider_id"`
	GroupId         int64  `json:"group_id" gorm:"index"`
	AssetType       string `json:"asset_type" gorm:"type:varchar(16);index"`
	Name            string `json:"name" gorm:"type:varchar(191)"`
	SourceUrl       string `json:"source_url" gorm:"type:text"`
	Status          string `json:"status" gorm:"type:varchar(32);index"`
	FailCode        string `json:"fail_code" gorm:"type:varchar(64)"`
	FailMessage     string `json:"fail_message" gorm:"type:text"`
	AuthMaterial    string `json:"auth_material" gorm:"type:text"`        // JSON 字符串，common.Marshal 写入
	LastSyncedAt    int64  `json:"last_synced_at" gorm:"index"`
	DeletedAt       int64  `json:"deleted_at" gorm:"index"`
}
```

三库注意点：

- 唯一索引**显式命名**且两表内不重名。PG 的 migrator 会按 auto-generated 名字去 drop 同名约束，`model/main.go` 里 `migratePrefillGroupUniqueness` 那段注释就是踩过的坑。
- 所有索引列 `varchar ≤ 191`（MySQL 5.7 的索引长度限制）。
- JSON 一律存 `text` + `common.Marshal` / `common.UnmarshalJsonStr`，不用 `json`/`jsonb` 方言类型。
- 不写 `AUTO_INCREMENT` 以外的方言语法；主键交给 GORM。
- 软删用 `DeletedAt int64`（0 表示未删），不用 `gorm.DeletedAt`：查询谓词显式写 `deleted_at = 0`，避免三库对 NULL 语义的差异。
- `AutoMigrate` 追加到 `model/main.go:358` 的列表（`&AssetGroup{}, &Asset{}`）。

## 5. 上游适配层 `pkg/arkasset`

签名器目前只存在于 JS 运行时（`pkg/jsplugin/utils.go` 的 `signVolcV4`），Go 侧无法调用，必须下沉。

```go
type Client struct {
	Endpoint string // https://ark.cn-beijing.volcengineapi.com
	Region   string // cn-beijing
	Service  string // ark
	AccessKey, SecretKey string
	HTTP     *http.Client
}

func (c *Client) CreateAssetGroup(ctx context.Context, name string) (string, error)
func (c *Client) CreateAsset(ctx context.Context, req CreateAssetRequest) (string, error)
func (c *Client) GetAsset(ctx context.Context, id string) (AssetState, error)
func (c *Client) DeleteAsset(ctx context.Context, id string) error
func (c *Client) ListAssets(ctx context.Context, f ListFilter) ([]AssetState, string, error)
```

要点：

- 调用形态：`POST {Endpoint}/?Action=CreateAsset&Version=2024-01-01`，body JSON；SigV4 签名，signed headers `content-type;host;x-content-sha256;x-date`，与 JS 侧实现保持一致。
- **AK/SK 从渠道 `Key` 读取**，格式 `AK|SK`（沿用 `relay/channel/volcengine/tts.go` 的 `appid|token|cluster` 先例）。`parseArkCredential` 兼容单字段（部分部署把两段塞在一个字段里）。
- 错误解析三处，缺一不可：① HTTP 非 200；② `ResponseMetadata.Error`（协议层，如 `InvalidAction`、`SignatureDoesNotMatch`）；③ **HTTP 200 但 `Result.Status == "Failed"`**（业务层，`Error.Code` / `Error.Message`）。漏掉第 ③ 点会把失败素材一直显示成"上传中"。
- `ProviderAssetId` 唯一索引是防止同一素材被重复入库的最后一道闸。
- 单测用固定签名向量对拍：同一组 AK/SK、date、body，Go 侧与 JS 侧必须产出同一个 `Authorization` 头。这条是防止两套实现漂移的唯一手段。

`region` / `Endpoint` / `ProjectName` 全部来自渠道设置，不硬编码。

## 6. 引用守卫 `middleware/asset_guard.go`

挂载点（按现有代码核实）：

| 入口 | 文件 | 插入位置 |
|---|---|---|
| `/v1/videos/generations/tasks`（Ark 风格）、`/v1/video/generations`、`/v1/videos/:video_id/remix` | `router/video-router.go` | 各自 group 的 `middleware.Distribute()` **之前** |
| `openai_video.create`、`openai_responses.create` | `router/task-plugin-protocol-router.go` | `PrepareTaskPluginEndpoint()` 与 `Distribute()` **之间**（此时插件已解析好 body） |
| `/doubao/api/v3/contents/generations/tasks` | `middleware/task_plugin.go` | `PrepareTaskPluginRoute()` 之后 |

三处必须全挂：插件链与 Go 适配器链是两条独立路径，漏一条越权就成立。

扫描范围（v1）：

1. `content[].image_url.url` / `content[].video_url.url` / `content[].audio_url.url`
2. 顶层 `image`（字符串）、`images[]`（字符串数组）、`input_reference`
3. `prompt` 文本中出现的 `asset://` → 400 `AssetReferenceInPrompt`

校验与改写：

- 命中 `asset://` → 取 id → 查归属缓存（进程内 LRU，TTL 60s；key = asset id）→ 未命中回 DB。
- 不存在 / 非本人 → 404 `AssetNotFound`，**与"不存在"同一个响应**，不泄露存在性。
- `status != active` → 400 `AssetNotReady`。
- 通过则不改动 `asset://` 原文（上游 id 即我方 id，§2.2）。
- body 内无任何素材标识时**不解析、不重写**，直接放行，避免给所有视频请求加一次 JSON 反序列化。

实现约束：需要读 body 的中间件必须复用已缓冲的 body（`c.GetRawData()` + 重新赋值 `c.Request.Body`），不能二次读。

## 7. 状态机、节流与排队

### 7.1 状态映射

```
提交成功 → submitted ──GetAsset=Processing──> uploading ──GetAsset=Active──> active   (终态)
                     └──GetAsset=Failed────> failed    (终态，可重新提交)
任意非删除态 ──DELETE 成功──> deleted（内部态，对外表现为 404）
```

- `submitted` 只出现在"刚创建、还没回源过"的极短窗口；第一次查询即推进。
- `uploading / active / failed` 与火山 `Processing / Active / Failed` 一一对应（需求书 §三.1）。
- `deleted` 不进对外四态枚举。

### 7.2 查询节流

- `now - last_synced_at < 2s` → 返回 DB 快照，不回源。
- 否则调 `GetAsset` 并回写 `status` / `fail_code` / `fail_message` / `last_synced_at`。
- 节流窗口内**不刷新**也**不报错**，响应里不带"数据可能过期"的提示（保持契约干净）。
- 2s 是账号级 QPS 预算的结果：100 QPS 支撑 200 个高频轮询的素材，超过由排队层兜底。

### 7.3 排队与限流

- 只包住**管控面 HTTP 调用**（CreateAssetGroup / CreateAsset / GetAsset / DeleteAsset），不包视频任务提交。
- 令牌桶默认 8 QPS（相对 10 QPS 上限留 20% 余量），按渠道可配。
- 有界 FIFO：容量 64，单次等待上限 3s，超时返回 429 `RateLimitExceeded`。
- 跨实例：Redis 可用时用 `common/limiter.RedisLimiter`（`Allow(ctx, key, WithRate, WithCapacity)`）裁决全局配额，进程内队列在其前面等待；Redis 不可用退化为进程内令牌桶（单实例语义，多实例部署时实际总量会超标，日志打 warning）。
- 客户感知：提交接口 P99 会被排队拉长（最坏 +3s），接口文档需写明。

## 8. 实现点（文件级）

后端新增：

- `model/asset.go`：两表 + `CreateAssetGroup` / `GetAssetGroupById` / `ListAssetGroupsByUser` / `CreateAsset` / `GetAssetByProviderId` / `ListAssetsByUser` / `UpdateAssetState` / `MarkAssetDeleted`
- `pkg/arkasset/types.go` `sign.go` `client.go`
- `service/asset.go`：提交编排（预检 → 建组兜底 → 排队 → CreateAsset → 落库）、查询（节流 + 状态映射）、列表、删除、`ensureAssetOwned`
- `service/asset_queue.go`：per-channel 有界 FIFO + 令牌桶
- `controller/asset.go`：5 个 handler，薄壳，错误统一走 `types.OpenAIError`
- `router/asset-router.go`：`/doubao/api/v3/assets` 组，`RouteTag("relay")` + `TokenAuth()`
- `middleware/asset_guard.go`
- `setting/asset.go`：`AssetProviderChannels`（JSON，`provider → {channel_id, project_name, endpoint, region, qps}`），getter 模式照抄 `setting/task_plugin.go`

修改：

- `model/main.go`：AutoMigrate 注册两表
- `router/main.go`：调用 `SetAssetRouter`
- `router/video-router.go` / `router/task-plugin-protocol-router.go` / `middleware/task_plugin.go`：三处插守卫
- `docs/` 补接口文档与失败码映射表（需求书 §三.2 要求）

前端：v1 不做。

## 9. 测试与验证

- 单测：签名向量对拍（Go vs JS）；`GetAsset` 200+`Failed` 的状态映射；归属判定四分支（本人/他 人/不存在/已删除）；节流窗口内不回源；队列超时返回 429。
- 三库矩阵：两张表 `AutoMigrate` 连跑两次幂等；fresh 库 + 由上一版本升级的库各跑一次；唯一索引名与既有约束不冲突；`deleted_at = 0` 谓词在 PG/MySQL/SQLite 行为一致。
- E2E（`e2e/specs/assets.spec.ts`，现有草稿需按本契约重写）：客户 B 查 A 的素材 → 404；B 引用 A 的 `asset://` 发起生成 → 被拒且不扣费；B 删 A 的素材 → 404；A 提交 → 查询推进到 `active`（mock 上游）；prompt 写 `asset://` → 400。
- 手工：真实火山渠道各跑一次建组/提交/查询/删除，核对 `fail_code` 原句。

## 10. 已知限制与待拍板

1. **上游建成但响应超时 → 孤儿素材**（占容量、无归属）。v1 不做自动补偿；建议 v1.1 加对账任务：定时 `ListAssets` 拉全项目，按 `SourceUrl` 与本地比对，把无归属的标记为 `orphan` 供运营清理。是否做、什么时候做待定。
2. **`CreateAsset` 是否支持幂等键**未核实。若支持，重试即可安全去重；若不支持，客户重试会产生重复素材（浪费容量）。
3. **对象存储是否纳入**：v1 依赖客户公网 URL（需求书原文），客户链接失效即失败。是否加"网关代抓 + 自有 bucket + 短期签名 URL"待拍板，这是独立于本设计的一块新组件。
4. **素材 URL 12 小时有效期**：只有 `GetAsset` 返回的带签名 `URL` 会过期，`asset://` 句柄不受影响。接口文档必须写清，避免客户把 URL 存下来二次使用。
5. **`ListAssets` 的 `GroupType`** 固定下发 `AIGC`，避免与同项目其他素材混在一起（仅影响对账任务）。

## 11. 风险与取舍

- **双通道一致性**：插件链与 Go 适配器链各有一套 body 解析，守卫必须挂满五处（§6 表），这是最容易漏的一环。
- **`GetAsset` 200 + `Failed`**：不读 `Result.Status` 会把失败素材显示成"上传中"，客户会一直轮询，反过来放大 QPS 压力。
- **项目名不一致**：素材、素材组与推理 Key 必须同一 `ProjectName`，否则"上传成功但生成报素材不存在"。`setting/asset.go` 里显式存 `project_name` 并在启动时校验与推理渠道一致（仅日志告警，不阻断）。
- **单点排队**：排队在进程内，多实例部署时进程内队列之和可能超过令牌桶配置；有 Redis 时靠 `RedisLimiter` 裁决，无 Redis 时接受超标并打 warning。
- **不引入自有 asset id 是有意的取舍**：接第二家上游时需要一次接口演进（新增 `asset_bindings` 表、`asset_uri` 语义保持不变），届时 v1 客户端不受影响。
