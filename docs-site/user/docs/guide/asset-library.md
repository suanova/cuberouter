# 素材库

> 上传并管理用于视频生成的私域素材（图像、视频、音频），在生成请求中通过 `asset://<id>` 引用，由 CubeRouter 完成跨账号隔离与引用校验。

素材库是 CubeRouter 为私域虚拟人像等素材提供的统一入口：使用个人 API 密钥（或组织管理员已分配组织素材库的组织 API 密钥）上传一次素材，入库审核通过后即可在支持的视频生成接口中通过 `asset://` 引用，无需自行对接上游控制台，也无需长期维护素材 URL。

- 地址前缀：`https://<base_url>/doubao/api/v3/assets`
- 鉴权方式：`Authorization: Bearer sk-xxxxxxxx`（与其它接口相同的**个人 API 密钥**；组织 API 密钥在分配组织素材库后也可使用，见下方「组织素材库」）
- 计费：创建素材组、提交/查询/删除素材均**不收费**，不生成任务，也不写消费日志；后续视频生成请求按所选模型正常计费。
- 归属：素材归属于**账号（用户）**，同一账号下的多个个人 API 密钥共享素材与素材组；不同账号之间互相不可见、不可引用、不可删除。
- 组织 Key：可使用组织管理员分配的组织素材库（私有与共享组织 Key 均按责任成员判定）；未分配任何组织素材库时调用返回 403 `AccessDenied`。组织 Key 不使用平台全局素材库，个人 Key 也看不到组织素材库中的素材。

::: tip 开通条件
个人 API 密钥按密钥所属分组开通素材库。如果密钥分组未开通该功能，调用时会返回 403 `AccessDenied`（`asset library is not available for this group`）。请确认密钥所属分组，或联系管理员开通。组织 API 密钥不受分组白名单限制，以组织管理员分配为准。
:::

## 组织素材库

组织可以配置自己的火山方舟素材库，由组织管理员分配给成员，成员通过**组织 API 密钥**（私有或共享）使用；个人 API 密钥仍使用平台全局素材库，两类素材互不可见。

**使用前提**

- 组织素材库的 AK/SK 必须与组织成员视频生成所用的火山方舟账号一致；`ProjectName` 必须与上游 API Key 可访问的项目一致。
- 不匹配时表现为**素材上传成功，但视频生成时报素材不存在**。系统不做自动校验，请配置前自行核对。

**组织管理员配置与分配**

1. 进入组织详情页的「素材库」tab，点击「添加素材库」，填写库 ID、AK/SK、ProjectName、Endpoint、Region、QPS（Endpoint、Region、QPS 有默认值）并保存。库 ID 创建后不可修改，删除后不可复用。编辑素材库时，AK/SK 留空表示保留原凭据；若修改 Endpoint，必须同时重新填写 AK/SK。自定义 Endpoint 必须是公网 https 地址，不允许回环、内网或链路本地地址。
2. 在「成员」页的成员行操作菜单中打开「素材库」，勾选该成员可用的素材库（可多选）；不分配或清空即无权限，变更立即生效。
3. 成员使用组织 API 密钥时，可用库即责任成员被分配的素材库：未分配返回 403 `AccessDenied`；分配 1 个库时可省略 `library_id`；分配多个库时须在创建素材组或提交素材时显式传入 `library_id`（否则 400 `InvalidParameter`）；传入未分配的库返回 403 `AccessDenied`，不存在或不属于本组织的库返回 404 `AssetLibraryNotFound`。
4. 共享组织 API 密钥创建的素材组与素材归责任成员（`responsible_user_id`），其他成员用自己的密钥不可见、不可引用、不可删除；成员之间素材仍相互隔离。
5. 组织素材库下仍有素材时默认不能删除（409 `asset library still has assets`）；确认后可使用「强制删除」，库下素材将不可再访问且无法恢复，库 ID 也无法复用。

## 使用流程

