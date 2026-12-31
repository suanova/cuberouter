package constant

type ContextKey string

const (
	ContextKeyTokenCountMeta  ContextKey = "token_count_meta"
	ContextKeyPromptTokens    ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens ContextKey = "estimated_tokens"
	// 当前请求的 token 估算构成分解（请求作用域，由 CountRequestToken 写入）
	ContextKeyTokenEstimateBreakdown ContextKey = "token_estimate_breakdown"

	// ContextKeyUpstreamAttempted marks that an outbound upstream HTTP request
	// was actually attempted for this request. Final failures only write a
	// type=8 usage failure log when the marker is set.
	ContextKeyUpstreamAttempted ContextKey = "upstream_attempted"
	// Per-attempt dispatch evidence, independent of the request-wide log snapshot.
	ContextKeyRelayAttemptDispatched ContextKey = "relay_attempt_dispatched"
	// ContextKeyUpstreamAttemptedChannelId/Name snapshot the channel active
	// when the attempt marker was set, so retries that switch channels before
	// failing during setup still attribute the usage-failure row correctly.
	ContextKeyUpstreamAttemptedChannelId   ContextKey = "upstream_attempted_channel_id"
	ContextKeyUpstreamAttemptedChannelName ContextKey = "upstream_attempted_channel_name"
	// ContextKeyTaskPersisted marks that the async task row was persisted. A later
	// settlement failure no longer writes a type=8 usage failure log because the
	// tasks table owns the final state.
	ContextKeyTaskPersisted ContextKey = "task_persisted"
	// ContextKeyMidjourneyTaskPersisted marks that the Midjourney row was
	// persisted; a final error after that point must not write a type=8 row.
	ContextKeyMidjourneyTaskPersisted ContextKey = "midjourney_task_persisted"

	ContextKeyOriginalModel    ContextKey = "original_model"
	ContextKeyRequestStartTime ContextKey = "request_start_time"

	// Request error attribution shared by middleware and handlers that write
	// an upstream error response directly.
	ContextKeyRequestErrorCode        ContextKey = "perf_request_error_code"
	ContextKeyRequestErrorAttribution ContextKey = "perf_request_error_attribution"

	/* token related keys */
	ContextKeyTokenUnlimited         ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey               ContextKey = "token_key"
	ContextKeyTokenId                ContextKey = "token_id"
	ContextKeyTokenGroup             ContextKey = "token_group"
	ContextKeyOriginTasks            ContextKey = "origin_tasks"
	ContextKeyChannelConstraints     ContextKey = "channel_constraints"
	ContextKeyTokenModelLimitEnabled ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit        ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry   ContextKey = "token_cross_group_retry"
	ContextKeyTokenAutoGroups        ContextKey = "token_auto_groups"

	/* account scope related keys */
	ContextKeyAccountContextType            ContextKey = "account_context_type"
	ContextKeyAccountContextId              ContextKey = "account_context_id"
	ContextKeyScopeType                     ContextKey = "scope_type"
	ContextKeyScopeId                       ContextKey = "scope_id"
	ContextKeyBillingAccountType            ContextKey = "billing_account_type"
	ContextKeyBillingAccountId              ContextKey = "billing_account_id"
	ContextKeyOrganizationId                ContextKey = "organization_id"
	ContextKeyOrganizationRole              ContextKey = "organization_role"
	ContextKeyOrganizationCapabilities      ContextKey = "organization_capabilities"
	ContextKeyOrganizationAccessMode        ContextKey = "organization_access_mode"
	ContextKeyActorUserId                   ContextKey = "actor_user_id"
	ContextKeyCreatorUserId                 ContextKey = "creator_user_id"
	ContextKeyResponsibleUserId             ContextKey = "responsible_user_id"
	ContextKeyOrganizationQuota             ContextKey = "organization_quota"
	ContextKeyOrganizationBillingSessionId  ContextKey = "organization_billing_session_id"
	ContextKeyOrganizationBillingSessionKey ContextKey = "organization_billing_session_key"

	/* channel related keys */
	ContextKeyChannelId                ContextKey = "channel_id"
	ContextKeyChannelName              ContextKey = "channel_name"
	ContextKeyChannelCreateTime        ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl           ContextKey = "base_url"
	ContextKeyChannelType              ContextKey = "channel_type"
	ContextKeyChannelSetting           ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting      ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride     ContextKey = "param_override"
	ContextKeyChannelHeaderOverride    ContextKey = "header_override"
	ContextKeyChannelOrganization      ContextKey = "channel_organization"
	ContextKeyChannelAutoBan           ContextKey = "auto_ban"
	ContextKeyChannelModelMapping      ContextKey = "model_mapping"
	ContextKeyChannelStatusCodeMapping ContextKey = "status_code_mapping"
	ContextKeyChannelIsMultiKey        ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex     ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey               ContextKey = "channel_key"

	// ContextKeyTaskPluginChannelAllowed 标记"供应商无关的任务端点"：请求体就是
	// 统一任务体，选中渠道自身的 task_plugin_key 足以确定插件，因此允许 Task
	// Plugin 渠道在没有 pin 的情况下参与选择（见 service.AppendTaskPluginIdentityFilter）。
	// 未标记的路由保持"必须先有插件身份"的约束。
	ContextKeyTaskPluginChannelAllowed ContextKey = "task_plugin_channel_allowed"

	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId             ContextKey = "id"
	ContextKeyUserSetting        ContextKey = "user_setting"
	ContextKeyUserQuota          ContextKey = "user_quota"
	ContextKeyUserStatus         ContextKey = "user_status"
	ContextKeyUserEmail          ContextKey = "user_email"
	ContextKeyUserGroup          ContextKey = "user_group"
	ContextKeyUserModelDiscounts ContextKey = "user_model_discounts"
	ContextKeyUsingGroup         ContextKey = "group"
	ContextKeyUserName           ContextKey = "username"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"
	// Tri-state evidence: true for missing counters, false for an explicit
	// report (including zero), absent when the adapter did not inspect the wire.
	ContextKeyUpstreamUsageMissing ContextKey = "upstream_usage_missing"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage ContextKey = "language"
	ContextKeyIsStream ContextKey = "is_stream"

	// ContextKeyAuditLogged marks that the current request has already recorded
	// a manage/operation audit log inside the handler. When set, the admin-audit
	// fallback in authHelper (finishAdminAudit) skips its record to avoid
	// duplicate entries.
	ContextKeyAuditLogged ContextKey = "audit_logged"

	// ContextKeyPluginSlugs stores the comma-joined slugs of plugins engaged by
	// the playground plugin loop, propagated into each per-round sub-context so
	// the consume log's other.plugin_slugs can record them for debugging.
	ContextKeyPluginSlugs ContextKey = "plugin_slugs"

	// ContextKeyPluginToolCalls stores the number of plugin tool calls executed
	// before the current loop round; it is updated in the request context before
	// each relay round and copied into that round's sub-context so the round's
	// consume log records other.plugin_tool_calls.
	ContextKeyPluginToolCalls ContextKey = "plugin_tool_calls"
)
