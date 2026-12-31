# Asset Library

> Upload and manage private assets (images, videos, and audio) for video generation, reference them with `asset://<id>`, and let CubeRouter handle cross-account isolation and reference validation.

The asset library is CubeRouter's unified entry point for private assets such as virtual-human portraits. Upload an asset once with your personal API key (or an organization API key once your organization administrator assigns you an organization asset library); once ingestion and review succeed, reference it with `asset://` in supported video generation endpoints—no need to integrate with the upstream console directly or maintain asset URLs long-term.

- Base path: `https://<base_url>/doubao/api/v3/assets`
- Authentication: `Authorization: Bearer sk-xxxxxxxx` (the same **personal API key** used by other endpoints; organization API keys also work once an organization asset library is assigned—see "Organization asset libraries" below)
- Billing: creating asset groups and submitting/querying/deleting assets are **free**, do not create tasks, and do not write usage logs; subsequent video generation requests are billed by the selected model as usual.
- Ownership: assets belong to the **account (user)**. Multiple personal API keys under the same account share assets and asset groups; different accounts cannot see, reference, or delete each other's assets.
- Organization keys: work with the organization asset libraries assigned by the organization administrator (both private and shared organization keys are evaluated by the responsible member). Calling with an organization key that has no assigned library returns 403 `AccessDenied`. Organization keys do not use platform global asset libraries, and personal keys cannot see assets in organization asset libraries.

::: tip Eligibility
Personal API keys are enabled per key group. If your key's group does not have this feature enabled, calling it returns 403 `AccessDenied` (`asset library is not available for this group`). Check the key's group or contact an administrator to enable it. Organization API keys are not restricted by the group allowlist; their access is determined by the organization administrator's assignment.
:::

## Organization asset libraries

Organizations can configure their own Volcengine Ark asset libraries. An organization administrator assigns them to members, and members use **organization API keys** (private or shared). Personal API keys keep using platform global asset libraries; the two namespaces cannot see each other's assets.

**Prerequisites**

- The organization library's Access Key and Secret Key must belong to the same Volcengine Ark account that organization members use for video generation; `ProjectName` must match a project the upstream API key can access.
- On a mismatch, **uploads still succeed, but video generation reports that the asset does not exist**. The system does not validate this automatically; verify before saving.

**Organization administrator setup and assignment**

1. Open the organization detail page's "Asset Libraries" tab, click "Add asset library", fill in the library ID, AK/SK, ProjectName, Endpoint, Region, and QPS (Endpoint, Region, and QPS have defaults), and save. The library ID cannot be changed after creation and cannot be reused after deletion. When editing a library, leave AK/SK blank to keep the stored credentials; changing Endpoint requires re-entering both AK/SK. A custom Endpoint must be a public https address; loopback, private, and link-local addresses are not allowed.
2. On the "Members" page, open the row actions menu for a member and choose "Asset Libraries" to check the libraries that member may use (multiple selections allowed). No assignment or clearing the selection revokes all access; changes take effect immediately.
3. When a member calls the asset library with an organization API key, the available libraries are those assigned to the responsible member. With no library assigned, calls return 403 `AccessDenied`. With one library assigned, `library_id` may be omitted. With multiple libraries assigned, pass `library_id` explicitly when creating an asset group or submitting an asset (otherwise 400 `InvalidParameter`). Passing an unassigned library returns 403 `AccessDenied`; passing a library that does not exist or belongs to another organization returns 404 `AssetLibraryNotFound`.
4. Asset groups and assets created with a shared organization API key belong to the responsible member (`responsible_user_id`). Other members cannot see, reference, or delete them with their own keys; member isolation still applies.
5. A library that still has assets cannot be deleted by default (409 `asset library still has assets`). After confirmation, "Force delete" can be used: assets under the library become unreachable and cannot be restored, and the library ID cannot be reused.

## Workflow

1. Optionally create an asset group; if you submit without a group, the system automatically uses the default group `user-<user_id>`.
2. Submit an asset URL and get `id` and `asset_uri` (`asset://<id>`).
3. Poll the query endpoint until `status` is `active` (ready) or `failed`.
4. Put `asset://<id>` in the media URL field of a video generation request.
5. Delete assets you no longer need.

## Endpoints

| Purpose | Method and path |
| --- | --- |
| Create asset group | `POST /doubao/api/v3/assets/groups` |
| Submit asset | `POST /doubao/api/v3/assets` |
| Get asset | `GET /doubao/api/v3/assets/{id}` |
| List assets | `GET /doubao/api/v3/assets` |
| Delete asset | `DELETE /doubao/api/v3/assets/{id}` |

All endpoints return regular JSON (not SSE). Request headers:

```http
Authorization: Bearer sk-xxxxxxxx
Content-Type: application/json
```

> **Multiple asset libraries**: your site may enable multiple asset libraries. Usually you do not need to pass `library_id`; the library is selected automatically from the caller's group (personal keys) or the responsible member's assignment (organization keys). If you receive 400 `InvalidParameter` with `multiple asset libraries match this group; specify library_id`, ask your administrator (or organization administrator) for the library ID and pass `library_id` when creating an asset group or submitting an asset.

### 1. Create an asset group

Group assets by purpose for easier management. Creating a group is optional: if you submit an asset without `group_id`, the system automatically creates or reuses a default group named `user-<user_id>` for your account.

```bash
curl https://<base_url>/doubao/api/v3/assets/groups \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "my_figures"}'
```

Request parameters:

| Parameter | Type | Required | Description |
| --- | --- | :---: | --- |
| `name` | string | Yes | Asset group name, at most 64 characters |
| `library_id` | string | No | Asset library ID; only needed with multiple libraries |

Response:

```json
{
  "id": "group-xxxxxxxx",
  "name": "my_figures",
  "created_at": 1765689600
}
```

Save `id` and pass it as `group_id` when submitting assets.

### 2. Submit an asset

`POST /doubao/api/v3/assets`

```json
{
  "group_id": "group-xxxxxxxx",
  "url": "https://example.com/portrait.png",
  "asset_type": "image",
  "name": "portrait-01",
  "auth_material": {
    "authorization_url": "https://example.com/authorization.pdf",
    "declarer": "Portrait owner or authorized entity",
    "usage_scope": "Authorized scope and validity period"
  }
}
```

Request parameters:

| Parameter | Type | Required | Description |
| --- | --- | :---: | --- |
| `url` | string | Yes | Publicly reachable HTTP(S) URL of the asset; Base64 is not supported |
| `asset_type` | string | Yes | Asset type: `image`, `video`, or `audio` |
| `group_id` | string | No | Asset group ID; omit to use the account's default asset group |
| `name` | string | No | Asset name, at most 64 characters |
| `library_id` | string | No | Asset library ID; only needed with multiple libraries |
| `auth_material` | object | No | Authorization record fields; not part of ingestion review |
| `auth_material.authorization_url` | string | No | Authorization document URL |
| `auth_material.declarer` | string | No | Portrait owner or authorized entity |
| `auth_material.usage_scope` | string | No | Authorized scope and validity period |

Response:

```json
{
  "id": "asset-20261221000000-xxxxx",
  "status": "submitted",
  "asset_uri": "asset://asset-20261221000000-xxxxx"
}
```

`id` is the asset ID, and `asset_uri` can be used directly in the media URL field of subsequent video generation requests.

#### Media limits

Before submission, the gateway sends a `HEAD` preflight request to `url`. If explicit `Content-Type` / `Content-Length` values are returned, mismatched types or oversized files are rejected; if the HEAD request fails or the upstream does not return a length, the gateway leaves the check to upstream during ingestion.

| `asset_type` | Allowed Content-Type | Size limit |
| --- | --- | --- |
| `image` | `image/jpeg`, `image/png`, `image/webp`, `image/gif`, `image/tiff`, `image/heic`, `image/heif` | 30 MB |
| `video` | `video/mp4`, `video/quicktime` | 200 MB |
| `audio` | `audio/mpeg`, `audio/wav`, `audio/x-wav`, `audio/mp4`, `audio/aac`, `audio/ogg`, `audio/flac` | 15 MB |

- The URL must be publicly accessible. It cannot be `localhost`, an internal address, a page requiring login, or a short-lived signed URL; upload the file to object storage or a CDN first.
- Specifications that require reading file content (aspect ratio, duration, frame rate, codec) are not checked by the gateway; upstream reports failures through `fail_code` / `fail_reason`.
- Make sure you have legal authorization for any portrait or material you submit. `auth_material` is kept only as an authorization declaration record and is not part of the review process; the submitter is responsible for infringing or prohibited content.

### 3. Get an asset

`GET /doubao/api/v3/assets/{id}`

```bash
curl https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

Response:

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

| Field | Description |
| --- | --- |
| `id` | Asset ID |
| `status` | Asset status, see the table below |
| `asset_uri` | Asset reference handle in the form `asset://<id>` |
| `asset_type` | Asset type |
| `group_id` | Asset group ID |
| `fail_code` | Error code when ingestion failed; empty string on success |
| `fail_reason` | Error message when ingestion failed; empty string on success |
| `created_at` | Creation time (Unix seconds) |
| `updated_at` | Last update time (Unix seconds) |

Status values:

| Status | Meaning |
| --- | --- |
| `submitted` | Submitted |
| `uploading` | Upstream ingestion in progress |
| `active` | Ingestion succeeded; can be referenced in generation requests |
| `failed` | Ingestion failed (terminal); see `fail_code` / `fail_reason` |

`active` and `failed` are terminal and will not change. While an asset is not terminal, the query endpoint refreshes its status from upstream; repeated queries within 2 seconds return the gateway snapshot. Poll every 2–5 seconds until the status becomes terminal.

### 4. List assets

`GET /doubao/api/v3/assets`

```bash
curl "https://<base_url>/doubao/api/v3/assets?status=active&asset_type=image&max_results=20" \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

Query parameters:

| Parameter | Type | Required | Description |
| --- | --- | :---: | --- |
| `status` | string | No | Filter by status: `submitted`, `uploading`, `active`, `failed` |
| `group_id` | string | No | Filter by asset group |
| `asset_type` | string | No | Filter by asset type: `image`, `video`, `audio` |
| `library_id` | string | No | Restrict to one asset library; returns 404 `AssetLibraryNotFound` if it does not exist |
| `max_results` | integer | No | Page size, default 20, maximum 100 (values above 100 are treated as 100) |
| `next_token` | string | No | The `next_token` from the previous page response, for pagination |

Response:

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

- Only returns assets owned by the current account and belonging to an available asset library. If `group_id` does not exist or belongs to another account, an empty list is returned (`total: 0`, `items: []`) without an error.
- An empty `next_token` means there is no next page. Pass `next_token=<previous value>` to fetch the next page.
- The list reads gateway records only and does not refresh status from upstream; use the single-asset query endpoint when you need the latest status.

### 5. Delete an asset

`DELETE /doubao/api/v3/assets/{id}`

```bash
curl -X DELETE https://<base_url>/doubao/api/v3/assets/asset-20261221000000-xxxxx \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY"
```

Response:

```json
{
  "id": "asset-20261221000000-xxxxx",
  "deleted": true
}
```

- You can only delete your own assets. Non-existent assets, assets owned by others, and already deleted assets all return 404 `AssetNotFound`.
- If the asset is referenced by a generation task, deletion may return 409 `InvalidAction.RunningTaskDeletion`; retry after the task finishes.
- Once deleted, the asset no longer appears in queries or lists and cannot be restored.

## Referencing assets in video generation

Once an asset's status is `active`, put its `asset_uri` (that is, `asset://<id>`) in the media URL field of a generation request.

Video generation endpoints with reference validation:

- `POST /v1/video/generations`
- `POST /v1/videos` (OpenAI video compatible)
- `POST /v1/videos/generations/tasks` (Ark style)
- `POST /v1/videos/{video_id}/remix`
- Tasks created by video plugins under `/v1/responses`
- `POST /doubao/api/v3/contents/generations/tasks` (Doubao protocol)
- `POST /v1/tasks/{key}` (task plugin submission endpoint)

Supported reference positions:

- `content[].image_url.url`, `content[].video_url.url`, `content[].audio_url.url`
- Top-level `image`, `images[]`, `input_reference`
- The same media fields nested inside `metadata`

Reference rules:

- You can only reference **your own** assets (any personal API key under the same account works; for an organization API key, the asset must belong to the responsible member and its library must be in that member's assignment). Referencing another account's asset returns 404 `AssetNotFound`, the same as a nonexistent asset.
- The asset must already be `active`; otherwise 400 `AssetNotReady` is returned.
- The calling key must be allowed to use the asset's asset library (personal keys by group allowlist, organization keys by responsible-member assignment); otherwise 403 `AccessDenied` is returned.
- `asset://` is only allowed in media URL fields; if it appears in `prompt` or text content, 400 `AssetReferenceInPrompt` is returned. Refer to assets as "image 1" or "reference image" in prompting.
- For requests that pass validation, `asset://` is forwarded to upstream unchanged; the gateway does not rewrite the request body.

Example: referencing an ingested image asset in video generation

```bash
curl https://<base_url>/v1/video/generations \
  -H "Authorization: Bearer $CUBEROUTER_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "doubao-seedance-2-5-260628",
    "content": [
      {"type": "text", "text": "Slow camera push-in, the character smiles"},
      {"type": "image_url", "image_url": {"url": "asset://asset-20261221000000-xxxxx"}}
    ]
  }'
```

Supported media fields for other video models or endpoints are documented per model; the way to pass `asset://<id>` is the same.

## Error handling

All errors use the OpenAI-style four-field structure:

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

| HTTP | `code` | Scenario |
| --- | --- | --- |
| 400 | `InvalidParameter` | Invalid parameters: `url` is not http(s), invalid `asset_type`, malformed `group_id`, more than one available asset library without `library_id`, `name` too long, invalid `max_results`, malformed JSON, etc. |
| 400 | `AssetNotReady` | Generation request references an asset that is not `active` yet |
| 400 | `AssetReferenceInPrompt` | `asset://` appears in `prompt` or text fields |
| 400 | `UnsupportedMedia` | `HEAD` preflight found a disallowed `Content-Type` or `Content-Length` |
| 401 | `Unauthorized` | Missing or invalid API key |
| 403 | `AccessDenied` | Personal key group has no access to the asset library, organization key has no assigned organization asset library, personal key accesses an organization asset library asset, key restrictions (IP/group), or user banned |
| 404 | `AssetNotFound` | Asset does not exist, belongs to another account, or was deleted (same response for all three) |
| 404 | `AssetGroupNotFound` | Asset group does not exist or belongs to another account |
| 404 | `AssetLibraryNotFound` | Explicit `library_id` does not exist (for organization keys this also covers platform libraries and other organizations' libraries) |
| 409 | `InvalidAction.RunningTaskDeletion` | Asset is referenced by a running generation task and cannot be deleted |
| 429 | `RateLimitExceeded` | Asset control-plane queue timed out; retry later |
| 500 | `InternalError` | Gateway internal error |
| 502 | `UpstreamUnavailable` | Upstream unavailable, network error, or asset library not configured |

For validation errors, `param` is the offending field name (for example `url`, `asset_type`, `group_id`, `name`, `max_results`, `prompt`); otherwise it is an empty string.

### Ingestion failure codes (`fail_code`)

Ingestion failures do not change the HTTP status: the query endpoint still returns 200, with `status` set to `failed` and `fail_code` / `fail_reason` carrying the upstream error code and message. Common values:

| `fail_code` | Meaning |
| --- | --- |
| `FaceMismatch` | Real-person face consistency check failed |
| `ContentRestricted` | Content safety review failed |
| `DownloadFailed` | The asset URL could not be downloaded |
| `FormatUnsupported` | Unsupported format or specification (aspect ratio, duration, frame rate, codec, etc.) |
| `TypeMismatch` | Declared `asset_type` does not match the actual file type |

Unlisted `fail_code` values are passed through as-is; treat them as strings.

## Rate limits and best practices

- Asset control-plane endpoints are rate-limited per account. Concurrent submissions may return 429 `RateLimitExceeded`; limit concurrency and retry 429/502 with backoff.
- The query endpoint has roughly 2-second snapshot throttling, so frequent polling does not multiply upstream requests; a 2–5 second polling interval is recommended.
- Check that the URL is publicly accessible before submitting to avoid repeated `DownloadFailed` failures.
- Reuse existing assets: store the `asset_id` returned on submission, or list assets by `group_id` / `asset_type` instead of uploading duplicates.
- Before deleting, make sure no running task references the asset to avoid 409.

## FAQ

### Q1: Why does the asset library return 403 `AccessDenied`?

Common causes:

1. You are using an **organization key**, but the responsible member has no organization asset library assigned, or the organization is disabled / the member is not active. Ask your organization administrator to configure and assign libraries on the organization page's "Asset Libraries" and member settings.
2. Your personal key's group does not have the asset library enabled. Check the group or contact an administrator.
3. The key has restrictions such as an IP allowlist, or the account is disabled.

### Q2: Why does querying or referencing an asset return 404 `AssetNotFound`?

The asset does not exist, was deleted, or belongs to another account. For security, all three cases return the same response without revealing whether the asset exists. Confirm that you are using an asset ID submitted under your own account.

### Q3: Why does video generation return 400 `AssetNotReady`?

The asset has not finished ingestion. Poll `GET /doubao/api/v3/assets/{id}` until `status` becomes `active` before referencing it. If `status` is `failed`, fix the asset according to `fail_code` / `fail_reason` and submit it again.

### Q4: Why does submitting an asset return 400 `UnsupportedMedia`?

The `Content-Type` in the `url` response header does not match `asset_type`, or `Content-Length` exceeds the size limit. Check the media limits above; a type/content mismatch will also return `TypeMismatch` during ingestion.

### Q5: Why does deleting an asset return 409 `InvalidAction.RunningTaskDeletion`?

The asset is still referenced by a generation task. Wait for the task to finish before deleting it.

### Q6: When do I need to specify `library_id`?

When the site has multiple available asset libraries and the system cannot match one automatically from your group. Ask your administrator for the asset library ID and pass `library_id` when creating an asset group or submitting an asset.

### Q7: Where does an asset go if I do not pass `group_id`?

It is automatically placed in the current account's default asset group for that asset library (named `user-<user_id>`), and later submissions do the same. You can also pass a custom `group_id` when submitting.
