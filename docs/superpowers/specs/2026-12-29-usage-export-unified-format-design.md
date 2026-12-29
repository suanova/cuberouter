# 用量导出统一格式（按天明细）设计文档

日期：2026-12-29
状态：已确认（2026-12-29）
关联：issue #347、`~/Downloads/usage-template.xlsx`、`~/Downloads/usage-unified-example.xlsx`

## 1. 背景与目标

当前个人 / 组织 / 站点用量页导出（`web/src/features/usage/lib/usage-export.ts`）仍是聚合表格式：一行 = 日期 × 类型 × 账单归属 × 用户 × 密钥 × 模型，金额只有单列 `Cost` 且格式为 `#,##0.0000`。页面已在 PR #345 增加「原始费用 / 折扣率 / 实际费用」并固定两位小数，导出未同步（issue #347）。

统一后的导出参考 `usage-template.xlsx` 的行项式「按天明细」格式，并解决：

1. 个人 / 组织 / 站点、按天 / 按小时导出全部使用同一套「按天明细」列结构与口径；
2. 金额精度：导出沿用模板格式（最多 6 位小数，便于对账），页面保持固定两位；合计按原始值求和后再显示；
3. 补齐原价 / 折扣 / 优惠金额 / 实付金额列（覆盖 issue #347 的列增强）；
4. 按请求计费的模型（视频任务、按次图片任务、MJ、按次 `model_price` 调用等）没有 token 用量，用 `request` 行承载，带「请求数 / 成功 / 失败」列；
5. 导出各行金额合计与用量页同一筛选、同一时间范围、同一粒度的 `original_quota` / `quota` 口径一致。

### 非目标 / 范围外

- 用量页表格、图表、概览卡的任何展示或接口改动；
- 后端计费、扣费、退款、折扣计算逻辑（导出只读，不改写入）；
- 组织结算导出（`organization-settlement-*.xlsx`）格式；
- 通用日志导出（PR #206 的实现已在 #214 移除）；
- CSV 导出选项（首版只保留 xlsx；如后续需要程序消费再单独加纯数据 CSV）；
- 动态备注数字（结算失败条数、错误请求数等；聚合接口没有现成字段，首版不放）；
- 表头筛选（autoFilter）、合并单元格、复杂条件样式；
- 新增数据库列或表结构迁移。

### 反目标

- 不为 token 计费模型生成 `request` 汇总行（已确认无用且迷惑）；
- 不出现同一笔费用被两行重复计入合计；
- 导出金额与页面同筛选条件下出现总额不一致（允许显示精度导致的舍入差，不允许口径差异）。

## 2. 已确认的导出格式

### 2.1 列

按视角保留现有导出维度列：

- 个人：`日期 | 账单归属 | 模型 | API 密钥 | 类型 | 请求数 | 成功 | 失败 | 用量 | 单位 | 单价 (...) | 折扣 | 原价 (...) | 优惠金额 (...) | 实付金额 (...)`
- 组织：`日期 | 用户 | 模型 | API 密钥 | 类型 | ...`
- 站点：`日期 | 用户 | 账单归属 | 模型 | API 密钥 | 类型 | ...`

说明：

- 列的可见性沿用现有 `buildSelfUsageExportSheet` 的 `variant` 规则（个人显示账单归属，组织显示用户，站点两者都显示）；
- 小时导出：首列表头为「时间」，值为 `YYYY-MM-DD HH:00`；按天为「日期」，值为 `YYYY-MM-DD`；
- `类型` 使用稳定英文标识，不翻译：`request`、`input_token`、`output_token`、`input_token_cache_read`、`input_token_cache_creation_5m`、`input_token_cache_creation_1h`、`input_token_cache_creation`、`image_input_token`、`image_output_token`、`audio_input_token`、`audio_output_token`，以及极端兜底 `fee` / `other`；
- `单位`：token 行显示「千token」（i18n），request 行显示「次」（i18n）；
- 金额列表头使用站点当前展示币种 `getCurrencyLabel()`，例如 `原价 (CNY)` / `原价 (USD)`；换算沿用现有 `quotaUnitsToDollars` / `quotaUnitsToCurrency` 显示助手（当前站点即 CNY）；
- 表头「单价」为 `单价 (${currency})`，单位由「单位」列表达（既有千token也有次，不能固定写「元/千token」）。

