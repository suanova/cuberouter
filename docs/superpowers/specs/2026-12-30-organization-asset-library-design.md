# Story 与技术设计：组织素材库（组织自配火山 AK/SK）

日期：2026-12-30
状态：已实现（2026-12-30）
相关：`docs/superpowers/specs/2026-12-14-asset-library-design.md`、`docs/superpowers/specs/2026-12-18-asset-library-group-scope-design.md`、`docs/asset-library-api.md`、`docs-site/user/docs/guide/asset-library.md`
涉及：新增 `model/organization_asset_library.go`、`service/organization_asset_library.go`、`controller/organization_asset_library.go` 及测试；改 `model/organization_member.go`、`model/main.go`、`service/asset.go`、`service/asset_queue.go`、`middleware/asset_guard.go`、`router/asset-router.go`、`router/organization-router.go`、`service/organization_policy.go`、`service/organization_access.go`、`service/organization_audit.go`、`controller/asset_settings.go`、`controller/option.go`、`web/src/features/organization/*`、`web/src/features/organization-admin/*`、`web/src/lib/account-context.ts`、文档与 i18n。不改 `relaykit/`、不改 `Asset` / `AssetGroup` 表结构。

## 1. 背景

现在素材库只能由平台管理员通过全局 `AssetProviderChannels` 配置，调用者分组必须在库的 `groups` 白名单里；组织 API Key 会被直接拒绝（`AssetPersonalScopeOnly` / `AssetReferenceGuard`），素材归属和隔离都按个人用户（`Asset.UserId` / `AssetGroup.UserId`）。

wumi 这类组织希望使用自己的火山账号，由组织管理员在组织页面配置素材库，并分配给成员使用。

## 2. 角色

- **组织管理员**（owner / admin）：配置组织素材库、给成员分配素材库
- **组织成员**：用组织 API Key 使用被分配的素材库
- **平台管理员**：不参与组织素材库的日常配置；平台全局素材库与个人 Key 现有逻辑不变

## 3. 范围与已确认的关键决策

- 支持组织自建素材库（自己的火山 AK/SK、Project、Endpoint、Region）
- 支持按成员分配可用素材库
- 支持组织 API Key（私有 Key 与共享 Key）访问素材管理与 `asset://` 引用
- 素材保持成员隔离

关键决策（来自需求确认）：

1. **成员隔离**：素材组、素材仍归成员（责任成员）个人所有，成员之间不可见、不可引用、不可删除。
2. **组织只配素材库**：推理渠道仍由平台配置，不交给组织管理员管理；组织管理员只配置组织素材库（自填 AK/SK）并分配给成员。
3. **组织 API Key 范围**：私有组织 Key 与共享组织 Key（public）都支持，统一按 `responsible_user_id` 对应的责任成员判定；共享 Key 创建的素材归责任成员。
4. **个人 API Key 不受影响**：继续走现有平台全局素材库逻辑。
5. **火山账号/项目一致性**：在配置界面和文档中写明前提，不做自动校验或阻断。
6. **组织 Key 只认组织素材库**：不再使用平台全局素材库及其分组白名单；平台全局素材库只服务个人 Key（及既有非组织会话路径）。
7. **成员分配默认无权限**：未分配 = 不能用任何组织素材库；成员可被分配多个库，请求用 `library_id` 消歧。

## 4. 技术方案备选与选择

### 方案 A（选中）：独立组织素材库表 + 成员分配列
新增 `organization_asset_libraries` 表保存组织自建库（库 ID、AK/SK、项目、端点、区域、QPS），成员分配挂在 `organization_members` 新列；组织 Key 的素材访问走独立解析分支，平台全局 `AssetProviderChannels` 原样服务个人 Key。

- 优点：组织数据与平台配置物理隔离；不暴露渠道与平台密钥；库 ID 全局唯一可校验；权限、审计沿用组织能力体系；删除/迁移单独可控。
- 代价：新增一套组织侧 CRUD、解析分支与队列 key；需要处理与平台库 ID 冲突校验。

### 方案 B（否决）：复用平台渠道，让组织管理员管理组织 group 的渠道
把组织自填 AK/SK 落成平台 `Channel` 记录（类型 45/54）并在 `AssetProviderChannels` 注册。

- 否决原因：渠道是全局共享资源、没有组织归属（线上 `volces-2` 等同时服务 `root` 与 `wumi`），按 `Group` 授权会改到其他分组的平台渠道；渠道 API 暴露密钥与路由参数（`models`、`base_url`、`param_override`）；且推理渠道与平台计费/路由绑定，超出“只做素材库”的范围。

