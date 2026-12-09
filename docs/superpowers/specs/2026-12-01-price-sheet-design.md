# 模型报价单（Price Sheet）设计

- 日期：2026-12-01
- 来源：把 `../cuberouter-ps`（CubeRouter Price Sheet 独立工具）并入本仓库
- 使用者：root / admin

## 1. 背景与目标

销售/运营需要一份「模型报价单」：把采购源（目前只有星图 AstraFlow）的挂牌价与本站售价对比，
套用折扣单，生成带折扣的报价并导出 Excel。现有 `cuberouter-ps` 已把业务规则跑通，但它是独立工具
（Go+Gin+SQLite+React/AntD，固定账号登录），数据与本站价目脱节。本次将其核心能力原样迁入本仓库，
成为 root/admin 的页面与后台任务。

为什么选「本站价目」作为对比基准：ps 原来登录远端 CubeRouter 管理 API 拉售价，但那套 API 形状
（`input_price_cny` 等）在本仓库不存在；本站价格是 `model_ratio` / `tiered_expr` / `video_prices` /
`image_prices` 体系。报价单必须反映本站真实在售价，因此对比基准改为「本站价目快照」。

## 2. 目标 / 非目标 / 反目标

### 目标

1. root/admin 可访问的报价单页面；采购源凭证直接取站点内启用的星图（AstraFlow）渠道，无需单独配置。
2. 拉取星图报价并生成本站价目快照由管理员手动触发（多节点只执行一次）；本期不自动同步。
3. 报价单：按日期取快照、折扣单上传解析、折扣应用、筛选、行内临时折扣编辑、批量设置折扣、
   详情对比抽屉、勾选/按筛选导出 Excel。
4. 采购源可扩展：星图是第一个采购源；阿里/京东/蚂蚁等以后按同一接口接入，不改表结构与页面骨架。

### 非目标

- 本期不接入阿里/京东/蚂蚁的采购价接口。
- 不迁移 ps 的历史快照/折扣数据（ps 数据仅 2026-08-20~09-01，新工具从接入当天积累）。
- 不在报价单页面编辑本地定价（仍走系统设置）。
- 不做用户侧/公开页面。
- 不按分组倍率比对：列表价一律用「基础列表价」（不含 group ratio、不含用户折扣）。

### 反目标

- 不影响现有计费/网关路径：报价单只读价目配置，不写入 ratio/price/expr。
- 多节点环境下不得重复拉取或并发写坏快照。
- 星图 API Key 不得回传到浏览器。

## 3. 约束

- 三库兼容：SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6；GORM AutoMigrate 幂等。
- JSON 统一走 `common.Marshal` / `common.Unmarshal*`，不直接调用 `encoding/json`。
- 新文件必须带 AGPL 头（`Copyright (C) 2023-2026 QuantumNous` + `Copyright (C) 2026 CubeRouter`）；
  web 新文件手动照抄许可头，不要整仓跑 `bun run copyright`。
- 后端 i18n（en/zh）：新增面向用户的 API 错误信息走 `i18n` 常量。
- 前端：React 19 + Rsbuild + Base UI + Tailwind + TanStack Router/Query/Table；bun；文案全部 i18n。
- 路由由 `SetApiRouter` 同时挂到 `/api`、`/api/v1`、`/api/v2`。
- 新增 Go 依赖：`github.com/xuri/excelize/v2`（纯 Go，xlsx 解析与导出）。

## 4. 方案选择（已与需求方确认）

### 4.1 对比基准

- A. 本站自身价目（选定）：快照本站 `model.GetPricing()` 推导 CNY 价格。
- B. 保留远端 CubeRouter 管理 API：本仓库无该 API，依赖外部平台，排除。
- C. A+B：成本高，本期不做。

### 4.2 实现形态

- 1. 原生嵌入（选定）：Go 服务端完成拉取、聚合、Excel 解析/导出；前端只做展示与交互。
- 2. 前端聚合：核心规则双端实现、无法服务端测试，排除。
- 3. 独立子服务挂反代：不算 porting，排除。

### 4.3 采购源扩展

定义 `PurchaseSource` 接口 + 注册表；星图第一个实现。快照表按 `source` 存。
本地模型的来源由其启用渠道的 base URL 归属决定（见 §7/§10），聚合只把「同来源」的本地模型与
采购源价目按名称比对。未来接入阿里/京东/蚂蚁时新增 source 实现并声明自己拥有的渠道 base URL，
不改表结构与页面骨架。

## 5. 总体架构

```
router/api-router.go                 /api/price_sheet/*（AdminAuth）
controller/price_sheet.go            HTTP handlers
controller/system_task_handlers.go   price_sheet_sync 调度 handler
service/pricesheet/                  业务核心
  types.go                           归一化数据结构 + PurchaseSource 接口 + 注册表
  astraflow_source.go                星图采购源适配器
  aggregate.go                       聚合/一致性/折扣（移植 ps）
  local.go                           本站价目推导（ratio/expr/video/image → CNY）
  sync.go                            拉取 → 快照落库（单事务）
  discount.go                        折扣单 xlsx 解析（移植 ps）
  export.go                          报价单 xlsx 导出（移植 ps）
pkg/astraflow/                       AstraFlow model API 客户端（Bearer key + /v1/models）
model/price_sheet.go                 两张表 + 查询/替换
model/channel_cache.go               按类型读取启用渠道（星图凭证来源）
model/ability.go                     启用能力 + 渠道 base URL（模型来源归属）
web/src/routes/_authenticated/price-sheet/index.tsx
web/src/features/price-sheet/        页面与逻辑
```

