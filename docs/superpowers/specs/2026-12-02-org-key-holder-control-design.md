# 组织 Key 控制权跟随使用者（设计）

日期：2026-12-02
状态：已批准（2026-12-02）
涉及：`service/organization_policy.go`、`service/organization_token.go`、组织 Key 前端、相关测试与文档

## 1. 背景与目标

当前（#142）规则：组织 Key 的管理权属于**创建者**（`creator_user_id`，UI 列名 Owner）；被代建或转交到手的**使用者**（`responsible_user_id`）只能查看和使用，连改名、启停都不行；非管理员的编辑字段还被钳制为仅名称与启停。管理员要替成员建 Key、或在成员之间转交，使用者就永远无法自行调整额度、有效期、IP、模型等。

目标：

- private 组织 Key 的**查看、编辑、启停、删除权全部跟随当前使用者**。
- 创建者退化为纯历史归属字段（Owner 列、审计、报表用），不再是权限判定的输入；转交后旧创建者/旧使用者立即失去查看和管理。
- 使用者可编辑全部运营字段：名称、启停、额度、有效期、模型限制、IP 白名单、分组、跨组重试。
- 管理员（`CanManageAllTokens`）保持全权，与今天一致。
- 普通成员在个人 API Keys 页（`/keys`）直接编辑、启停、删除自己持有的 private 组织 Key：组织中心只对 owner/admin 展示，普通成员没有其他入口；该页复用组织 Key 的编辑/删除对话框，写请求与分组读取都携带组织账户上下文。public 与非持有者不显示这些操作。

非目标：

- public Key 的成员管理（仍只能管理员创建和管理，使用者必须是 owner/admin）。
- 成员创建表单的字段（成员创建仍只提交名称，服务端填默认值；创建后可自行调整）。
- 组织级 Key 硬策略（如强制 IP 白名单、最大有效期、单 Key 额度上限）——目前没有，本次不做。

## 2. 决策

1. **控制跟随使用者**。`canView` / `canManage` 的 private 分支只认 `responsible_user_id == 当前用户`，删除 `isCreator` 分支。
2. **转交 = 转移一切**。`responsible_user_id` 变更后，旧创建者和旧使用者都不再看到该 Key；`creator_user_id` 仍留在行上供归属展示与审计。
3. **管理员独占**：`visibility`（public）与责任人转交（`responsible_user_id` 变更）仍只有 `CanManageAllTokens` 能操作。
4. **删除随控制**：使用者可删除自己持有的 private Key；批量删除的成员过滤条件同步从 `creator_user_id` 改为 `responsible_user_id`。
5. **系统兜底不变**：成员配额（`quota_limit`）是跨 Key 硬上限、成员模型白名单限制 `model_limits`、组织 group 决定可用分组、组织总额度是总上限；停用成员/组织仍通过 blocker 禁用 Key，管理员手动禁用的 Key 使用者仍无法自行启用。
6. **成员创建规则不变**：`normalizeOrganizationMemberTokenRequest` 继续在创建时填默认值；编辑时不再回填钳制。
7. **顺带修复**：列表把过期 Key 表现成 `status=3`（耗尽的 Key 可能是 `4`），编辑表单原样回传会被更新校验拒绝（`invalid token status`）。更新时接受 3/4，视为“不改变启停”，只有 1/2 触发启停动作。

## 3. 行为矩阵（private Key）

| 角色 | 查看 | 编辑/启停 | 删除 |
|---|---|---|---|
| 当前使用者（普通成员） | 是 | 是（全部运营字段） | 是 |
| 其他普通成员（含旧创建者） | 否 | 否 | 否 |
| 组织 owner/admin（`CanManageAllTokens`） | 是 | 是（含 visibility/转交） | 是 |
| 平台管理员（admin 入口） | 是 | 是 | 是 |

public Key 不变：所有成员可查看、使用；仅管理员可编辑/删除/改 visibility/转交。