### 方案 C（否决）：把组织配置内嵌到全局 `AssetProviderChannels` 选项
在同一 JSON 选项里增加组织归属与 AK/SK 字段。

- 否决原因：全局 option 无事务与唯一约束，密钥进入内存 option map 并可能通过 option 读取接口回显；审计、校验与并发创建都更脆弱。

## 5. 详细设计

### 5.1 数据模型

新增 `model/organization_asset_library.go`：

```go
type OrganizationAssetLibrary struct {
	Id             int    `json:"id" gorm:"primary_key"`
	OrganizationId int    `json:"organization_id" gorm:"index;not null"`
	LibraryId      string `json:"library_id" gorm:"type:varchar(64);not null"` // 唯一索引由 ensureOrganizationAssetLibraryIndexes 显式创建：SQLite 上 gorm uniqueIndex 标签会导致每次 AutoMigrate 整表重建（见 OrganizationExchangeRate 先例）
	Provider       string `json:"provider" gorm:"type:varchar(32);not null"` // 固定 ark
	AccessKey      string `json:"-" gorm:"type:varchar(255);not null"`
	SecretKey      string `json:"-" gorm:"type:varchar(255);not null"`
	ProjectName    string `json:"project_name" gorm:"type:varchar(191)"`
	Endpoint       string `json:"endpoint" gorm:"type:varchar(255)"`
	Region         string `json:"region" gorm:"type:varchar(64)"`
	Qps            int    `json:"qps" gorm:"not null;default:0"`
	CreatedBy      int    `json:"created_by"`
	UpdatedBy      int    `json:"updated_by"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	DeletedAt      int64  `json:"deleted_at" gorm:"index"`
}
```

- 表名 `organization_asset_libraries`；唯一索引 `uni_org_asset_library_id`（由 `ensureOrganizationAssetLibraryIndexes` 在迁移流程显式创建，不写 gorm `uniqueIndex` 标签）保证库 ID 站点内全局唯一（跨组织、跨平台配置由应用层再校验）。删除采用软删（`deleted_at`），唯一索引包含已删行——**库 ID 删除后永久不可复用**，避免重建库复用旧素材组却落到另一个火山账号的问题。
- `organization_members` 新增列：`AssetLibraries string gorm:"type:text;column:asset_libraries"`，存 JSON 字符串数组（库 ID 列表），空串/空数组 = 未分配 = 无权限。
- JSON 读写统一走 `common.Marshal` / `common.UnmarshalJsonStr`；解析函数宽松处理非法值（整体视为空 + `SysError`），写入前排序、去重、逐条校验非空且 ≤64 字符、上限 200 条（与成员模型白名单的存储形态一致）。
- `model/main.go` 中 `AutoMigrate` 与 `migrateDBFast` 的迁移列表都要注册 `&OrganizationAssetLibrary{}`；`OrganizationMember` 新列由 GORM AutoMigrate 追加。
- 迁移要求：SQLite/MySQL/PostgreSQL 三库 fresh + 由当前版本升级 + 启动两次幂等；存量成员 `asset_libraries` 为空 = 未分配，不改变任何既有行为。
- 不修改 `Asset` / `AssetGroup` 表结构：`Asset.UserId` / `AssetGroup.UserId` 继续归责任成员，`LibraryId` 存组织库 ID，`ChannelId` 对组织库存 0。

### 5.2 库 ID 与校验规则

- 格式：`^[a-z0-9][a-z0-9_-]{0,63}$`（trim 后校验）；保留字 `ark`。
- 创建/改名时校验：不等于 `ark`、不在 `setting.GetAssetProviderChannels()` 的 key 中、不与任何组织库（含已软删）重复（DB 唯一索引兜底，重复键映射为校验错误）。
- 平台配置写入的所有路径都要做冲突检查：`controller.UpdateAssetLibraryConfig`、通用 `controller.UpdateOption` 对 `AssetProviderChannels` 键增加解析与冲突校验（与组织库 ID 冲突则拒绝），以及 `ValidateAssetLibraryConfig` / `service.ValidateAssetProviderConfig` 启动告警。
- 运行时若仍出现历史/人工造成的 ID 冲突：组织 Key 只查组织库表，个人 Key 只要发现该 ID 存在于组织库表就一律按组织库处理并拒绝/排除（见 §5.5），不产生跨命名空间可见。
- `provider` 固定 `ark`（仅支持当前唯一的 ark 适配器）。
- 默认值沿用现有：`project_name = default`、`endpoint = https://ark.cn-beijing.volcengineapi.com`、`region = cn-beijing`、`qps = 8`；endpoint 归一化后必须是合法 https URL（不允许 userinfo）；非默认 endpoint 保存时无条件执行公网目标策略（回环、私网、链路本地、保留地址及解析到这些地址的域名均拒绝，不受 Fetch 设置影响）；运行时独立执行同一目标策略（全局 Fetch SSRF 关闭时仍拒绝私网，仅平台管理员显式开启 SSRF 防护且允许私网时放行私网目标）；qps 必须为正整数。
- AK/SK：创建时都必填（非空、trim、≤255）；更新时两者同时省略/空 = 保持原值，同时非空 = 替换，只给其中一个 = 400；若更新修改了 endpoint 而 AK/SK 留空，返回 400（强制重新提供凭据，避免已有凭据被转发到新 endpoint）。
- 凭据存储：按现有渠道先例明文落库（仓库没有通用的静态加密设施）；接口响应、审计快照、日志一律不输出明文。