## 6. 数据模型

两张新表，加入 `model/main.go` 的 AutoMigrate 列表。

### 6.1 `price_sheet_snapshots`

| 列 | 类型 | 说明 |
|---|---|---|
| id | 自增主键 | |
| date | varchar(10) | `YYYY-MM-DD`，固定 **UTC+8** 日期键 |
| source | varchar(32) | 采购源 key：`astraflow` / `local`（扩展：`ali`、`jd`、`ant`…） |
| model_name | varchar(191) | 原始模型名（不归一化） |
| payload | text | 归一化 JSON（采购源为 `SourceModel`，本地为 `LocalModel`） |
| created_at | datetime | |

唯一索引 `(date, source, model_name)`。

### 6.2 `price_sheet_discounts`

| 列 | 类型 | 说明 |
|---|---|---|
| id | 自增主键 | |
| source | varchar(32) | 采购源 key（折扣是厂商给 CubeRouter 的，按来源隔离） |
| date_col | varchar(4) | 折扣单日期列 `MMDD` |
| model_name | varchar(191) | 折扣单里的模型名（原样） |
| value | double | 折扣乘数（0.65 = 6.5 折） |
| uploaded_at | bigint | 上传时间戳（`common.GetTimestamp()`） |
| uploaded_by | int | 上传管理员用户 id（审计） |

唯一索引 `(source, date_col, model_name)`。原始 xlsx 不入库：只保留解析后的折扣值。

### 6.3 写入语义

- 快照：`(date, source)` 全量替换，事务内 delete + batch insert；重复执行幂等。
- 同步任务一次写入 `astraflow` 与 `local` 两个 source，**同一事务**提交：任一失败则当天两者都不落库，
  避免「半边快照」导致报价单日期不一致。
- 折扣：上传时按 `(source, MMDD)` 全量替换（同一来源同一日期多份以最近上传为准）。

## 7. 采购源扩展设计

```go
// service/pricesheet/types.go
type PurchaseSource interface {
    Key() string                 // 快照 source key，如 "astraflow"
    Label() string               // 展示标签，如 "星图"
    Enabled() bool               // 凭证已配置等
    // 渠道的生效 base URL 是否属于本来源的厂商
    MatchesChannelBaseURL(baseURL string) bool
    Fetch(ctx context.Context) ([]SourceModel, error)
}

type SourceModel struct {
    ModelName    string `json:"model_name"`
    Manufacturer string `json:"manufacturer,omitempty"`
    Tiers        []Tier `json:"tiers"`
}
type Tier struct {
    Condition string `json:"condition"`
    Rates     []Rate `json:"rates"`
}
type Rate struct {
    ChargeItem string  `json:"charge_item"`
    Price      float64 `json:"price"`
    Unit       string  `json:"unit,omitempty"`
}
```

- 注册表按注册顺序保存 source；本地模型被多个来源的渠道服务时，按注册顺序取第一个命中的来源。
- **本地模型来源归属**：`LoadLocalModels` 读取启用的 abilities 及其实服务渠道，取渠道生效 base URL
  （渠道配置为空时回落渠道类型的默认 URL），交给各 source 的 `MatchesChannelBaseURL` 判断；
  命中的来源写入本地快照的 `LocalModel.SourceKey/SourceLabel`。没有任何已支持来源命中 → 来源为空。
- 星图实现：base URL 主机为 `api.modelverse.cn` 即属于星图——包括 H3/Suno 这类插件渠道
  （插件拿到的就是渠道 base_url）。
- 星图适配器把 `GET /v1/models` 响应转成 `SourceModel`（保留 charge item / unit / condition，
  价格单位按上游返回的 CNY；该接口不返回 manufacturer）。
- 未来阿里/京东/蚂蚁接入：新增实现 + `init()` 注册，并在 `MatchesChannelBaseURL` 声明自己拥有的
  base URL；来源标签、快照、详情抽屉、导出自动生效。
- 本地独有模型保留渠道归属得到的来源标签（如星图渠道但星图价目没有该模型），价格取本地，
  不参与比对、不套折扣。

## 8. 星图客户端（pkg/astraflow）

移植 ps 的 `ucloud` + `astraflow` 两个包，合并为 `pkg/astraflow`：

- 使用平台模型 API Key（与星图渠道一致的 Bearer key）：`GET https://api.modelverse.cn/v1/models`。
- 带有效 key 返回该账号可见的全量模型（实测 295 个），每个模型带 `pricing`
  （`Condition` / `Rates` / `ChargeItem` / `Price` / `Currency` / `Unit` / `UnitEn`，CNY）。
- 匿名请求只返回区域子集（实测 137 个、无 claude/gpt/gemini）；无效 key 返回 400
  `Validate Certification failed`。
- `Price` 兼容 JSON 数值与字符串（`FlexibleFloat`）。
- 30s 超时；错误信息截断 500 字符。

## 9. 本站价目推导（service/pricesheet/local.go）

数据源：`model.GetPricing()`（站点价目缓存，1 分钟 TTL；只含有可用分组的启用模型）。
对每个模型生成 `LocalModel`（价格一律换算为 **CNY**，汇率用 `operation_setting.USDExchangeRate`，
默认 7.3）：

