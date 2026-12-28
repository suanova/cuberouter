# 看板微调：容量卡片精简 + 错误类型按来源分组 — 设计文档

日期：2026-12-28
状态：已确认（2026-12-28）

## 目标

1. 「容量（24h）」卡片移除 `Rejected 503`（503 拒绝）与 `Rate limit 429`（限流 429）两张小图，只保留 RPS 与 Inflight peak。
2. 错误监控明细表的「错误类型」维度按来源分组展示：客户端 → 网关 → 上游。

## 方案

### 1. 容量卡片

- `web/src/features/dashboard/components/capacity/capacity-overview-card.tsx` 删除两张小图及对应的 `CapacityChartPoint` / `CapacityMetricKey` 字段与转换；骨架屏由 4 份改为 2 份；布局保持两列。
- 后端 `capacity-metrics` API 与 `CapacityPoint` 类型字段保持不变（兼容旧缓存与其他消费方），仅前端不再展示。

### 2. 错误类型分组

推荐方案 A（不改后端）：
- 在 `ErrorBreakdownTable` 的 `category` 维度内按 `source` 分组，固定组顺序 `client → gateway → upstream`（未知来源追加在后面）。
- 每组前增加分组行：来源名 + 组内错误数 + 占当前表总错误数的比例；无数据的来源不显示分组。
- 组内按错误数降序，并列按 `category`、`code` 字典序（前端显式排序，不依赖后端返回顺序）。
- 空状态、节点 / 渠道 / 模型维度、表格列、卡片头部筛选与图表均不变。

未采用方案 B（新增排序/分组下拉或表头点击排序）：需求明确是按来源组织，固定分组更直观且不增加控件。

## 非目标

- 不修改后端 `pkg/perf_metrics/error_query.go` 的排序与接口契约。
- 不改错误监控图表、其他维度表格或既有 i18n 键（来源标签复用现有 `Client` / `Gateway` / `Upstream` 翻译）。

## 测试

- `error-breakdown-table.test.tsx`：补充多来源交错输入，断言分组顺序（客户端 → 网关 → 上游）、组内错误数降序与组小计。
- 新增 `capacity/__tests__/capacity-overview-card.test.tsx`：mock API 后断言只渲染 RPS 与 Inflight peak，不出现 `Rejected 503` / `Rate limit 429`。

## 涉及文件

- `web/src/features/dashboard/components/capacity/capacity-overview-card.tsx`
- `web/src/features/dashboard/components/errors/error-breakdown-table.tsx`
- 上述两个测试文件
