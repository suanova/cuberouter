# 素材庫

> 上傳並管理用於影片生成的私域素材（圖像、影片、音頻），在生成請求中透過 `asset://<id>` 引用，由 CubeRouter 完成跨賬號隔離與引用校驗。

素材庫是 CubeRouter 為私域虛擬人像等素材提供的統一入口：使用個人 API 金鑰（或組織管理員已分配組織素材庫的組織 API 金鑰）上傳一次素材，入庫審核通過後即可在支援的影片生成接口中透過 `asset://` 引用，無需自行對接上游控制台，也無需長期維護素材 URL。

- 地址前綴：`https://<base_url>/doubao/api/v3/assets`
- 鑑權方式：`Authorization: Bearer sk-xxxxxxxx`（與其它接口相同的**個人 API 金鑰**；組織 API 金鑰在分配組織素材庫後也可使用，見下方「組織素材庫」）
- 計費：創建素材組、提交/查詢/刪除素材均**不收費**，不生成任務，也不寫消費日誌；後續影片生成請求按所選模型正常計費。
- 歸屬：素材歸屬於**賬號（用戶）**，同一賬號下的多個個人 API 金鑰共享素材與素材組；不同賬號之間互相不可見、不可引用、不可刪除。
- 組織金鑰：可使用組織管理員分配的組織素材庫（私有與共享組織金鑰均按責任成員判定）；未分配任何組織素材庫時調用返回 403 `AccessDenied`。組織金鑰不使用平台全域素材庫，個人金鑰也看不到組織素材庫中的素材。

::: tip 開通條件
個人 API 金鑰按金鑰所屬分組開通素材庫。如果金鑰分組未開通該功能，調用時會返回 403 `AccessDenied`（`asset library is not available for this group`）。請確認金鑰所屬分組，或聯繫管理員開通。組織 API 金鑰不受分組白名單限制，以組織管理員分配為準。
:::

## 組織素材庫

組織可以配置自己的火山方舟素材庫，由組織管理員分配給成員，成員透過**組織 API 金鑰**（私有或共享）使用；個人 API 金鑰仍使用平台全域素材庫，兩類素材互不可見。

**使用前提**

- 組織素材庫的 AK/SK 必須與組織成員影片生成所用的火山方舟賬號一致；`ProjectName` 必須與上游 API Key 可存取的專案一致。
- 不匹配時表現為**素材上傳成功，但影片生成時回報素材不存在**。系統不做自動校驗，請配置前自行核對。

**組織管理員配置與分配**

1. 進入組織詳情頁的「素材庫」tab，點擊「新增素材庫」，填寫庫 ID、AK/SK、ProjectName、Endpoint、Region、QPS（Endpoint、Region、QPS 有預設值）並儲存。庫 ID 建立後不可修改，刪除後不可重複使用。編輯素材庫時，AK/SK 留空表示保留原憑證；若修改 Endpoint，必須同時重新填寫 AK/SK。自訂 Endpoint 必須是公網 https 位址，不允許回環、內網或鏈路本地位址。
2. 在「成員」頁的成員行操作選單中開啟「素材庫」，勾選該成員可用的素材庫（可多選）；不分配或清空即無權限，變更立即生效。
3. 成員使用組織 API 金鑰時，可用庫即責任成員被分配的素材庫：未分配返回 403 `AccessDenied`；分配 1 個庫時可省略 `library_id`；分配多個庫時須在創建素材組或提交素材時顯式傳入 `library_id`（否則 400 `InvalidParameter`）；傳入未分配的庫返回 403 `AccessDenied`，不存在或不屬於本組織的庫返回 404 `AssetLibraryNotFound`。
4. 共享組織 API 金鑰創建的素材組與素材歸責任成員（`responsible_user_id`），其他成員用自己的金鑰不可見、不可引用、不可刪除；成員之間素材仍相互隔離。
5. 組織素材庫下仍有素材時預設不能刪除（409 `asset library still has assets`）；確認後可使用「強制刪除」，庫下素材將無法再存取且無法復原，庫 ID 也無法重複使用。

## 使用流程