```go
type LocalModel struct {
    ModelName      string          `json:"model_name"`
    Provider       string          `json:"provider,omitempty"`   // vendor 名（可空）
    SourceKey      string          `json:"source_key,omitempty"`   // 采购源 key（渠道 base URL 归属）
    SourceLabel    string          `json:"source_label,omitempty"` // 来源展示标签（如 星图）
    Input          float64         `json:"input"`                // 元/1M token
    Output         float64         `json:"output"`
    CacheRead      float64         `json:"cache_read"`
    CacheWrite     float64         `json:"cache_write"`
    ImageInput     float64         `json:"image_input"`          // 图片输入倍率价（本站语义）
    AudioInput     float64         `json:"audio_input"`
    AudioOutput    float64         `json:"audio_output"`
    UnitPrices     []UnitPriceItem `json:"unit_prices,omitempty"`     // 按次/按秒/按张/任务明细（元/单位）
    VideoPrices    []VideoPriceRow `json:"video_prices,omitempty"`    // 详情展示用：分辨率 + 正常/谷时（元/秒）
    UnresolvedExpr bool            `json:"unresolved_expr,omitempty"`
}
type UnitPriceItem struct {
    Label string  `json:"label"` // 按次 / 视频生成 - 720P / 图片 - standard / seconds（秒）
    Price float64 `json:"price"`
    Unit  string  `json:"unit"`  // "次" / "秒" / "张" / "token" / "积分"
}
type VideoPriceRow struct {
    Resolution string  `json:"resolution"`
    Normal     float64 `json:"normal"`   // 元/秒
    OffPeak    float64 `json:"off_peak"` // 元/秒
}
```

推导规则（计价优先级与真实计费一致：表达式 → 图片按张 → 视频按秒 → 按次 → 倍率）：

1. **纳入条件**：模型至少满足其一——配置了 model ratio、model price、`tiered_expr` 表达式、
   视频价表、图片价表。仅占位 ratio（37.5）的模型不纳入，避免假价格。
2. **token 型 tiered_expr**：表达式不含 `u(...)` 用量事实时，用 `billingexpr.RunExpr` 分别按
   1000 token 采样各 lane（`p` / `c` / `cr` / `cc` / `img` / `ai` / `ao`）。
   换算口径：`RunExpr` 返回值 `R` 满足 `USD = R / 1e6`（结算 quota = R / 1e6 × QuotaPerUnit），
   因此采样 1000 token 时 `USD/1M = R / 1000`，`元/1M = R / 1000 × USDExchangeRate`。
   时间敏感表达式（峰谷）按快照时刻求值；请求条件规则（`|||`）无请求上下文时取基准值。
3. **任务型 tiered_expr**（`billing_expr` 使用 `u("seconds")` / `u("units")` 等用量事实，
   如 wan3 / seedance / kling 等任务模型）：先做仿射形状校验，再按 schema 合成用量事实求值。
   - 仿射校验解析表达式 AST：只有「常数为截距 + 每个数值事实只以 `u("<数值事实>") * 常数`
     形式出现」的形状（对应 `pkg/billingexpr/expr.md` 的规范形状）才提取单价；分支条件只允许
     引用枚举/布尔事实或请求属性。数值事实之间的乘除、除数为事实、`max(u(...), 1)` 之类的
     函数、以及以数值事实为条件的条件表达式（如 `u("seconds") > 2 ? ... : ...`）都是
     非仿射，标记 `expr_unresolved`，不做单价提取——抽样求值只能证明样本点上的线性，
     挡不住超过样本点的分段价。
   - schema 解析顺序与后端校验一致：插件注册表（经 task 模型别名解析）→
     `billingexpr.LookupTaskUsageSchema`（Go 任务适配器注册）。
   - 枚举字段（`Enum` 非空，如分辨率）逐个组合；每个组合下：
     - 全部数值字段取 0 求值 → 固定费用 `C0`；
     - 单个数值字段取 1、其余取 0 求值 → `C1`，该字段单价 `USD = C1 - C0`；
     - 任务表达式输出即美元成本，引擎不做 `/1e6`（与 token 表达式不同，见
       `pkg/billingexpr/expr.md`「Task Usage Expressions」）。
   - 输出为 `UnitPrices` 多行收费项：`标签 - 枚举组合：元/单位`（单位映射 `second→秒`、`count→次`、
     `token→token`、`credit→积分`）；`C0 > 0` 时另加 `固定费用：元/次`。
   - 用量阶梯按最小用量（1 单位）取基准档；时间条件按快照时刻求值——这是展示口径的近似，
     文档与详情抽屉注明。
   - schema 缺失或求值失败：模型仍纳入快照，标记 `expr_unresolved`，列表价显示
     「按表达式计费」（不可核对），并记录日志。
4. **ratio 模型**：`input = model_ratio × 2 × USDExchangeRate`；
   `output = input × completion_ratio`；`cache_read = input × cache_ratio`；
   `cache_write = input × create_cache_ratio`；`image_input = input × image_ratio`；
   `audio_input = input × audio_ratio`；`audio_output = input × audio_ratio × audio_completion_ratio`。
5. **按次计费**：`model_price × USDExchangeRate` 元/次，写一条 `UnitPrices{按次, 元/次, 次}`，`Input/Output` 为空。
6. **视频价表**：`UnitPrices` 每分辨率一行（normal 价，元/秒）；`VideoPrices` 保留正常/谷时双价供详情展示。
7. **图片价表**：`UnitPrices` 每档位/分辨率一行（元/张）。
8. 同一模型配置了多种价格时，按上面的优先级只取第一个命中的形态，与真实计费一致。
9. 字段语义按本站口径标注：`image_ratio` 是图片**输入**倍率，`audio_ratio × audio_completion_ratio`
   是音频**输出**价；不复用 ps 远端 API 的 `image_output/audio_output` 语义。