## 4. 实现点

### 后端

- `service/organization_policy.go` `applyTokenResourcePolicy`
  - `canView`：`canViewAll` 或 public 或（private 且 `isResponsible`）；删除 `isCreator`。
  - `canManage`：`canManageAll` 或（非只读、有 `view_organization_tokens`、private 且 `isResponsible`）；删除 `isCreator`。
- `service/organization_token.go`
  - `ListOrganizationTokens` 非管理者过滤：`(visibility <> public AND responsible_user_id = 操作者) OR visibility = public`，删除 creator 分支。
  - `BatchDeleteOrganizationTokens` 非管理者过滤：`responsible_user_id = 操作者 AND visibility = private`。
  - `UpdateOrganizationToken`：删除 `isRestrictedOrganizationTokenActor` 的受限字段回填块（原 `:822-832`），保留：
    - public 可见性拒绝（`ensureOrganizationTokenVisibilityAllowed`）
    - 责任人不可变校验
    - 成员模型白名单校验（`ensureOrganizationTokenModelLimitsWithinMemberAccess`）
    - 组织分组校验（`validateOrganizationTokenGroup`）
    - 活跃成员校验
  - `validateOrganizationTokenRequest`：更新时允许 3/4 通过（不改变启停）。
  - 更新时若 `original_remain_quota` 等于提交的 `remain_quota`（表单载入值未被改动），保留库中当前 `remain_quota`：用量在对话框打开后仍在扣减，直接回写快照会把已消耗的额度退回去。
  - 未携带快照的请求只有在提交额度等于库中当前值时才允许；不同则返回 400（`original_remain_quota is required when changing the token quota`），避免旧客户端用陈旧行值静默退回额度。`unlimited` 请求保留库中余量，防止再次开启上限时退回。
- Delete 代码无需改动，策略放开即生效；单删/批删行为一致。

### 前端

- `web/src/features/organization/lib/organization-token.ts` `getOrganizationTokenActionFlags`
  - `canEdit` / `canDelete`：`!readOnly && isResponsible && !isPublic`。
  - `canCopy`：`hasKey && (isResponsible || isPublic)`。
  - 删除 `isCreator`，更新注释与文档措辞。
- `web/src/features/organization/components/organization-token-form-dialog.tsx`
  - 拆分“创建默认表单”（成员仍只有名称）与“编辑字段可见性”：编辑时若当前用户是该 Key 的使用者（非 public），展示全部运营字段。
  - `visibility` / `responsible_user_id` 仍仅 `canManageAllTokens` 可见。
  - 模型选择继续走 `getUserModels`（该接口已按成员白名单过滤，使用者自编时即本人有效范围）。
- `web/src/features/organization/lib/organization-token-form.ts`
  - 编辑已过期 Key 时表单会载入过去的到期时间；schema 改为可配置（创建时仍拒绝过去的到期时间，编辑时允许原样回传），否则持有人无法给过期 Key 改名/改配置。
- `web/src/features/keys/components/data-table-row-actions.tsx`
  - 个人 Key 页的组织 Key 启停从 `creator_user_id` 改为 `responsible_user_id`（private）。
  - 同一判定下新增「编辑」与「删除」入口：组织中心对普通成员隐藏，`/keys` 是他们唯一的组织 Key 管理面；删除带确认弹窗，且只对持有者的 private Key 提供。
- `web/src/features/keys/components/organization-key-edit-dialog.tsx` / `organization-key-delete-dialog.tsx` + `api-keys-dialogs.tsx`
  - `/keys` 编辑/删除组织 Key 时复用组织的 `OrganizationTokenFormDialog` / `OrganizationTokenDeleteDialog`；把个人列表行映射成组织 Token 行。
  - 写请求和分组读取都带 `accountContextId`（`X-Account-Context-*`），因为该页的账户上下文是个人。
