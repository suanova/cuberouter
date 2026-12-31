# 素材库（Asset Library）API

火山方舟私域虚拟人像素材库的网关接入。调用方使用中转 API Key 调用，不接触火山控制台与 AK/SK（组织素材库由组织管理员配置组织自己的 AK/SK）；素材归属与状态以网关数据库为唯一真相，跨客户隔离由网关强制。

- Base：`/doubao/api/v3/assets`
- 鉴权：`Authorization: Bearer sk-<你的中转 API Key>`（与视频任务接口一致，不选渠道、不需要 `model`）。个人 API Key 与组织 API Key 使用两套互不相通的素材库：
  - **个人 API Key**：使用平台全局素材库，调用者 `using_group` 必须在目标素材库的允许分组内（分组白名单不变）；分组不匹配返回 403 `AccessDenied`。
  - **组织 API Key（私有 / 共享）**：使用组织管理员配置并分配的责任成员组织素材库，不再受平台全局素材库分组白名单限制；组织 Key 不访问平台全局素材库。共享组织 Key 创建的素材组、素材归属与权限跟随责任成员（`responsible_user_id`），成员隔离语义不变。被分配 0 个库返回 403 `AccessDenied`。详见「组织素材库」。
  - 两套命名空间互不可见：个人 Key 看不到、列不出、访问不了组织素材库素材；组织 Key 看不到、访问不了平台全局素材库素材。
- 多素材库：个人 Key 下，一个站点可配置多个平台全局素材库（各自独立渠道/项目/分组）。创建素材组和提交素材可通过请求体 `library_id` 显式指定；缺省时按调用者 `using_group` 唯一匹配，命中多个库时必须显式传 `library_id`。查询/删除/引用校验按素材所属库的分组判断权限。组织 Key 的库选择规则见「组织素材库 → 运行时解析与 `library_id` 选择规则」。
- 响应：普通 JSON（非 SSE）
- 计费：素材接口不参与计费，不创建 `Task`、不写 `logs`

## 接口

### 1. 创建素材组

`POST /doubao/api/v3/assets/groups`

```json
请求: { "name": "my_figures", "library_id": "yiguang" }
响应: { "id": "group-xxx", "name": "my_figures", "created_at": 1765689600 }
```

- `name` 必填，≤ 64 字符；`library_id` 可选，缺省按调用者分组（个人 Key）或责任成员分配（组织 Key）自动选择素材库。
- 提交素材时 `group_id` 可选；缺省时网关自动为当前用户维护一个名为 `user-<user_id>` 的默认组。

### 2. 提交素材

`POST /doubao/api/v3/assets`

```json
请求: {
  "group_id": "group-xxx",          // 可选；必须是本人的组
  "library_id": "yiguang",          // 可选；缺省按调用者分组（个人 Key）或责任成员分配（组织 Key）唯一匹配素材库
  "url": "https://...",             // 必填，公网可达；仅支持 URL，不支持 Base64
  "asset_type": "image",            // image / video / audio
  "name": "optional",
  "auth_material": {                // 可选存证字段，不参与审核流程
    "authorization_url": "https://...",
    "declarer": "肖像权人姓名/主体",
    "usage_scope": "授权范围与有效期"
  }
}
响应 200: { "id": "asset-xxx", "status": "submitted", "asset_uri": "asset://asset-xxx" }
```

提交前校验：

- `url` 必须是 `http/https`；`asset_type` 必须是 `image` / `video` / `audio`；`group_id` 必须属于本人且属于当前素材库的渠道/项目配置（否则 404）；`name` 可选，≤ 64 字符。
- 网关对 `url` 发起 `HEAD` 预检：仅在 HEAD 成功且返回了明确的 `Content-Type` / `Content-Length` 时拦截不匹配的类型或超限大小；HEAD 失败或上游不返回长度时不拦截，交由火山判定。预检遵循系统 Fetch 设置（默认禁止内网/回环/链路本地地址与未允许端口，管理员可调整），不跟随重定向；被策略拒绝时按 HEAD 失败处理。
- 宽高比、时长、帧率、编码等需要读取字节的规格不在网关校验，由火山在入库失败时通过 `fail_code` / `fail_reason` 回填。

媒体限制（HEAD 预检）：