## 10. 聚合规则（service/pricesheet/aggregate.go，移植 ps）

- **模型匹配**：只有「来源相同」且模型名归一化（去掉最后一个 `/` 前缀并小写）后严格相等的采购源模型
  与本地模型才匹配；不做日期后缀/别名模糊匹配。来源由本地模型的渠道 base URL 归属决定（§7）。
- **匹配到采购源的本地模型**：来源 = 该采购源标签（星图）。
  比较采购源默认档（第一档）的 `input` / `output` 与本地 `Input` / `Output`：
  - 两侧都取到 input/output 时，先各自四舍五入到 4 位小数再严格相等 → 一致。
    （本地价格由「系数 = 元价 ÷ 7.3」反推，四舍五入可吸收 349.99996 vs 350、
    0.2799988 vs 0.28 这类系数取整误差；4 位与导出展示精度一致。）
  - 四舍五入后不等 → `price_mismatch`，tooltip 给出两侧价格；
  - 任一侧没有 input/output 收费项（视频/图片/语音等按次/按单位计费，或本地为
    `按表达式计费`/按次/价表形态）→ **跳过一致性判定**，不标警告，只在详情并列展示。
  - 采购源默认档没有 input/output 时，列表价显示默认档实际收费项（0 值省略，带单位 `/秒`、`/张`）。
- **本地独有模型**（含「星图渠道服务但星图价目没有」的模型）：保留渠道归属得到的来源标签，
  列表价取本地、不参与比对；没有采购源列表价，因此不套厂商折扣（折扣/折后价显示 `-`）。
  没有 input/output 的本地模型（按次 / 按秒 / 按张 / 任务表达式）用本地的收费项
  （`按次 X/次`、`视频生成 X/秒`、`图片 X/张`、任务明细行）填充列表价。
  无法提取的任务表达式显示 `按表达式计费`。
- **采购源独有模型**：来源 = 采购源标签，标记 `not_in_local`（未录入本站），价格取采购源默认档。
  即使本站存在同名模型但归属其他来源，星图这一行仍照常展示（按 `row_key` 区分）。
- **行标识**：`row_key = <source_key>|<model_name>`（无来源本地行为 `local|<model_name>`），
  因此同名模型可同时存在「本站其他渠道」行与「星图未录入」行。
- **折扣**：上传的折扣属于厂商（按 source 存储），只作用于「有采购源列表价」的行
  （匹配行 + 采购源独有行）；按次/按单位模型逐收费项 × 折扣；本地价行不套折扣。
  折扣单模型名与行模型名同一归一化规则匹配。
- 输出 `Row` 在 ps 字段上增加 `row_key / source_key / discount_allowed`。

## 11. 折扣单（service/pricesheet/discount.go）

- 统一格式（2026-12-04 起）：
  - 文件名必须是 `UC<MMDD>.xlsx`，例如 `UC1201.xlsx`（UC 固定，MMDD 为四位月日；大小写不敏感）。
  - 只读第一个工作表；第 1 行必须是表头：A1 = `id`、B1 = `折扣`（也接受供应商的日期表头，
    如 `12-01-26`；日期以文件名为准）；数据从第 2 行开始。
  - A 列：模型 id（与采购源价目一致，匹配时走 `NormalizeModelName`）；必填；归一化后相同别名会合并，
    折扣冲突拒绝。
  - B 列：折扣；支持 `85%`、0–1 小数（0.85 = 85%）、2–100 的整数百分比（85 = 85%），
    以及 `暂时免费`/`免费`（按 0 处理）；大于 1 的非整数必须带 `%`（如 `1.5%`），
    裸写 `1.5` 视为歧义并报错；必填；负数或大于 100 拒绝。
  - C 列及之后、空行忽略；未知 id 不算格式错误，进入 unmatched 预览。
  - 仅支持 `.xlsx`，文件 ≤5MB。
- 解析失败返回具体错误（文件名/表头/行号/列/值）；前端弹出「折扣单格式」对话框，展示错误 + 完整格式说明，
  支持一键复制格式说明，方便用户转给 AI agent 统一格式。工具条也提供「格式说明」入口。
- 上传（multipart，≤5MB）：可带 `source` 字段指定采购源；留空时取第一个启用来源（当前即星图）。
  解析成功后按文件名的 MMDD 全量替换该来源该日期的折扣，返回
  `source / source_label / date_col / model_count / matched / unmatched` 预览
  （与**该来源**最新价目快照比对，归一化名匹配）。
  原始 xlsx 不入库；只保存解析后的 `(source, date_col, model_name, value)` 行。
- 日期列选择：每个来源取 ≤ 报价日 `MMDD` 的最近一列（即最近上传的、日期不晚于报价日的折扣单）；
  全部晚于报价日时取最早一列并提示；无任何折扣数据时给出 warning。

## 12. 同步任务（price_sheet_sync）

- 新增 system task 类型 `price_sheet_sync`（`model/system_task.go` 常量）。
- 实现 `ScheduledSystemTaskHandler`，在 `controller/system_task_handlers.go` 注册：
  - `Type()` = `price_sheet_sync`
  - `Enabled()` = false（本期关闭自动调度；handler 保持注册，手动入队的任务照常执行）
  - `Interval()` = 14 天（仅保留定义，自动调度关闭）
  - `NewPayload()` = nil
  - `Run()`：拉星图 → 生成本站价目 → 单事务写两个 source 的当日快照；本地价目快照同时按
    「启用渠道 base URL → 采购源」写入每个模型的来源标签；失败写 task error
