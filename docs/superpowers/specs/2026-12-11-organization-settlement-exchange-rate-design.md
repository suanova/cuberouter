# 组织结算汇率（Organization Settlement Exchange Rate）设计

**Date:** 2026-12-11

**Status:** Draft（待评审）

**范围:** 后端 `model/` `service/` `controller/` `router/`、前端 `web/`（组织设置、组织用量/结算、定价页）

**相关:** `2026-09-08-model-pricing-currency-design.md`、`docs/billing/fixed-rate.md`、`docs/billing/tiered-expr.md`、`2026-10-16-org-member-model-access-design.md`、`2026-10-17-org-member-quota-limit-design.md`

## 1. 背景与目标

线上 CubeRouter 的展示货币是 CNY，全站只有一个全局 USD→CNY 汇率（`USDExchangeRate` / `Price`，默认 7.3）。部分企业组织（如 cn 站 wumi）希望按自己与上游对齐的汇率，向组织成员展示价格并结算，而不是沿用平台的 7.3。

核心诉求（2026-12-11 与需求方确认）：

1. 组织管理员可以为自己的组织设置汇率 R；
2. 该汇率影响组织上下文下的模型定价展示，以及组织对成员的结算金额；
3. **平台给组织的配额和平台计费保持 CubeRouter 口径不变**（一本 quota 账，"总配额一定是 cuberouter 给定的"）；
4. 国产模型（CNY 锚定，如 GLM 输入 ¥1 / 输出 ¥10）不受组织汇率影响。

## 2. 原则与不变式

- **I1 一本账**：平台 ↔ 组织只有一本 quota 账。组织汇率**不进入任何计费公式**（预扣、结算、任务、退款、平台账单均不变）；它只作用于组织↔成员之间的展示/结算视角。
- **I2 按组织隔离**：汇率是组织级配置。A 组织的汇率不影响 B 组织，也不影响平台普通用户。
- **I3 按锚定币种生效**：只有 **USD 锚定**的模型按组织汇率换算；**CNY 锚定**的模型继续按站点汇率（当前 7.3）展示/结算，保持其人民币刊例价。
- **I4 按生效时间生效**：每次设置汇率都指定生效时间（默认保存即生效，可预约未来）。一笔用量按它发生时的有效汇率结算；改价只影响生效时间之后的用量，已发生的记录不变。
- **I5 历史稳定**：结算记录在产生时快照模型的锚定币种；历史结算金额不因后续 vendor 锚定调整或新组织汇率配置而变化。**v1 例外（见 §5.3）**：settle 时缺 `model_name` 的记录在消费日志回填时按回填时刻的 vendor 锚定补快照；若期间 vendor 锚定发生变化，结算时锚定无法还原（未引入锚定历史/请求侧快照）。平台管理员覆盖/回填历史组织汇率会按新值重算受影响的既有结算（纠错，审计留痕）；站点汇率不保存历史，站点汇率变化会按当前站点汇率重算历史平台金额与站点汇率口径（CNY 锚定）结算金额（见 §7.2）。
- **I6 默认零变化**：组织未设置汇率时，所有展示/结算与现状完全一致。
- **I7 结算只读**：结算金额是报表计算结果，不产生转账、不冻结、不产生第二钱包。
- **I8 平台金额与结算金额并存**：组织侧同时能看到平台口径金额（quota × 站点汇率）和成员结算金额（quota × 有效汇率）。

## 3. 术语

| 术语 | 含义 |
|---|---|
| 站点汇率 | 全局 `USDExchangeRate`（cn 站 7.3），用于平台展示/支付/报表 |
| 组织汇率 R | 某组织在某个生效时间之后适用的 USD→CNY 结算汇率 |
| 有效汇率 | 对某条记录：USD 锚定 → 该记录时间生效的 R（无自定义/为空则站点汇率）；CNY 锚定 → 站点汇率 |
| 平台金额 | 按平台 quota 口径折算的 CNY 金额（quota ÷ 500000 × 站点汇率） |
| 结算金额 | 组织向成员结算的 CNY 金额（USD 锚定部分按各记录当时的 R，CNY 锚定按站点汇率） |
| 锚定币种 | 模型官方定价的币种（`CNY` / `USD`），v1 挂在 vendor 上、模型继承 |

## 4. 关键决策与备选方案

### 4.1 已选方案：账本结算 + 定价展示（方案 1）

- 结算金额从组织账本 `organization_billing_records` 的 settle / refund 记录计算（覆盖文本 / 任务 / MJ），按成员 / 月汇总。
- 定价页在组织上下文按有效汇率展示。
- 平台计费链路零改动。

### 4.2 备选方案（已排除）