| asset_type | Content-Type 白名单 | 大小上限 |
|---|---|---|
| `image` | `image/jpeg` `image/png` `image/webp` `image/gif` `image/tiff` `image/heic` `image/heif` | 30 MB |
| `video` | `video/mp4` `video/quicktime` | 200 MB |
| `audio` | `audio/mpeg` `audio/wav` `audio/x-wav` `audio/mp4` `audio/aac` `audio/ogg` `audio/flac` | 15 MB |

### 3. 查询素材

`GET /doubao/api/v3/assets/{id}`

```json
响应 200: {
  "id": "asset-xxx",
  "status": "active",
  "asset_uri": "asset://asset-xxx",
  "asset_type": "image",
  "group_id": "group-xxx",
  "fail_code": "",
  "fail_reason": "",
  "created_at": 1765689600,
  "updated_at": 1765689700
}
```

- 状态机：`submitted → uploading → active`；`failed` 为终态（可重新提交），`active` 为终态。
- 第一次查询会回源火山；之后 2 秒内的重复查询直接返回网关快照。`active` / `failed` 为终态，不再回源。
- 火山 `GetAsset` 的 `Status` 映射：`Processing → uploading`、`Active → active`、`Failed → failed`；失败时 `fail_code` / `fail_reason` 为火山返回的 `Error.Code` / `Error.Message` 原文。
- `group_id` 是网关素材组对应的上游素材组 id。

### 4. 列表

`GET /doubao/api/v3/assets?status=active&group_id=group-xxx&asset_type=image&library_id=yiguang&max_results=20&next_token=asset-yyy`

```json
响应 200: {
  "total": 37,
  "items": [ /* 与查询接口同形 */ ],
  "next_token": "asset-yyy"
}
```

- 只返回当前用户本人、且属于当前调用者可用素材库的素材（组织 Key 的可用库 = 责任成员被分配的本组织现存素材库）；`group_id` 不存在、非本人或属于不可用素材库时返回空列表（不返回 404，避免探测）；可用 `library_id` 查询参数进一步限定单个素材库（不存在返回 404 `AssetLibraryNotFound`；组织 Key 传入本组织未分配的库返回 403 `AccessDenied`；个人 Key 显式传组织素材库 ID 返回 404 `AssetLibraryNotFound`）。个人 Key 的列表始终排除组织素材库素材。
- `max_results` 默认 20，上限 100（超过 100 按 100 处理；小于 1 或非整数返回 400）。
- `next_token` 为上一页最后一条的 `id`，按主键游标翻页；没有下一页时为空字符串。`total` 为当前过滤条件下的总数（不受游标影响）。
- `items` 始终为数组（无数据时为 `[]`）。

### 5. 删除素材

`DELETE /doubao/api/v3/assets/{id}`

```json
响应 200: { "id": "asset-xxx", "deleted": true }
```

- 仅限本人素材且所属素材库对调用者可用（个人 Key 按分组白名单，组织 Key 按责任成员分配）；非本人、不存在、已删除统一返回 404 `AssetNotFound`，库不可用返回 403 `AccessDenied`。
- 素材正被生成任务引用时火山返回 409，网关原样映射为 409 `InvalidAction.RunningTaskDeletion`。
- 删除成功后该素材不再出现在查询与列表中。

## 生成接口引用校验

以下视频生成入口会在转发与扣费前解析请求体中的 `asset://<id>` 引用：

- `/v1/videos/generations/tasks`（Ark 风格）、`/v1/video/generations`、`/v1/videos/:video_id/remix`
- `openai_video.create`（`/v1/videos`）、`openai_responses.create`（`/v1/responses`）的插件任务链
- `/doubao/api/v3/contents/generations/tasks`（豆包插件链）
- `/v1/tasks/:key`（插件任务提交入口）

校验规则：

- 支持的引用位置：`content[].image_url.url` / `video_url.url` / `audio_url.url`、顶层 `image`、`images[]`、`input_reference`（以及嵌套在 `metadata` 中的同类字段）。
- 个人 Key：调用者 `using_group` 必须在被引用素材所属素材库的允许分组内，否则 403 `AccessDenied`（分组规则见「管理端配置」）；若素材属于组织素材库，个人 Key 一律 403 `AccessDenied`。
- 组织 Key：责任成员必须被分配被引用素材所属的组织素材库（且素材归责任成员本人所有）；未分配或属于平台库/他组织库一律 403 `AccessDenied`。
- 引用必须属于发起调用的用户，否则 404 `AssetNotFound`（与不存在同响应，不泄露存在性）。
- 引用素材必须处于 `active`，否则 400 `AssetNotReady`。
- `prompt` / 文本字段中出现 `asset://` 返回 400 `AssetReferenceInPrompt`（请改用「图片N」等指代，素材引用只能放在媒体 URL 字段）。
- 通过校验的请求体不做改写，`asset://` 原样发往上游。