### 5.3 权限与路由

新增 capability（`service/organization_policy.go`）：

- `manage_organization_asset_libraries`：owner、admin、平台管理员（`capabilitiesForPlatformRole` 追加）。
- `manage_member_asset_libraries`：owner、admin（与 `manage_member_models` 同级，不下放平台管理员；与现有成员模型白名单先例一致）。

读取权限复用 `view_members_full`（owner/admin/平台管理员持有，普通成员不可读库列表与分配）。

路由（`router/organization-router.go`）：

| 挂载面 | Method | Path | 权限 |
|---|---|---|---|
| `/api/organizations/:id` | GET | `/asset-libraries` | `OrganizationReadAccessAuth(ViewMembersFull)` |
| `/api/organizations/:id` | POST | `/asset-libraries` | `OrganizationManagementAuth(ManageOrganizationAssetLibraries)` |
| `/api/organizations/:id` | PUT | `/asset-libraries/:libraryId` | 同上 |
| `/api/organizations/:id` | DELETE | `/asset-libraries/:libraryId` | 同上 |
| `/api/organizations/:id` | GET | `/members/:userId/asset-libraries` | `OrganizationReadAccessAuth(ViewMembersFull)` |
| `/api/organizations/:id` | PUT | `/members/:userId/asset-libraries` | `OrganizationManagementAuth(ManageMemberAssetLibraries)` |
| `/api/admin/organizations/:id` | GET/POST/PUT/DELETE | `/asset-libraries[/:libraryId]` | `OrganizationAdminAuth(ViewMembersFull / ManageOrganizationAssetLibraries)` |

- 管理面只开放组织库 CRUD（需求 Story 1 要求平台管理员可查看/管理）；成员分配仅在成员面，与现有成员模型白名单一致。
- `OrganizationActorCapabilities` 增加 `can_manage_organization_asset_libraries`、`can_manage_member_asset_libraries` 两个 JSON 字段（`service/organization_access.go`），前端 `organizationCapabilitiesSchema` 同步。
- 组织禁用时管理写能力被 `disabledManagementCapabilities` 过滤；解散后管理面只读，运行时 TokenAuth 拒绝组织 Key，因此组织素材库不可用。
- 审计（`service/organization_audit.go` + 前端 `organization-audit.ts`）：
  - 动作：`organization.asset_library.create`、`organization.asset_library.update`、`organization.asset_library.delete`、`organization.member.asset_libraries.update`。
  - target_type：`asset_library`（新增，前端加标签/色调）与 `member`。
  - before/after 快照只记录非敏感字段（`library_id`、`provider`、`project_name`、`endpoint`、`region`、`qps`）与是否更换凭据的布尔标记，绝不写入 AK/SK 明文或掩码原文。

### 5.4 组织侧管理接口契约

`GET /api/organizations/:id/asset-libraries`（成员面/管理面同形）：

```json
{ "success": true, "data": { "items": [ {
  "id": 7, "library_id": "wumi-ark", "provider": "ark",
  "access_key_masked": "AKLT****9f2c", "secret_key_masked": "****",
  "project_name": "default", "endpoint": "https://ark.cn-beijing.volcengineapi.com",
  "region": "cn-beijing", "qps": 8,
  "created_at": 1767000000, "updated_at": 1767000000
} ] } }
```