- 文案：组织 Key 区注释、个人 Key 页注释同步；无新增 i18n key，除非实现时发现需要。
- 编辑与启停请求携带 `original_remain_quota`（表单/列表载入时的额度），让后端识别“额度未被改动”并保留实时余量；未携带快照的额度变更会被拒绝。

### 测试

- `service/organization_policy_test.go`
  - 使用者可看可管（原“能看不能管”改为可管）。
  - 创建者转交后不可看不可管（原“创建者保留管理”反转）。
  - public Key、read-only、平台入口行为不变。
- `service/organization_token_test.go`
  - 使用者（创建者或转交来的）改名、启停、改额度/有效期/IP/模型/分组成功。
  - 使用者不能改 public、不能转交责任人。
  - 使用者可删除、可批量删除自己持有的 private Key。
  - 旧创建者转交后 List/Get/Update/Delete 全部拒绝。
  - 管理员禁用后使用者仍无法启用（blocker）。
  - 过期/耗尽 Key 编辑保存不再 400。
- 前端：`organization-token.test.ts` 行权限断言按新语义更新；`api-keys-table-merged.test.tsx` 确认个人页行为。
- 文档：`docs/ORGANIZATION_PRD.md` 权限矩阵增加/修改“编辑、删除自己负责的 Key”；2026-10-19 成员默认值 spec 的“成员编辑只能名称/启停”段落标注被本设计取代。

## 5. 删除审计与用量保留（已核实）

- 单删 `DeleteOrganizationToken` 与批删 `BatchDeleteOrganizationTokens` 都写组织审计 `organization.token.delete`（每把 Key 一条）：操作者（id/用户名/显示名/角色）、目标 Key（id、掩码 `api_key`、名称、创建者/使用者 id 与用户名、visibility、status）、`before` 快照（token 行全字段，但 `key` 字段被 `isSensitiveOrganizationAuditSnapshotKey` 丢弃，不落明文 secret）、IP/UA、时间。审计表独立于 token 表，删除不影响；快照读取用 `Unscoped()`，软删后仍能解析。
- 用量不丢：用量事实在 `logs` 表，写入时固化 `token_id`/`token_name`，统计从日志聚合，不 join `tokens` 表；组织账本 `organization_billing_records` 在结算时固化 `token_id`/`token_name`/`responsible_user_id`/`creator_user_id`/模型/分组。删除 Key 不清理日志或账本。
- 组织用量页的筛选项已把日志中出现但已删除的 Key 名合并回来（`organization_usage.go:260-320`）。
- 唯一缺口：个人「用量」页的 Key 筛选下拉只列当前存在的 Key（`service/usage_self.go:366-404`），已删除 Key 的用量行仍会显示，但无法从下拉中筛选。本次纳入：按组织用量页的方式，把日志中出现但已删除的 Key 名合并回筛选项。

## 6. 验证

- `go test`：service 包（organization policy/token），按本地规程跑 CI 等价命令。
- 前端：相关单测 + `bun run build`（按 `web/AGENTS.md` 检查）。
- 数据库：涉及列表/批量删除查询谓词与更新校验，无 schema/migration；按 AGENTS.md 跑 SQLite / MySQL / PostgreSQL 的 service 测试矩阵。
- 可选：本地 127.0.0.1 站点端到端复核“管理员建 Key → 成员改额度/IP/模型 → 管理员转交 → 旧创建者列表消失”。

## 7. 风险与取舍

- 旧创建者在转交后失去 secret 访问：这正是“转交即交出”的语义，PR 描述与发布说明中写明。
- 单 Key 额度、IP 白名单、有效期不再受创建者/管理员约束：管理员仍可用成员配额、成员模型白名单、组织分组、组织总额度、停用成员/组织兜底；若需要真正的硬约束，另做组织级 Key 策略。
- 创建者与使用者恰好是同一人（成员自建）时行为不变，只是权限依据从 creator 改为 responsible。
- 无数据迁移；回滚即恢复策略与过滤条件，已存数据无需变更。