## 错误契约

所有错误响应均为以下格式，四字段齐全、无外层包装、不追加 Request id：

```json
{"error":{"message":"...","type":"...","param":"...","code":"..."}}
```

| HTTP | code | type | 场景 |
|---|---|---|---|
| 400 | `InvalidParameter` | `invalid_request_error` | `url` 非 http(s)、`asset_type` 非法、`group_id`/`library_id` 格式错误、调用者可用素材库多于一个且未指定 `library_id`、`name` 超长、`max_results` 非法、请求体不是合法 JSON |
| 400 | `AssetNotReady` | `invalid_request_error` | 生成请求引用了非 `active` 的素材 |
| 400 | `AssetReferenceInPrompt` | `invalid_request_error` | `prompt`/文本字段中出现 `asset://` |
| 400 | `UnsupportedMedia` | `invalid_request_error` | HEAD 预检的 `Content-Type` 或 `Content-Length` 不合规 |
| 401 | `Unauthorized` | `authentication_error` | 缺失或无效的令牌 |
| 403 | `AccessDenied` | `permission_error` | 令牌受限（IP/分组）、个人 Key 分组不在素材库允许范围、组织 Key 未被分配任何/指定的组织素材库、个人 Key 访问组织素材库素材、引用校验不通过或用户被封禁 |
| 404 | `AssetNotFound` | `not_found_error` | 素材不存在、非本人、已删除（三者同响应） |
| 404 | `AssetGroupNotFound` | `not_found_error` | 素材组不存在或非本人 |
| 404 | `AssetLibraryNotFound` | `not_found_error` | 显式指定的 `library_id` 不存在；组织 Key 传平台库或他组织库、个人 Key 传组织素材库 ID 也按不存在处理 |
| 409 | `InvalidAction.RunningTaskDeletion` | `invalid_request_error` | 删除被生成任务引用的素材 |
| 429 | `RateLimitExceeded` | `rate_limit_error` | 素材管控面排队超时 |
| 500 | `InternalError` | `api_error` | 网关内部/数据库错误 |
| 502 | `UpstreamUnavailable` | `api_error` | 上游 5xx / 签名失败 / 网络错误 / 素材渠道未配置 / 组织素材库已不存在或凭据不可用 |

`param` 在参数校验类错误中为出错的字段名（如 `url`、`asset_type`、`group_id`、`name`、`max_results`、`prompt`），其余为空字符串。

### 火山业务失败码（`fail_code`）

火山入库失败不占用 HTTP 错误位：`GET` 返回 200，`status=failed`，`fail_code` / `fail_reason` 为火山 `Error.Code` / `Error.Message` 原文。常见值：

| fail_code | 含义 |
|---|---|
| `FaceMismatch` | 真人人脸一致性校验未通过 |
| `ContentRestricted` | 内容安全审核未通过 |
| `DownloadFailed` | 素材 URL 无法下载 |
| `FormatUnsupported` | 格式/规格不支持（宽高比、时长、帧率、编码等） |
| `TypeMismatch` | 声明的 `asset_type` 与实际文件类型不一致 |

未列出的 `fail_code` 原样透传，客户端按字符串处理。

## 限流与排队

- 火山 `CreateAsset` 等管控面接口为账号维度限流（约 10 QPS，随权益档位变化）。网关对每个素材渠道做有界 FIFO 排队（容量 64）与令牌桶限流（默认 8 QPS，可用渠道配置的 `qps` 调整），全局配额在 Redis 可用时由 `RedisLimiter` 裁决；等待超时（默认 3 秒）返回 429 `RateLimitExceeded`。
- 并发提交时提交接口的 P99 延迟可能因排队增加（最坏约 3 秒）。
- 查询接口有 2 秒快照节流，高频轮询不会等比例放大上游 QPS。

## 注意事项