`POST /asset-libraries` 请求体：`{ "library_id", "access_key", "secret_key", "project_name"?, "endpoint"?, "region"?, "qps"? }`。
`PUT /asset-libraries/:libraryId`：`library_id` 不可改（改 ID 会让存量素材/组失联）；其余字段同创建，endpoint 未变时凭据省略/空表示保留，修改 endpoint 时必须同时提供 AK/SK；返回同列表单项视图。
`DELETE /asset-libraries/:libraryId[?force=true]`：
- 默认若该库仍存在未删除素材（`assets.library_id = ? AND deleted_at = 0`）→ 409 拒绝删除并提示先删除素材。
- `force=true` 允许在仍有素材时删除（组织管理员显式确认，前端弹确认框说明“库下素材将不可再访问”）：软删库记录，清空本组织成员分配中的该库 ID；本地 `Asset` / `AssetGroup` 行保留但不可达（审计记录 `force=true` 与素材数）；上游火山素材不自动删除，需要时由组织在火山控制台自行处理。
- 无存量素材时软删库记录并清理成员分配；已有素材组行保持原状（库 ID 不可复用，不会与新库串用）。
- 错误走组织错误通道（`writeOrganizationError`），校验失败 400、不存在 404、占用 409。

`GET /api/organizations/:id/members/:userId/asset-libraries`：
- 目标必须是本组织 active 成员（含 owner/admin）；返回 `{ "library_ids": [...], "available": [ { "library_id", "project_name" } ] }`，`available` 为本组织全部素材库摘要。
`PUT /api/organizations/:id/members/:userId/asset-libraries`：
- 请求体 `{ "library_ids": [...] }`，`library_ids` 必填（缺失或 `null` 返回 400），全量替换；空数组 = 取消全部权限；每个 ID 必须是本组织现存素材库，否则 400。
- 目标规则：允许本组织任意 active 成员（包括 owner/admin 本人），不复用 `ensureOrganizationMemberTargetAllowed` 的“不能操作 owner/平级”限制——该限制针对降权/禁用类动作，而素材库分配是授权动作，且共享组织 Key 的责任成员必然是 owner/admin，必须能被分配。
- 成员退出/被移除/被禁用：分配数据保留但不生效（运行时要求 active membership）；重新加入后恢复生效。

### 5.5 素材服务运行时解析（`service/asset.go`）

**身份判定**：沿用 `middleware/asset_guard.go` 的 `isOrganizationScopedToken` 口径——`token_id > 0 && ContextKeyScopeType == organization`。注意 Playground 组织上下文的临时 token `Id = 0`（`middleware/playground_organization.go`），不视为组织 API Key，继续走现有分组路径，行为不变。

- 组织 Key：`organizationID = ContextKeyOrganizationId`，`responsibleUserID = ContextKeyResponsibleUserId`（缺失时回退 `c.GetInt("id")`，组织 Key 的 `token.UserId` 即责任成员）。不再读取 `using_group`/`user_group`。
- 个人 Key：现有 `AssetCallerGroups` + `setting.GetAssetProviderChannels()` + 分组白名单逻辑完全不变。

**调用者可用组织库解析** `loadOrganizationCallerAssetLibraries(organizationID, responsibleUserID)`：

1. 读取组织状态要求 active（TokenAuth 已校验，服务层再做防御性检查）。
2. 查 `organization_members` 中 `(organization_id, user_id, status=active)` 行；无行或 `asset_libraries` 为空 → 空集。
3. 按分配 ID 查 `organization_asset_libraries` 中属于该组织的记录；不存在的 ID（已删除）自动忽略。
4. 返回按 `library_id` 索引的库集合；DB 错误返回错误，素材接口 500，守卫按拒绝处理（组织路径 **fail-closed**）。
5. 不做进程内/Redis 缓存：每请求一次主键/索引查询，数据量小，避免多实例失效复杂度。

**请求作用域**：扩展 `assetRequestScope`，增加 `organizationID`、`responsibleUserID`；`controller/asset.go` 的 `assetScopedContext` 按是否组织 Key 构造对应 scope（保留现有 `WithAssetRequestScope` 签名兼容个人路径与测试，新增组织路径构造函数）。`AssetCallerGroups` 仅服务个人路径。

**库选择**（改造 `selectedAssetLibrary`）：

- 组织 scope 分支：先于“平台配置存在性”检查执行（平台 `AssetProviderChannels` 为空不影响组织库）。
  - 显式 `library_id`：不在本组织库表 → 404 `LibraryNotFound`（含属于其他组织/平台配置的同名 ID 场景，不泄露存在性）；在本组织库表但未分配给责任成员 → 403 `AccessDenied`；通过则选中。
  - 未显式指定：可用集 = 分配集 ∩ 现存组织库；0 个 → 403 `AccessDenied`；多个 → 400 `InvalidParameter`（param=`library_id`，要求指定）；恰好 1 个 → 自动选中。