### 2.2 行规则

**token 计费组**（`usage_source=text` 且非按次 `model_price` 的日志聚合组）：

- 一行 = 日期桶 × 账单归属 × 用户（按视角） × 模型 × API 密钥 × 用量类型；
- token 模型不输出 `request` 行；
- `请求数 / 成功 / 失败` 三列在这些行留空；
- 各行：`用量`（千token）、`单位`、`单价 = 原价金额 ÷ 用量(千token)`、`折扣 = 实付 ÷ 原价`（原价为 0 时留空）、`原价`、`优惠金额 = 原价 − 实付`、`实付金额`；
- 只输出有正 token 用量的 token 行；`settle_failed` 等不计费日志不参与行项分摊；免费模型（单价与金额为 0）仍按用量输出、单价/金额为 0。

**按请求计费组**（`tasks` / `midjourneys` 来源，或日志聚合组按次 `model_price` 计费）：

- 每个（日期桶 × 账单归属 × 用户 × 模型 × API 密钥）只输出一行 `类型=request`；
- `请求数 = request_count`，`成功 = success_count`，`失败 = failure_count`（页面同口径，满足 `请求数 = 成功 + 失败`）；
- `用量 = 成功计费次数`（`success_count`），`单位 = 次`；
- `单价 = 原价金额 ÷ 成功计费次数`（跨档位/跨折扣按用量加权；成功数为 0 时留空）；
- `折扣 = 实付 ÷ 原价`（原价为 0 时留空）；
- `原价 = 该组 original_quota 换算金额`，`优惠金额 = 原价 − 实付`，`实付金额 = 该组 quota 换算金额`；
- 全部失败（成功数为 0）：仍输出 request 行，请求数/成功/失败照填，用量=0，金额列为 0 或空，单价/折扣留空。

**合计行**：

- 只汇总 `原价 / 优惠金额 / 实付金额` 三列；
- `请求数 / 成功 / 失败 / 用量 / 单位 / 单价 / 折扣` 在合计行留空；
- 金额按所有明细行原始 quota 值求和后换算显示，不是可见单元格数值相加；
- 整批综合折扣可由 `实付合计 ÷ 原价合计` 得到，不单独放折扣列。

**表尾说明**：

- 仅静态口径说明，放在表尾 A 列的若干普通文本行（不合并、不写动态数字），内容：
  1. 原价 = 用量 × 单价（列表价）；折扣 = 定价折扣（按原价加权）；优惠金额 = 原价 − 实付；按请求计费的模型在 `request` 行计费，用量为成功计费次数，单价 = 原价 ÷ 成功次数（跨档位按用量加权）；
  2. 请求数 / 成功 / 失败 只在 `request` 行填写（token 计费行留空）；请求数 = 成功 + 失败；
  3. 失败请求未产生费用，不计入用量；未计费错误请求不列入明细。
- 文本按前端当前语言 i18n。

### 2.3 样式与精度

- 沿用 `usage-template.xlsx` 的数字格式：用量 `#,##0.000`；单价 `0.######`；折扣 `0.00%`；原价 / 优惠金额 / 实付金额 `#,##0.######`；
- **金额精度口径（issue #347 待确认项的结论）**：
  - 单元格写入未舍入的原始数值（quota 按展示币种换算后的数值），Excel 数字格式只影响显示；SUM/合计使用单元格原始值，不会因显示舍入产生累计误差；
  - 显示精度按模板：金额与单价最多 6 位小数、去尾零（例如 `1.0727`、`0.772413`、`19,690.6743`）；用量 3 位小数；折扣百分比 2 位小数；
  - 页面继续使用页面的固定两位小数（`formatQuotaToCents`）；导出刻意不复用页面两位格式，保留对账所需精度；
  - 合计行金额按全部明细行的原始 quota 求和后再换算显示，不是可见单元格数值相加；合计行不放折扣，整批综合折扣可用 `实付合计 ÷ 原价合计` 计算；
  - 不采用模板 README 文字描述的「≥¥1 4 位 / <¥1 6 位」阈值规则由 Excel 数字格式直接表达（Excel 无法按数值阈值切换小数位，且模板 xlsx 实际单元格格式就是 `#,##0.######`）；