| 方案 | 说明 | 排除原因 |
|---|---|---|
| A. 汇率进计费链路 | 组织账户下 USD 锚定模型按 R/7.3 放大 quota | 违反 I1：改变平台对组织的实际收费，且组织管理员可自调定价，风险不可控 |
| B. 只做展示 + 导出 | 不做系统内结算 | 与"最终结算"目标不符，组织仍需手工算账 |
| C. 日志级快照 | 每条消费日志存汇率/锚定，所有页面按结算价展示 | 日志表大、聚合需解析 JSON 或加列，改动面和回归风险最大；v1 不需要 |
| D. 不区分国内/国外 | 组织汇率作用于全部模型 | 国产模型 CNY 刊例价（GLM ¥1/¥10）会随 R 变化，与需求方确认的预期不符 |

### 4.3 分类方式：vendor 定价锚定币种

- 不给模型逐条打"国内/国外"：在 `vendors` 上增加 `price_anchor`（`CNY` / `USD`），模型按 `vendor_id` 继承。
- 未配置 / 无 vendor / 未知模型 → 默认 `CNY`（走站点汇率，不会意外变价）。
- 这同时是未来"组织管理员自己定价"的扩展点：每个价格带自己的锚定币种，组织定价层按锚定币种分别换算。

## 5. 数据模型

### 5.1 `vendors` 增加列

| 列 | 类型 | 说明 |
|---|---|---|
| `price_anchor` | `varchar(8) not null default 'CNY'` | `CNY` / `USD` |

- 现有 vendor 迁移后默认 `CNY`；平台管理员在 vendor 编辑弹窗中维护。
- 模型通过 `model_meta.vendor_id` 继承；`model.Pricing` 与 vendor API 下发该字段。
- 锚定币种是**平台配置**，组织管理员不可改。

### 5.2 新表 `organization_exchange_rates`

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | int PK | 自增 |
| `organization_id` | int not null, index | 所属组织 |
| `effective_at` | `bigint not null, index` | 生效时间（Unix 秒）；从该时刻起的用量按此汇率 |
| `rate` | `float64 NULL` | USD→CNY；`NULL` = 从该时刻起跟随站点汇率 |
| `created_by` | int not null default 0 | 操作人 |
| `created_at` / `updated_at` | bigint | 时间戳 |

- 唯一索引：`(organization_id, effective_at)`。
- 解析规则：时间 t 的有效组织汇率 = 满足 `effective_at <= t` 的最新一行；无行或 `rate <= 0` → 站点汇率。
- 组织管理员只能写入 `effective_at >= 当前时间`（默认保存即生效，可预约未来）；过去时间不可写。
- `rate = NULL` 表示从该时刻起跟随站点汇率（并阻断继承更早的自定义汇率）；没有自定义行时默认就是站点汇率（当前 7.3）。
- 未来生效的行在生效前可通过同一 `effective_at` 的 PUT 修改；已生效的行对组织管理员只读，组织管理员对同一秒内已生效的 `effective_at` 重复提交也拒绝。平台管理员可回填/覆盖历史行做纠错（审计留痕）。
- 写入即审计；不提供删除接口，历史行只增不改（平台管理员纠错通过覆盖同一 `effective_at` 行实现）。

### 5.3 `organization_billing_records` 增加列

| 列 | 类型 | 说明 |
|---|---|---|
| `price_anchor` | `varchar(8) not null default ''` | 结算时快照的模型锚定币种；`''` = 未解析：历史行为空串，按 `CNY`/站点汇率处理；新行在 settle 时缺 `model_name` 或元数据查询失败也留空，待消费日志/修复任务回填 |
| `rate_at` | `bigint not null default 0` | 汇率解析时间：settle = 会话结算时间（`session.SettledAt`），refund = 原 settle 的 `SettledAt`；`0` = 历史行，回落 `created_at` |