- 个人 scope 分支：保持现有平台配置逻辑与错误契约不变，但必须排除/拒绝组织库 ID（fail-closed）：显式 `library_id` 命中组织库（含已软删记录）一律 404 `LibraryNotFound`（即使平台 `AssetProviderChannels` 为空或未配置）；平台配置中与组织库 ID 冲突的条目按不存在处理，不参与显式查找或自动匹配（排除后无可用平台配置按未配置处理）。

**上游构造与队列**：

- `assetUpstream` 增加 `queueKey string`；平台库队列 key 为 `channel:<channelID>`，组织库为 `org_library:<libraryID>`；`AssetGroup.ChannelId` 组织库持久化 0（`AssetGroup.LibraryId` 已能区分）。
- `service/asset_queue.go` 的 `Run` / channel 状态 map / Redis key（`asset:qps:<queueKey>`）由 `int channelID` 改为 `string queueKey`；平台库语义保持（按渠道共享 QPS），组织库按库限流（各库独立火山账号/QPS 配置）。
- 组织库上游用组织库记录的 `Endpoint/Region/ProjectName/AK/SK` 构造 `arkasset.Client`；`provider=ark`。
- `resolveAssetUpstreamForGroup(ctx, group)`：按 scope 命名空间解析。
  - 组织 scope：按 `(organizationID, group.LibraryId)` 查组织库取凭据/provider/qps，`project_name`/`endpoint`/`region` 沿用 `group` 创建时快照（缺失回退库当前值），队列 key 用组织库。
  - 个人 scope：保持现有平台配置 + 渠道逻辑，但排除与组织库 ID 冲突的平台配置项。
- `CreateAssetGroup` / `SubmitAsset` / `ensureDefaultAssetGroup`：沿用现有 `libraryID + channelID(0) + project + endpoint + region` 匹配口径，无额外结构变化；AK/SK 轮换后既有素材组直接使用新凭据解析。

**鉴权与列举**：

- `AssetLibraryCallerAccess(c, libraryID)`：
  - 组织 Key：仅当 `libraryID` 在本组织分配集内 → allowed=true；其余一律 allowed=false, resolved=true（fail-closed，即使库不存在/属于别处）。
  - 个人 Key：若库 ID 存在于组织库表（含已软删）→ 一律 allowed=false, resolved=true（堵住现有 unresolved fail-open 漏洞，并让历史 ID 冲突 fail-closed）；否则走现有平台配置分组判断，两边都不存在时维持现有 unresolved fail-open（兼容历史行为）。
- `authorizeAssetLibraryAccess(ctx, libraryID)`（Get/Delete 用）：组织 scope 同上 fail-closed；个人 scope 在现有逻辑上加“库 ID 属于组织库 → 403 `AccessDenied`”。
- `accessibleAssetLibraryIDs(ctx)`：组织 scope 返回分配集 ∩ 现存组织库；显式 `library_id` 按上节规则校验；空集 403。个人 scope 平台配置逻辑不变，但显式 `library_id` 若命中组织库（含已软删记录）一律 404 `LibraryNotFound`（即使平台 `AssetProviderChannels` 为空或未配置）。
- 个人 Key 的 `ListAssets` 必须始终排除组织库素材：无论平台配置是否存在/有效，列表过滤都追加“`library_id` 不属于 `organization_asset_libraries` 中任何记录（含已软删）”的条件（小表，可按需加载 ID 集合或扩展 `AssetListFilter` 排除字段；无组织库时零额外条件）。这样平台配置为空时个人 Key 也不会把自己用组织 Key 建的素材列出来。
- 个人 Key 的 `AssetLibraryCallerAccess` / `authorizeAssetLibraryAccess` 对任何存在于组织库表（含已软删）的 `library_id` 一律拒绝（resolved=true），即使同名 ID 也出现在平台配置里；仅当两边都不存在时维持现有 unresolved fail-open（兼容历史行为）。
- `AssetCallerHasAnyLibrary(c)`（`AssetGroupAccess` 中间件）：组织 Key → 分配集 ∩ 现存组织库非空；个人 Key 逻辑不变。
- 归属检查不变：`GetAsset`/`DeleteAsset`/`AssetReferenceGuard` 比较 `asset.UserId == c.GetInt("id")`；组织 Key 的 `id` 即责任成员，天然实现成员隔离与共享 Key 归责任成员。
- 列表隔离：`ListAssets` 继续按 `user_id` + `library_id IN 可访问库` 过滤；库 ID 全局唯一保证个人/组织命名空间不会串数据。

**中间件调整**：