- 表头：加粗、白字、深蓝底（`#1F4E79`）、居中、自动换行；数据区默认微软雅黑 10pt；
- 冻结表头一行（`write-excel-file` 的 `stickyRowsCount: 1`）；**不设置** autoFilter、不合并单元格、不设置复杂条件格式；
- 列宽按示例设置（日期 13、模型 26、密钥 20、类型 30、请求数/成功/失败 10、用量 16、单位 10、单价 18、折扣 9、金额列 17）；
- 合计行加粗 + 浅蓝底（`#D9E1F2`）；
- 表尾注释为灰色斜体 9pt 普通行；
- 工作表名：按天 `按天明细` / 按小时 `按小时明细`（i18n）。

### 2.4 按小时导出

按天与按小时共用同一套列、行规则、合计与说明，前端同一 `buildSelfUsageExportSheet` 按 `data.granularity` 切换四处：

| 项 | 按天（day） | 按小时（hour） |
|---|---|---|
| 工作表名 | 按天明细 | 按小时明细 |
| 首列表头 | 日期（Date） | 时间（Time） |
| 首列值 | `YYYY-MM-DD` | `YYYY-MM-DD HH:00`（本地时区，与现有 `formatSelfUsageBucket` 一致） |
| 文件名 | `usage-day-…xlsx` / `organization-usage-day-…xlsx` / `site-usage-day-…xlsx` | `usage-hour-…xlsx` 等（保持现有命名） |

按小时导出示例（个人视角；组织/站点同样在首列后增加用户/账单归属列）：

| 时间 | 模型 | API 密钥 | 类型 | 请求数 | 成功 | 失败 | 用量 | 单位 | 单价 (CNY) | 折扣 | 原价 (CNY) | 优惠金额 (CNY) | 实付金额 (CNY) |
|---|---|---|---|---|---:|---:|---:|---:|---|---:|---:|---:|---:|---:|
| 2026-11-19 10:00 | gpt-6.1-terra-b | POC | input_token | | | | 12.500 | 千token | 0.0073 | 72.00% | 0.0913 | 0.0256 | 0.0657 |
| 2026-11-19 10:00 | wan3.0-video-a | 测试Key | request | 3 | 2 | 1 | 2 | 次 | 1.25 | 80.00% | 2.5000 | 0.5000 | 2.0000 |
| 合计 | | | | | | | | | | | 2.5913 | 0.5256 | 2.0657 |

- 其余列顺序、token / request 行规则、合计行、表尾说明、数字格式、表头样式、列宽、冻结表头与按天完全一致；
- 后端对 `granularity=hour` 使用现有按小时桶（`SelfUsageHourSeconds`）加载聚合组、流式日志扫描与组级校准，逻辑复用，不新增第二套导出路径；
- 每行仍是「时间桶 × 账单归属 × 用户 × 模型 × 密钥 × 类型」；同一个日期下不同小时是不同行，不做按天合并；
- 截断上限、筛选参数、个人 / 组织 / 站点三个视角与按天一致。

## 3. 方案取舍

- **方案 A：仅前端改列（保留现有聚合行粒度）**：把当前导出的列换成模板的费用列并加请求数/成功/失败。改动最小，但没有模板的用量类型拆分、用量、单位、单价，无法按 token 类型对账，放弃。
- **方案 B（采用）：后端扩展导出数据为行项明细，前端按统一格式生成 xlsx**。后端基于现有聚合行 + 流式扫描匹配日志计算各用量类型的用量与价格权重；合计与页面严格同源；前端继续用现有 `write-excel-file` 生成简化版 xlsx。
- **方案 C：在计费写入时把行项明细快照写入日志 `other`，再做历史回填**：新日志精确且查询简单，但覆盖不了现有历史日志（除非回填），改动写路径与回填风险大；作为未来优化方向，不进本次范围。

## 4. 后端设计

### 4.1 导出 DTO

替换现有导出的 `rows`（`SelfUsageRow` 聚合行）为行项列表：