- **素材访问 URL 有效期 12 小时**：火山 `GetAsset` 返回的带签名 `URL` 会过期；`asset://<id>` 句柄不受影响。不要缓存该 URL 二次使用。
- `auth_material` 仅作为提交方授权声明存证留档，不参与审核流程；素材侵权/违规责任由提交方承担。
- 提交失败（上游调用失败）不会落库；上游已建但网关响应超时的孤儿素材属于已知限制（后续版本通过对账清理）。
- `project_name` 必须与上游 API Key 所属项目一致，否则会出现「上传成功但生成时报素材不存在」。网关启动时会对素材渠道配置做告警校验（不阻断启动）。组织素材库同理：AK/SK 必须与成员视频生成所用火山账号一致，`project_name` 必须与上游 API Key 可访问项目一致（见「组织素材库 → 组织配置前提」）。
- 管理员修改 `AssetProviderChannels` 的渠道、项目、endpoint 或 region 后，新提交只会复用当前配置下的素材组；已有素材与素材组仍按其创建时记录的渠道/项目/endpoint/region 继续查询与删除。

## 管理端配置

以下平台全局素材库仅服务个人 API Key（及既有非组织会话路径）；组织 API Key 使用组织管理员配置的组织素材库，见下一节「组织素材库」。平台全局素材库通过 `AssetProviderChannels` 配置（map key 为素材库 id，`provider` 可选、默认 `ark`）；也可在管理端侧边栏「管理员 → 素材库」（`/admin/asset-library`）中由管理员配置，页面通过 `POST /api/admin/asset-library/config/validate` 实时显示配置校验告警（渠道不可用/禁用/类型不符/凭据格式错误/分组为空/多个库共享同一分组/与组织素材库 ID 冲突等）。后端管理员接口：`GET/PUT /api/admin/asset-library/config`、`POST /api/admin/asset-library/config/validate`（需要管理员渠道读写权限）：

```json
{
  "yiguang": {
    "provider": "ark",
    "channel_id": 54,
    "project_name": "sf",
    "endpoint": "https://ark.cn-beijing.volcengineapi.com",
    "region": "cn-beijing",
    "qps": 8,
    "groups": ["yiguang"]
  },
  "supplier_b": {
    "channel_id": 55,
    "project_name": "other",
    "groups": ["supplier_b"]
  }
}
```

- 每个 key 是一个独立素材库 id（≤ 64 字符，且不得与任何组织素材库的库 ID 冲突，含已删除库；冲突会被校验接口、`PUT` 与通用 option 写入拒绝，启动时也会告警）；`channel_id` 指向一个火山渠道，其 `Key` 格式为 `AK|SK`（需要 `ark:*Asset*` 权限）；渠道需处于启用状态。
- `groups` 可选：非空时作为该素材库允许分组白名单；缺省或空数组时继承 `channel_id` 对应渠道的 `Group`（支持逗号分隔多个分组）。判断使用调用者 `using_group`（Token 显式 pin 的分组优先，否则账户/上下文分组；`auto` 按请求解析出的 auto 分组集合匹配）；素材管理接口与 `asset://` 引用守卫都按素材所属库的白名单校验，不匹配返回 403 `AccessDenied`。
- 缺省 `library_id` 时按调用者分组（个人 Key）自动匹配唯一素材库；多个库共享同一分组时自动选择会有歧义，校验接口会给出告警，调用方需显式传 `library_id`。
- `endpoint` 必须使用 `https`，签名请求不跟随重定向；素材上游调用与 HEAD 预检都遵循系统 Fetch 设置，请确保 Ark endpoint 在 Fetch 策略允许范围内（默认允许公网 https）。
- `endpoint` / `region` / `project_name` / `qps` 均有默认值（如上所示），`project_name` 缺省为 `default`、`qps` 缺省为 8。

## 组织素材库

组织可使用自己的火山方舟账号管理素材：由组织管理员（owner / admin）在组织页面配置组织素材库并分配给成员，成员使用组织 API Key（私有或共享）访问。个人 API Key 仍使用平台全局素材库，两者命名空间互不相通。

### 配置入口