- `router/asset-router.go`：移除 `AssetPersonalScopeOnly`（及 `middleware/asset_guard.go` 中对应函数及测试）；保留 `AssetGroupAccess`，其内部改按组织/个人分支判定。
- `AssetReferenceGuard`：删除“组织 Key 带 `asset://` 直接 403”的拦截；改为走通用归属 + `AssetLibraryCallerAccess` 分组/分配校验。其余逻辑（prompt 内 `asset://` 400、归属 404、非 active 400、错误契约、不改写 body）不变。
- 组织 Key 引用其责任成员用个人 Key 建在平台库的素材：归属通过但库鉴权拒绝（403），反之个人 Key 引用组织库素材同样拒绝——两套命名空间互不可见。

### 5.6 前端

- `web/src/lib/account-context.ts`：能力 schema 增加 `can_manage_organization_asset_libraries`、`can_manage_member_asset_libraries`。
- 组织详情新增 tab `asset-libraries`（`ORGANIZATION_DETAIL_TAB_KEYS`、标签 `Asset Libraries`）：`getOrganizationTabs` 可见性 = `can_view_organization_wide_data`；`readOnly` 由既有页面状态传递。
- 平台管理员组织详情页（`web/src/features/organization-admin/lib/organization-platform-detail.ts` 与 `platform-organization-detail.tsx`）：`PLATFORM_ORGANIZATION_TAB_KEYS` / 标签表 / `getPlatformOrganizationTabs` 同步增加 `asset-libraries` tab（可见性 = `can_view_organization_wide_data`，与成员面一致，使平台管理员在已解散组织上也能只读查看），走现有 `OrganizationSections` 共享渲染（`showsOrganizationSections` 已覆盖非 join-rules/owner-repair 的 tab），复用同一 section 组件并以 `surface='admin'` 调管理面 API。
- 新组件 `organization-asset-libraries-section.tsx`：
  - 列表：库 ID、Project、Endpoint、Region、QPS、脱敏 AK/SK、更新时间；操作按钮受 `can_manage_organization_asset_libraries` 与 `readOnly` 门控。
  - 新建/编辑对话框：library_id（编辑时只读）、AK/SK（编辑时留空不修改；修改 endpoint 时必须重新填写两项凭据）、project_name、endpoint、region、qps；提交调用 API，成功后刷新与 toast；409/400 错误就地展示。
  - 删除确认：有存量素材时提示将被拒绝，并提供“强制删除（库下素材将不可再访问）”二次确认路径（带 `force=true`）。
  - 顶部提示（Alert）：AK/SK 必须与组织成员视频生成所用火山账号一致、ProjectName 必须与上游 API Key 可访问项目一致；不匹配表现为素材可上传但生成报素材不存在；系统不自动校验。
- 成员分配：`organization-members-section.tsx` 行操作菜单增加入口，**不受 `flags.canChangeStatus` 门控**——组织管理员（有 `can_manage_member_asset_libraries`）对任意 active 成员行（包括 owner、自己、其他管理员）都应看到入口，且即使该行没有其他可执行动作也要能渲染菜单（单独的行级可见性判断）；平台管理员行菜单保持不提供（与现有 Model Settings 说明一致）。打开新对话框 `organization-member-asset-libraries-dialog.tsx`：加载成员已分配 ID 与本组织可用库摘要，多选勾选（空 = 不使用任何组织素材库），保存 PUT 全量替换。
- `api.ts` / `types.ts`：新增组织库与成员分配的请求/响应类型与函数，沿用 `organizationResourceBase(surface, id)`，成员分配仅成员面。
- 审计界面：`organization-audit.ts` 增加新动作标签、`asset_library` target 标签与色调。
- i18n：新增 UI 文案与提示语加入 locale（以英文源串为 key），运行 `bun run i18n:sync`。

### 5.7 文档

- `docs/asset-library-api.md`：
  - 鉴权说明改为：个人 API Key 使用平台全局素材库；组织 API Key（私有/共享）使用组织管理员配置并分配给责任成员的组织素材库。
  - 写明共享组织 Key 的素材归属与权限跟随责任成员。
  - 写明 `library_id` 选择规则（0/1/多库、显式未分配 403、不存在 404）。
  - 增加“组织配置前提”：AK/SK 与成员视频生成火山账号一致、ProjectName 与上游 API Key 可访问项目一致，不匹配表现；组织管理员配置入口与成员分配说明。
- `docs-site/user/docs/guide/asset-library.md`（及 `en/`、`zh-Hant/`）：补充组织素材库使用前提与配置说明。

## 6. 安全与兼容性不变量