```go
type SelfUsageExportData struct {
    Granularity string                `json:"granularity"`
    Items       []SelfUsageExportItem `json:"items"`
    Total       int                   `json:"total"`          // 截断前过滤命中的用量组数
    Exported    int                   `json:"exported"`       // 实际导出的用量组数
    Truncated   bool                  `json:"truncated"`
}

type SelfUsageExportItem struct {
    Date               string
    BillingAccountType string
    OrganizationId     int
    OrganizationName   string
    UserId             int
    UserName           string
    ResponsibleUserId  int
    ResponsibleName    string
    TokenId            int
    TokenName          string
    ModelName          string
    Type               string
    Quantity           float64 // token 类型为 token 数（前端 ÷1000 显示千token）；request 为成功计费次数
    RequestCount       int     // 仅 request 行有意义
    SuccessCount       int
    FailureCount       int
    OriginalQuota      float64 // 原价（quota 单位，前端按展示币种换算并除以 Quantity 得单价）
    Quota              float64 // 实付（quota 单位，可为拆分后小数，合计与聚合行 quota 相等）
}
```

- `UserId/UserName` 在站点视角填 actor 维度；`Responsible*` 在组织视角填责任人；个人视角不需要用户列；
- 后端不感知币种/汇率，只返回 quota 单位与 token 数/次数；金额换算和单价计算在前端完成（与现有显示逻辑一致）；
- 截断仍以「用量组」为单位沿用 `MaxSelfUsageExportRows`，避免截断半组；导出明细行数可大于 1 万（每组最多约 8 个 token 类型 + request）。

三个导出端点保持路径与查询参数不变：`/api/usage/self/export`、`/api/usage/site/export`、`/api/organizations/:id/usage/export`、`/api/admin/organizations/:id/usage/export`。

### 4.2 导出组装流程

不改页面/表格查询路径（`collectSelfUsageRows` 等）。新增共享的导出组装逻辑：

1. **加载聚合总账**：复用现有按天/按小时的日志聚合、任务聚合、MJ 聚合加载器与名称补全、筛选函数，并沿用 `mergeSelfUsageRows` 的合并结果作为每个用量组的权威总额与请求计数：
   - 合并后的聚合组提供 `OriginalQuota`、`Quota`、`RequestCount` / `SuccessCount` / `FailureCount`、`Type` 等页面口径数值；
   - 保留「任务/MJ 来源」标记（或由任务/MJ 键集合判断），用于区分按请求计费组；
   - 这样视频提交失败这类 `usage_source=text` 的失败记录与任务表行仍按页面口径合并到同一组，请求数 / 成功 / 失败不会被拆成两行；
   - 独立的日志聚合组（`SelfUsageLogRow`）继续作为 token 行费用校准的组总额来源。
2. **流式扫描日志明细**（新增 model 层函数，复用 `applyUsageLogRowConditions` 与相同 scope/time 条件，仅 Select 必要列）：
   - 只读参与计费的日志行（`usage_source=text`、consume 等；表/筛选与聚合一致），分批读取（如 1000 行/批），避免内存放大；
   - 使用 gjson 读取 `other` 中需要的字段，避免完整解析大 JSON；表达式编译/变量集合按 `expr_b64` 缓存；
   - 不走特定数据库的 JSON SQL/窗口函数，跨 SQLite / MySQL / PostgreSQL / ClickHouse 日志库通用；无 schema 改动。