- 锚定币种由 `resolveOrganizationBillingPriceAnchor` 在**计费事务外**解析并传给 `buildOrganizationBillingRecordFromSession`：元数据查询会访问全局连接池，放在事务内会在单连接池下自锁；快照查询用错误感知的 `GetModelPriceAnchorForSnapshot`，直接读当前 `models` / `vendors` 元数据（忽略停用/隐藏状态，按 exact / prefix / suffix / contains 同优先级且 `id` 序匹配，并覆盖默认供应商映射；默认映射对配置了 Ability 的模型生效，不因 Ability 停用而丢失），不读进程内展示缓存，避免其他节点更新 vendor 锚定后在本进程 TTL 内把旧锚定冻结进账本；元数据查询失败返回错误，settle/replay 先退回同一会话预扣记录已落库的锚定快照，仍不可用才留空，只有确实没有元数据才回落 `CNY`。settle 记录写 `price_anchor` 与 `rate_at = session.SettledAt`（缺失回落记录创建时间）；**refund** 记录在同一会话的 settle 行存在时直接继承其 `price_anchor` / `rate_at`（读取 settle 行同样加行锁；`created_at` 早于继承的 `rate_at` 时抬到 `rate_at`，时间戳在拿到会话锁后取，避免跨月等待漏算），不重新按模型名解析；只有找不到 settle 行时才回落解析结果，保证结算口径与现有 `organizationBillingRecordUsageQuery`（settle + 已结算会话的 refund）一致。会话缺 `session.ModelName` 时 settle/refund 留空 `price_anchor` 等待消费日志回填；已结算会话重放会在幂等早退分支补齐缺失快照，主节点的组织账本修复任务每分钟调用 `RepairPendingOrganizationBillingRecordSnapshots` 持久化重试空锚定及 settle/refund 不一致记录（优先使用预扣锚定与会话精确 billed model，Gizmo 等展示名不参与锚定解析；`rate_at = 0` 的历史行不会被追溯改写）。
- `rate_at` 只用于组织汇率解析；月度归属仍按 `created_at`（现有报表口径）。
- 消费日志回填 `model_name` 时先独立提交 settle 的 token 用量事务，再在单独事务内先 `LockForUpdate` 会话行（与 settle/refund 事务同锁序）原子更新 settle 与 refund 快照：仅对 `rate_at > 0` 的新 settle 记录补齐空锚定（已有锚定不改写）；refund 直接继承 settle 的 `price_anchor` / `rate_at`（settle 已有快照时一并修复混合版本写入的 `rate_at = 0` 空锚定退款行，`created_at` 同样用 `CASE` 抬到不小于 settle 的 `rate_at`），不再单独按当前模型锚定覆盖。快照修复失败只回滚快照事务，已提交的 token 用量不回滚，等待消费日志/修复任务重试；`rate_at = 0` 的历史行保持 `''`（按站点汇率 / CNY 处理），不会被追溯改成 USD 锚定。回填优先使用预扣记录里的锚定快照并优先按会话保存的精确 billed model 解析；会话模型查询失败时本次保持空锚定（token 用量仍独立提交），由后续日志/修复任务重试，不用日志展示名回落；只有预扣锚定与模型元数据都不可用时才按回填/修复时刻的供应商锚定解析，v1 接受该边界（未引入 vendor 锚定版本历史）。
- 混合版本/回滚窗口：旧版本 writer 写 refund 时不知道新列，会落默认值 `''` / `0`，新版本 reader 会把这类 refund 当站点汇率。只要后续有消费日志触发回填，回填会把 refund 修成 settle 快照；若旧版本节点在无后续日志的场景（如孤儿会话修复退款）写了 refund，仍可能残留，需在混跑/回滚后核对同一会话 settle 与 refund 的 `price_anchor` / `rate_at` 是否一致并按 settle 修数，或发布时避免新旧版本节点同时处理同一批会话。
  - 对账查询（混跑/回滚后执行）：`SELECT r.id, r.session_id, s.price_anchor, s.rate_at FROM organization_billing_records r JOIN organization_billing_records s ON s.organization_id = r.organization_id AND s.session_id = r.session_id AND s.record_type = 'settle' WHERE r.record_type = 'refund' AND s.rate_at > 0 AND (r.price_anchor <> s.price_anchor OR r.rate_at <> s.rate_at OR r.created_at < s.rate_at)`；命中的 refund 行按对应 settle 的 `price_anchor` / `rate_at` 修数，并把 `created_at` 抬到不小于 settle 的 `rate_at`（保留原本更晚的 `created_at`），即可与消费日志回填口径一致。
- 该列只用于结算报表，不参与任何计费。

### 5.4 缓存

- 组织汇率量小且变更低频，v1 直接 DB 读取（定价接口一次点查询，报表一次区间查询）。
- 如后续有性能需要，可加进程内 TTL 缓存或 Redis；本设计不强制。
- 模型锚定查询：展示查询走现有 `model.GetPricing()` 内存缓存（1 分钟 TTL，失效只标记过期、预加载失败保留上一代）；账本快照写入用 `GetModelPriceAnchorForSnapshot(modelName)`，直接查 `models` / `vendors` 元数据，不依赖进程内缓存（避免多节点 TTL 内把旧锚定写入账本），默认供应商映射对已配置 Ability（含已停用）的模型仍生效；查询失败返回错误由调用方使用预扣锚定快照或留空交给消费日志回填/修复任务重试，只有查询成功且确实无元数据才回落 `CNY`；展示缓存路径与快照路径都按 `id ASC` 处理重叠规则，不因模型停用/隐藏丢失 vendor 锚定。

## 6. 汇率解析与生效规则

### 6.1 时间口径