1. 直接提交素材（系统会自动使用默认素材组 `user-<user_id>`），或先创建自定义素材组。
2. 提交素材 URL，获得 `id` 和 `asset_uri`（`asset://<id>`）。
3. 轮询查询接口，直到 `status` 为 `active`（可用）或 `failed`（失败）。
4. 在视频生成请求的媒体字段中填入 `asset://<id>`。
5. 不再使用的素材可以删除。

## 接口一览

| 用途 | 方法与路径 |
| --- | --- |
| 创建素材组 | `POST /doubao/api/v3/assets/groups` |
| 提交素材 | `POST /doubao/api/v3/assets` |
| 查询素材 | `GET /doubao/api/v3/assets/{id}` |
| 列出素材 | `GET /doubao/api/v3/assets` |
| 删除素材 | `DELETE /doubao/api/v3/assets/{id}` |

所有接口返回普通 JSON（非 SSE），请求头：

```http
Authorization: Bearer sk-xxxxxxxx
Content-Type: application/json
```

> **多素材库说明**：站点可能为你开通了多个素材库。通常无需传入 `library_id`，系统会按调用者分组（个人密钥）或责任成员分配（组织密钥）自动匹配；如果返回 400 `InvalidParameter` 且提示 `multiple asset libraries match this group; specify library_id`，请向管理员（或组织管理员）确认素材库 ID 后在创建素材组或提交素材时传入 `library_id`。

### 1. 创建素材组

将同一用途的素材归入一个素材组，便于管理。创建组不是必须的：提交素材时不传 `group_id`，系统会为该账号自动创建或复用一个名为 `user-<user_id>` 的默认组。

```bash
curl https://<base_url>/doubao/api/v3/assets/groups \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "my_figures"}'
```

请求参数：

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | :---: | --- |
| `name` | string | 是 | 素材组名称，不超过 64 个字符 |
| `library_id` | string | 否 | 指定素材库 ID；仅多素材库场景需要 |

响应：

```json
{
  "id": "group-xxxxxxxx",
  "name": "my_figures",
  "created_at": 1765689600
}
```

保存 `id`，提交素材时作为 `group_id` 使用。

### 2. 提交素材

`POST /doubao/api/v3/assets`

```json
{
  "group_id": "group-xxxxxxxx",
  "url": "https://example.com/portrait.png",
  "asset_type": "image",
  "name": "portrait-01",
  "auth_material": {
    "authorization_url": "https://example.com/authorization.pdf",
    "declarer": "肖像权人姓名或主体",
    "usage_scope": "授权范围与有效期"
  }
}
```

请求参数：

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | :---: | --- |
| `url` | string | 是 | 素材的公网可访问 HTTP(S) 地址；不支持 Base64 |
| `asset_type` | string | 是 | 素材类型：`image`、`video`、`audio` |
| `group_id` | string | 否 | 素材组 ID；不传时使用账号默认素材组 |
| `name` | string | 否 | 素材名称，不超过 64 个字符 |
| `library_id` | string | 否 | 指定素材库 ID；仅多素材库场景需要 |
| `auth_material` | object | 否 | 授权声明存证字段，不参与入库审核 |
| `auth_material.authorization_url` | string | 否 | 授权证明链接 |
| `auth_material.declarer` | string | 否 | 肖像权人或授权主体 |
| `auth_material.usage_scope` | string | 否 | 授权范围与有效期 |

