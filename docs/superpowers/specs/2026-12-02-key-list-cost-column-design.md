# Key 列表「费用」列设计

日期：2026-12-02
状态：待评审

## 背景与意图

参考 ztokenrouter 的 Key 列表，在 cuberouter 的 API Key 列表（`/keys`）新增一列「费用」，按 key 展示：

```
费用
今日      HK$0.0000
近30天    HK$7.2469
额度      HK$7.24 / HK$50.00
[██████░░░░]
```

目的：让用户（和管理员）一眼看出每把 key 今天/近 30 天花了多少、额度用了多少，而不是只能看到整站/整人的汇总。

管理端「全部用户」视图（`viewScope === 'all'`）也要显示这一列。

## 目标

- Key 列表新增「费用」列：今日花费、近 30 天花费、额度已用/总额 + 进度条。
- 花费口径与用量页 `/usage` 一致，覆盖**全量**：文本/费用日志 + 图片 + 视频 + 异步任务 + Midjourney。
- 个人 Key 页与管理端全用户视图都支持。
- 列表渲染不被统计拖慢；统计失败只影响这一列。

## 非目标

- 不按费用排序/筛选。
- 不做每 key 每日明细图；不加预聚合表。
- 不改 `/api/token/`（聊天、Dashboard 等复用方不受影响）。
- 移动端卡片布局本期不改（该列标记为桌面列）。
- 后端不做货币换算，raw quota 交给前端 `formatQuota`。

## 现状

- 列表：`web/src/features/keys/api-keys-table.tsx` 用 `/api/token/self/all`（个人 + 可见组织 Key）或 `/api/admin/token/`（管理端个人 Key），分页服务端完成；列定义在 `api-keys-columns.tsx`，当前无任何花费/额度列。
- Token 行已带 `remain_quota`、`used_quota`、`unlimited_quota`（组织 Key 也有），额度行无需新数据。
- 用量页：`service/usage_self.go` 按 actor 把 `logs`（LOG_DB）+ `tasks` + `midjourneys`（主库）合并；`model/applySelfUsageLogRowConditions` 集中定义了哪些日志算用量（`usage_source IN ('text','fee')`、consume/refund、排除 task/MJ 行，滚动升级安全网）。
- 货币格式化：`formatQuota`（`@/lib/format`，底层 `formatQuotaWithCurrency`，跟随站点货币配置）。
- 组件：`web/src/components/ui/progress.tsx` 已存在。
- i18n：`Cost`（费用）、`Today`、`Quota`、`Unlimited` 已有；缺 `Last 30 days`。

## 方案对比

- **A. 列表接口内联统计**：扩展 `/api/token/self/all` 与 `/api/admin/token/`，返回前聚合本页 token。少一次请求，但整张表要等 30 天聚合；列表接口职责变重，慢日志拖累整个页面。
- **B. 独立批量统计接口（选用）**：新增两个批量端点，前端列表先渲染、统计并行加载。列表零改动、权限口子独立、失败可降级、将来可单独缓存/加索引。
- **C. 预聚合表 + 定时任务**：读最快，但要新表、任务、回填、多节点一致性，第一版不值得。

选 B，管理端一并覆盖（聚合层共用，只多鉴权分支）。

## 接口设计

- `GET /api/token/usage-summary?token_ids=1,2,3`（UserAuth）
- `GET /api/admin/token/usage-summary?token_ids=1,2,3`（AdminAuth，走 `adminTokenOperator` 的 role 体系）

用 GET 而不是 POST：这是只读聚合，且 `AdminAuth` 会对 POST/PUT/PATCH/DELETE 执行通用管理审计——POST 版本会在每次翻页/筛选时写一条 `LogTypeManage` 记录。GET 与 `AdminListTokens` 同属跨用户读接口（该列表本来就返回 key 的额度字段），不逐次审计。`token_ids` 放 query，≤100 个 id（与 `GetTokenKeysBatch` 上限一致），URL 长度安全。

- 非法/空参数返回 HTTP 200 且 `success: false`（仓库惯例），经 `common.ApiErrorI18n` 返回 `MsgInvalidParams` / `MsgBatchTooMany`。
- 去重；非调用者可见的 id **静默忽略**（不泄露存在性）。

