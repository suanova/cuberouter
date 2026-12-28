# 日志 IP 常记录与 User-Agent 采集设计

日期：2026-12-25
状态：已确认并实施

## 背景与意图

当前使用/错误日志只有在用户个人设置里打开 `record_ip_log` 时才写入 `logs.ip`（默认关闭），组织日志里的 IP 列因此几乎恒为空；同时日志里没有客户端 `User-Agent`，无法判断请求来自哪个 agent/客户端。

本次改动：

1. 组织使用日志表格移除 IP 列（仅表格列，详情弹窗保留）。
2. 去掉用户的 IP 记录开关，消费/错误日志始终记录 `c.ClientIP()`。
3. 消费/错误日志记录原始 `User-Agent` 请求头；IP 与 User-Agent 都展示在日志详情弹窗里（个人与组织视图一致）。

## 目标

- 组织使用日志表格不再有 IP 列。
- 消费/错误日志始终写入请求 IP（`logs.ip`），不再受用户设置控制；存量设置里的 `record_ip_log` 被忽略，无需 DB 迁移。
- 消费/错误日志把原始 `User-Agent` 写入 `other.user_agent`（去空白、最长 512 字节，空值不写）。
- 日志详情弹窗（`DetailsDialog`，个人与组织共用）在请求类日志的概览区同时显示 IP 与 User-Agent；登录日志保持原有 Login Info 区块展示，不重复。

## 非目标

- 不解析/归类 agent 名称，只存原始头。
- 不给 `logs` 表加 `user_agent` 列，不改表结构。
- 任务轮询阶段的结算/退款日志（`RecordTaskBillingLog`，无 gin 请求上下文）不补 IP/UA；任务提交的消费日志走 `RecordConsumeLog`，自动覆盖。
- 任务详情弹窗（`TaskDetailsDialog`）不变；本次只涉及使用日志详情。
- 组织日志接口继续返回 `ip` 字段（只删表格列，不走服务端脱敏）。

## 现状

- `model/log.go`：`RecordConsumeLog` / `RecordErrorLog` 里读 `GetUserSetting(userId).RecordIpLog`，为 false 时 `Ip` 写空串。
- 开关入口：个人资料 → 通知设置（`web/src/features/profile/components/tabs/notification-tab.tsx`），字段 `record_ip_log` 定义在 `relaykit/dto/user_settings.go`、`controller/user.go`（`UpdateUserSettingRequest` / `UpdateUserSetting`）、`web/src/features/profile/types.ts`。
- 组织使用日志表格 IP 列：`web/src/features/organization/components/organization-logs-section.tsx` 的 `buildLogColumns`；详情弹窗 `DetailsDialog` 的 `showAdminIp` 已对消费/错误（timing 类型）显示 IP，组织视图传 `showRequestDetails` + `isAdmin=false` 同样命中。
- UA 现状：仅登录日志 `other.user_agent`（Login Info 区块渲染）、登录会话 `user_sessions.user_agent`、组织审计 `organization_audit_logs.user_agent` 有记录；消费/错误日志没有。
- `LogOtherData` 前端类型已有 `user_agent?: string`，i18n 已有 `User Agent` 文案。

## 方案对比

- **UA 存储位置**
  - A. `other.user_agent`（选用）：与登录日志同字段、不改表、三库/ClickHouse 通用；只用于详情展示足够。
  - B. 新增 `logs.user_agent` 列：可索引/筛选，但要三库迁移、日志库与 ClickHouse 同步改造，本期不需要。
- **IP 开关**
  - A. 删除设置字段与 UI，后端无条件写 `Ip`（选用）：满足"不再可配置、始终记录"。
  - B. 保留字段但默认 true：仍可被关掉，不符合要求。
- **组织 IP**
  - 只删表格列（用户确认）：详情弹窗和 API 保留，列移除不影响审计排查。

## 改动设计

### 后端

- `model/log.go`
  - `RecordConsumeLog` / `RecordErrorLog`：删除 `needRecordIp` / `GetUserSetting` 判断，`Ip` 一律取请求客户端 IP。加一个兜底 helper：`c == nil || c.Request == nil` 返回空串（保住用裸 `&gin.Context{}` 的单测），否则 `c.ClientIP()`。
  - 新增 `attachRequestUserAgent(c, other)`：请求上下文可用且 `User-Agent` 去空白非空时，写入 `other["user_agent"]`（已存在不覆盖），截断到 512 字节。在两处 `common.MapToJsonStr(params.Other)` 之前调用；`params.Other` 为 nil 时初始化。
- `relaykit/dto/user_settings.go`：移除 `RecordIpLog` 字段。
- `controller/user.go`：从 `UpdateUserSettingRequest` 与 `dto.UserSetting` 构造中移除 `RecordIpLog`。
- 不改 `RecordTaskBillingLog`、`RecordLoginLog`、`RecordTopupLog`、审计日志。

### 前端

- `web/src/features/organization/components/organization-logs-section.tsx`：`buildLogColumns` 删除 `ip` 列；保留 `organizationLogToUsageLog` 的 `ip` 映射供详情弹窗使用。
- `web/src/features/usage-logs/components/dialogs/details-dialog.tsx`：概览区在 IP 行之后新增 User-Agent 行（`other.user_agent` 且非登录日志时渲染，`!isLogin` 避免与 Login Info 区块重复）；个人与组织视图共用同一渲染。
- `web/src/features/profile/components/tabs/notification-tab.tsx`、`web/src/features/profile/types.ts`：删除 `record_ip_log` 默认值、回填与开关 UI，以及两个类型字段。
- 不新增 i18n key（复用 `IP Address`、`User Agent`）。

## 验证

- 后端 `model` 测试：用 `gin.CreateTestContext` + `httptest.NewRequest`（关闭可信代理或设 `RemoteAddr`/`X-Forwarded-For`）验证：
  - `RecordConsumeLog` / `RecordErrorLog` 在未配置任何用户设置时仍写入 `Ip`。
  - `other.user_agent` 写入原始头并被截断到 512 字节；空 UA 不写。
  - `&gin.Context{}`（无 Request）不 panic。
- 既有测试：`go test ./model/...`，及按影响面跑 `service`/`controller` 相关包；`cd relaykit && GOWORK=off go build ./...`。
- 前端测试：
  - `details-dialog-org.test.tsx`：组织非管理员视图同时显示 IP 与 User-Agent（fixture 的 `other` 加 `user_agent`）。
  - 组织日志表格测试：断言不再渲染 IP 列表头。
  - `bun run typecheck`、涉及文件 lint、受影响 vitest。

## 发布

无数据库迁移，无配置变更；旧用户设置 JSON 中残留的 `record_ip_log` 会被反序列化忽略，下次保存设置时自然移除。既有日志没有 UA，详情弹窗仅在 `other.user_agent` 存在时显示。