1. 直接提交素材（系統會自動使用預設素材組 `user-<user_id>`），或先創建自訂素材組。
2. 提交素材 URL，獲得 `id` 和 `asset_uri`（`asset://<id>`）。
3. 輪詢查詢接口，直到 `status` 為 `active`（可用）或 `failed`（失敗）。
4. 在影片生成請求的媒體字段中填入 `asset://<id>`。
5. 不再使用的素材可以刪除。

## 接口一覽

| 用途 | 方法與路徑 |
| --- | --- |
| 創建素材組 | `POST /doubao/api/v3/assets/groups` |
| 提交素材 | `POST /doubao/api/v3/assets` |
| 查詢素材 | `GET /doubao/api/v3/assets/{id}` |
| 列出素材 | `GET /doubao/api/v3/assets` |
| 刪除素材 | `DELETE /doubao/api/v3/assets/{id}` |

所有接口返回普通 JSON（非 SSE），請求頭：

```http
Authorization: Bearer sk-xxxxxxxx
Content-Type: application/json
```

> **多素材庫說明**：站點可能為你開通了多個素材庫。通常無需傳入 `library_id`，系統會按調用者分組（個人金鑰）或責任成員分配（組織金鑰）自動匹配；如果返回 400 `InvalidParameter` 且提示 `multiple asset libraries match this group; specify library_id`，請向管理員（或組織管理員）確認素材庫 ID 後在創建素材組或提交素材時傳入 `library_id`。

### 1. 創建素材組

將同一用途的素材歸入一個素材組，便於管理。創建組不是必須的：提交素材時不傳 `group_id`，系統會為該賬號自動創建或複用一個名為 `user-<user_id>` 的預設組。

```bash
curl https://<base_url>/doubao/api/v3/assets/groups \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "my_figures"}'
```

請求參數：

| 參數 | 類型 | 必填 | 說明 |
| --- | --- | :---: | --- |
| `name` | string | 是 | 素材組名稱，不超過 64 個字符 |
| `library_id` | string | 否 | 指定素材庫 ID；僅多素材庫場景需要 |

響應：

```json
{
  "id": "group-xxxxxxxx",
  "name": "my_figures",
  "created_at": 1765689600
}
```

保存 `id`，提交素材時作為 `group_id` 使用。

### 2. 提交素材

`POST /doubao/api/v3/assets`

```json
{
  "group_id": "group-xxxxxxxx",
  "url": "https://example.com/portrait.png",
  "asset_type": "image",
  "name": "portrait-01",
  "auth_material": {
    "authorization_url": "https://example.com/authorization.pdf",
    "declarer": "肖像權人姓名或主體",
    "usage_scope": "授權範圍與有效期"
  }
}
```

請求參數：

| 參數 | 類型 | 必填 | 說明 |
| --- | --- | :---: | --- |
| `url` | string | 是 | 素材的公網可訪問 HTTP(S) 地址；不支援 Base64 |
| `asset_type` | string | 是 | 素材類型：`image`、`video`、`audio` |
| `group_id` | string | 否 | 素材組 ID；不傳時使用賬號預設素材組 |
| `name` | string | 否 | 素材名稱，不超過 64 個字符 |
| `library_id` | string | 否 | 指定素材庫 ID；僅多素材庫場景需要 |
| `auth_material` | object | 否 | 授權聲明存證字段，不參與入庫審核 |
| `auth_material.authorization_url` | string | 否 | 授權證明連結 |
| `auth_material.declarer` | string | 否 | 肖像權人或授權主體 |
| `auth_material.usage_scope` | string | 否 | 授權範圍與有效期 |

