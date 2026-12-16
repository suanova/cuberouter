# 从模型价格到扣费与展示：换算全链路

> 面向运营 / 接入 / 研发：你拿到一个模型的官方价格后，它在 CubeRouter 里如何落库、如何扣费、最后如何显示。
> 分模式的配置细节见 `../import-models/model-pricing.md`；固定费率与表达式计费细节见 `fixed-rate.md` / `tiered-expr.md`。

## 0. 一句话版本

管理员在后台用**展示货币（cn 站 = CNY）**录入价格 → 前端在输入边界按站点汇率（当前 7.3）折成 **USD** 落库（按 token 的倍率再 ÷2）→ 请求时后端**只用 USD/倍率算 quota，不乘任何汇率** → 展示与报表再把 quota 折回 USD、再 ×7.3 显示为 CNY。

```
你提供的价格（CNY 刊例价 / USD 官方价）
        │  后台录入，按展示货币（CNY）
        ▼
[前端边界]  CNY ÷ 7.3 → USD
        ▼
[落库]  ModelRatio = USD/1M ÷ 2
        ModelPrice = USD/次
        表达式系数 = USD/1M（或 USD/整单）
        视频表 = USD/s；图像表 = USD/张
        ▼
[请求计费 · 后端]  quota = f(USD 价格 × 用量) × GroupRatio
        ▼
[展示/报表]  USD = quota ÷ 500,000    CNY = USD × 7.3
```

## 1. 三个坐标

| 坐标 | 含义 | 关键常量 / 公式 |
|---|---|---|
| **quota** | 内部记账整数，扣费与日志的实际单位 | `$1 = 500,000 quota`（`common/constants.go: QuotaPerUnit`） |
| **ratio** | 按 token 固定费率的无量纲倍率 | `ModelRatio = 输入美元价($/1M) ÷ 2`；即 **ratio 1 = $2 / 1M tokens**（`setting/ratio_setting/model_ratio.go: USD = 500`） |
| **展示货币** | 后台录入、用户页面、报表显示用的货币 | cn 站 = CNY：`CNY = USD × 站点汇率`（`USDExchangeRate` / `Price`，默认 7.3） |

> `USDExchangeRate`（展示汇率）与 `Price`（充值价）在配置层同值双写，但角色不同：前者用于展示/报表，后者是"1 USD 卖多少 CNY"的支付价。见 `fixed-rate.md §2.3`。

## 2. 录入：各种计费模式的输入 → 落库

后台管理端的所有价格输入都以**展示货币**呈现；前端在保存/加载边界做换算。cn 站（CNY）的换算如下：

| 计费模式 | 你在后台输入 | 落库值（USD 语义） | 换算 |
|---|---|---|---|
| 按 token 固定倍率 | 输入价 CNY/1M，及各 lane 价（输出/缓存/图像/音频） | `ModelRatio` = USD/1M ÷ 2；lane 倍率 = lane 价 ÷ 主价 | 主价 ÷7.3 ÷2；lane 倍率无量纲（汇率约去） |
| 按次 ModelPrice | CNY/次 | `ModelPrice` = USD/次 | ÷7.3 |
| 表达式 tiered_expr | 可视化 lane 输入 CNY/1M | `billing_expr` 文本，系数为 USD 价 | lane 输入 ÷7.3；**直接粘贴的表达式文本必须已经是 USD** |
| 视频按秒 VideoPrice | CNY/秒 | 价格表 USD/s | ÷7.3 |
| 图像按张 ImagePrice | CNY/张 | 价格表 USD/张 | ÷7.3 |
| TTS 按字符（表达式） | 元/字符 | 表达式系数 USD/1M 字符 | 元/字符 × 1e6 ÷ 7.3 |

要点：

- **展示货币不是 CNY 时（USD / TOKENS / CUSTOM），录入边界不乘 7.3**；CUSTOM 用自定义汇率，TOKENS 回落 USD。cn 站实际是 CNY。
- **ratio 家族与汇率无关**：主价在 ÷7.3 折回 USD 后又 ÷2，得到纯倍率；换展示货币不会改变落库倍率。
- **表达式文本永远美元**：可视化编辑器的 lane 输入按展示货币呈现，但生成/保存的表达式字符串是 USD 系数；手工粘贴请直接写美元价。
- **视频/图像价格表已统一为 USD 语义**（视频 2026-09-08 迁移）；界面显示 CNY，保存时 ÷7.3。

代码入口：

- 管理端换算：`web/src/features/system-settings/models/model-pricing-core.ts`（`basePriceToRatio` / `displayPriceToUsd`）、`model-pricing-sheet.tsx`、`tiered-pricing-editor.tsx`、`video-price-editor.tsx`、`image-price-editor.tsx`
- 存储读取：`setting/ratio_setting/model_ratio.go`（`ModelRatio`/`ModelPrice`）、`setting/billing_setting`（表达式）、`setting/ratio_setting/video_price.go`、`image_price.go`

## 3. 存储与模式优先级

一个模型同一时刻只走一种计费模式，判定顺序固定（`relay/helper/price.go` → `ModelPriceHelper` / `relay/relay_task.go`）：