3. **每条日志的用量类型拆分与价格权重**：
   - 字段来源：`prompt_tokens` / `completion_tokens` / `cache_tokens` 列，`other` 中的 `cache_creation_tokens*`、`image_output`（历史字段实际存输入图片 token，做兼容映射到 `image_input_token`）、`audio_input_token_count` / `audio_output` / `text_*`、`usage_semantic` / `claude`、`billing_mode` / `expr_b64`、`model_ratio` / `completion_ratio` / `cache_ratio` / `cache_creation_ratio*` / `image_ratio` / `audio_*`、`model_price` 等；
   - 类型映射与计费变量对齐（`input_token`=P、`output_token`=C、`input_token_cache_read`=CR、`input_token_cache_creation_5m/1h`=CC/CC1h、`image_input_token`=Img、`image_output_token`=ImgO、`audio_input_token`=AI、`audio_output_token`=AO）；未单独计价的子类别留在 `input_token` / `output_token` 中（与 `BuildTieredTokenParams` / `calculateTextQuotaSummary` 的归一化一致）；Claude 语义与 OpenAI 语义分别按现有规则处理；
   - 相对单价权重：
     - `billing_mode=tiered_expr`：使用 `billingexpr.UsedVars` 确定子类别归一化，再用表达式在**日志创建时间**求值（给 `billingexpr` 增加显式时钟/时间入参，避免导出时按当前时间选错峰谷/时间档），用「全量成本 − 去掉某类型后的成本」作为各类型边际权重；请求规则若缺失 header/body 输入，其整体倍率在权重归一化中抵消；时间条件因按时钟求值可落到正确档位；
     - 倍率模型：按现有 `calculateTextQuotaSummary` 的相对公式构造权重（`model_ratio`、`completion_ratio`、`cache_ratio`、`cache_creation_ratio(_5m/_1h)`、`image_ratio`、音频独立价），全局 `other_ratios` 抵消；
     - 权重缺失 / 表达式求值失败 / 旧日志无明细字段：回退为按现有 token 数量比例（仅拆分 input/output 等可识别类型），记录告警日志，不阻断导出；
     - 按次 `model_price > 0` 的日志组不拆 token 行，按 request 行处理。
   - 单条日志费用分摊：按权重把该日志 `quota / discount_ratio`（原价）与 `quota`（实付）分给各类型，使用 decimal 计算并处理尾差，保证单条日志分摊之和等于该日志总额；`settle_failed` / 零费用失败行不参与行项分摊；refund / fee 的净额影响在下一步与聚合总账对齐。
4. **组级汇总与对齐**：
   - 按（桶、账单归属、组织、责任人/用户、密钥、模型）把日志行项累加为 `token` 行；
   - 用聚合总账的 `OriginalQuota` / `Quota` 对组内行项做比例校准（处理 refund、fee、工具附加费、取整等差异），保证 `Σ行项原价 = 组原价`、`Σ行项实付 = 组实付`；页面口径的组费用为 0 的组不输出 token 行；
   - 若组有费用但既无 token 行项也非 request 计费（如纯 `fee` 行或无法识别的历史行），输出兜底 `fee` / `other` 行（用量 1、单位 次、单价=原价、原价/优惠/实付照填，请求数列留空）；
   - 任务 / MJ 来源或按次 `model_price` 日志组输出 `request` 行，请求计数与金额取合并后的权威聚合组；token 行与 request 行分别来自不同计费模式，不重复金额；
   - 同组内 `request` 行的 `原价 / 实付` 直接用合并后的组聚合值；`折扣` 由前端用 实付 ÷ 原价 计算。
5. **排序与截断**：
   - 按日期升序（小时升序），同日/时段内按账单归属 → 用户 → 模型 → 密钥 → 类型固定顺序（`request`, `input_token`, `input_token_cache_read`, `input_token_cache_creation_5m`, `input_token_cache_creation_1h`, `input_token_cache_creation`, `output_token`, `image_input_token`, `image_output_token`, `audio_input_token`, `audio_output_token`, `fee`, `other`）；
   - 截断在组装前按用量组进行（与现有 `MaxSelfUsageExportRows` 上限一致），返回 `Total` / `Exported` / `Truncated`。

### 4.3 兼容性与边界

- 不新增表/列/迁移；聚合查询与日志扫描均使用 GORM 简单 Select/Where，无方言专用 SQL；
- 聚合口径全部复用现有条件（渠道测试排除、legacy task/MJ 标记排除、outcome 规则、refund/fee 规则），避免导出与页面漂移；
- `logs.other` 历史字段语义（尤其 `image_output` 实为输入图片 token）在映射表中显式注释并有测试锁定；
- 旧日志缺少拆分字段时降级为 `input_token` / `output_token` 两行，金额仍与页面组总额一致；
- 导出接口属内部 Web API，前后端随同一二进制发布；旧前端缓存兼容不在本次范围。

## 5. 前端设计

- `web/src/lib/excel.ts`：扩展 `ExcelSheet` 支持可选 `sheet`（工作表名）与 `stickyRowsCount`（透传到 `write-excel-file` 的 sheet options），保持现有调用兼容；
- `web/src/features/usage/types.ts`：新增 `SelfUsageExportItem`，更新 `SelfUsageExportData`（`items`、`total`、`exported`、`truncated`）；移除旧导出 DTO 引用；
- `web/src/features/usage/lib/usage-export.ts`：
  - 由 `items` 生成表头、明细行、合计行、表尾说明；不设置 autoFilter、不合并单元格；
  - 金额换算使用 `quotaUnitsToDollars`（或等价显示换算函数），token 用量 `/1000`，单价 = 原价金额 ÷ 显示用量；
  - 按 `variant` 决定用户 / 账单归属列；按 `granularity` 决定日期/时间表头与值；
  - 样式与数字格式按 §2.3；合计行仅汇总原价/优惠金额/实付金额；
  - 文件名维持现有命名规则；工作表名 i18n（按天明细 / 按小时明细）；