- **组织管理员**：组织详情页的「素材库」tab 中新建、编辑、删除本组织素材库；在「成员」页的成员行操作菜单中打开「素材库」，为该成员勾选可用素材库（多选，清空 = 撤销全部权限）。
- **平台管理员**：管理面组织详情页也有「素材库」tab，可查看/管理组织素材库；成员素材库分配仅在成员面提供（平台管理员不持有 `manage_member_asset_libraries`）。
- 组织库管理写能力对应 `manage_organization_asset_libraries`（owner / admin / 平台管理员），成员分配写能力对应 `manage_member_asset_libraries`（owner / admin，平台管理员不可用）；读取库列表与成员分配需要 `view_members_full`（普通成员不可读）。组织禁用时，组织管理面（owner / admin）的管理写能力被过滤（仅保留只读与启用相关能力），平台管理员管理面仍保留管理能力；组织解散后所有管理写能力失效，平台管理面只读（GET 仍可查看），成员管理面拒绝访问，运行时组织 Key 被拒绝，组织素材库不可用。

### 组织配置前提

- 组织素材库的 AK/SK 必须与组织成员视频生成所用火山方舟账号一致；`project_name` 必须与该上游 API Key 可访问的项目一致。
- 不匹配时表现为**素材上传成功，但视频生成时报素材不存在**。
- 系统不会自动校验或阻断保存，请在保存前自行核对。

### 管理接口

成员面（`/api/organizations/:id`）：

| Method | Path | 权限 | 说明 |
|---|---|---|---|
| GET | `/asset-libraries` | `view_members_full` | 列出本组织素材库（凭据只返回掩码） |
| POST | `/asset-libraries` | `manage_organization_asset_libraries` | 创建 |
| PUT | `/asset-libraries/:libraryId` | `manage_organization_asset_libraries` | 更新（库 ID 不可改） |
| DELETE | `/asset-libraries/:libraryId[?force=true]` | `manage_organization_asset_libraries` | 删除（默认有存量素材返回 409） |
| GET | `/members/:userId/asset-libraries` | `view_members_full` | 读取成员已分配库与可用库摘要 |
| PUT | `/members/:userId/asset-libraries` | `manage_member_asset_libraries` | 全量替换成员分配 |

平台管理面 `/api/admin/organizations/:id/asset-libraries[/:libraryId]` 提供相同 CRUD（读 `view_members_full`，写 `manage_organization_asset_libraries`）；成员分配仅在成员面提供。

创建请求体：

```json
{
  "library_id": "wumi-ark",
  "access_key": "AKLTxxxxxxxx",
  "secret_key": "xxxxxxxx",
  "project_name": "default",
  "endpoint": "https://ark.cn-beijing.volcengineapi.com",
  "region": "cn-beijing",
  "qps": 8
}
```

列表/单项响应（`GET` 为 `data.items`，`POST`/`PUT` 为 `data` 单项）：

```json
{
  "id": 7,
  "library_id": "wumi-ark",
  "provider": "ark",
  "access_key_masked": "AKLT****9f2c",
  "secret_key_masked": "abcd****wxyz",
  "project_name": "default",
  "endpoint": "https://ark.cn-beijing.volcengineapi.com",
  "region": "cn-beijing",
  "qps": 8,
  "created_at": 1767000000,
  "updated_at": 1767000000
}
```

成员分配读取响应：

```json
{
  "library_ids": ["wumi-ark"],
  "available": [{ "library_id": "wumi-ark", "project_name": "default" }]
}
```

成员分配写入请求体 `{ "library_ids": ["wumi-ark"] }`（字段必填；缺失或 `null` 返回 400，空数组才表示撤销全部权限；全量替换；每个 ID 必须是本组织现存素材库，否则 400）。目标必须是本组织 active 成员（含 owner/admin 本人）。

规则：