- 月度报表的月份边界继续复用现有组织账单口径（`currentMonthStartTimestamp()`、`time.Local`、`YYYY-MM`），但**汇率解析不按月份**，按每条记录的 `rate_at` 时刻解析（`rate_at = 0` 的历史行回落 `created_at`）。
- `effective_at` 由客户端可选（Unix 秒或 RFC3339），缺省为服务端当前时间；组织管理员不得写过去时间。
- 服务端时间以应用节点当前时间为准；显式写入的 `effective_at` 在响应与历史中回显。

### 6.2 写入规则

- `PUT` 插入一条新的汇率生效记录：
  - `rate > 0`：从 `effective_at` 起按新汇率；
  - `rate = NULL`：从 `effective_at` 起跟随站点汇率（并阻断继承更早的自定义汇率）；
  - `effective_at` 缺省 = 当前时间；组织管理员不允许 `effective_at < now`（400）。
- 校验：`rate` 必填，可为 `null`（跟随站点汇率）或 `0 < rate <= 1000` 的有限数；0、负数、NaN/Inf、非数字拒绝。
- 同一 `(organization_id, effective_at)` 的重复提交按 upsert 处理，便于修正预约行；组织管理员不能修改已生效的既有行（`effective_at <= now` 的重复提交也拒绝），平台管理员可覆盖历史行做纠错。
- 未来生效的行可以在生效前修改；已生效的行对组织管理员只读。平台管理员可回填历史做纠错（审计留痕），组织管理员不可。
- 审计动作：`organization.exchange_rate.update`，记录 `{effective_at, before, after}`（复用组织审计日志框架）。

### 6.3 示例

- 2026-12-11 10:00 设 8.0、生效时间 = 保存时刻 → 12-11 10:00 起的用量按 8.0，之前的按站点 7.3。
- 2026-12-20 设 8.2、生效时间 2026-12-21 00:00 → 12-21 起按 8.2；12-11~12-20 的用量仍是 8.0。
- 2027-01-01 设为「跟随站点汇率」（`rate = null`）、生效时间 2027-01-01 00:00 → 从此跟随站点汇率；此前历史不变。

## 7. 结算计算

### 7.1 数据源

- 结算记录集 = 现有 `organizationBillingRecordUsageQuery` 口径：`settle` 记录 + 已结算会话的 `refund` 记录（`usage_quota` 为负）。这样结算金额与现有 `quota` 列同口径，退款会从结算中扣回。
- 字段：`usage_quota`、`price_anchor`（settle 与 refund 都写，refund 继承会话锚定）、`responsible_user_id`、`created_at`、`model_name`。
- 任务 / Midjourney 的 settle 记录同样覆盖。
- 记录所属月份沿用现有月度汇总口径（`created_at` + `time.Local`），与用户/月度汇总一致。

### 7.2 公式

对成员 u、时间区间 [start, end)：

```
对每条账本记录 r：
rate(r)   = effective_at <= r.rate_at 的最新组织汇率（rate_at = 0 回落 r.created_at）；无行/NULL → 站点汇率
settle(r) = usage_quota(r) / 500000 × (price_anchor(r) == 'USD' ? rate(r) : 站点汇率)

平台金额  = Σ_r usage_quota(r) / 500000 × 站点汇率
结算金额  = Σ_r settle(r)
```

- 计算使用 `decimal`，逐成员汇总后按 2 位小数四舍五入（half-up）展示/导出，不在单条记录上提前取整；组织总额取逐成员取整后金额之和，保证成员合计 = 组织总额。`QuotaPerUnit` 在 option 写入时校验为有限正数，换算前在 `OptionMapRWMutex.RLock` 下取一次快照并校验/转换（不 panic）；refund 的 `created_at` 不小于其继承的 `rate_at`，保证按 `created_at` 归入的报表窗口能覆盖该汇率时间。
- `usage_quota` 为负（refund 记录）时按同公式代入；**refund 的汇率与锚定都继承其会话的 settle 记录**（按原扣费时间解析，而不是退款时刻），避免跨汇率退款产生差额。该不回溯保证针对组织汇率与锚定快照；站点汇率变化会按当前值重述站点汇率口径，见下条。
- 聚合实现按 `rate_at` 切段：resolver 加载所有 `effective_at <= end` 的汇率行，并从 0 到查询结束 `end` 切段（每段一次 SQL SUM 后合并）；所有分段聚合在同一个只读事务快照内执行（MySQL/PostgreSQL 使用 `REPEATABLE READ`，SQLite 同一事务），避免并发退款修复在段间提交导致同一笔退款在一次报表里被重复或漏计；汇总/月度/成员结算接口的 quota 聚合与金额计算也共享同一个事务快照，避免同一响应的 quota 与金额口径不一致。站点汇率通过 `operation_setting.GetUSDExchangeRate()` 取有限正值并在非法配置时回落默认值。跨月 refund 的 `rate_at` 会落到其原始时间所在的分段并按当时汇率结算，段数等于 `end` 之前的汇率变更次数 + 1。
- 站点汇率使用**当前**全局汇率（现有报表行为；系统没有站点汇率历史快照，本次不引入）。因此站点汇率调整会按当前值重述历史平台金额和站点汇率口径（CNY 锚定部分）的结算金额；跨报表日期的同笔消费/退款可能呈现不同 CNY 金额（同一份报表内仍互相抵消）。
- 结算金额为组织↔成员的内部结算口径，不写回任何账户余额或 quota。

