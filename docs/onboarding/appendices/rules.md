# 附录 IB：CubeRouter 供应商准入内部评审规则（内部）

> 规范主文见 [供应商接入准入验收标准](../supplier-onboarding-standard.md)。本附录集中存放供应商准入验收中仅限内部使用的内容：内部评分与权重、测试工具映射、计费核验的站内实现细节。正式判定只看主标准第 7 节，本文件不改变判定结果。本附录仅供 cuberouter 内部使用，不随主标准分发。

## 1 内部评分

仅作同模型多供应商横向比较与优先级排序的参考，**不改变正式判定**。维度与初版权重如下（待内部评审校准）：

| 维度 | 初版权重 | 主要依据 |
|---|---:|---|
| 一致性与功能 | 30 | `cons.pass_rate`、`cons.compare`、`cons.coverage`、`cons.severity`、`cons.tool_closure`、`cons.stream_complete`、`cons.usage` |
| 时延 | 15 | `lat.ttfb`、`lat.ttft`、`lat.total`、`stat.slow`（TTFT 门槛场景与观察场景） |
| 吞吐 | 10 | `lat.tpot`、`lat.otps`、`thru.output_tps` |
| 容量与限流 | 10 | `cap.offered`、`cap.achieved`、`cap.errors`、`cap.inflight`、`cap.point` |
| 缓存 | 10 | `cache.req_hit`、`cache.token_cov`、`cache.ttft_delta`、`cache.verdict` |
| 稳定性 | 15 | `soak.ok_rate`、`soak.classes`、`soak.drift`、`soak.idle_probe` |
| 计费与用量 | 10 | `bill.usage`、`bill.e2e_quota`、`bill.stream_consistency`、`bill.refund`、`bill.task_unit` |

- **等级**：A（优于承诺/门槛，边界清晰）/ B（达标，存在可接受限制）/ C（接近门槛或存在风险项）；加权汇总可给出 0–100 分或 A/B/C 总评，仅用于内部记录与排序。
- **TTFT 承诺审核**：文本入口的 TTFT P50/P90 为供应商核心承诺项。业务负责人确认承诺值时，对照主标准附录 A.5.1 的标准最低门槛；承诺值明显偏松的，在准入判定记录中注明，并作为内部评分时延维度的降档依据。
- 内部评分只记录在内部的准入判定记录中，不写入对供应商提供的报告。

## 2 工具映射

当前测试工具（`llm-api-test`）对主标准各层的覆盖情况与剩余 TODO，见 [附录 IA：工具映射](tool-mapping.md)。

## 3 计费核验的站内实现细节

主标准第 6 节只对外说明「会做计费核验、核验范围与判定标准」，以下为内部实现口径：

- **价目配置**：期望 quota 按站点当前生效价目计算，涉及配置键 ModelRatio / CompletionRatio / CacheRatio / CreateCacheRatio / tiered_expr / ImagePrice / VideoPrice / ModelPrice。
- **核对数据**：消费日志与 quota 字段；对账表逐计价模式记录期望值与实测值，差值要求 0。
- **换算**：quota 单位与金额的换算公式、对账脚本以当前代码为准，不在此展开。

## 4 维护

- 权重、等级、对账细节调整时仅修订本文件，不影响主标准正文。
- 主标准引用的内部内容如需调整章节，同步更新主标准 §0 的分发说明。