响应：

```json
{
  "success": true,
  "data": {
    "items": [
      { "token_id": 1, "today_quota": 0, "last_30d_quota": 72469 }
    ]
  }
}
```

raw quota 单位，前端换算货币。

## 聚合口径（与用量页对齐）

时间窗（服务器本地时区，部署为 Asia/Shanghai 无 DST）：

- `todayStart = LocalDayStartSeconds(now)`，即 `floor((now + offset) / 86400) * 86400 - offset`，与用量页 `localUTCOffsetSeconds` 的天桶一致（在 `model/log_billing.go` 导出一个共享 helper，避免两处漂移）。
- 近 30 天：`start = todayStart - 29*86400`，`end = now`。

三类来源按 `token_id` 聚合，求和即该 key 花费：

1. **logs（LOG_DB）**：`SUM(consume 的 quota − refund 的 quota)`；复用 `applySelfUsageLogRowConditions`（含 `usage_source` 过滤、task/MJ 行排除、ClickHouse 分支）。一条查询用 conditional SUM 同时出今日与 30 天两列，`GROUP BY token_id`。
2. **tasks（主库）**：`SUM(quota)`，时间取 `COALESCE(NULLIF(submit_time, 0), created_at)`（秒）。写成 sargable 形式：`submit_time BETWEEN` 或 `(submit_time = 0 AND created_at BETWEEN)`，语义等价但可走索引。
3. **midjourneys（主库）**：`SUM(quota)`，时间取 `COALESCE(NULLIF(submit_time,0), NULLIF(start_time,0), finish_time)`（毫秒），窗口镜像用量页 `[start*1000, (end+1)*1000)`。

口径说明：与用量页的行合并结果一致（任务失败退款后 `task.quota` 归零的语义、组织账单失败任务保留 quota 的已知差异都随用量页）；`usage_source='fee'` 的罚金计入花费。

**组织 Key 的可见性（决定 A，用户确认）：**

- 个人 Key：按 `token_id` 聚合整把 key（只有一个使用者）。
- 组织 Key：调用者在该组织有 `CanViewOrganizationWideData`（owner/admin/management 视角）→ 整把 key 的全组织花费；普通成员 → 只统计 `actor_user_id = 调用者` 的行，即"我自己在这把 key 上的用量"。三张来源表都按 `actor_user_id` 过滤，与 `/usage` 完全一致，不向普通成员暴露其他成员的花费。
- 能力判定复用 `ListUserOrganizations(userId, false)` 返回的 `Capabilities`（与 `/usage` 的 filter options 同一套 workspace 视图）。
- 实现上把授权 id 分成两组：`unfiltered`（个人 Key + 全量可见的组织 Key）与 `actor_scoped`（普通成员可见的组织 Key）；每条来源查询加
  `token_id IN (unfiltered) OR (token_id IN (actor_scoped) AND actor_user_id = ?)`，仍是一次查询/来源。

权限收窄：

- self：`SelfTokensQuery(userId).Where("id IN ?", ids).Pluck("id")`（个人 + 可见组织 Key），再按上面的能力规则分组。
- admin：`AdminPersonalTokensQuery(operatorId, operatorRole).Where("id IN ?", ids)`——管理端全用户视图只含个人 Key，均为整把 key。
- 只用授权后的 id 去聚合。

## 后端落点

- `controller/token.go`（或新文件 `controller/token_usage_summary.go`）：解析/校验 query，self 端点。
- `controller/admin_token.go`：admin 端点（复用 `adminTokenOperator`、`writeAdminTokenError` 风格）。
- `service/token_usage_summary.go`：时间窗、可见性收窄、组织能力分组（`ListUserOrganizations`）、三源合并。
- `model/usage_token_summary.go`：三个分组求和的模型函数 + 两个可见性 helper；SQL 保持三库/ClickHouse 兼容（CASE WHEN、IN、GROUP BY，无方言函数）。
- `dto/token_usage_summary.go`：响应 item。
- `router/api-router.go`：两个 GET 路由（`/token/usage-summary`、`/admin/token/usage-summary`）。