### 7.3 示例

站点 7.3；12-11 10:00 起 R=8.0，12-21 00:00 起 R=8.2：
- 12-05 的海外用量 1,000,000 quota（$2.00）：当时无自定义汇率 → 平台 ¥14.60，结算 ¥14.60；
- 12-15 的海外用量 1,000,000 quota（$2.00）：R=8.0 → 平台 ¥14.60，结算 ¥16.00；
- 12-25 的海外用量 1,000,000 quota（$2.00）：R=8.2 → 平台 ¥14.60，结算 ¥16.40；
- 国产 GLM 在任何时段都按站点 7.3 → 平台与结算相同（¥1.00）；
- 已发生的请求结算价不会因之后的组织汇率或 vendor 锚定改价而变化（站点汇率调整会按当前站点汇率重述站点汇率口径，见 §7.2）；月度结算 = 各请求当时组织汇率相加。

## 8. 展示

### 8.1 定价页（组织上下文）

- `GET /api/pricing` 在组织上下文额外返回：
  - 顶层：`site_exchange_rate`、`organization_exchange_rate`（当前时刻有效组织汇率，未设置为 0）、`organization_exchange_rate_effective_at`；
  - 每个 pricing 项：`price_anchor`（`CNY` / `USD`）。
- 前端在 **显示货币 = CNY** 时：
  - `price_anchor = USD` 且组织汇率 > 0 → CNY 展示用组织汇率；
  - 其它情况 → 保持站点汇率。
- 非 CNY 展示类型（USD / TOKENS / CUSTOM）v1 不做组织汇率覆盖；组织汇率只影响结算报表（报表固定 CNY 口径）。
- 充值价（recharge price）展示保持现状：它基于平台充值汇率 `Price`，不是成员结算价；v1 不改为组织汇率。
- 展示精度沿用现有价格格式化管线；只替换汇率乘数。

### 8.2 组织用量页 / 成员结算视图

结算并入现有组织用量页（2026-12-11 确认）：在用量页内新增「成员结算」视图/子标签，数据来自组织账本聚合（billing 接口），**不在请求级明细行上按日志逐行计算**，避免与账本口径（含退款、任务结算）不一致。请求级明细行继续显示平台口径金额。

新增字段（不改现有字段语义）：

| 接口 | 新增字段 |
|---|---|
| `GET /organizations/:id/billing/summary` | `site_exchange_rate`、`exchange_rates`（区间内生效时间轴）、`platform_amount`、`settlement_amount`（当前月） |
| `GET /organizations/:id/billing/user-summaries` | 每成员 `platform_amount`、`settlement_amount`；响应级 `site_exchange_rate`、`exchange_rates`（区间内生效时间轴）；`include_inactive=1` 时纳入当期有消费但已退出/被移除的成员 |
| `GET /organizations/:id/billing/monthly-summaries` | 每月 `platform_amount`、`settlement_amount`、`exchange_rates`（该月内生效时间轴） |
| `GET /organizations/:id/billing/records` | 每条 `price_anchor`、`settlement_amount`、`settlement_rate`（该记录生效汇率） |
| `GET /organizations/:id/billing/members/me` | 当前月 `platform_amount`、`settlement_amount`（成员本人可读） |
| 用量页「成员结算」导出 | 结算金额（CNY）列 |

- `settlement_amount` 按每条记录的 `rate_at`（`rate_at = 0` 回落 `created_at`）解析当时汇率后求和；`exchange_rates` 返回区间内的汇率时间轴（含区间起点生效的汇率），供 UI 展示分段。
- `include_inactive=1`（结算视图使用）：成员集合 = 现有在册成员 ∪ 该期间账本中出现过的 `responsible_user_id`；已退出/被移除成员也纳入并标注状态（`exited` / `removed`），用户已删除时回落 `responsible_name` 或 `用户#id`。默认 `0` 保持现有接口行为。
- 结算视图默认当前月，支持月/月区间与成员筛选；每行并列展示平台金额与结算金额，并标注口径。
- 成员本人的月度结算：`billing/members/me` 返回当前月平台金额与结算金额，供成员在「我的结算」卡查看；请求级个人用量/日志仍显示平台口径。
- 口径示例（站点 7.3；12-11 10:00 起 8.0；12-21 起 8.2）：
  - 12-10 的海外请求：平台 ¥14.60、结算 ¥14.60（当时还是站点汇率）；
  - 12-15 的海外请求：平台 ¥14.60、结算 ¥16.00（8.0）；
  - 12-25 的海外请求：平台 ¥14.60、结算 ¥16.40（8.2）；
  - 国产 GLM 任何时间两者都是 ¥1.00；
  - 已发生的请求结算价不会因之后的组织汇率或 vendor 锚定改价而变化（平台管理员纠错覆盖/回填历史除外；站点汇率调整会按当前站点汇率重述站点汇率口径，见 §7.2）；月度结算 = 各请求当时组织汇率相加。