1. 个人 Key 现有行为 bit 级不变（含分组白名单、`auto` 展开、平台库选择）；Playground 组织上下文（token_id=0）不变。例外：个人 Key 永远看不到、列不出、访问不了组织库素材（含平台未配置、平台配置为空、ID 冲突的历史数据），见 §5.5。
2. 组织 Key 只访问组织老板分配的库；fail-closed（DB 错误、库缺失、未分配均拒绝）。
3. 个人 Key 不得访问组织库素材（显式堵住 unresolved fail-open 路径与空平台配置下的列表泄漏）。
4. 素材归属仍为责任成员 `user_id`；跨成员 404、跨组织不可见；共享 Key 与责任成员共享视角。
5. AK/SK 明文仅存在于 DB 与内存调用链；接口、审计、日志不输出明文；GET 只返回掩码。修改组织库 endpoint 必须同时重新提供 AK/SK（防止已有凭据被转发到他方地址）；endpoint 不允许 userinfo，运行时仅 https、不跟随重定向；组织库 endpoint 保存时无条件校验 URL 与解析结果并拒绝回环、私网、链路本地与保留地址；运行时独立 RoundTripper 校验 URL 且拨号前校验解析 IP（防 DNS 重绑定），全局 Fetch SSRF 关闭时仍拒绝私网，仅平台管理员显式开启 SSRF 防护且允许私网时放行私网目标。
6. 库 ID 站点唯一且删除后不可复用；平台配置与组织库冲突在所有写路径拒绝（含通用 option 接口），启动/校验告警；运行时冲突按个人 Key fail-closed 兜底。
7. 组织禁用/解散：管理写能力自动失效，运行时 TokenAuth 拒绝组织 Key，`AssetCallerHasAnyLibrary` 亦无法解析。
8. 只有组织库 CRUD 与成员分配产生组织审计记录，且审计不含凭据。

## 7. 测试与验证计划

- **Model**：新表与成员新列三库矩阵（SQLite / MySQL ≥5.7.8 / PostgreSQL ≥9.6）fresh + 升级 + 二次启动幂等；存量数据保留；唯一索引约束；`Parse/MarshalMemberAssetLibraries` 宽松解析、去重、上限、空语义；记录实际版本与命令结果。
- **Service**：组织库 CRUD 校验（ID 格式、保留字/冲突、默认值、掩码、凭据更新语义、修改 endpoint 未提供凭据被拒、endpoint userinfo 被拒、私网/回环/链路本地 endpoint 被拒）；组织 Key 解析矩阵（0/1/多库自动选择、显式库、未分配 403、跨组织 404、组织禁用、成员非 active、DB 错误 fail-closed）；删除占用 409、`force=true` 软删与分配清理、库 ID 不可复用；上游构造与队列 key；组织库 HTTP 客户端在关闭 Fetch SSRF/允许私网时仍拒绝私网目标（保存与运行时一致）；个人 Key 回归（现有 `service/asset_test.go` 全过 + 个人 Key 对组织库 fail-closed、平台配置为空时 `ListAssets` 排除组织库素材、显式组织库 ID 404）。
- **Middleware/Router**：`AssetReferenceGuard` 组织 Key 引用本人活跃素材通过、未分配/他组织拒绝、他成员 404、个人 Key 引用组织库素材拒绝、Playground 路径回归；`/doubao/api/v3/assets*` 组织私有/共享 Key 全链路；组织管理接口权限矩阵（owner/admin/member/平台管理员双面）、审计落库不含明文、共享 Key 归属责任成员、成员分配目标规则（含 owner/admin 本人）；通用 `/api/option` 写 `AssetProviderChannels` 与组织库 ID 冲突被拒。
- **前端**：成员组织页与平台管理员组织页 tab 可见性、组织库列表/表单/掩码/删除与强制删除确认、成员分配对话框（加载/勾选/空=无权限/保存/失败不关闭，owner/自己行可见入口）、能力门控与 i18n。
- **手工/E2E**（mock Ark）：组织管理员建库 → 分配成员 A/B → A 私有组织 Key 建组/提交/查询/列表/删除 + 生成引用 `asset://`；A/B 互相不可见；共享 Key 按责任成员生效；个人 Key 回归。

## 8. 回滚

- 代码回滚后组织库表与成员列保留但不生效；组织 Key 恢复被 `AssetPersonalScopeOnly` / 守卫拒绝；平台全局素材库与个人 Key 不受影响。
- 如需要清除数据：先删 `organization_asset_libraries` 记录并清空 `organization_members.asset_libraries`。

## 9. 实施者自行决定的点（评审时可确认）