1. `tiered_expr`（`billing_setting.billing_mode` 标记了该模型）
2. 图像按张价目表（`ImagePrice`）
3. 视频按秒价目表（`VideoPrice`，仅 Task）
4. 按次 `ModelPrice`（Task/MJ 的 `ModelPriceHelperPerCall` 在缺失时回落 `GetDefaultModelPriceMap` 内置默认价）
5. 按 token 倍率 `ModelRatio`（默认）
6. 都没有 → 报错"模型价格未配置"（自用模式 / `AcceptUnsetRatioModel` 例外）

所有模式之上再乘 **GroupRatio**（分组倍率；组织上下文用组织分组，用户×模型折扣会折叠进它）。详见 `../import-models/model-pricing.md §0`。

## 4. 请求计费（后端，不乘汇率）

| 模式 | 公式（quota） | 代码 |
|---|---|---|
| 按 token 倍率 | `(未命中缓存输入 + 缓存×CacheRatio + 缓存写入×CreateCacheRatio + 图像×ImageRatio + 输出×CompletionRatio) × ModelRatio × GroupRatio`（音频输入/工具费另加） | `service/text_quota.go` |
| 按次 | `ModelPrice × 500,000 × GroupRatio × otherRatios(n/quality/size)` | `relay/helper/price.go: ModelPriceHelperPerCall` |
| 表达式（token） | `表达式输出(USD) ÷ 1,000,000 × 500,000 × GroupRatio` | `relay/helper/price.go: modelPriceHelperTiered` |
| 表达式（task） | `表达式输出(USD) × 500,000 × GroupRatio` | 同上 / `service/task_billing.go` |
| 视频按秒 | `锚点 USD/s × 秒数 × 分辨率系数 × 错峰系数 × 500,000 × GroupRatio` | `relay/helper/video_price.go` |
| 图像按张 | `锚点 USD/张 × 档位/分辨率系数 × n × 500,000 × GroupRatio` | `relay/helper/price.go` / `image_price.go` |
| 工具调用附加费 | `USD/1K 次 × 次数 ÷ 1000 × GroupRatio × 500,000` | `service/text_quota.go` |

- **计费引擎不读取站点汇率**；quota 只由 USD 价格/倍率和用量算出。
- `USD = quota ÷ 500,000`；预扣（pre-consume）与结算（settle）都走同一套公式，差额多退少补。
- 用户×模型折扣折叠进 GroupRatio；与汇率无关。

## 5. 展示与报表

| 位置 | 换算 |
|---|---|
| 用户余额 / 消耗 / 日志 / 用量 | `quota ÷ 500,000 × 站点汇率`（cn = ×7.3） |
| 定价页单 token 价 | `ModelRatio × 2 × GroupRatio × 用户折扣`（USD/1M），再 `× 7.3` 显示 CNY |
| 定价页按次价 | `ModelPrice × GroupRatio`（USD/次），再 ×7.3 |
| 定价页视频/图像表 | 表内 USD 价 × 7.3 |
| 账单报表 / 报价单 CNY 快照 | `quota ÷ 500,000 × 7.3`；报价单另见 `service/pricesheet/local.go` |
| 充值支付金额 | 按 `Price`（充值汇率）计算；`Price` 与 `USDExchangeRate` 是同一汇率的联动配置（改任一都会同步写两份）。各支付网关可用 `EpayRate` / `AlipayRate` 单独覆盖（未配置/非法回退 `Price`）；CNY 展示模式下金额单位是元，支付金额不乘汇率（见 `controller/topup.go`） |

组织结算汇率（**计划中**：由组织结算汇率栈的后续 PR 引入，合并后可用；设计见 `2026-12-11-organization-settlement-exchange-rate-design.md`）是另一个**展示/结算乘数**：只对 USD 锚定模型把 `×7.3` 换成组织汇率，不进入上表的计费公式，也不改变 quota。

## 6. 完整示例

### 6.1 GLM：国内 CNY 刊例价

官方价：输入 ¥1 / 输出 ¥10（每 1M）。cn 站 7.3。

- 输入：¥1 ÷ 7.3 = **$0.136986/1M** → `ModelRatio = 0.068493`
- 输出：¥10 ÷ 7.3 = **$1.369863/1M** → `CompletionRatio = 10`（lane 价 ÷ 主价）
- 1M 输入：`quota = 1,000,000 × 0.068493 × 1 = 68,493` → `USD = 0.136986` → `CNY = ¥1.00`
- 1M 输出：`quota = 1,000,000 × 0.068493 × 10 = 684,930` → `USD = 1.369860` → `CNY = ¥10.00`

### 6.2 GPT：海外 USD 官方价

官方价：输入 $2 / 输出 $10（每 1M）。cn 站 7.3。

- 输入：`ModelRatio = 2 ÷ 2 = 1.0`；输出 lane 倍率 = 10 ÷ 2 = 5
- 1M 输入：`quota = 1,000,000 × 1.0 = 1,000,000` → `USD = $2.00` → 定价页显示 **¥14.60**
- 1M 输出：`quota = 1,000,000 × 1.0 × 5 = 5,000,000` → `USD = $10.00` → **¥73.00**