- 明确标注：`platform_amount` = 平台口径（批发），`settlement_amount` = 组织结算口径（零售）。
- 组织余额 / 组织额度 / 平台账单继续按站点汇率展示。

### 8.3 明确不做（v1）

- 请求级用量明细行、个人用量日志、Key 费用列不显示结算价（保持平台口径）；结算只出现在用量页「成员结算」视图与导出。
- 成员个人页面的金额口径切换。
- 会员额度上限按组织汇率折算（额度仍是 CubeRouter quota；无法按模型混合汇率设单一人民币硬上限）。

## 9. API 与权限

### 9.1 组织端

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/organizations/:id/exchange-rate` | `view_organization` | 返回当前有效汇率、生效时间、站点汇率与历史时间轴 |
| PUT | `/api/organizations/:id/exchange-rate` | 新能力 `manage_organization_exchange_rate` | `{rate, effective_at?}`，插入或覆盖未生效的同 `effective_at` 行；`rate: null` = 跟随站点汇率；`effective_at` 缺省 now；已生效行组织管理员只读 |

- 新能力在组织策略中授予 `owner` / `admin`；`member` 不可读写（读可沿用 `view_organization` 或按现有策略决定）。
- `GET` 同时返回 `configured_rate`（自定义值，`null` = 跟随站点）与 `effective_rate`（当前实际生效值；跟随站点时等于 `site_exchange_rate`）。
- 响应示例：

```json
{
  "site_exchange_rate": 7.3,
  "configured_rate": 8.0,
  "effective_rate": 8.0,
  "effective_at": 1796973600,
  "history": [
    {"effective_at": 1796973600, "rate": 8.0, "created_at": 1796970000},
    {"effective_at": 1797800000, "rate": 8.2, "created_at": 1796970000, "scheduled": true}
  ]
}
```

### 9.2 平台管理端

| 方法 | 路径 | 权限 |
|---|---|---|
| GET | `/api/admin/organizations/:id/exchange-rate` | `OrganizationAdminAuth` + `view_organization` |
| PUT | `/api/admin/organizations/:id/exchange-rate` | `OrganizationAdminAuth` + `manage_organization_exchange_rate` |

- 平台管理员可写任意 `effective_at`（含过去时间，用于纠错）；用于客服/运营代设置。
- 组织列表/详情增加只读的当前汇率字段（便于排障）。

### 9.3 审计

- `organization.exchange_rate.update`：`before` / `after` 含 `{effective_at, rate}`；记录操作人、角色、IP、UA（复用 `OrganizationAuditRequestMetadata`）。

## 10. 前端

1. **组织设置**（`organization-settings-section.tsx` 或独立卡片）：
   - 展示站点汇率（只读）、当前组织汇率（可编辑）、当前生效时间；
   - owner/admin 可编辑；留空 = 跟随站点汇率（提交 `rate: null`）；
   - 可选择生效时间（默认保存即生效，支持未来时间；组织管理员不能回填过去）；提示"新汇率从生效时间起对新用量生效，已发生的用量不变（平台管理员纠错覆盖/回填历史除外）"；
   - 汇率变更时间轴（只读，含预约中的未来行）。
2. **Vendor 编辑弹窗**（`vendor-mutate-dialog.tsx`）：
   - 新增"定价锚定币种"选择（CNY/USD），默认 CNY；
   - 帮助文案说明：USD 锚定模型会按组织汇率展示/结算，CNY 锚定保持站点汇率。
3. **定价页**：
   - 新增按模型的汇率覆盖逻辑（`web/src/features/pricing/lib/price.ts` / `formatCurrencyFromUSD` 增加 rate override 入口）；
   - 组织上下文从 pricing 响应读取 `price_anchor` 与 `organization_exchange_rate`；
   - 非 CNY 展示类型忽略覆盖。
4. **组织用量页 / 成员结算视图**：
   - 在现有 `organization-usage-section.tsx` 内新增「成员结算」视图/子标签，请求级明细保持不变；
   - 数据来源为 billing 接口（账本聚合），支持月/区间、成员筛选、含离职成员、Excel 导出；
   - 成员本人通过 `billing/members/me` 的「我的结算」卡查看当前月平台金额/结算金额；
   - 旧账单三面板不恢复（#177 已移除）。
5. **i18n**：en / zh 新增键，`bun run i18n:sync`；新 web 文件手动加许可头（不整仓跑 copyright）。

## 11. 迁移与灰度

### 11.1 迁移

- GORM AutoMigrate 新增表与列；默认值保证存量行为不变：
  - `vendors.price_anchor` 默认 `CNY`；
  - `organization_billing_records.price_anchor` 默认 `''`（按 CNY 处理）；
  - `organization_exchange_rates` 新表，初始为空。
- 无数据回填；启用前产生的结算记录不参与组织汇率结算（等同站点汇率）。
- 按 AGENTS.md 要求验证 SQLite / MySQL / PostgreSQL 三库：全新库、存量库升级、启动迁移跑两遍幂等。

### 11.2 灰度步骤

1. 发布迁移与代码（未设置汇率、未标 USD vendor → 零变化）。
2. 平台管理员把海外 vendor 标为 `USD`（cn 站 wumi 目录涉及 OpenAI / Anthropic / Google；其余组织按实际 vendor 清单处理）。
3. 验证定价页：GLM 等 CNY 锚定模型保持原 CNY 价；GPT/Gemini 等按站点 7.3 展示（未设组织汇率时）。
4. 组织管理员设置汇率 R（生效时间=现在），验证：
   - 定价页 USD 锚定模型 CNY = USD × R；GLM 不变；
   - 用量页「成员结算」视图出现平台金额/结算金额两列（含离职成员）；
   - quota 消耗、平台账单、其它组织不变。
5. 改价后确认：生效时间之前的结算不变，之后的新用量按新汇率；预约未来时间到点后生效。

### 11.3 wumi 现状（2026-12-11 探测，供验证基准）

- 组织 id=2，slug `wumi`，group `wumi`，26 active 成员 / 40 组织 Key。
- 配额 $13,698.80，已用 $8,812.14，当前月 $4,952.08。
- 模型目录 117 个（`root + wumi` 隔离），vendor：OpenAI 38 / Google 22 / Anthropic 13 / 阿里 8 / DeepSeek 9 / Moonshot 9 / 智谱 8 / 字节 6 / MiniMax 4。
- 近 30 天用量 $7,288.16 / 255,731 请求；USD 锚定模型占 95.28%，CNY 锚定占 4.72%（主要是 wan3.0-video-a $316、deepseek $21、kimi $3）。
- 站点汇率 7.3；group ratio `wumi` = 1。

## 12. 测试与验证

### 12.1 后端

- 汇率解析：`effective_at <= 记录时间` 的最新行；`rate = NULL` 阻断继承并回落站点汇率；无行同样回落；未来行生效前不参与解析。
- 写入校验：组织管理员不得写过去时间；当前/未来时间可写；`null` 或正数范围；0、负数、NaN/Inf 拒绝；权限与审计。
- 退款解析：refund 按原 settle 的时间与锚定计算，跨汇率变更时结算差额为零。
- 结算计算：USD/CNY 混合、`usage_quota` 负数、2 位小数取整、空记录/历史 `''` 锚定、区间内多次汇率变更的分段聚合。
- 锚定快照：settle 记录写入 `price_anchor`；未知模型回落 CNY；历史记录不因 vendor 修改而变。
- 计费不变性：同一请求在有无组织汇率下 quota / 预扣 / 结算 / 任务结果逐字节一致（回归测试）。
- 定价接口：组织上下文返回 `price_anchor` 与组织汇率；非组织上下文不返回覆盖。
- 三库矩阵与并发（race）：汇率 upsert + 结算记录创建。

### 12.2 前端

- 汇率格式化覆盖：USD 锚定按 R、CNY 锚定按站点、非 CNY 展示类型回落；浮点归整。
- 组织设置表单：0/空、非法值、权限只读、历史展示。
- Vendor 编辑：锚定币种默认值与保存载荷。
- 用量页「成员结算」视图：平台金额 vs 结算金额列、含离职成员、导出列。
- i18n 键完整性。

### 12.3 手工验收

- wumi（或本地等价组织）：设 R=8.0（生效时间=现在），确认 GLM 输入/输出仍为 ¥1/¥10，GPT/Gemini CNY 价 = USD × 8；平台 quota 与账单不变。
- 生效边界：设置前发生的请求仍按 7.3，设置后发生的按 8.0；已显示的结算数字不回溯变化。
- 预约未来：未到生效时间的行不生效；到点后新请求按新汇率。
- 设为「跟随站点汇率」：从生效时间起回到 7.3，更早的自定义汇率不再继承。

## 13. 风险与缓解

| 风险 | 缓解 |
|---|---|
| vendor 锚定误标（USD 标成 CNY / 反之） | 平台管理员集中维护 + 编辑弹窗说明；上线前按 vendor 清单核对；锚定快照让历史不被追溯改写 |
| 组织管理员把 R 设成异常值 | `NULL`（跟随站点）或 `0 < R <= 1000` 校验 + 审计；汇率不进入平台计费，风险限于组织内部结算 |
| 站点汇率历史缺失 | 现状即按当前站点汇率重算历史平台金额；本次沿用，不额外引入站点汇率历史 |
| 页面口径混淆（平台金额 vs 结算金额） | 两列并列并明确标注；余额/额度始终平台口径；v1 不改用量日志/Key 费用列 |
| 生效时间边界/时钟偏差 | 服务端时间判定（应用节点当前时间，非共享 DB 时间）；各节点需 NTP 校时；组织管理员不允许写过去时间，写路径在事务等锁后重新取时间校验；响应/历史回显生效时间 |
| 汇率查询影响定价接口性能 | 单行查询 + DB 索引；必要时加缓存，v1 不做 |
| 任务/异步结算跨月 | 汇率按 settle 记录的 `rate_at`（缺失回落 `created_at`）解析；refund 继承原 settle 的 `rate_at`，与月度归属一致 |

## 14. 非目标（v1 不做）

- 组织自定义逐模型价格（未来扩展；本设计的锚定币种/生效时间汇率是基础）。
- 修改平台定价、分组倍率、用户×模型折扣。
- 组织余额/额度按组织汇率展示或折算。
- 成员额度上限按组织汇率设人民币硬上限（一台账原则）。
- 用量日志、Key 费用列按结算价展示。
- 追溯启用前的历史结算。
- 国产模型对站点汇率变化的绝对 CNY 锚定（需另存 CNY 刊例价，另议）。
- 多币种（仅 USD→CNY）；组织充值/支付按自定汇率。
- 逐模型锚定（v1 为 vendor 级）。

## 15. 初步文件清单

**后端：**
- `model/vendor_meta.go`（`PriceAnchor` 字段/校验）
- `model/pricing.go`（`Pricing.PriceAnchor`、vendor 列表、`GetModelPriceAnchor`）
- `model/organization_exchange_rate.go`（新表、解析/写入）
- `model/organization_foundation.go`（账本 `PriceAnchor`）
- `model/main.go`（AutoMigrate 列表）
- `service/organization_exchange_rate.go`（解析、写入、审计）
- `service/organization_billing.go`（settle 记录快照锚定）
- `service/organization_billing_summary.go`（结算金额聚合字段）
- `service/organization_policy.go`（新能力）
- `controller/organization_exchange_rate.go`（组织端 + 管理端）
- `controller/pricing.go`（组织上下文汇率/锚定下发）
- `router/organization-router.go`（新路由）
- 对应测试

**前端：**
- `web/src/features/organization/`（设置卡片、API、类型）
- `web/src/features/organization/components/organization-usage-section.tsx` 及子组件（新增「成员结算」视图）
- `web/src/features/organization/lib/organization-billing.ts`、`api.ts`（结算字段与导出）
- `web/src/features/models/components/dialogs/vendor-mutate-dialog.tsx`、`types.ts`
- `web/src/features/pricing/`（锚定 + 汇率覆盖格式化）
- `web/src/lib/currency.ts`（rate override）
- i18n 文件

## 16. 留给实现者的决定

- 组织设置卡片的具体位置与信息组织（现有 settings section 内 vs 独立 section）。
- 汇率历史时间轴展示多少条、是否分页；生效时间选择器精度（建议分钟级）。
- 未来生效行的修改交互（已实现：生效前可通过同 `effective_at` 的 PUT 覆盖，不提供删除；生效后组织管理员只读）。
- 结算金额字段的 JSON 命名与精度（建议 `settlement_amount` float CNY，2 位小数）。
- 是否需要平台管理端组织列表的汇率列（建议 v1 仅详情/接口）。
- 缓存策略（建议 v1 直读 DB）。
- 锚定解析在 settle 记录为空 model_name 时的回填时机（建议消费日志回填时 best-effort 再解析一次）。

## 17. 已确认（2026-12-11）

1. **汇率生效方式**：按生效时间生效（默认保存即生效，可预约未来）；每笔用量按发生时汇率结算，已发生的记录不因后续改价而变化；不采用"按月整月重算"。
2. **默认与清空**：未配置时默认就是站点汇率（当前 7.3）；清空/设为「跟随站点汇率」用 `rate = null` 表示，不使用 0 哨兵。
3. **结算报表落点**：并入现有组织用量页，新增「成员结算」视图；不恢复 #177 移除的旧账单三面板。结算数据从账本聚合，请求级明细行保持平台口径。
4. **离职/被移除成员**：纳入结算视图（`include_inactive=1`），按 `responsible_user_id` 聚合当期账本记录并标注状态，保证成员合计 = 组织总额。