- 调度语义：自动调度已关闭，系统任务调度器不会创建 `price_sheet_sync` 行；管理员通过页面「立即同步」或
  `POST /api/price_sheet/sync` 手动入队，仍受同类型活跃任务去重。未来恢复自动调度时按 `Interval()` 判定
  （无历史任务时启动后立即跑一次，此后距上次运行满间隔再跑）。
- 手动触发：`POST /api/price_sheet/sync` → `service.EnqueueSystemTask("price_sheet_sync", nil)`；
  同类型已有活跃任务时直接返回该任务，不重复拉取。
- 日期键固定 UTC+8（`time.FixedZone("CST", 8*3600)`）：容器时区不影响快照日期。

## 13. API 与权限

| 方法 | 路径 | 权限 | 说明 |
|---|---|---|---|
| GET | `/api/price_sheet/meta` | AdminAuth | today、可用快照日期（按 source）、折扣列、采购源列表、最近同步任务状态、是否已配置采购源（存在启用的星图渠道） |
| POST | `/api/price_sheet/quote` | AdminAuth | `{date}` → 报价单 rows |
| POST | `/api/price_sheet/export` | AdminAuth | `{date, row_keys[], discounts{row_key}}` → xlsx 流 |
| POST | `/api/price_sheet/discounts` | AdminAuth | multipart `file` + 可选 `source` → 解析预览（并落库） |
| POST | `/api/price_sheet/sync` | AdminAuth | 触发同步 → `{task_id}`；无启用渠道时返回 not_configured |

- 请求体/上传大小限制；错误信息走 i18n（en/zh）。
- 报价日期解析：每个 source 取 ≤ 所选日期的最近快照（无当日快照时沿用之前最近一日，与 ps 一致），
  响应中的 `snapshot_dates` 返回各 source 实际使用的日期，页面展示该日期；
  日期选择器默认最新可用快照日（有当日快照则为当日）。
- 导出行按 `row_key` 选择；页面编辑的临时折扣同样以 `row_key` 为 key，后端只对有采购源列表价的行生效。
- 采购源凭证见 §15：从启用渠道解析，不再有独立的设置接口。

## 14. 前端（web）

- 路由：`web/src/routes/_authenticated/price-sheet/index.tsx`，`beforeLoad` 用 `isAdmin(role)` 守卫
  （admin 与 root 可见）。
- 侧边栏：admin 分组新增「报价单」入口（lucide `FileSpreadsheet`），不加入 sidebar module 开关。
- 功能目录：`web/src/features/price-sheet/`
  - `api.ts`、`types.ts`、`index.tsx`
  - `components/`：工具条（日期、同步、上传折扣、导出）、筛选行、报价表格、详情抽屉、批量折扣弹窗
  - `lib/`：折扣编辑/重算、筛选、格式化（移植 ps 的展示规则）
- 表格：TanStack Table + 现有 `Table` 组件；本地筛选/搜索；勾选跨筛选保留（按 `row_key`）。
- 来源筛选只列已支持的采购源（当前仅星图），不提供「全部来源」；默认选中第一个来源，表格展示该来源的行
  （无来源的行不在当前视图里）。来源列显示行来源（当前均为星图）。
- 表格分页：每页 20 行，底部 `Total / 上一页 / Page x of y / 下一页`；翻页或改筛选回到页面顶部。
  长表格在页面容器内纵向滚动，不被主区域裁剪。
- 折扣列只对「有采购源列表价」的行显示可编辑输入（`discount_allowed`）；本地价行显示 `-`。
  批量设置只作用于当前筛选结果中可折扣的行。行内「详情」打开右侧抽屉，
  对比采购源全档位与本站价目（✓/✗/—）。
- 上传折扣单后提示「<来源> 折扣单（MMDD）：匹配 X / 未匹配 Y」，来源与日期来自上传响应；工具条提供
  「格式说明」，解析失败弹出格式说明 + 具体错误。
- 空状态：无启用星图渠道（提示先在渠道中启用）、无快照（提示等待同步或手动同步）、所选日期无折扣数据 warning。
- 同步状态：meta 返回最近任务状态（pending/running/succeeded/failed + error），页面提示并可刷新。
- i18n：新增 key 写入 `web/src/i18n/locales/en.json` 与 `zh.json`，按需跑 `bun run i18n:sync` 补 zh-TW。
- 系统任务面板：`web/src/features/system-info/components/system-tasks-panel.tsx` 的 `TYPE_LABEL`
  增加 `price_sheet_sync` → `Price sheet sync`。

## 15. 采购源凭证

- 不再维护独立的报价单凭证：星图采购源直接使用站点内**启用的 AstraFlow（type 59）渠道**的 key 与 base_url。
- 选择规则：按渠道 id 升序取第一个启用且 key 非空的渠道；多 key 渠道取第一个 key。
  base_url 取渠道配置，空时回落 `https://api.modelverse.cn`。
- 该 key 即平台模型 API Key（与推理同款 Bearer），`GET {base_url}/v1/models` 返回账号可见的全量价目。
- 无启用渠道时：`meta.configured=false`，页面提示先启用星图渠道；手动同步返回 not_configured；定时任务不调度。
- 渠道 key 在渠道管理接口中本就以掩码展示，报价单不新增任何密钥回传面。
- 未来新增采购源时由各自实现决定凭证来源，不引入全局设置组。

## 16. Excel