响应：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "status": "submitted",
  "asset_uri": "asset://asset-20261221000000-xxxxx"
}
```

`id` 即素材 ID，`asset_uri` 可以直接用于后续视频生成请求的媒体 URL 字段。

#### 媒体限制

提交前网关会对 `url` 发起 `HEAD` 预检：如果能拿到明确的 `Content-Type` / `Content-Length`，会拦截类型不匹配或超限的素材；HEAD 失败或上游未返回长度时不拦截，交由上游在入库阶段判定。

| `asset_type` | 允许的 Content-Type | 大小上限 |
| --- | --- | --- |
| `image` | `image/jpeg`、`image/png`、`image/webp`、`image/gif`、`image/tiff`、`image/heic`、`image/heif` | 30 MB |
| `video` | `video/mp4`、`video/quicktime` | 200 MB |
| `audio` | `audio/mpeg`、`audio/wav`、`audio/x-wav`、`audio/mp4`、`audio/aac`、`audio/ogg`、`audio/flac` | 15 MB |

- URL 必须能被公网访问，不能是 `localhost`、内网地址、需要登录的页面或很快过期的临时链接；建议先上传到对象存储或 CDN。
- 宽高比、时长、帧率、编码等需要读取文件内容的规格不在网关校验，由上游在入库失败时通过 `fail_code` / `fail_reason` 返回。
- 请确保对提交的肖像和素材拥有合法授权；`auth_material` 仅作为授权声明存证留档，不参与审核流程，素材侵权或违规责任由提交方承担。

### 3. 查询素材

`GET /doubao/api/v3/assets/{id}`

```bash
curl https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

响应：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "status": "active",
  "asset_uri": "asset://asset-20261221000000-xxxxx",
  "asset_type": "image",
  "group_id": "group-xxxxxxxx",
  "fail_code": "",
  "fail_reason": "",
  "created_at": 1765689600,
  "updated_at": 1765689700
}
```

| 字段 | 说明 |
| --- | --- |
| `id` | 素材 ID |
| `status` | 素材状态，见下表 |
| `asset_uri` | 素材引用句柄，格式为 `asset://<id>` |
| `asset_type` | 素材类型 |
| `group_id` | 所属素材组 ID |
| `fail_code` | 入库失败时的错误码；成功时为空字符串 |
| `fail_reason` | 入库失败时的错误说明；成功时为空字符串 |
| `created_at` | 创建时间（Unix 秒） |
| `updated_at` | 最近更新时间（Unix 秒） |

状态说明：

| 状态 | 含义 |
| --- | --- |
| `submitted` | 已提交 |
| `uploading` | 上游入库处理中 |
| `active` | 入库成功，可以在生成请求中引用 |
| `failed` | 入库失败（终态），原因见 `fail_code` / `fail_reason` |

`active` 和 `failed` 是终态，不会再变化。素材未到终态前，查询接口会回源上游刷新状态；2 秒内的重复查询直接返回网关快照。建议每 2–5 秒轮询一次，直到变为终态。

### 4. 列出素材

`GET /doubao/api/v3/assets`

```bash
curl "https://<base_url>/doubao/api/v3/assets?status=active&asset_type=image&max_results=20" \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

查询参数：

| 参数 | 类型 | 必填 | 说明 |
| --- | --- | :---: | --- |
| `status` | string | 否 | 按状态筛选：`submitted`、`uploading`、`active`、`failed` |
| `group_id` | string | 否 | 按素材组筛选 |
| `asset_type` | string | 否 | 按素材类型筛选：`image`、`video`、`audio` |
| `library_id` | string | 否 | 限定素材库；素材库不存在返回 404 `AssetLibraryNotFound` |
| `max_results` | integer | 否 | 每页数量，默认 20，上限 100（超过 100 按 100 处理） |
| `next_token` | string | 否 | 上一页响应返回的 `next_token`，用于继续翻页 |

响应：

```json
{
  "total": 37,
  "items": [
    {
      "id": "asset-20261221000000-xxxxx",
      "status": "active",
      "asset_uri": "asset://asset-20261221000000-xxxxx",
      "asset_type": "image",
      "group_id": "group-xxxxxxxx",
      "fail_code": "",
      "fail_reason": "",
      "created_at": 1765689600,
      "updated_at": 1765689700
    }
  ],
  "next_token": "asset-20261221000000-yyyyy"
}
```

- 只返回当前账号本人且属于可用素材库的素材；传入不存在或非本人的 `group_id` 时返回空列表（`total: 0`、`items: []`），不会报错。
- `next_token` 为空字符串表示没有下一页。下一页请求带上 `next_token=<上一页返回值>` 即可。
- 列表只读取网关记录，不会主动回源刷新素材状态；需要最新状态请使用单条查询接口。

### 5. 删除素材

`DELETE /doubao/api/v3/assets/{id}`

```bash
curl -X DELETE https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

