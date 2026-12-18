# 素材库分组访问限制（设计）

日期：2026-12-18
状态：待确认
涉及：`setting/asset.go`、`service/asset.go`、`middleware/asset_guard.go`、`router/asset-router.go`、测试与 `docs/asset-library-api.md`

## 背景与目标

素材渠道由 `AssetProviderChannels.ark.channel_id` 指定，可能来自特定供应商/分组（例如 yiguang 的 Key）。当前素材管理接口与 `asset://` 引用守卫只做 TokenAuth 与归属校验，不检查调用者分组，任何分组的个人 Key 都能使用这套素材库。

目标：素材库与指定渠道的分组保持一致——只有命中允许分组的调用者才能管理素材，并在生成请求中引用 `asset://`。

## 方案（已选 C：配置优先，默认继承渠道分组）

- 在 `setting.AssetProviderChannel` 增加可选字段 `groups []string`（JSON `"groups"`），写入前 trim、去空、去重。
- 允许分组解析 `ResolveAssetAccessGroups`：
  1. `ark.groups` 非空 → 使用配置的分组列表；
  2. 否则读取 `channel_id` 对应渠道的 `Group`（`channel.GetGroups()`，支持逗号分隔多个分组）。
- 调用者分组取上下文中的 `using_group`（Token pin 分组或账户/组织上下文分组，与渠道选择口径一致）；未设置时回退 `user_group`。
- `using_group == "auto"` 时用 `service.GetRequestAutoGroups(c, userGroup)` 展开，命中任一允许分组即通过。
- 允许分组无法解析（provider 未配置或渠道不存在）：素材管理接口不新增分组拒绝（沿用现有行为，需要上游的接口自然返回 502）；引用守卫记录告警并跳过分组门槛，仍执行归属/状态校验。
- 受限响应：403 `AccessDenied` / `permission_error`，`param` 为空，沿用四字段素材错误契约。

## 生效范围

- 素材管理路由 `/doubao/api/v3/assets*`：在 `AssetPersonalScopeOnly()` 之后新增分组校验，作用于建组/提交/查询/列表/删除全部接口。
- `AssetReferenceGuard`：提取到 `refs` 非空时先做组织 Key 拒绝与分组校验，再做归属/状态查询；无 `asset://` 引用的请求不受影响。
- 组织 Key 仍按现有 `AssetPersonalScopeOnly` / 守卫规则拒绝（是否支持组织 Key 的素材归属另行确认，不在本设计内）。

## 非目标

- 不改管理页面 UI；`AssetProviderChannels` 仍通过 admin option API 配置（新增 `groups` 字段同现有 JSON）。
- 不改组织 Key 的素材归属模型。
- 不改素材渠道的推理路由或模型分组逻辑。

## 兼容性

- 未配置 `groups` 时继承资产渠道 `Group`；渠道默认分组 `default` 与现有测试/默认用户一致。
- 已有素材不迁移；分组变更后按实时解析结果生效。

## 测试

- `setting`：`groups` JSON 解析与归一化、缺省回退渠道分组。
- `middleware`：守卫在允许分组放行、非允许分组 403、无 `asset://` 请求放行、`auto` 分组展开。
- `router`：素材管理五接口按显式 `groups` 与渠道 `Group` 回退分别校验；非允许分组 403 且不调用 Ark；既有归属隔离测试保持通过。
