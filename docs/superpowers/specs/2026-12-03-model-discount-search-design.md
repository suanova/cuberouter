# 模型折扣编辑器：模型选择支持搜索

- 日期：2026-12-03
- 相关：[2026-10-14-user-model-discount-design.md](2026-10-14-user-model-discount-design.md)

## 1. 背景与意图

「更新用户」抽屉的「模型折扣」区块使用 `ModelDiscountEditor`（自由模式，
`web/src/features/users/components/model-discount-editor.tsx`）。行内模型选择器和
「Add model discount」新行都是一个 Base UI `Select`，选项为该用户可用模型全集
（`getUserEnabledModels`）。站点模型达到几十上百个时，只能滚动查找，难以定位目标模型。

本次为这两个选择器增加「输入即过滤」的搜索能力。

## 2. 目标 / 非目标 / 反目标

### 目标

1. 行内模型选择器与新增行选择器都支持搜索：点击/聚焦展开，输入关键字过滤
   （不区分大小写、包含匹配），↑/↓ + Enter 选择，ESC 关闭。
2. 复用 `@/components/ui/combobox` 的 Base UI Combobox 原语，不新增依赖。
3. 关闭时未选择任何项则输入框回到当前模型（Base UI 单选行为），不误触发重命名/写入。

### 非目标

- 不改组织成员模型设置弹窗的锁定模式（没有选择器，不受影响）。
- 不加「已配置折扣行」的过滤框（已确认只要下拉内搜索）。
- 不改折扣存储格式、保存流程、后端接口。

### 反目标

- 不改变行布局：选择器 flex-1 + 百分比输入 w-24 + 删除按钮，高度 h-8 对齐。
- 不改变「新增行只在选中模型后才写入」的既有语义。
- 不引入键盘/焦点可达性回退。

## 3. 方案与裁决

- **方案 A（选定）：Base UI Combobox 单选。** 仓库已有
  `web/src/components/ui/combobox.tsx`（Base UI 原语），`MultiSelect` 已在组织邀请/令牌
  里用它选模型；单选形态由输入框本身承担搜索，ARIA、键盘、过滤均由 Base UI 提供。
  默认过滤为 `Intl.Collator` 的 contains（大小写不敏感）。
- **方案 B（弃用）：legacy `Combobox`（options 版）。** 集成最省事
  （`combobox-input.tsx` 一个 `options` prop），但它是手写实现（内部命名
  `LegacyComboboxInput`），键盘/焦点/ARIA 语义自维护，不适合新代码继续扩散。
- **方案 C（否决）：把搜索输入塞进 `SelectContent`。** Base UI Select 的 typeahead 与
  焦点管理冲突，需绕开框架行为，脆弱。

## 4. 实现要点（已定）

- 自由模式的两个使用点（既有行选择器、新增行选择器）替换为 Base UI Combobox 的
  「触发器 + 弹层内搜索框」形态：`Combobox`（root：`items=options`、`value`、
  `onValueChange`、`disabled`、`autoHighlight`）+
  `ComboboxTrigger`（维持原 Select 触发器的外观与 `h-8` 高度，内含
  `ComboboxValue`，空值 `placeholder=t('Select a model')`、`aria-invalid`）+
  `ComboboxContent` 内的 `ComboboxInput`（搜索框，`showTrigger={false}`、
  `placeholder=t('Search models...')`）+ `ComboboxList` / `ComboboxItem` /
  `ComboboxEmpty`（`t('No models matched your search.')`）。
  搜索框放在弹层内是有意的：Base UI 在关闭时清空弹层输入框，每次打开都是空白可直接
  输入；触发器继续显示当前模型，不出现「在模型名后面追加输入」的过滤问题。
- 行内：`onValueChange` → `handleModelChange(model, next)`；新增行：→
  `handleNewRowModel(next)`。两处忽略 `null`。
- 行内输入框显示当前模型名；新增行未选时显示占位文案，`aria-invalid` 维持
  「Model name is required」错误态。
- 行布局与高度：`ComboboxInput` 的 InputGroup 高度同为 `h-8`，外层
  `flex-1 min-w-0`；百分比输入 `w-24`、删除按钮不变。
- i18n：`Search models...` 与 `No models matched your search.` 三个语言文件
  （en / zh / zh-TW）里已存在，直接复用；仅新增 `Select a model` 一个 key 写入
  三个 locale。
- 测试：更新 `web/src/features/users/components/__tests__/model-discount-editor.test.tsx`：
  - 既有内容断言由 `toHaveTextContent` 改为 `toHaveValue`（选择器变为输入框）；
  - 输入关键字后选项被过滤，点击过滤后的选项完成重命名/新增；
  - 新增行未选模型时仍显示「Model name is required」且不写入；
  - 禁用态：输入框禁用。
- 验证：`bun run typecheck`、涉及文件 lint、受影响测试文件。

## 5. 留给实现者

- Combobox 弹层在 Sheet（抽屉）内的视觉细节（宽度跟随触发器 `--anchor-width`、
  z-index 与 Sheet 层叠）。
- 过滤匹配范围：本场景 label 与 value 是同一字符串，无可调项；如后续出现
  label≠value 的模型选项再议。