響應：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "status": "submitted",
  "asset_uri": "asset://asset-20261221000000-xxxxx"
}
```

`id` 即素材 ID，`asset_uri` 可以直接用於後續影片生成請求的媒體 URL 字段。

#### 媒體限制

提交前網關會對 `url` 發起 `HEAD` 預檢：如果能拿到明確的 `Content-Type` / `Content-Length`，會攔截類型不匹配或超限的素材；HEAD 失敗或上游未返回長度時不攔截，交由上游在入庫階段判定。

| `asset_type` | 允許的 Content-Type | 大小上限 |
| --- | --- | --- |
| `image` | `image/jpeg`、`image/png`、`image/webp`、`image/gif`、`image/tiff`、`image/heic`、`image/heif` | 30 MB |
| `video` | `video/mp4`、`video/quicktime` | 200 MB |
| `audio` | `audio/mpeg`、`audio/wav`、`audio/x-wav`、`audio/mp4`、`audio/aac`、`audio/ogg`、`audio/flac` | 15 MB |

- URL 必須能被公網訪問，不能是 `localhost`、內網地址、需要登入的頁面或很快過期的臨時連結；建議先上傳到對象存儲或 CDN。
- 寬高比、時長、幀率、編碼等需要讀取檔案內容的規格不在網關校驗，由上游在入庫失敗時透過 `fail_code` / `fail_reason` 返回。
- 請確保對提交的肖像和素材擁有合法授權；`auth_material` 僅作為授權聲明存證留檔，不參與審核流程，素材侵權或違規責任由提交方承擔。

### 3. 查詢素材

`GET /doubao/api/v3/assets/{id}`

```bash
curl https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

響應：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "status": "active",
  "asset_uri": "asset://asset-20261221000000-xxxxx",
  "asset_type": "image",
  "group_id": "group-xxxxxxxx",
  "fail_code": "",
  "fail_reason": "",
  "created_at": 1765689600,
  "updated_at": 1765689700
}
```

| 字段 | 說明 |
| --- | --- |
| `id` | 素材 ID |
| `status` | 素材狀態，見下表 |
| `asset_uri` | 素材引用句柄，格式為 `asset://<id>` |
| `asset_type` | 素材類型 |
| `group_id` | 所屬素材組 ID |
| `fail_code` | 入庫失敗時的錯誤碼；成功時為空字符串 |
| `fail_reason` | 入庫失敗時的錯誤說明；成功時為空字符串 |
| `created_at` | 創建時間（Unix 秒） |
| `updated_at` | 最近更新時間（Unix 秒） |

狀態說明：

| 狀態 | 含義 |
| --- | --- |
| `submitted` | 已提交 |
| `uploading` | 上游入庫處理中 |
| `active` | 入庫成功，可以在生成請求中引用 |
| `failed` | 入庫失敗（終態），原因見 `fail_code` / `fail_reason` |

`active` 和 `failed` 是終態，不會再變化。素材未到終態前，查詢接口會回源上游刷新狀態；2 秒內的重複查詢直接返回網關快照。建議每 2–5 秒輪詢一次，直到變為終態。

### 4. 列出素材

`GET /doubao/api/v3/assets`

```bash
curl "https://<base_url>/doubao/api/v3/assets?status=active&asset_type=image&max_results=20" \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

查詢參數：

| 參數 | 類型 | 必填 | 說明 |
| --- | --- | :---: | --- |
| `status` | string | 否 | 按狀態篩選：`submitted`、`uploading`、`active`、`failed` |
| `group_id` | string | 否 | 按素材組篩選 |
| `asset_type` | string | 否 | 按素材類型篩選：`image`、`video`、`audio` |
| `library_id` | string | 否 | 限定素材庫；素材庫不存在返回 404 `AssetLibraryNotFound` |
| `max_results` | integer | 否 | 每頁數量，預設 20，上限 100（超過 100 按 100 處理） |
| `next_token` | string | 否 | 上一頁響應返回的 `next_token`，用於繼續翻頁 |

響應：

```json
{
  "total": 37,
  "items": [
    {
      "id": "asset-20261221000000-xxxxx",
      "status": "active",
      "asset_uri": "asset://asset-20261221000000-xxxxx",
      "asset_type": "image",
      "group_id": "group-xxxxxxxx",
      "fail_code": "",
      "fail_reason": "",
      "created_at": 1765689600,
      "updated_at": 1765689700
    }
  ],
  "next_token": "asset-20261221000000-yyyyy"
}
```

- 只返回當前賬號本人且屬於可用素材庫的素材；傳入不存在或非本人的 `group_id` 時返回空列表（`total: 0`、`items: []`），不會報錯。
- `next_token` 為空字符串表示沒有下一頁。下一頁請求帶上 `next_token=<上一頁返回值>` 即可。
- 列表只讀取網關記錄，不會主動回源刷新素材狀態；需要最新狀態請使用單條查詢接口。

### 5. 刪除素材

`DELETE /doubao/api/v3/assets/{id}`

```bash
curl -X DELETE https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