- 解析：`excelize.OpenReader`，上限 5MB；只读第一个 sheet；表头定位与 ps 相同（前 8 行）。
- 导出：与 ps 格式一致（业务模板，固定中文表头，不随 UI 语言变化）：
  - 标题行「模型需求清单」合并 A1:F1；表头：序号 / 模型名称 / 列表价（元/百万Token）/ 折扣 /
    成交价（元/百万Token）/ 备注。
  - 列表价与成交价多行文本（每收费项一行），成交价 = 列表价 × 折扣；0 值省略；收费项按输入 → 缓存 →
    输出排序；多档位 token 模型带档位条件，视频/图片/按次/任务明细带单位。
  - 本地独有的按次/按秒/按张/任务明细模型同样逐收费项多行展示（如 `按次：5/次`、
    `视频生成 - 720p：0.25/秒`、`固定费用：1/次`）。
  - 无折扣模型成交价 `-`；备注列留空。
  - 列宽/行高/自动换行与 ps 一致。
  - 文件名 `price-sheet-<date>.xlsx`。
- 导出范围：传了 `row_keys` 按传入顺序导出勾选行；未传导出当前全量（页面筛选由前端在传参时决定）。

## 17. 可观测性

- 同步任务在「System Info → System Tasks」面板可见，失败信息写入 task.error。
- meta 暴露最近同步状态，页面无需 root 权限即可看到。
- 星图拉取/表达式求值失败 `logger.LogWarn`（不打印密钥）。

## 18. 测试与验证

### 后端单测（testify require/assert，表驱动）

- `aggregate`：名称归一化、同来源匹配/不一致/未录入、同名跨来源双行与 `row_key`、折扣只作用于
  有来源列表价的行、按单位收费项、浮点相等。
- `local`：ratio 推导、tiered_expr lane 采样（含 `len` 档位条件落第一档）、按次、视频/图片价表、
  占位 ratio 排除；来源归属（渠道 base URL、类型默认回落、非星图渠道不归属）。
- `discount`：`UC<MMDD>.xlsx` 文件名、A1/B1 表头、小数/百分比折扣、必填项、越界、重复 id、
  忽略 C 列与空行；用 excelize 现场生成 fixture。
- 前端折扣单格式弹窗：错误展示、完整格式说明、复制格式说明。
- `astraflow_source`：启用渠道凭证选择（禁用/异类渠道忽略、最低 id、多 key 取首个）；
  `MatchesChannelBaseURL` 主机匹配；启用 abilities + 渠道 base URL 的来源归属。
- `controller`：路由权限（AdminAuth）回归测试；无启用渠道时手动同步拒绝、有渠道时入队去重；
  同步 handler 的启用跟随渠道；折扣上传来源缺省/预览、导出按 row_key 过滤。
- `sync`：快照单事务替换、失败不落半边。

### 数据库验证（必须记录版本与命令）

- SQLite、MySQL 5.7.x、PostgreSQL 9.6+（至少一个支持版本；用到版本差异时覆盖最低版本）：
  - 新库启动 AutoMigrate 建表；连续启动两次验证幂等；
  - 由最新发布版本创建的代表库升级后启动，验证既有数据不受影响；
  - 快照替换/查询、折扣唯一索引冲突路径在三库各跑一遍。

### 前端

- `lib` 纯逻辑单测：折扣编辑重算、筛选、导出行选择、格式化。
- 组件测试：工具条、来源筛选（仅支持来源、无「全部来源」）、分页（上一页/下一页/页码）、
  折扣编辑/批量设置行为（仅可折扣行）、空状态。
- `bun run typecheck`、受影响文件 lint、相关 vitest。

### 端到端

- 本地测试站（`127.0.0.1:3000`，DB `/tmp/dbq/one-api.db`）：启用星图渠道（渠道 key 即凭证）→ 手动同步 →
  生成报价单 → 导出 xlsx 并核对格式与数值。
- 星图真实凭证不入库、不提交（使用本地未跟踪文件/环境变量）。

## 19. 发布与回滚

- 仅新增表，无破坏性迁移；AutoMigrate 自动建表。
- 回滚：回退代码即可，新表保留不影响旧版本运行。
- 首次上线步骤：部署 → 确认存在启用的星图渠道 → 手动触发同步 → 验证报价单与导出。

## 20. 留给实现者的决定

- 前端组件拆分粒度、表格分页/虚拟滚动阈值、抽屉布局细节。
- i18n 文案措辞与 key 命名。
- 未来采购源的渠道 base URL 声明方式、同一模型命中多个来源时的业务优先级（当前按注册顺序）。
- 导出 Excel 的行高/列宽微调（以 ps 输出为准）。

## 21. 评审问题处理记录（2026-12-01）

1. **任务类模型（任务型 tiered_expr）**：纳入（需求方确认）。按 schema 合成用量事实求值，
   见 §9.3；无法提取时标记 `expr_unresolved`、列表显示「按表达式计费」。
2. **对比容差**：四舍五入到 4 位小数后比较；任一侧缺少 input/output 时跳过一致性判定。
3. **tiered_expr 换算**：`USD = R / 1e6`；采样 1000 token 时 `元/1M = R / 1000 × 汇率`
   （修正了初稿的 ×1000 笔误）。
4. **本地独有的按次/按秒/按张/任务模型**：用本地收费项多行展示、逐项折扣、导出同格式；
   计价优先级与真实计费一致：表达式 → 图片按张 → 视频按秒 → 按次 → 倍率。
5. **报价日期**：取 ≤ 所选日期的最近快照；页面展示实际使用的日期，默认最新可用快照日。


## 22. 变更记录：星图数据源改用渠道 API Key（2026-12-01）