- 组织库 ID 使用小写 slug 规则 `^[a-z0-9][a-z0-9_-]{0,63}$`，删除后永久不可复用（软删 + 唯一索引）。
- 组织库删除为软删：默认有存量素材时 409；支持 `force=true` 强制软删（素材/素材组本地行保留但不可达，上游素材不自动删）。
- 组织库凭据明文落库（沿用渠道先例），不引入新的静态加密层。
- 成员分配无缓存，DB 直读。
- 平台管理员可查看/管理组织库配置（成员面与平台管理面均有 UI 与 API），但不可管理成员分配（与成员模型白名单先例一致）。
- 成员分配入口在成员行菜单中不受 `canChangeStatus` 门控，owner/自己/管理员行也可分配（共享 Key 需要）。
- 个人 Key 在所有路径上显式排除/拒绝组织库素材，包括平台 `AssetProviderChannels` 为空时；平台配置写入的通用 option 路径也做 ID 冲突校验。
- 队列 key 改为字符串后，平台库 Redis 限流 key 从 `asset:qps:<channelID>` 变为 `asset:qps:channel:<channelID>`，上线瞬间计数重置（可接受）。

## 10. 需求 Story（已确认原文）

### Story 1：组织管理员配置组织素材库

**As 组织管理员**，我想在组织页面配置组织自己的素材库（填组织自己的火山 AK/SK），这样组织可以用自己的火山账号管理素材。

验收标准：

1. 组织页面新增“素材库”配置入口，仅组织 owner / admin 可见可写；平台管理员在管理面也能查看/管理。
2. 一个组织可配置多个素材库，每个库包含：库 ID（组织管理员命名）、AK/SK、ProjectName、Endpoint、Region（缺省沿用现有默认值）、QPS（缺省沿用默认值）。
3. 库 ID 在站点内唯一，不会与平台全局素材库 ID 冲突；创建/编辑/删除写入组织审计日志。
4. AK/SK 保存后接口与界面只展示脱敏信息，不再返回明文。
5. 配置界面与文档明确提示：**AK/SK 必须与组织成员视频生成所用火山账号一致，ProjectName 必须与上游 API Key 可访问的项目一致**；不匹配时表现为“素材上传成功但生成时报素材不存在”。系统不做自动校验或阻断。
6. 组织禁用/解散时，组织素材库不可用。

### Story 2：组织管理员为成员分配素材库

**As 组织管理员**，我想给成员勾选可用的组织素材库，这样只有被授权的成员可以使用。

验收标准：

1. 成员配置中有“素材库”分配项，候选项为本组织已配置的素材库，可多选。
2. 未分配 = 该成员不能使用任何组织素材库（默认无权限）。
3. 分配变更立即生效，无需重新登录；成员退出、被移除、被禁用或组织被禁用后自动失效。
4. 分配变更写入组织审计日志。

### Story 3：组织成员使用组织 API Key 访问素材库

**As 组织成员**，我想用组织 API Key 管理素材库并在生成请求中引用 `asset://`，这样可以在视频生成中使用被分配的素材库。

验收标准：

1. **私有组织 Key**：按责任成员（即该成员本人）的素材库分配判定是否可用。
2. **共享组织 Key（public）**：同样按责任成员（owner/admin）的分配判定；用它创建的素材组、素材归责任成员，成员隔离语义不变（其他成员用自己的 Key 看不到）。
3. 组织 Key 请求可访问的库 = 责任成员被分配的组织素材库；不再要求 `using_group` 命中平台库的 `groups` 白名单。
4. 被分配 0 个库：素材管理接口返回 403 `AccessDenied`，提示无可用素材库。
5. 被分配 1 个库：请求可省略 `library_id` 自动选中。
6. 被分配多个库：请求须带 `library_id` 指明；缺失或有歧义返回 400 要求指定 `library_id`；传未分配/不存在的库按现有错误语义拒绝（403 / 404）。
7. 生成请求引用 `asset://`：仅允许引用责任成员本人、状态 `active`、且所属库在责任成员被分配范围内的素材；引用他人素材或未分配库的素材、未激活素材按现有错误契约拒绝，且不产生计费。
8. 素材保持成员隔离：A 的素材组和素材对 B 不可见、不可引用、不可删除。
9. 个人 API Key 继续按现有平台全局素材库逻辑工作，不受组织素材库配置影响。

### 非目标

- 不改平台全局素材库配置，不改个人 API Key 的现有素材库行为
- 不让组织管理员管理平台渠道（推理渠道仍由平台配置）
- 暂不做“组织内共享素材池”（保持成员隔离）
- 不自动校验火山账号/项目是否与推理渠道一致
- 不做组织自有推理渠道 / Ark API Key 配置
