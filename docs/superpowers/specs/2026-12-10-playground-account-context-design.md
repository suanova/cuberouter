# 操练场跟随账户上下文（组织成员只看组织模型）

日期：2026-12-10
状态：已确认（方案与计费口径经用户拍板）

## 意图

组织成员在模型广场（`/pricing`）看到的是**组织分组**的模型与倍率（`pricingAccountGroup` 按持久化的账户上下文取组），但操练场的模型列表固定用 `users.group`（个人分组），`/pg/*` 请求也只有一条「个人钱包低于 ¥0.2 就静默切组织」的兜底。两处口径不一致：列表里出现调不通的模型、调得通的却不在列表里。

目标：**操练场与模型广场同口径**——组织成员的操练场就是组织分组的操练场；个人上下文维持现状。`users.group` 不做任何持久化改动。

## 已定决策

1. 解析口径复用模型广场：读持久化的当前账户上下文（`user_account_context` 表），不依赖 `X-Account-Context-*` 请求头（SSE 等非 axios 请求也能一致）。
2. 当前上下文是可用组织 → 组织分组；个人上下文、组织不可用（停用/解散/已是退出态）→ 个人分组（`ResolveCurrentAccountContext` 已有回退并持久化）。
3. 一人多组织：由当前账户上下文显式决定，操练场不再自选组织。
4. 计费：组织上下文下操练场消耗记组织账；个人上下文继续记个人钱包。
5. **删除低余额兜底**（`PlaygroundOrganizationFallback`、`SelectPlaygroundOrganization`、`PlaygroundOrgFallbackThreshold`）。个人上下文余额不足时直接报不足，由用户自己切到组织上下文。理由：按余额静默切分组与「口径统一到账户上下文」相冲突，保留会复现同类错位。
6. `users.group` 完全不动；加入/退出组织无分组副作用。
7. 模型列表与请求路由必须同源（只改列表会出现「看得到调不通」）。

## 非目标

- 不处理「加入组织时把用户分组设置成组织分组」的方案（已否决）。
- 不改模型广场现有行为。
- 清理存量 `playground_last_organization_id` 字段数据：不清理，只停止读写该字段的写入方。

## 方案对比（备查）

- **A. 操练场跟随账户上下文（选用）**：与模型广场同一解析函数；不动用户数据；退出组织无残留。
- **B. 加入组织时写 `users.group`**：多入口写入、个人 Key/个人上下文被连带改变、多组织冲突、退出回退无定义，否决。
- **C. 只统一模型列表**：列表按组织、路由按个人，会更糟（看得到调不通），否决。

## 改动面

### 后端

1. `service/account_context.go`：`AccountContext` 增加 `group` 字段。个人上下文填 `users.group`；组织上下文填 `organizations.group`（`NormalizeOrganizationGroup`）。`availableAccountContexts` 的列表行同步填。
2. `controller/user.go` `GetUserModels`：查看者本人（self 路由）按账户上下文取组；管理员看他人（`/:id/models`）保持被查用户的个人分组。`group` 查询参数与 `endpoint=chat` 过滤逻辑不变。
3. `middleware/playground_organization.go`：重写为「按当前上下文决定作用域」——组织上下文时用 `BuildPlaygroundOrganizationScope` + 临时 token 写入组织 scope（沿用兜底中间件既有机制），个人上下文直接放行；任一步失败 fail-open 回个人。仍注册在 `UserAuth` 之后、`Distribute` 之前（`/pg/chat`、`/pg/images`、`/pg/video` 三处挂载保持）。
4. `controller/playground.go` `preparePlaygroundContext` 现成的「组织作用域已写全则提前返回」分支保留。
5. 删除：`service/playground_organization.go` 中 `SelectPlaygroundOrganization`；`setting/playground_setting.go` 整个文件；`relaykit/dto/user_settings.go` 中 `PlaygroundLastOrganizationId` 的读写方（字段保留，仅停止使用）。

### 前端

6. 操练场 `use-playground-options.ts`：分组来源从 `auth.user.group` 改为账户上下文下发的 `group`（个人上下文即个人分组、组织上下文即组织分组）。`SHOW_PLAYGROUND_GROUP_SELECTOR=false` 行为不变；chat payload 的 `group` 随之下发正确值。

### 测试

7. 更新 `router/relay_router_test.go` 的两个兜底测试为上下文驱动测试（组织上下文切组织、个人上下文保持个人）。
8. `controller/user_model_access_test.go` 等直调 `GetUserModels` 的用例补充账户上下文夹具。
9. 新增：`AccountContexts` 响应带 `group` 的断言；组织上下文下 `/pg` 作用域断言（含失败 fail-open）。

## 边界情况

- 组织上下文但组织额度耗尽：仍走组织账（结算会因额度不足失败），不自动回个人——与组织 Key 口径一致。
- 成员被移出/组织解散：`ResolveCurrentAccountContext` 自动回个人并持久化，操练场随之为个人分组。
- `playground_last_organization_id` 存量数据不再被读取，无迁移。