响应：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "deleted": true
}
```

- 仅能删除自己的素材；不存在、非本人或已删除统一返回 404 `AssetNotFound`。
- 素材正被生成任务引用时，可能返回 409 `InvalidAction.RunningTaskDeletion`，请等待任务结束后重试。
- 删除成功后不会再出现在查询与列表中，且无法恢复。

## 在视频生成中引用素材

素材状态变为 `active` 后，把 `asset_uri`（即 `asset://<id>`）填入生成请求的媒体 URL 字段即可。

支持引用校验的视频生成入口：

- `POST /v1/video/generations`
- `POST /v1/videos`（OpenAI 视频兼容）
- `POST /v1/videos/generations/tasks`（Ark 风格）
- `POST /v1/videos/{video_id}/remix`
- `/v1/responses` 中由视频插件创建的任务
- `POST /doubao/api/v3/contents/generations/tasks`（豆包协议）
- `POST /v1/tasks/{key}`（任务插件提交入口）

支持的引用位置：

- `content[].image_url.url`、`content[].video_url.url`、`content[].audio_url.url`
- 顶层 `image`、`images[]`、`input_reference`
- 嵌套在 `metadata` 中的同类媒体字段

引用规则：

- 只能引用**自己的**素材（同一账号下任意个人 API 密钥均可；组织 API 密钥为责任成员本人且所属库在分配范围内的素材）；引用他人素材与引用不存在素材一样返回 404 `AssetNotFound`。
- 素材必须已处于 `active`，否则返回 400 `AssetNotReady`。
- 调用密钥必须可以使用该素材所属素材库（个人密钥按分组白名单，组织密钥按责任成员分配），否则返回 403 `AccessDenied`。
- `asset://` 只能放在媒体 URL 字段；写在 `prompt` 或文本内容中会返回 400 `AssetReferenceInPrompt`。描述素材时请使用“图片1”“参考图”等指代。
- 通过校验的请求中 `asset://` 会原样传给上游，网关不会改写请求体。

示例：在视频生成中引用已入库的图片素材

```bash
curl https://<base_url>/v1/video/generations \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "doubao-seedance-2-5-260628",
    "content": [
      {"type": "text", "text": "镜头缓慢推进，人物微笑"},
      {"type": "image_url", "image_url": {"url": "asset://asset-20261221000000-xxxxx"}}
    ]
  }'
```

其他视频模型或端点支持的媒体字段以对应模型文档为准，填入 `asset://<id>` 的方式相同。

## 错误处理

所有错误响应均为 OpenAI 风格的四字段结构：

```json
{
  "error": {
    "message": "asset is not active",
    "type": "invalid_request_error",
    "param": "",
    "code": "AssetNotReady"
  }
}
```

| HTTP | `code` | 场景 |
| --- | --- | --- |
| 400 | `InvalidParameter` | 参数不合法：`url` 非 http(s)、`asset_type` 非法、`group_id` 格式错误、可用素材库多于一个且未指定 `library_id`、`name` 超长、`max_results` 非法、请求体不是合法 JSON 等 |
| 400 | `AssetNotReady` | 生成请求引用了尚未 `active` 的素材 |
| 400 | `AssetReferenceInPrompt` | `prompt` 或文本字段中出现 `asset://` |
| 400 | `UnsupportedMedia` | `HEAD` 预检发现 `Content-Type` 或 `Content-Length` 不符合要求 |
| 401 | `Unauthorized` | 缺少或无效的 API 密钥 |
| 403 | `AccessDenied` | 个人密钥分组未开通素材库、组织密钥未被分配组织素材库、个人密钥访问组织素材库素材、密钥受限（IP/分组）或用户被封禁 |
| 404 | `AssetNotFound` | 素材不存在、非本人或已删除（三者返回相同响应） |
| 404 | `AssetGroupNotFound` | 素材组不存在或非本人 |
| 404 | `AssetLibraryNotFound` | 显式指定的 `library_id` 不存在（组织密钥场景还包含平台库或其他组织的库） |
| 409 | `InvalidAction.RunningTaskDeletion` | 素材正被运行中的生成任务引用，无法删除 |
| 429 | `RateLimitExceeded` | 素材管控面排队超时，请稍后重试 |
| 500 | `InternalError` | 网关内部错误 |
| 502 | `UpstreamUnavailable` | 上游服务不可用、网络错误或素材库未配置 |