- **库 ID**：`^[a-z0-9][a-z0-9_-]{0,63}$`（trim 后校验），保留字 `ark`；站点内全局唯一（跨组织），且不得与平台全局素材库 ID 冲突（含已删除库）。编辑时库 ID 不可更改（请求体传不同值返回 400）；删除为软删，唯一索引包含已删记录，**库 ID 删除后永久不可复用**。
- **字段默认值**：`project_name` 缺省 `default`（≤191 字符）、`endpoint` 缺省 `https://ark.cn-beijing.volcengineapi.com`（必须为不含 userinfo 的公网 https URL，≤255 字符；保存时始终拒绝回环、私网、链路本地、保留地址及解析到这些地址的域名；运行时无论全局 Fetch SSRF 是否关闭都会校验，仅当平台管理员显式开启 SSRF 防护并允许私网时放行私网目标）、`region` 缺省 `cn-beijing`（≤64 字符）、`qps` 缺省 `8`（`0` 或缺省按默认 `8`，负数返回 400）。PUT 更新为非凭据字段全量替换：省略或空的 `project_name` / `endpoint` / `region` / `qps` 分别重置为默认值。AK/SK 创建时必填（≤255 字符，trim）；更新时同时省略/为空表示保留原值，同时非空表示替换，只提供其中一个返回 400；若 PUT 修改了 `endpoint` 但未同时提供 AK/SK，返回 400（避免已有凭据被转发到新地址）。
- **凭据**：按现有渠道先例明文落库；接口响应与组织审计快照只输出掩码/非敏感字段，不输出 AK/SK 明文（审计仅记录 `library_id`、`provider`、`project_name`、`endpoint`、`region`、`qps` 与是否更换凭据）。
- **删除与强制删除**：默认当库下仍有未删除素材（`assets.library_id` 且未删除）时返回 409 `asset library still has assets`，需先删除素材；`force=true` 允许在仍有素材时软删库记录，清空本组织成员分配中的该库 ID，本地素材/素材组行保留但不可再访问（上游火山素材不自动删除，需组织自行在火山控制台处理），审计记录 `force` 与素材数。无存量素材时直接软删并清理成员分配；已有素材组行保持原状（库 ID 不可复用，不会与新库串用）。
- **成员分配**：未分配 = 不能使用任何组织素材库（默认无权限）；分配变更立即生效，无需重新登录；成员退出、被移除或被禁用后分配数据保留但不生效，恢复/重新加入 active 后恢复生效。
- **组织审计**：动作包括 `organization.asset_library.create`、`organization.asset_library.update`、`organization.asset_library.delete`、`organization.member.asset_libraries.update`。

### 运行时解析与 `library_id` 选择规则

- 组织 Key 的可用库 = 责任成员（`responsible_user_id`；私有 Key 即该成员本人，共享 Key 为持有管理权的责任成员）被分配的本组织现存素材库。不再要求 `using_group` 命中平台库分组白名单，也不读取平台 `AssetProviderChannels`。组织必须为 active、成员必须为 active，否则视为无可用库（fail-closed）。
- 创建素材组 / 提交素材：
  - 显式 `library_id`：不属于本组织（不存在、平台库、他组织库、已删除）→ 404 `AssetLibraryNotFound`；属于本组织但未分配给责任成员 → 403 `AccessDenied`；通过则选中。
  - 未显式指定：可用库 0 个 → 403 `AccessDenied`（`asset library is not available for this member`）；恰好 1 个 → 自动选中；多于 1 个 → 400 `InvalidParameter`（`param=library_id`，`multiple asset libraries match this group; specify library_id`，需显式指定）。
- 列表/查询/删除：列表只返回责任成员本人且所属库在分配集内的素材（分配集为空时返回 403 `AccessDenied`，未分配或已删除库的素材不出现）；查询/删除他人素材按不存在处理返回 404 `AssetNotFound`，本人的素材若所属库不在责任成员分配集内（含库已删除）返回 403 `AccessDenied`。显式 `library_id` 按上述 404/403 规则校验。
- 共享组织 Key：创建的素材组与素材归责任成员（`assets.user_id = responsible_user_id`），其他成员用自己的 Key 看不到、不可引用、不可删除；共享 Key 与责任成员的组织 Key 视角一致。
- 组织素材库按库独立限流与排队（队列 key 为 `org_library:<libraryID>`，QPS 取该库配置），与平台渠道限流互不影响。

### 组织侧错误

组织管理接口走组织统一响应 `{"success": false, "message": "..."}`（非下方 OpenAI 风格）：校验失败 400（非法库 ID、保留字、与平台库或已有库冲突、AK/SK 不完整、修改 endpoint 未同时提供 AK/SK、endpoint 非 https/含 userinfo/指向回环、私网、链路本地或保留地址、qps 非正、修改库 ID、缺少/非法 `library_ids`、未知成员库 ID、目标非 active 成员等）；权限不足或组织禁用 403；组织解散 410 Gone（`code=organization_dissolved`；仅平台管理面 GET 仍可只读查看）；组织素材库不存在 404；库下仍有素材且未带 `force=true` 409。运行时素材接口仍使用下方 OpenAI 风格错误契约。
