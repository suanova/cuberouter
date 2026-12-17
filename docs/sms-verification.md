# 短信验证（算丰云 USMS）

注册与手机号绑定支持短信验证码。短信与邮箱验证可以同时开启，注册时任选其一；两个都开启时注册页默认选中手机号。

> 开关默认仍是关闭：`SmsVerificationEnabled=false`。这是部署侧的安全默认——没有 USMS 凭据时打开只会让发码请求报错。配好下面的凭据后把它置 `true`，产品默认通道就是手机号。

## 开关与配置

配置项走 OptionMap：后台「系统设置 → 认证 → 短信验证」表单里直接填，保存后写入 `options` 表，下一次发码即生效，不需要重启；也可以用管理员接口写入。没有新增环境变量。

| 键 | 默认 | 说明 |
|---|---|---|
| `SmsVerificationEnabled` | `false` | 短信验证总开关 |
| `SmsDebugMode` | `false` | 只打日志不调用网关；生产环境必须为 `false` |
| `UsmsEndpoint` | 空 | 留空即用 SDK 内置网关（`api.ucloud.cn`）。**不要**填品牌域名 `api.usuanova.com`：域名解析到同一 IP，但网关按 Host 分区，那个分区不认识这个账号（RetCode 172） |
| `UsmsPublicKey` / `UsmsPrivateKey` | 空 | 算丰云 AccessKey ID / Secret |
| `UsmsProjectId` | 空 | 项目 ID（国际短信可留空） |
| `UsmsTemplateId` | 空 | 已审核通过的消息模板 ID |
| `UsmsSigContent` | 空 | 已审核通过的短信签名；国际号码可留空 |
| `UsmsTemplateParams` | `{code}` | 模板变量，按模板顺序逗号分隔。`{code}` 是验证码，`{minutes}` 是有效分钟数；数量必须与模板一致 |
| `UsmsTimeoutSeconds` | `8` | 单次请求超时 |

写入方式：

```bash
curl -X PUT $BASE/api/option -H 'Content-Type: application/json' \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -d '{"key":"SmsVerificationEnabled","value":"true"}'
```

## 接入前必须确认

1. **模板变量是位置参数**：按 `UsmsTemplateParams` 的顺序发送，`{code}` 取值验证码、`{minutes}` 取 `VerificationValidMinutes`。数量与顺序都必须和审核通过的模板一致：多传一个参数会被判 `18003`，顺序错了用户收到的内容就错位。
2. **签名**：国内号码必填；国际可空。
3. **SDK**：走 `github.com/ucloud/ucloud-sdk-go` 的 `services/usms` 客户端，签名由 SDK 生成。此前手写的「排序拼接 + 私钥 + SHA1」在密钥不是经典 32 位 hex 时被网关判 `Signature VerifyAC Error`（171），不要再改回自实现。
4. **号码格式**：网关要 `(86)13812345678`，库里存的是 E.164 `+86...`，发送前由 `GatewayPhone` 转换。带 `+` 会被判 `18014`。
5. **配置值会被 `TrimSpace`**：从控制台复制时带上的换行会让签名差一个字节，症状同样是 171。

## 接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/verification/sms?phone=...&turnstile=...` | 发送注册验证码；与邮箱共用 30 秒限流与 Turnstile 校验 |
| POST | `/api/oauth/phone/bind` | 已登录用户凭验证码绑定手机号，body `{phone, code}` |

注册接口新增可选字段 `verification_channel`（`email` / `sms`）。未传时：只填手机号则按短信处理，其余沿用邮箱，老客户端行为不变。

## 后台页面

路径：系统设置 → 认证 → 短信验证（`/system-settings/auth/sms`）。表单字段与上面的 OptionMap 键一一对应，含总开关、调试模式、Endpoint、PublicKey、PrivateKey、ProjectId、TemplateId、签名、模板变量、超时。私钥输入框为密码类型，保存后不回显明文提示。

## 行为变化（重要）

- 号码统一存 E.164（`+86...`），`138...`、`(86)...`、`0086...` 归一化到同一形式。
- **只有通过短信验证码的号码才会写 `phone_verified_at`**；未验证号码仅在「邮箱与短信都关闭」的旧配置下作为资料保存。
- 「填写手机号」类奖励（`CampaignTypePhoneFilled`）现在以 `phone_verified_at > 0` 为条件触发。此前只要 `phone` 非空就发奖励，而个人资料接口允许任意写入号码，等于可以一个人反复领奖。
- 短信开启后，个人资料的 `PUT /api/user/self` 不再接受手机号修改，绑定必须走 `/api/oauth/phone/bind`；管理员改号会清零 `phone_verified_at`。