- `web/src/features/usage/index.tsx` 与 `organization-usage-section.tsx`：导出空态判断改用 `items.length`，截断提示按 `exported` / `total` 组数；调用不变；
- i18n：新增列名（用量、单位、单价、原价、优惠金额、实付金额）、单位、说明文本、工作表名等 key，更新 `en/zh/zh-TW` 等 locales（按项目 i18n 流程）；
- 测试：更新 `usage-export.test.ts` 覆盖 token 行 / request 行 / 合计行 / 列变体 / 小时 / 注释 / 数字格式与换行；更新 menu/page 相关测试的 mock DTO；确认 sheet 选项只使用 `write-excel-file` 支持的能力。

## 6. issue #347 对应

- 金额精度（issue #347 待确认项）：导出写入原始值并按模板格式最多显示 6 位小数（`#,##0.######`），页面保持固定两位；合计按原始值求和后再显示；单价最多 6 位、用量 3 位、折扣百分比 2 位（详见 §2.3）；
- 列增强：导出包含 `折扣`（折扣率）、`原价`（原始费用）、`优惠金额`、`实付金额`（实际费用），并拆分到用量类型行；
- 与页面一致：使用同一筛选、时间范围、日/小时粒度与聚合口径，组总额校准保证一致；
- 汇总行：保留原价/优惠/实付合计，不加请求数/成功/失败/折扣合计（已确认）。

## 7. 验证计划

- 后端单测（SQLite，必要时复用现有三库测试夹具）：
  - 倍率模型、tiered_expr（含多档/时间条件/缓存 5m/1h）、图片/音频 token、混合折扣、refund、fee、settle_failed、渠道测试排除；
  - 按次 `model_price` 日志、视频任务成功/失败、MJ、全失败 request 行；
  - 不变量：每个用量组 `Σ行项 original_quota == 组 original_quota`、`Σ行项 quota == 组 quota`（容差内）；token 模型无 request 行；request 行 `请求数 = 成功 + 失败`；分小时/分天、组织/站点/个人、筛选一致；
  - 旧日志缺字段回退路径；表达式权重提取失败回退告警；
- 前端单测：文件名、工作表名、列顺序、金额/百分比/数字格式、合计行、说明行、变体列、空数据与截断提示；
- 手工验证：本地站导出个人/组织/站点 × 按天/按小时，对照页面总额与示例文件；`bun run build`/类型检查/相关测试，Go 相关包测试；无 schema 变更无需迁移矩阵，但确认未引入方言专用 SQL。

## 8. 风险与已知限制

- tiered_expr 行项权重依赖日志内表达式重放（按日志时间求值）；header/param 条件中的缺失输入可能使权重近似（整体倍率抵消），失败时回退到 token 比例并打警告；
- 历史日志缺少输出图片/音频等细分字段时只能降级映射，极端多模态日志的行项类型可能不完整，但组金额与页面一致；
- 站点级大时间范围导出需要流式扫描较多日志（cn 月级约 68 万条）；采用分批 + gjson + 表达式缓存的流式实现，沿用 1 万用量组上限；若后续性能不足，再考虑写入时快照（方案 C）；
- 展示币种为 `TOKENS` 时沿用现有导出换算行为（金额列显示额度单位），以站点默认 CNY/USD 场景为主。

## 9. 实现备注（2026-12-29）

- 列头「折扣」沿用现有 i18n key `Discount Rate`（中文显示「折扣率」），避免复用已有 `Discount`（中文为「优惠」）；request / fee / other 行的「单位=次」使用新增 key `Times`（中文「次」），不复用已有 `Per request`（中文为「每次请求」）。
- 实现与验证记录见 `.superpowers/sdd/2026-12-29-usage-export-unified-format/progress.md`（本地 scratch，不提交）。