> 若该模型在组织上下文按组织汇率 8.0 结算，quota 与平台金额不变，成员结算金额变为 `$2 × 8 = ¥16.00`；参见组织结算汇率设计。

### 6.3 图像按张：¥0.2/张

- `ModelPrice = 0.2 ÷ 7.3 = 0.027397 USD/张`
- `quota = 0.027397 × 500,000 ≈ 13,699` → `USD = 0.027398` → 显示 **¥0.20**

### 6.4 视频按秒：$0.1/s

- 表内锚点 `USD/s = 0.1`；请求 5 秒、分辨率系数 1、非错峰
- `quota = 0.1 × 5 × 500,000 = 250,000` → `USD = $0.50` → 显示 **¥3.65**

### 6.5 TTS 按字符：¥0.00035/字符

- 表达式系数 = `0.00035 × 1,000,000 ÷ 7.3 = 47.9452`（USD/1M 字符）
- 表达式：`tier("默认", p * 47.9452)`；100 字符：
  - 表达式输出 = `47.9452 × 100 = 4,794.52`
  - `quota = 4,794.52 ÷ 1,000,000 × 500,000 = 2,397` → `USD = 0.004794` → 显示 **¥0.035**

## 7. 7.3 出现和消失的地方

**出现：**

- 管理端录入/编辑的 CNY ↔ USD 边界（`model-pricing-core.ts` 等）
- 用户侧展示（余额、消耗、定价、日志）`logger/logger.go`、`web/src/lib/currency.ts`
- 账单报表、报价单 CNY 快照（`controller/billing_report.go`、`service/pricesheet/local.go`）
- 充值支付：`Price`（与 `USDExchangeRate` 联动同步的同一汇率；网关独享汇率是 `EpayRate` / `AlipayRate`）
- `setting/ratio_setting/model_ratio.go` 的 `USD2RMB = 7.3` / `RMB`：只用于少量内置默认倍率的编译期常量，不参与运行时换算

**不出现：**

- 计费公式本身：quota 只由 USD 价格/倍率与用量算出
- 预扣、结算、任务、退款：全程 quota/USD，不乘汇率
- 因此**调整站点汇率不会改任何模型的价格/倍率/quota**，只改所有 CNY 展示、支付与报表数字

## 8. 常见误区

1. **在计费里再乘 7.3**：录入时已经 ÷7.3，展示时再 ×7.3；计费链路再乘就是二次换算。
2. **把 `ModelRatio` 当美元价**：它是 `USD/1M ÷ 2` 的倍率；`ratio 1 = $2/1M`。
3. **表达式文本写成 CNY**：表达式系数必须是 USD；可视化 lane 输入的 CNY 换算只发生在 UI 边界。
4. **分层条件用 `p`**：缓存/图像单独计价会扣小 `p`，阶梯判断要用 `len`。
5. **视频/图像表当 CNY 用**：表内已是 USD，界面只是按展示汇率显示。
6. **以为 `Price` 与 `USDExchangeRate` 可独立配置**：两者是同一汇率的两份联动配置，改任一都会同步落库并更新两份内存值；需要网关独立汇率时用 `EpayRate` / `AlipayRate`。CNY 展示模式下充值金额单位是元，支付金额不乘汇率（`controller/topup.go`）。
7. **把 GroupRatio 当汇率**：它是分组倍率/折扣，不改 USD→CNY 的换算。
8. **只看定价页核对扣费**：定价页有汇率换算；核对实扣看消费日志的 quota（`USD = quota ÷ 500,000`）。

## 9. 接入后的核对清单

1. 落库值符合预期：`GET /api/option/` 看 `ModelRatio` / `ModelPrice` / `billing_setting.*` / `VideoPrice` / `ImagePrice`（或对应 REST 回读）。
2. 发一笔真实请求，取消费日志的 `quota`，手算 `USD = quota ÷ 500,000` 与 `CNY = USD × 7.3`，与定价页/日志显示对照。
3. 按 token 模型核对输入/输出/缓存 lane 的倍率；表达式模型核对 `matched_tier` 与系数；视频/图像模型核对秒数/张数/档位系数。
4. 组织上下文（组织结算汇率的后续栈 PR 合并后）：确认平台金额（站点汇率）与组织结算金额（若配置了组织汇率）分别符合预期。

## 10. 参考

- `fixed-rate.md`：按 token 固定费率的公式、配置项与示例
- `tiered-expr.md`：表达式/分时/阶梯计费
- `preconsume.md`：预扣与结算
- `logs-and-reconciliation.md`：消费日志与对账
- `user-model-discount.md`：用户×模型折扣
- `../import-models/model-pricing.md`：接入新模型的模式选型与配置速查
- `../superpowers/specs/2026-09-08-model-pricing-currency-design.md`：管理端定价界面的货币换算设计
- `../superpowers/specs/2026-12-11-organization-settlement-exchange-rate-design.md`：组织结算汇率（展示/结算乘数，不进入计费）