- 原方案使用 UCloud 控制台 API 公私钥签名调用 `GetUFSquareModelPrices`；实测 `GET https://api.modelverse.cn/v1/models`
  携带星图渠道的模型 API Key（Bearer）即可返回该账号可见的全量模型与 `pricing`（295 个、CNY），
  匿名请求只返回区域子集（137 个、无 claude/gpt/gemini）。
- 因此星图采购源改为「渠道 key + `/v1/models`」，不再需要 UCloud 公私钥，也不保留方场兜底；
  设置项合并为单一 `astraflow_api_key`，保存时调用 `/v1/models` 校验，无效 key 立即报错。
- E2E（真实 key）：同步成功写入 295 条 astraflow 快照；报价 294 行（291 not_in_local、2 ok、1 mismatch），
  视频模型按 `视频生成时长 1.2/秒` 展示，导出 xlsx 正常。

## 23. 变更记录：星图凭证取自渠道，移除独立设置（2026-12-03）

- 本期只接星图，不再单独配置 `astraflow_api_key`：`setting/price_sheet_setting` 配置组、
  root-only 设置接口与设置弹窗全部移除，`/api/price_sheet/*` 统一 AdminAuth。
- 星图采购源凭证改为从站点内启用的 AstraFlow（type 59）渠道读取：按 id 升序取第一个启用且 key 非空的渠道，
  多 key 渠道取第一个 key；base_url 取渠道配置，空时回落 `https://api.modelverse.cn`。
- 无启用渠道时 `meta.configured=false`、手动同步返回 not_configured、定时任务不调度；页面提示先启用渠道。
- 本地独有模型不再按后缀标注阿里/京东/蚂蚁/其他（来源列显示 `-`），来源筛选仅列实际支持的采购源（当前仅星图）。
- 采购源扩展点不变：未来新增来源各自决定凭证来源，不改表结构与页面骨架。

## 24. 变更记录：来源按渠道 base URL 归属，折扣按来源隔离（2026-12-03）

- 「来源」不再按模型名是否出现在星图价目判断，而是按本地模型的实际服务渠道 base URL 归属：
  启用 abilities 关联渠道 → 渠道生效 base URL（空则用类型默认）→ 各采购源 `MatchesChannelBaseURL`；
  按注册顺序取第一个命中的来源。H3/Suno 等插件渠道使用渠道 base_url，同样归入星图。
- 聚合改为「同来源 + 同名」才匹配：星图价目只与来源=星图的本地模型比对；其余渠道模型不比对，
  来源显示 `-`；星图价目独有模型仍显示「未录入」，即使本站有同名但归属其他来源的模型。
- 行标识改为 `row_key`（`source|model` / `local|model`），选择、临时折扣、导出均按 row_key，
  同名跨来源行可共存。
- 折扣表增加 source 维度（唯一键 `source + MMDD + model`）；上传可选 `source`，缺省取第一个启用来源；
  预览按该来源的价目匹配。星图折扣只作用于「有星图列表价」的行（匹配行/未录入行），
  本地价行不套折扣。
- 前端恢复来源筛选（仅列支持来源、当前只有星图，无「全部来源」），默认选中第一个来源；新增每页 20 行的
  分页并修复长表格被主区域裁剪、无法滚动导致只看得到首行的问题；折扣输入只在 `discount_allowed` 行显示，
  批量折扣只作用于可折扣行。

## 25. 变更记录：同步周期改为两周（2026-12-03）

- `price_sheet_sync` 的调度间隔从 24h 改为 14 天（两周）。
- 启动时仍会在无历史任务的情况下立即跑一次；之后按「上次运行 + 14 天」调度，手动同步不受影响。

## 26. 变更记录：停用自动同步，改为手动触发（2026-12-03）

- `price_sheet_sync` 关闭自动调度（`Enabled()=false`）；管理员按需点「立即同步」，
  典型场景是每月上传折扣单后手动同步一次。
- handler 仍保留注册，手动入队的任务照常执行；同类型活跃任务仍会去重。
- 14 天的 `Interval()` 定义保留，方便以后恢复自动调度。

## 27. 变更记录：统一折扣单格式（2026-12-04）

- 折扣单统一为 `UC<MMDD>.xlsx`：文件名带日期；第一个工作表只有两列，第 1 行表头 `id` / `折扣`
  （也接受供应商的日期表头，如 `12-01-26`；日期以文件名为准），数据从第 2 行开始；C 列之后与空行忽略。
- B 列支持 `85%`、0–1 小数、2–100 的整数百分比，以及 `暂时免费`/`免费`（按 0）；大于 1 的非整数必须带 %（1.5%），裸写 1.5 报歧义。
- 归一化后相同别名的折扣一致时合并，冲突时拒绝。
- 解析失败返回具体错误，前端弹出「折扣单格式」说明，并支持一键复制给 AI agent；工具条也提供入口。
- 上传按文件名的 MMDD 全量替换该来源该日期的折扣；旧的多日期列格式不再支持。

## 28. 变更记录：任务表达式按仿射形状校验（2026-12-07）

- 评审指出：任务表达式只按 0/1/2 个用量单位抽样，只能证明样本点上的线性；分段价
  （如 `tier("base", u("seconds") > 2 ? u("seconds") * 0.8 : u("seconds") * 0.4)`）
  在 3 秒时实际价格与提取出的固定单价不符。改为先解析表达式 AST 做仿射形状校验：
  只接受「常数 + 每个数值事实仅以 `u("<事实>") * 常数` 出现」的形状（数值事实不得相互
  乘除、不得作为除数或 `max`/`min` 等函数参数，条件只能基于枚举/布尔事实或请求属性），
  不符合形状的任务表达式不再提取单价，直接标记 `expr_unresolved`（显示「按表达式计费」）。