参数校验类错误的 `param` 为出错字段名（如 `url`、`asset_type`、`group_id`、`name`、`max_results`、`prompt`），其余为空字符串。

### 入库失败码（`fail_code`）

素材入库失败不占用 HTTP 错误码：查询接口仍返回 200，`status` 为 `failed`，`fail_code` / `fail_reason` 为上游返回的原始错误码与说明。常见值：

| `fail_code` | 含义 |
| --- | --- |
| `FaceMismatch` | 真人人脸一致性校验未通过 |
| `ContentRestricted` | 内容安全审核未通过 |
| `DownloadFailed` | 素材 URL 无法下载 |
| `FormatUnsupported` | 格式或规格不支持（宽高比、时长、帧率、编码等） |
| `TypeMismatch` | 声明的 `asset_type` 与实际文件类型不一致 |

未列出的 `fail_code` 原样透传，客户端按字符串处理即可。

## 限流与最佳实践

- 素材管控面接口按账号维度限流，并发提交时可能返回 429 `RateLimitExceeded`；请控制并发并对 429/502 做退避重试。
- 查询接口有约 2 秒的快照节流，高频轮询不会等比例放大上游请求；建议轮询间隔 2–5 秒。
- 提交素材前先检查 URL 可公网访问，避免因 `DownloadFailed` 反复提交。
- 复用已有素材：保存提交接口返回的 `asset_id`，或通过列表接口按 `group_id` / `asset_type` 查询，避免重复上传相同素材。
- 删除前确认没有运行中的任务引用该素材，避免 409。

## 常见问题

### Q1: 调用素材库返回 403 `AccessDenied`？

常见原因：

1. 使用的是**组织 Key**，但责任成员未被组织管理员分配组织素材库，或组织已禁用/成员非 active。请联系组织管理员在组织详情页「素材库」配置并分配。
2. 个人密钥的分组未开通素材库。请确认分组或联系管理员。
3. 密钥设置了 IP 白名单等限制，或账号被禁用。

### Q2: 查询或引用素材返回 404 `AssetNotFound`？

素材不存在、已删除，或者属于其他账号。出于安全考虑，这三种情况返回相同响应，不透露素材是否存在。请确认使用的是自己账号下提交的素材 ID。

### Q3: 视频生成返回 400 `AssetNotReady`？

素材还没有入库完成。请先轮询 `GET /doubao/api/v3/assets/{id}`，直到 `status` 变为 `active` 再引用；如果 `status` 是 `failed`，请根据 `fail_code` / `fail_reason` 修正素材后重新提交。

### Q4: 提交素材返回 400 `UnsupportedMedia`？

`url` 的响应头中 `Content-Type` 与 `asset_type` 不匹配，或 `Content-Length` 超过大小上限。请对照「媒体限制」检查；类型与内容不符时也会在入库阶段返回 `TypeMismatch`。

### Q5: 删除素材返回 409 `InvalidAction.RunningTaskDeletion`？

该素材正在被生成任务引用。请等待引用它的任务结束后再删除。

### Q6: 提示需要指定 `library_id`？

站点存在多个可用素材库，无法按分组自动匹配。请向管理员确认要使用的素材库 ID，并在创建素材组或提交素材时传入 `library_id`。

### Q7: 提交时没有传 `group_id`，素材在哪里？

素材会自动归入当前账号在该素材库下的默认素材组（名称为 `user-<user_id>`），后续提交同理；也可以在提交时传自定义的 `group_id`。