響應：

```json
{
  "id": "asset-20261221000000-xxxxx",
  "deleted": true
}
```

- 僅能刪除自己的素材；不存在、非本人或已刪除統一返回 404 `AssetNotFound`。
- 素材正被生成任務引用時，可能返回 409 `InvalidAction.RunningTaskDeletion`，請等待任務結束後重試。
- 刪除成功後不會再出現在查詢與列表中，且無法恢復。

## 在影片生成中引用素材

素材狀態變為 `active` 後，把 `asset_uri`（即 `asset://<id>`）填入生成請求的媒體 URL 字段即可。

支援引用校驗的影片生成入口：

- `POST /v1/video/generations`
- `POST /v1/videos`（OpenAI 影片兼容）
- `POST /v1/videos/generations/tasks`（Ark 風格）
- `POST /v1/videos/{video_id}/remix`
- `/v1/responses` 中由影片插件創建的任務
- `POST /doubao/api/v3/contents/generations/tasks`（豆包協議）
- `POST /v1/tasks/{key}`（任務插件提交入口）

支援的引用位置：

- `content[].image_url.url`、`content[].video_url.url`、`content[].audio_url.url`
- 頂層 `image`、`images[]`、`input_reference`
- 嵌套在 `metadata` 中的同類媒體字段

引用規則：

- 只能引用**自己的**素材（同一賬號下任意個人 API 金鑰均可；組織 API 金鑰為責任成員本人且所屬庫在分配範圍內的素材）；引用他人素材與引用不存在素材一樣返回 404 `AssetNotFound`。
- 素材必須已處於 `active`，否則返回 400 `AssetNotReady`。
- 調用金鑰必須可以使用該素材所屬素材庫（個人金鑰按分組白名單，組織金鑰按責任成員分配），否則返回 403 `AccessDenied`。
- `asset://` 只能放在媒體 URL 字段；寫在 `prompt` 或文本內容中會返回 400 `AssetReferenceInPrompt`。描述素材時請使用「圖片1」「參考圖」等指代。
- 通過校驗的請求中 `asset://` 會原樣傳給上游，網關不會改寫請求體。

示例：在影片生成中引用已入庫的圖片素材

```bash
curl https://<base_url>/v1/video/generations \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "doubao-seedance-2-5-260628",
    "content": [
      {"type": "text", "text": "鏡頭緩慢推進，人物微笑"},
      {"type": "image_url", "image_url": {"url": "asset://asset-20261221000000-xxxxx"}}
    ]
  }'
```

其他影片模型或端點支援的媒體字段以對應模型文檔為準，填入 `asset://<id>` 的方式相同。

## 錯誤處理

所有錯誤響應均為 OpenAI 風格的四字段結構：

```json
{
  "error": {
    "message": "asset is not active",
    "type": "invalid_request_error",
    "param": "",
    "code": "AssetNotReady"
  }
}
```

| HTTP | `code` | 場景 |
| --- | --- | --- |
| 400 | `InvalidParameter` | 參數不合法：`url` 非 http(s)、`asset_type` 非法、`group_id` 格式錯誤、可用素材庫多於一個且未指定 `library_id`、`name` 超長、`max_results` 非法、請求體不是合法 JSON 等 |
| 400 | `AssetNotReady` | 生成請求引用了尚未 `active` 的素材 |
| 400 | `AssetReferenceInPrompt` | `prompt` 或文本字段中出現 `asset://` |
| 400 | `UnsupportedMedia` | `HEAD` 預檢發現 `Content-Type` 或 `Content-Length` 不符合要求 |
| 401 | `Unauthorized` | 缺少或無效的 API 金鑰 |
| 403 | `AccessDenied` | 個人金鑰分組未開通素材庫、組織金鑰未被分配組織素材庫、個人金鑰存取組織素材庫素材、金鑰受限（IP/分組）或賬號被封禁 |
| 404 | `AssetNotFound` | 素材不存在、非本人或已刪除（三者返回相同響應） |
| 404 | `AssetGroupNotFound` | 素材組不存在或非本人 |
| 404 | `AssetLibraryNotFound` | 顯式指定的 `library_id` 不存在（組織金鑰場景還包含平台庫或其他組織的庫） |
| 409 | `InvalidAction.RunningTaskDeletion` | 素材正被運行中的生成任務引用，無法刪除 |
| 429 | `RateLimitExceeded` | 素材管控面排隊超時，請稍後重試 |
| 500 | `InternalError` | 網關內部錯誤 |
| 502 | `UpstreamUnavailable` | 上游服務不可用、網絡錯誤或素材庫未配置 |