- 0/1/2 抽样与全 1 交互检查保留为数值兜底；校验器测试覆盖分段价、二次项、事实相乘、
  除数为事实、事实作为函数参数、动态 `u()` 键等拒绝形状，以及枚举条件、枚举条件乘数、
  请求属性乘数等接受形状。

## 29. 变更记录：百万像素单价不再按 token 价比对（2026-12-07）

- 评审指出 `isTokenUnit` 把任何含「百万」的单位当作 token 单位，来源价目中以「百万像素」计价的
  输入/输出会被读成 token 单价，并与本站 token 价错误比对。
- token 单位的中英文写法都含 `token`（`Million Tokens` / `百万 Token`），改为只按 `token` 判定；
  百万像素等按像素计价的行仍进入明细收费项（`PriceItems`），单位显示「百万像素」。
- 新增回归测试：来源输入/输出为百万像素时状态保持「一致」，不做 token 价对比，明细保留两条单价。

## 30. 变更记录：上传先预览后落库、极小价格不用指数形式（2026-12-09）

- 折扣单上传改为先调用 `PreviewDiscount`（只读最新快照），成功后才写入折扣；预览失败时
  不再出现「客户端看到错误、折扣却已落库」的半成功状态。
- 前端价格展示对小于 0.0001 的值展开科学计数法为普通小数（`1e-7` → `0.0000001`），
  与 Go 导出的 `'f'` 格式保持一致；补测试覆盖 1e-7 / 1.5e-10。
- pr-agent 其余意见核实为误报或不适用：`Blob.text()` 不消费 Blob、`deal_items` 在 Go 端
  只由折扣计算产生（本地行从不携带）、`MaxBytesReader` 已封顶整个请求体、`source` 参数
  后端已支持、等第二个采购源接入时前端再透传。

## 31. 变更记录：快照写入按任务租约围栏（2026-12-09）

- 评审指出：系统任务 runner 在租约丢失时会取消 handler 的 ctx，但 RunSync 只在 Fetch 阶段
  检查；租约丢失后 Fetch 才结束的慢 worker 仍会写入快照，覆盖掉新 worker 刚发布的价格。
- `ReplacePriceSheetSnapshotsLeased` 在写事务内校验任务租约：任务仍处于 running、locked_by
  是本 runner、锁未过期（任务行在 MySQL/PostgreSQL 上 FOR UPDATE 锁定），任一不满足直接返回
  `ErrSystemTaskLockLost`，事务回滚、不触碰任何行；无 TaskID 时保持原行为。
- `priceSheetSyncHandler` 把 task.TaskID / runnerID 传入 `SyncDeps`；`RunSync` 在本地价目
  加载前也检查一次 ctx，租约已丢时提早退出。
- 三库矩阵（SQLite / MySQL 5.7.44 / PostgreSQL 9.6.24）的 `TestPriceSheetStoreConfiguredDatabases`
  增加两条断言：持有租约可以提交、租约被接管后写入被拒绝且不留行；service 层新增
  `TestRunSyncWritesWhenTaskHoldsItsLease` / `TestRunSyncRejectsWriteAfterLeaseLoss` /
  `TestRunSyncStopsBeforeWriteWhenContextCanceled`。
- 同批 web 修复：`resolveExportRowKeys` 选中项与报价单无交集时返回 null（空数组会触发后端
  「空=全部行」语义、错误导出整份报价单）；补齐 pickDefaultDate 全未来日期 fallback 与
  api.ts 导出 blob/错误信封/上传字段的边界测试。

## 32. 变更记录：第二轮评审修复（2026-12-09）

- quote/export 接口的 JSON body 加 1 MB 字节上限（`http.MaxBytesReader`，分块请求同样受限），
  超限返回专门的「请求体过大」错误。
- `systemTaskLeaseHeld` 的时钟采样移到任务行锁之后：等待其他事务期间租约过期不再能通过检查。
- 前端价格标签/单位翻译：后端（service/pricesheet）输出的中文标签与单位经 `priceLabelText` /
  `priceUnitText` 映射到 i18n key，保留「 - 档位」后缀与未知标识；表单单 tier 条件（如 720P）
  不再隐藏，默认档位（base/default/默认）仍不展示。
- 详情抽屉：`tier.rates` 为 null 时按空数组渲染；本地非 token 计价模型（`token_priced=false` 且
  input/output 为 0，如按次/视频模型）不再显示 Input 0 / Output 0 的假 mismatch；零价 token 模型
  仍正常比较。
- 状态标记（价格不一致/未录入）的 tooltip 触发器加 `tabIndex`，键盘可聚焦。
- 同步轮询：meta 增加 `last_sync.id`、触发接口返回 `id`/`updated_at`；被跟踪任务按 task_id
  匹配，出现不同任务且其自增行 id 大于本次触发的任务时按 `replaced` 结束轮询并提示（id 严格
  有序，同秒创建的任务也能区分；小于等于本次 id 的 meta 视为触发前的陈旧数据，不结束轮询），
  绝不把新任务的结果当成本次任务的结果。
- 折扣单格式弹窗加 `max-h-[85vh]` 内部滚动；zh-TW 补齐 4 个未翻译值，并把「暂时免費」改回
  解析器实际接受的简体字面量 `暂时免费`/`免费`。
- 补页面级回归测试（筛选后分页复位、换日期清空选择、选中导出的 row_keys、上传失败弹格式说明、
  同步轮询按钮状态）与抽屉/表格/标签映射测试。