## 前端落点

- `web/src/features/keys/api.ts`：`getSelfTokenUsageSummary` / `getAdminTokenUsageSummary`（GET，`token_ids` 逗号分隔）。
- `web/src/features/keys/types.ts`：summary 响应类型。
- `api-keys-table.tsx`：列表返回后按本页 id（排序后）发 summary 查询；`staleTime: 60_000`，`placeholderData` 保留上一页；失败静默返回空 map；按 id 查表传给列定义，避免翻页时错行。
- `api-keys-columns.tsx`：新增 `cost` 列，表头 `t('Cost')`，位置在计费账户（管理端在 Owner）之后；`meta: { mobileHidden: true }`。
- 新增 `ApiKeyUsageCell`（`api-keys-cells.tsx` 或独立文件）：
  - 今日 / 近30天：`formatQuota`；summary 未到显示骨架/`-`，失败显示 `-`。
  - 额度：`formatQuota(used_quota)` / `formatQuota(used_quota + remain_quota)` + `Progress`（used/total）；`unlimited_quota` 显示 `Unlimited` 徽章，无进度条。
- i18n：补 `Last 30 days`（zh：近30天），其余 key 复用。
- 移动端卡片本期不动。

## 性能

- 每次列表加载 3 条分组查询（logs/tasks/MJ），输入 ≤100 个 id，输出 ≤100 行；只做 `SUM + GROUP BY`，不读 JSON 列、不做内存分桶（比用量页更轻）。
- 等宽条件与用量页一致才有可比性；logs 30 天窗口是唯一可能的慢点：`logs` 目前只有 `token_id` 单列索引和 `created_at` 复合索引，没有 `(token_id, created_at)` 复合索引。
- 本期先用前端 `staleTime` 60s（翻页/刷新命中 React Query 缓存）。上线前用生产/测试库对 30 天聚合做一次只读基准（EXPLAIN + 计时）；若慢，再加 `(token_id, created_at)` 索引（幂等迁移、三库验证）和/或服务端短 TTL 缓存。索引决策不阻塞第一版。

## 验证

- 后端：testify 表驱动测试（SQLite fixture）覆盖 consume+refund、fee 日志、任务（含 `submit_time=0` 旧行）、MJ、今日 vs 30 天边界、越权 id 被丢弃、空/超限参数；按 AGENTS.md 跑真实 SQLite/MySQL≥5.7.8/PostgreSQL≥9.6 三库验证并记录版本与命令；LOG_DB 若启用 ClickHouse，跑通该查询。
- 前端：费用列行为测试（金额格式化、无限额度、加载、失败降级、管理端显示）；`bun run typecheck`、涉及文件 lint、受影响测试。
- 手工：
  - 个人 Key：列上的今日/近30天与 `/usage` 同一 key 同一窗口一致。
  - 组织 Key（owner/admin 视角）：与组织用量页一致（全组织）。
  - 组织 Key（普通成员视角）：只等于自己在该 key 上的 `/usage` 用量，看不到其他成员花费。
  - 管理端全用户视图能看到他人 key 的费用且无越权。
  - 列表先于统计渲染。

## 已定决策

- 选用方案 B（独立批量统计接口）；管理端视图一并覆盖。（对话确认）
- 组织 Key 花费按能力区分：全量查看者看整把 key，普通成员只看自己在该 key 上的用量。（用户确认，方案 A）
- 两个接口用 GET：只读且避开 `AdminAuth` 对写方法的通用审计，避免每次翻页落一条管理审计。（评审后定，与 `AdminListTokens` 一致）
- 移动端卡片本期不动；费用列 `mobileHidden`。（我定）
- 服务端缓存/logs 复合索引不预置，先基准再定。（我定）

## 留给 builder 的决定

- SQL 的具体 sargable 写法与 model 函数拆分粒度。
- 基准后是否加 logs 复合索引、是否加服务端缓存（按实测决定）。
- 前端骨架屏的具体样式、列宽；测试 fixture 的具体放置。