參數校驗類錯誤的 `param` 為出錯字段名（如 `url`、`asset_type`、`group_id`、`name`、`max_results`、`prompt`），其餘為空字符串。

### 入庫失敗碼（`fail_code`）

素材入庫失敗不佔用 HTTP 錯誤碼：查詢接口仍返回 200，`status` 為 `failed`，`fail_code` / `fail_reason` 為上游返回的原始錯誤碼與說明。常見值：

| `fail_code` | 含義 |
| --- | --- |
| `FaceMismatch` | 真人臉部一致性校驗未通過 |
| `ContentRestricted` | 內容安全審核未通過 |
| `DownloadFailed` | 素材 URL 無法下載 |
| `FormatUnsupported` | 格式或規格不支援（寬高比、時長、幀率、編碼等） |
| `TypeMismatch` | 聲明的 `asset_type` 與實際檔案類型不一致 |

未列出的 `fail_code` 原樣透傳，客戶端按字符串處理即可。

## 限流與最佳實踐

- 素材管控面接口按賬號維度限流，並發提交時可能返回 429 `RateLimitExceeded`；請控制並發並對 429/502 做退避重試。
- 查詢接口有約 2 秒的快照節流，高頻輪詢不會等比例放大上游請求；建議輪詢間隔 2–5 秒。
- 提交素材前先檢查 URL 可公網訪問，避免因 `DownloadFailed` 反覆提交。
- 複用已有素材：保存提交接口返回的 `asset_id`，或透過列表接口按 `group_id` / `asset_type` 查詢，避免重複上傳相同素材。
- 刪除前確認沒有運行中的任務引用該素材，避免 409。

## 常見問題

### Q1: 調用素材庫返回 403 `AccessDenied`？

常見原因：

1. 使用的是**組織金鑰**，但責任成員未被組織管理員分配組織素材庫，或組織已停用/成員非 active。請聯繫組織管理員在組織詳情頁「素材庫」配置並分配。
2. 個人金鑰的分組未開通素材庫。請確認分組或聯繫管理員。
3. 金鑰設置了 IP 白名單等限制，或賬號被禁用。

### Q2: 查詢或引用素材返回 404 `AssetNotFound`？

素材不存在、已刪除，或者屬於其他賬號。出於安全考慮，這三種情況返回相同響應，不透露素材是否存在。請確認使用的是自己賬號下提交的素材 ID。

### Q3: 影片生成返回 400 `AssetNotReady`？

素材還沒有入庫完成。請先輪詢 `GET /doubao/api/v3/assets/{id}`，直到 `status` 變為 `active` 再引用；如果 `status` 是 `failed`，請根據 `fail_code` / `fail_reason` 修正素材後重新提交。

### Q4: 提交素材返回 400 `UnsupportedMedia`？

`url` 的響應頭中 `Content-Type` 與 `asset_type` 不匹配，或 `Content-Length` 超過大小上限。請對照「媒體限制」檢查；類型與內容不符時也會在入庫階段返回 `TypeMismatch`。

### Q5: 刪除素材返回 409 `InvalidAction.RunningTaskDeletion`？

該素材正在被生成任務引用。請等待引用它的任務結束後再刪除。

### Q6: 提示需要指定 `library_id`？

站點存在多個可用素材庫，無法按分組自動匹配。請向管理員確認要使用的素材庫 ID，並在創建素材組或提交素材時傳入 `library_id`。

### Q7: 提交時沒有傳 `group_id`，素材在哪裡？

素材會自動歸入當前賬號在該素材庫下的預設素材組（名稱為 `user-<user_id>`），後續提交同理；也可以在提交時傳自訂的 `group_id`。
