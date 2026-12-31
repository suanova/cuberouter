package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"

	// Import oauth package to register providers via init()
	_ "github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	registerApiRoutes(router.Group("/api"), false)
	registerApiRoutes(router.Group("/api/v1"), false)
	// /api/v2 是对外第三方收敛接口的稳定契约前缀，Swagger 文档也只描述这里的
	// 接口；整组挂 IP 白名单，名单为空时不做限制。
	registerApiRoutes(router.Group("/api/v2", middleware.SwaggerAPIIPWhitelist()), true)
}

// registerApiRoutes 注册 /api 前缀下的全部内部路由。SetApiRouter 将其挂到
// /api、/api/v1 与 /api/v2 三前缀（对外第三方收敛接口的稳定契约前缀，见
// controller/aggregated_api.go）。三套前缀共享同一组 handler 与中间件。
// documented 为 true 时额外注册 Swagger 文档中描述的对外接口；这些接口只存在于
// /api/v2，/api 与 /api/v1 上不保留同路径，否则调用方可以绕开 /api/v2 的 IP 白名单。
func registerApiRoutes(apiRouter *gin.RouterGroup, documented bool) {
	apiRouter.Use(middleware.RouteTag("api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	anonymousRequestBodyLimit := middleware.AnonymousRequestBodyLimit()
	studio := apiRouter.Group("/media-studio", middleware.UserAuth())
	studio.GET("/config", controller.MediaStudioConfig)
	studio.POST("/uploads/presign", middleware.UserCriticalRateLimit("studio-upload"), controller.MediaStudioUpload)
	imageJobs := studio.Group("/image-jobs", middleware.StudioImageIPRateLimit(), middleware.StudioImageUserRateLimit(), controller.StudioImageAccess)
	imageJobs.GET("/session", controller.StudioImageSession)
	imageJobs.POST("", controller.SubmitStudioImageJob)
	imageJobs.GET("/:job", controller.RequireStudioImageJobEpoch, controller.GetStudioImageJob)
	imageJobs.POST("/:job/cancel", controller.RequireStudioImageJobEpoch, controller.CancelStudioImageJob)
	imageJobs.GET("/:job/result", controller.RequireStudioImageJobEpoch, controller.GetStudioImageResult)
	imageJobs.POST("/:job/ack", controller.RequireStudioImageJobEpoch, controller.AckStudioImageResult)
	apiRouter.GET("/image-studio-audit", middleware.RootAuth(), controller.GetStudioImageAudit)
	// 账户助手：只读自助问答。模型调用由运营方配置的计费账号承担，
	// 服务端工具门禁保证没有工具结果时不会透出模型自由文本。
	accountAssistant := apiRouter.Group("/account/assistant", middleware.UserAuth())
	accountAssistant.GET("/config", middleware.DisableCache(), controller.AccountAssistantConfig)
	accountAssistant.POST("/chat", middleware.UserCriticalRateLimit("account-assistant"), controller.AccountAssistantChat)
	{
		// Prometheus 薄导出（spec §6）：匿名路由，handler 依据
		// perf_metrics_setting.export_enabled/export_token 自鉴权。
		apiRouter.GET("/metrics", controller.MetricsExport)
		apiRouter.GET("/setup", controller.GetSetup)
		apiRouter.POST("/setup", anonymousRequestBodyLimit, controller.PostSetup)
		apiRouter.GET("/status", controller.GetStatus)
		apiRouter.GET("/uptime/status", controller.GetUptimeKumaStatus)
		apiRouter.GET("/models", middleware.UserAuth(), controller.DashboardListModels)
		apiRouter.GET("/status/test", middleware.AdminAuth(), controller.TestStatus)
		apiRouter.GET("/capacity-metrics", middleware.AdminAuth(), controller.GetCapacityMetrics)
		apiRouter.GET("/error-metrics", middleware.AdminAuth(), controller.GetErrorMetrics)
		apiRouter.GET("/notice", controller.GetNotice)
		apiRouter.GET("/user-agreement", controller.GetUserAgreement)
		apiRouter.GET("/privacy-policy", controller.GetPrivacyPolicy)
		apiRouter.GET("/about", controller.GetAbout)
		//apiRouter.GET("/midjourney", controller.GetMidjourney)
		apiRouter.GET("/home_page_content", controller.GetHomePageContent)
		apiRouter.GET("/pricing", middleware.HeaderNavModuleAuth("pricing"), controller.GetPricing)
		perfMetricsRoute := apiRouter.Group("/perf-metrics")
		perfMetricsRoute.Use(middleware.HeaderNavModulePublicOrUserAuth("pricing"))
		{
			perfMetricsRoute.GET("/summary", controller.GetPerfMetricsSummary)
			perfMetricsRoute.GET("", controller.GetPerfMetrics)
		}
		apiRouter.GET("/rankings", middleware.HeaderNavModuleAuth("rankings"), controller.GetRankings)
		apiRouter.GET("/verification", middleware.EmailVerificationRateLimit(), middleware.TurnstileCheck(), controller.SendEmailVerification)
		apiRouter.GET("/reset_password", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.SendPasswordResetEmail)
		apiRouter.POST("/user/reset", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, controller.ResetPassword)
		// OAuth routes - specific routes must come before :provider wildcard
		apiRouter.POST("/oauth/state", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), anonymousRequestBodyLimit, controller.GenerateOAuthCode)
		apiRouter.POST("/oauth/email/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.EmailBind)
		// Non-standard OAuth (WeChat, Telegram) - keep original routes
		apiRouter.GET("/oauth/wechat", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.WeChatAuth)
		apiRouter.POST("/oauth/wechat/bind", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.WeChatBind)
		apiRouter.GET("/oauth/telegram/login", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramLogin)
		apiRouter.POST("/oauth/telegram/bind/start", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBindStart)
		apiRouter.GET("/oauth/telegram/bind/:flow_token", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.TelegramBind)
		// Standard OAuth providers (GitHub, Discord, OIDC, LinuxDO) - unified route
		apiRouter.GET("/oauth/:provider", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.TryUserAuth(), controller.HandleOAuth)
		apiRouter.GET("/ratio_config", middleware.CriticalRateLimit(), controller.GetRatioConfig)

		apiRouter.POST("/stripe/webhook", anonymousRequestBodyLimit, controller.StripeWebhook)
		apiRouter.POST("/creem/webhook", anonymousRequestBodyLimit, controller.CreemWebhook)
		apiRouter.POST("/waffo/webhook", anonymousRequestBodyLimit, controller.WaffoWebhook)
		// :env separates test vs prod URLs so the operator can register each
		// in Pancake's matching webhook slot; handler enforces env match.
		apiRouter.POST("/waffo-pancake/webhook/:env", anonymousRequestBodyLimit, controller.WaffoPancakeWebhook)
		apiRouter.POST("/alipay/notify", anonymousRequestBodyLimit, controller.AlipayNotify)
		apiRouter.POST("/paymentasia/notify", anonymousRequestBodyLimit, controller.PaymentAsiaNotify)

		// Universal secure verification routes
		apiRouter.POST("/verify", middleware.UserAuth(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UniversalVerify)

		userRoute := apiRouter.Group("/user")
		{
			userRoute.POST("/auth/refresh", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.RefreshAuth)
			userRoute.POST("/auth/logout", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), middleware.DisableCache(), controller.AuthLogout)
			userRoute.POST("/register", middleware.CriticalRateLimit(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Register)
			userRoute.GET("/login/encryption-key", middleware.DisableCache(), controller.GetPasswordEncryptionKey)
			userRoute.POST("/login", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, middleware.TurnstileCheck(), controller.Login)
			userRoute.POST("/login/2fa", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.Verify2FALogin)
			userRoute.POST("/passkey/login/begin", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginBegin)
			userRoute.POST("/passkey/login/finish", middleware.CriticalRateLimit(), middleware.DisableCache(), anonymousRequestBodyLimit, controller.PasskeyLoginFinish)
			//userRoute.POST("/tokenlog", middleware.CriticalRateLimit(), controller.TokenLog)
			userRoute.POST("/epay/notify", anonymousRequestBodyLimit, controller.EpayNotify)
			userRoute.GET("/epay/notify", controller.EpayNotify)
			userRoute.GET("/groups", controller.GetUserGroups)

			selfRoute := userRoute.Group("/")
			selfRoute.Use(middleware.UserAuth())
			{
				selfRoute.GET("/sessions", middleware.DisableCache(), controller.GetLoginSessions)
				selfRoute.DELETE("/sessions/:sid", middleware.DisableCache(), controller.DeleteLoginSession)
				selfRoute.POST("/sessions/revoke-others", middleware.DisableCache(), controller.RevokeOtherLoginSessions)
				selfRoute.GET("/self/groups", controller.GetUserGroups)
				selfRoute.GET("/self", controller.GetSelf)
				selfRoute.GET("/models", controller.GetUserModels)
				selfRoute.PUT("/self", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.UpdateSelf)
				selfRoute.DELETE("/self", controller.DeleteSelf)
				selfRoute.GET("/token", middleware.CriticalRateLimit(), middleware.UserCriticalRateLimit("access-token"), middleware.DisableCache(), controller.GenerateAccessToken)
				selfRoute.GET("/passkey", controller.PasskeyStatus)
				selfRoute.POST("/passkey/register/begin", middleware.DisableCache(), controller.PasskeyRegisterBegin)
				selfRoute.POST("/passkey/register/finish", middleware.DisableCache(), controller.PasskeyRegisterFinish)
				selfRoute.POST("/passkey/verify/begin", middleware.DisableCache(), controller.PasskeyVerifyBegin)
				selfRoute.POST("/passkey/verify/finish", middleware.DisableCache(), controller.PasskeyVerifyFinish)
				selfRoute.DELETE("/passkey", middleware.DisableCache(), controller.PasskeyDelete)
				selfRoute.GET("/aff", controller.GetAffCode)
				selfRoute.GET("/topup/info", controller.GetTopUpInfo)
				selfRoute.GET("/topup/self", controller.GetUserTopUps)
				selfRoute.POST("/topup", middleware.CriticalRateLimit(), controller.TopUp)
				selfRoute.POST("/pay", middleware.CriticalRateLimit(), controller.RequestEpay)
				selfRoute.POST("/amount", controller.RequestAmount)
				selfRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.RequestStripePay)
				selfRoute.POST("/stripe/amount", controller.RequestStripeAmount)
				selfRoute.POST("/alipay/pay", middleware.CriticalRateLimit(), controller.RequestAlipayPay)
				selfRoute.POST("/alipay/amount", controller.RequestAlipayAmount)
				selfRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.RequestCreemPay)
				selfRoute.POST("/waffo/amount", controller.RequestWaffoAmount)
				selfRoute.POST("/waffo/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPay)
				selfRoute.POST("/waffo-pancake/amount", controller.RequestWaffoPancakeAmount)
				selfRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.RequestWaffoPancakePay)
				selfRoute.POST("/paymentasia/amount", controller.RequestPaymentAsiaAmount)
				selfRoute.POST("/paymentasia/pay", middleware.CriticalRateLimit(), controller.RequestPaymentAsiaPay)
				selfRoute.POST("/aff_transfer", middleware.UserCriticalRateLimit("aff-transfer"), controller.TransferAffQuota)
				selfRoute.PUT("/setting", controller.UpdateUserSetting)

				// 2FA routes
				selfRoute.GET("/2fa/status", controller.Get2FAStatus)
				selfRoute.POST("/2fa/setup", middleware.DisableCache(), controller.Setup2FA)
				selfRoute.POST("/2fa/enable", middleware.DisableCache(), controller.Enable2FA)
				selfRoute.POST("/2fa/disable", middleware.DisableCache(), controller.Disable2FA)
				selfRoute.POST("/2fa/backup_codes", middleware.DisableCache(), controller.RegenerateBackupCodes)

				// Check-in routes
				selfRoute.GET("/checkin", controller.GetCheckinStatus)
				selfRoute.POST("/checkin", middleware.TurnstileCheck(), controller.DoCheckin)

				// Custom OAuth bindings
				selfRoute.GET("/oauth/bindings", controller.GetUserOAuthBindings)
				selfRoute.DELETE("/oauth/bindings/:provider_id", controller.UnbindCustomOAuth)
			}

			// 用户管理读接口：ops(role>=ops) 及以上可访问（运营只读浏览全量用户）。
			// 写接口仍由下方 adminRoute 的 AdminAuth() 保护，确保 ops 无法增删改/导出。
			userReadRoute := userRoute.Group("/")
			userReadRoute.Use(middleware.OpsAuth())
			{
				userReadRoute.GET("/", controller.GetAllUsers)
				userReadRoute.GET("/topup", controller.GetAllTopUps)
				userReadRoute.GET("/search", controller.SearchUsers)
				userReadRoute.GET("/columns", controller.GetUserColumns)
				userReadRoute.GET("/:id/oauth/bindings", controller.GetUserOAuthBindingsByAdmin)
				// 更具体的子路径在前，防御通配冲突（Gin radix tree 当前正确处理，
				// 但显式顺序更安全；详见 router/user_invitees_route_test.go）
				userReadRoute.GET("/:id/invitees", controller.GetUserInvitees)
				userReadRoute.GET("/:id/quota-dates", controller.GetUserQuotaDatesByAdmin)
				// 被编辑用户可见的模型列表：折扣编辑器的模型下拉据此取数，避免
				// 复用管理员自己的价目表（价目表按查看者分组过滤）。
				userReadRoute.GET("/:id/models", controller.GetUserModels)
				userReadRoute.GET("/:id/model-discounts", controller.GetUserModelDiscounts)
				userReadRoute.GET("/:id", controller.GetUser)

				// 2FA 统计（只读）
				userReadRoute.GET("/2fa/stats", controller.Admin2FAStats)
			}

			// 用户管理写接口：仅 admin 及以上
			adminRoute := userRoute.Group("/")
			adminRoute.Use(middleware.AdminAuth())
			{
				adminRoute.POST("/topup/complete", controller.AdminCompleteTopUp)
				adminRoute.DELETE("/:id/oauth/bindings/:provider_id", controller.UnbindCustomOAuthByAdmin)
				adminRoute.DELETE("/:id/bindings/:binding_type", controller.AdminClearUserBinding)
				adminRoute.POST("/", controller.CreateUser)
				adminRoute.POST("/manage", controller.ManageUser)
				adminRoute.POST("/export", controller.ExportUsers)
				adminRoute.PUT("/", controller.UpdateUser)
				adminRoute.PUT("/:id/model-discounts", controller.UpdateUserModelDiscounts)
				adminRoute.DELETE("/:id", controller.DeleteUser)
				adminRoute.DELETE("/:id/reset_passkey", controller.AdminResetPasskey)

				// Admin 2FA routes (write)
				adminRoute.DELETE("/:id/2fa", controller.AdminDisable2FA)
			}
		}

		// Subscription billing (plans, purchase, admin management)
		subscriptionRoute := apiRouter.Group("/subscription")
		subscriptionRoute.Use(middleware.UserAuth())
		{
			subscriptionRoute.GET("/plans", controller.GetSubscriptionPlans)
			subscriptionRoute.GET("/self", controller.GetSubscriptionSelf)
			subscriptionRoute.PUT("/self/preference", controller.UpdateSubscriptionPreference)
			subscriptionRoute.POST("/balance/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestBalancePay)
			subscriptionRoute.POST("/epay/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestEpay)
			subscriptionRoute.POST("/stripe/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestStripePay)
			subscriptionRoute.POST("/creem/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestCreemPay)
			subscriptionRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), controller.SubscriptionRequestWaffoPancakePay)
		}
		subscriptionAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionAdminRoute.Use(middleware.AdminAuth())
		{
			subscriptionAdminRoute.GET("/plans", controller.AdminListSubscriptionPlans)
			subscriptionAdminRoute.POST("/plans", controller.AdminCreateSubscriptionPlan)
			subscriptionAdminRoute.PUT("/plans/:id", controller.AdminUpdateSubscriptionPlan)
			subscriptionAdminRoute.PATCH("/plans/:id", controller.AdminUpdateSubscriptionPlanStatus)
			subscriptionAdminRoute.POST("/bind", controller.AdminBindSubscription)
			subscriptionAdminRoute.POST("/plans/:id/subscriptions/reset", controller.AdminResetPlanSubscriptions)

			// User subscription management (admin)
			subscriptionAdminRoute.GET("/users/:id/subscriptions", controller.AdminListUserSubscriptions)
			subscriptionAdminRoute.POST("/users/:id/subscriptions", controller.AdminCreateUserSubscription)
			subscriptionAdminRoute.POST("/users/:id/subscriptions/reset", controller.AdminResetUserSubscriptionsByPlan)
			subscriptionAdminRoute.POST("/user_subscriptions/:id/invalidate", controller.AdminInvalidateUserSubscription)
			subscriptionAdminRoute.DELETE("/user_subscriptions/:id", controller.AdminDeleteUserSubscription)
		}

		// Subscription payment callbacks (no auth)
		apiRouter.POST("/subscription/epay/notify", anonymousRequestBodyLimit, controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/epay/return", anonymousRequestBodyLimit, controller.SubscriptionEpayReturn)
		optionRoute := apiRouter.Group("/option")
		optionRoute.Use(middleware.RootAuth())
		{
			optionRoute.GET("/", controller.GetOptions)
			optionRoute.GET("/model-pricing", controller.GetModelPricing)
			optionRoute.PUT("/model-pricing", controller.UpdateModelPricing)
			optionRoute.PUT("/", controller.UpdateOption)
			optionRoute.GET("/channel_affinity_cache", controller.GetChannelAffinityCacheStats)
			optionRoute.DELETE("/channel_affinity_cache", controller.ClearChannelAffinityCache)
			optionRoute.POST("/rest_model_ratio", controller.ResetModelRatio)
			optionRoute.GET("/waffo-pancake/catalog", controller.ListWaffoPancakeCatalog)
			optionRoute.POST("/waffo-pancake/pair", controller.CreateWaffoPancakePair)
			optionRoute.POST("/waffo-pancake/save", controller.SaveWaffoPancake)
			optionRoute.POST("/waffo-pancake/subscription-product", controller.CreateWaffoPancakeSubscriptionProduct)
			optionRoute.GET("/waffo-pancake/subscription-product-options", controller.ListWaffoPancakeSubscriptionProductOptions)
		}

		assetLibraryAdminRoute := apiRouter.Group("/admin/asset-library")
		assetLibraryAdminRoute.Use(middleware.AdminAuth())
		{
			assetLibraryAdminRoute.GET("/config", middleware.RequirePermission(authz.ChannelRead), controller.GetAssetLibraryConfig)
			assetLibraryAdminRoute.PUT("/config", middleware.RequirePermission(authz.ChannelWrite), controller.UpdateAssetLibraryConfig)
			assetLibraryAdminRoute.POST("/config/validate", middleware.RequirePermission(authz.ChannelRead), controller.ValidateAssetLibraryConfig)
		}

		// Custom OAuth provider management (root only)
		customOAuthRoute := apiRouter.Group("/custom-oauth-provider")
		customOAuthRoute.Use(middleware.RootAuth())
		{
			customOAuthRoute.POST("/discovery", controller.FetchCustomOAuthDiscovery)
			customOAuthRoute.GET("/", controller.GetCustomOAuthProviders)
			customOAuthRoute.GET("/:id", controller.GetCustomOAuthProvider)
			customOAuthRoute.POST("/", controller.CreateCustomOAuthProvider)
			customOAuthRoute.PUT("/:id", controller.UpdateCustomOAuthProvider)
			customOAuthRoute.DELETE("/:id", controller.DeleteCustomOAuthProvider)
		}
		performanceRoute := apiRouter.Group("/performance")
		performanceRoute.Use(middleware.RootAuth())
		{
			performanceRoute.GET("/stats", controller.GetPerformanceStats)
			performanceRoute.DELETE("/disk_cache", controller.ClearDiskCache)
			performanceRoute.POST("/reset_stats", controller.ResetPerformanceStats)
			performanceRoute.POST("/gc", controller.ForceGC)
			performanceRoute.GET("/logs", controller.GetLogFiles)
			performanceRoute.DELETE("/logs", controller.CleanupLogFiles)
		}
		ratioSyncRoute := apiRouter.Group("/ratio_sync")
		ratioSyncRoute.Use(middleware.RootAuth())
		{
			ratioSyncRoute.GET("/channels", controller.GetSyncableChannels)
			ratioSyncRoute.POST("/fetch", controller.FetchUpstreamRatios)
		}
		taskPluginRoute := apiRouter.Group("/plugin/task")
		taskPluginRoute.Use(middleware.RootAuth())
		{
			taskPluginRoute.GET("", controller.ListTaskPlugins)
			taskPluginRoute.POST("", controller.UploadTaskPlugin)
			taskPluginRoute.PUT("", controller.UploadTaskPlugin)
			taskPluginRoute.GET("/runtime/status", controller.GetTaskPluginRuntime)
			taskPluginRoute.GET("/marketplace/sources", controller.GetTaskPluginMarketplaceSources)
			taskPluginRoute.PUT("/marketplace/sources", controller.UpdateTaskPluginMarketplaceSources)
			taskPluginRoute.GET("/:key", controller.GetTaskPlugin)
			taskPluginRoute.GET("/:key/versions", controller.GetTaskPluginVersions)
			taskPluginRoute.POST("/:key/activate", controller.ActivateTaskPlugin)
			taskPluginRoute.POST("/:key/status", controller.SetTaskPluginStatus)
			taskPluginRoute.POST("/:key/dryrun", controller.DryRunTaskPlugin)
			taskPluginRoute.DELETE("/:key/versions/:version", controller.DeleteTaskPluginVersion)
		}
		apiRouter.GET("/task_plugin_options", middleware.AdminAuth(), middleware.RequirePermission(authz.TaskPluginBind), controller.GetTaskPluginOptions)
		registerChannelRoutes(apiRouter)
		registerAuthzRoutes(apiRouter)
		accountContextRoute := apiRouter.Group("/account-contexts")
		accountContextRoute.Use(middleware.UserAuth())
		{
			accountContextRoute.GET("", controller.ListAccountContexts)
			accountContextRoute.PUT("/current", controller.SetCurrentAccountContext)
		}
		setOrganizationApiRoutes(apiRouter)
		tokenRoute := apiRouter.Group("/token")
		tokenRoute.Use(middleware.UserAuth())
		{
			tokenRoute.GET("/", controller.GetAllTokens)
			tokenRoute.GET("/self/all", middleware.SearchRateLimitWhenQuery(), controller.GetSelfTokens)
			tokenRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchTokens)
			tokenRoute.GET("/auto-groups", controller.GetTokenAutoGroups)
			tokenRoute.GET("/usage-summary", controller.GetSelfTokenUsageSummary)
			tokenRoute.GET("/:id", controller.GetToken)
			tokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKey)
			tokenRoute.POST("/", controller.AddToken)
			tokenRoute.PUT("/", controller.UpdateToken)
			tokenRoute.DELETE("/:id", controller.DeleteToken)
			tokenRoute.POST("/batch", controller.DeleteTokenBatch)
			tokenRoute.POST("/batch/keys", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.GetTokenKeysBatch)
		}

		adminTokenRoute := apiRouter.Group("/admin/token")
		adminTokenRoute.Use(middleware.AdminAuth())
		{
			adminTokenRoute.GET("/", middleware.SearchRateLimitWhenQuery(), controller.AdminListTokens)
			adminTokenRoute.GET("/usage-summary", controller.AdminTokenUsageSummary)
			adminTokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), controller.AdminGetTokenKey)
			adminTokenRoute.PUT("/:id/status", controller.AdminUpdateTokenStatus)
			adminTokenRoute.DELETE("/:id", controller.AdminDeleteToken)
		}

		usageRoute := apiRouter.Group("/usage")
		usageRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			usageRoute.GET("/self", middleware.UserAuth(), controller.GetSelfUsage)
			usageRoute.GET("/self/export", middleware.UserAuth(), controller.ExportSelfUsage)
			usageRoute.GET("/site", middleware.AdminAuth(), controller.GetSiteUsage)
			usageRoute.GET("/site/export", middleware.AdminAuth(), controller.ExportSiteUsage)
			tokenUsageRoute := usageRoute.Group("/token")
			tokenUsageRoute.Use(middleware.TokenAuthReadOnly())
			{
				tokenUsageRoute.GET("/", controller.GetTokenUsage)
			}
		}

		redemptionRoute := apiRouter.Group("/redemption")
		redemptionRoute.Use(middleware.AdminAuth())
		{
			redemptionRoute.GET("/", controller.GetAllRedemptions)
			redemptionRoute.GET("/search", controller.SearchRedemptions)
			redemptionRoute.GET("/:id", controller.GetRedemption)
			redemptionRoute.POST("/", controller.AddRedemption)
			redemptionRoute.PUT("/", controller.UpdateRedemption)
			redemptionRoute.DELETE("/invalid", controller.DeleteInvalidRedemption)
			redemptionRoute.DELETE("/:id", controller.DeleteRedemption)
		}
		campaignRoute := apiRouter.Group("/campaign")
		campaignRoute.Use(middleware.AdminAuth())
		{
			campaignRoute.GET("/", controller.GetAllCampaigns)
			campaignRoute.GET("/search", controller.SearchCampaigns)
			campaignRoute.GET("/:id", controller.GetCampaign)
			campaignRoute.POST("/", controller.AddCampaign)
			campaignRoute.PUT("/", controller.UpdateCampaign)
			campaignRoute.PUT("/:id/status", controller.UpdateCampaignStatus)
			campaignRoute.DELETE("/:id", controller.DeleteCampaign)
			campaignRoute.GET("/:id/stats", controller.GetCampaignStats)
			campaignRoute.GET("/:id/participants", controller.GetCampaignParticipants)
			campaignRoute.GET("/:id/rewards", controller.GetCampaignRewards)
			campaignRoute.POST("/rewards/:id/resend", controller.ResendCampaignRewardEmail)
		}

		// Campaign management (ops — read-only, filtered by invitee_user_id)
		opsCampaignRoute := apiRouter.Group("/ops/campaign")
		opsCampaignRoute.Use(middleware.OpsAuth())
		{
			opsCampaignRoute.GET("/", controller.GetOpsCampaigns)
			opsCampaignRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchOpsCampaigns)
			opsCampaignRoute.GET("/:id", controller.GetOpsCampaign)
			opsCampaignRoute.GET("/:id/stats", controller.GetOpsCampaignStats)
			opsCampaignRoute.GET("/:id/participants", controller.GetOpsCampaignParticipants)
			opsCampaignRoute.GET("/:id/rewards", controller.GetOpsCampaignRewards)
		}

		// User invitee history (ops — read-only + export, filtered by inviter_id = current user)
		opsUserRoute := apiRouter.Group("/ops/user")
		opsUserRoute.Use(middleware.OpsAuth())
		{
			opsUserRoute.GET("/columns", controller.GetOpsUserColumns)
			opsUserRoute.GET("/", controller.GetOpsInvitees)
			opsUserRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchOpsInvitees)
			opsUserRoute.POST("/export", middleware.CriticalRateLimit(), controller.ExportOpsInvitees)
		}

		// User billing report (ops) 属于 Swagger 文档描述的接口，只在 /api/v2
		// 由 registerDocumentedAPIRoutes 注册。
		logRoute := apiRouter.Group("/log")
		// 只读日志：ops 及以上可查看全量日志（运营核查，只读）；/search 仍仅 admin
		logRoute.GET("/", middleware.OpsAuth(), controller.GetAllLogs)
		logRoute.GET("/stat", middleware.OpsAuth(), controller.GetLogsStat)
		logRoute.GET("/self/stat", middleware.UserAuth(), controller.GetLogsSelfStat)
		logRoute.GET("/channel_affinity_usage_cache", middleware.OpsAuth(), controller.GetChannelAffinityUsageCacheStats)
		logRoute.GET("/search", middleware.AdminAuth(), controller.SearchAllLogs)
		logRoute.GET("/self", middleware.UserAuth(), controller.GetUserLogs)
		logRoute.GET("/self/search", middleware.UserAuth(), middleware.SearchRateLimit(), controller.SearchUserLogs)

		systemTaskRoute := apiRouter.Group("/system-task")
		systemTaskRoute.Use(middleware.RootAuth())
		{
			systemTaskRoute.POST("/log-cleanup", controller.CreateLogCleanupSystemTask)
			systemTaskRoute.GET("/list", controller.ListSystemTasks)
			systemTaskRoute.GET("/current", controller.GetCurrentSystemTask)
			systemTaskRoute.GET("/:task_id", controller.GetSystemTask)
		}
		systemInfoRoute := apiRouter.Group("/system-info")
		systemInfoRoute.Use(middleware.RootAuth())
		{
			systemInfoRoute.GET("/instances", controller.ListSystemInstances)
			systemInfoRoute.DELETE("/stale-instances", controller.DeleteStaleSystemInstances)
			systemInfoRoute.DELETE("/instances/:node_name", controller.DeleteStaleSystemInstance)
		}

		dataRoute := apiRouter.Group("/data")
		dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
		dataRoute.GET("/users", middleware.AdminAuth(), controller.GetQuotaDatesByUser)
		dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)
		dataRoute.GET("/flow", middleware.AdminAuth(), controller.GetAllFlowQuotaDates)
		dataRoute.GET("/flow/self", middleware.UserAuth(), controller.GetUserFlowQuotaDates)
		// /data/billing 与 /data/reconciliation 属于 Swagger 文档描述的接口，
		// 只在 /api/v2 由 registerDocumentedAPIRoutes 注册。

		logRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			logRoute.GET("/token", middleware.TokenAuthReadOnly(), controller.GetLogByKey)
		}
		groupRoute := apiRouter.Group("/group")
		groupRoute.Use(middleware.AdminAuth())
		{
			groupRoute.GET("/", controller.GetGroups)
		}

		prefillGroupRoute := apiRouter.Group("/prefill_group")
		prefillGroupRoute.Use(middleware.AdminAuth())
		{
			prefillGroupRoute.GET("/", controller.GetPrefillGroups)
			prefillGroupRoute.POST("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.CreatePrefillGroup)
			prefillGroupRoute.PUT("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.UpdatePrefillGroup)
			prefillGroupRoute.DELETE("/:id", middleware.RequirePermission(authz.ModelMetadataWrite), controller.DeletePrefillGroup)
		}

		pluginRoute := apiRouter.Group("/plugin")
		{
			pluginRoute.GET("/enabled", middleware.UserAuth(), controller.GetEnabledPluginList)

			pluginAdminRoute := pluginRoute.Group("")
			pluginAdminRoute.Use(middleware.AdminAuth())
			{
				pluginAdminRoute.GET("/", controller.GetPlugins)
				pluginAdminRoute.POST("/", controller.CreatePlugin)
				pluginAdminRoute.PUT("/", controller.UpdatePlugin)
				pluginAdminRoute.DELETE("/:id", controller.DeletePlugin)
				pluginAdminRoute.POST("/:id/refresh", controller.RefreshPlugin)
				pluginAdminRoute.POST("/test", controller.TestPluginConnection)
			}
		}

		mjRoute := apiRouter.Group("/mj")
		mjRoute.GET("/self", middleware.UserAuth(), controller.GetUserMidjourney)
		mjRoute.GET("/", middleware.AdminAuth(), controller.GetAllMidjourney)

		taskRoute := apiRouter.Group("/task")
		{
			taskRoute.GET("/self", middleware.UserAuth(), controller.GetUserTask)
			taskRoute.GET("", middleware.AdminAuth(), controller.GetAllTask)
			taskRoute.GET("/:task_id/artifacts", middleware.UserAuth(), controller.GetDashboardTaskArtifacts)
		}

		vendorRoute := apiRouter.Group("/vendors")
		vendorRoute.Use(middleware.AdminAuth())
		{
			vendorRoute.GET("/", controller.GetAllVendors)
			vendorRoute.GET("/search", controller.SearchVendors)
			vendorRoute.GET("/:id", controller.GetVendorMeta)
			vendorRoute.POST("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.CreateVendorMeta)
			vendorRoute.PUT("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.UpdateVendorMeta)
			vendorRoute.DELETE("/:id", middleware.RequirePermission(authz.ModelMetadataWrite), controller.DeleteVendorMeta)
		}

		modelsRoute := apiRouter.Group("/models")
		modelsRoute.Use(middleware.AdminAuth())
		{
			modelsRoute.GET("/sync_upstream/preview", controller.SyncUpstreamPreview)
			modelsRoute.POST("/sync_upstream", middleware.RequirePermission(authz.ModelMetadataWrite), controller.SyncUpstreamModels)
			modelsRoute.GET("/missing", controller.GetMissingModels)
			modelsRoute.GET("/resolve", controller.ResolveModelMeta)
			modelsRoute.PUT("/resolve", middleware.RequirePermission(authz.ModelMetadataWrite), controller.SaveResolvedModelMeta)
			modelsRoute.GET("/", controller.GetAllModelsMeta)
			modelsRoute.GET("/search", controller.SearchModelsMeta)
			modelsRoute.GET("/:id", controller.GetModelMeta)
			modelsRoute.POST("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.CreateModelMeta)
			modelsRoute.PUT("/", middleware.RequirePermission(authz.ModelMetadataWrite), controller.UpdateModelMeta)
			modelsRoute.DELETE("/:id", middleware.RequirePermission(authz.ModelMetadataWrite), controller.DeleteModelMeta)
		}

		// Price sheet (purchase-source vs local price quotes)
		priceSheetRoute := apiRouter.Group("/price_sheet")
		priceSheetRoute.Use(middleware.AdminAuth())
		{
			priceSheetRoute.GET("/meta", controller.GetPriceSheetMeta)
			priceSheetRoute.POST("/quote", controller.GeneratePriceSheetQuote)
			priceSheetRoute.POST("/export", controller.ExportPriceSheetQuote)
			priceSheetRoute.POST("/discounts", controller.UploadPriceSheetDiscounts)
			priceSheetRoute.POST("/sync", controller.TriggerPriceSheetSync)
		}

		// Deployments (model deployment management)
		deploymentsRoute := apiRouter.Group("/deployments")
		deploymentsRoute.Use(middleware.AdminAuth())
		{
			deploymentsRoute.GET("/settings", controller.GetModelDeploymentSettings)
			deploymentsRoute.POST("/settings/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/", controller.GetAllDeployments)
			deploymentsRoute.GET("/search", controller.SearchDeployments)
			deploymentsRoute.POST("/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/hardware-types", controller.GetHardwareTypes)
			deploymentsRoute.GET("/locations", controller.GetLocations)
			deploymentsRoute.GET("/available-replicas", controller.GetAvailableReplicas)
			deploymentsRoute.POST("/price-estimation", controller.GetPriceEstimation)
			deploymentsRoute.GET("/check-name", controller.CheckClusterNameAvailability)
			deploymentsRoute.POST("/", controller.CreateDeployment)

			deploymentsRoute.GET("/:id", controller.GetDeployment)
			deploymentsRoute.GET("/:id/logs", controller.GetDeploymentLogs)
			deploymentsRoute.GET("/:id/containers", controller.ListDeploymentContainers)
			deploymentsRoute.GET("/:id/containers/:container_id", controller.GetContainerDetails)
			deploymentsRoute.PUT("/:id", controller.UpdateDeployment)
			deploymentsRoute.PUT("/:id/name", controller.UpdateDeploymentName)
			deploymentsRoute.POST("/:id/extend", controller.ExtendDeployment)
			deploymentsRoute.DELETE("/:id", controller.DeleteDeployment)
		}

		if documented {
			registerDocumentedAPIRoutes(apiRouter)
		}
	}
}

// registerDocumentedAPIRoutes 注册对外 OpenAPI 文档（docs/swagger.json）中描述的
// 全部接口。它们只在 /api/v2 挂载：/api 与 /api/v1 不再保留同路径，否则调用方
// 可以绕开 /api/v2 上的 IP 白名单（middleware.SwaggerAPIIPWhitelist）。
func registerDocumentedAPIRoutes(apiRouter *gin.RouterGroup) {
	channelRoute := apiRouter.Group("/channel")
	channelRoute.Use(middleware.AdminAuth())
	channelRoute.POST("/:id/import_models_csv",
		middleware.RequirePermission(authz.ChannelSensitiveWrite),
		controller.ImportChannelModelsCsv,
	)

	opsDataRoute := apiRouter.Group("/ops/data")
	opsDataRoute.Use(middleware.OpsAuth())
	{
		opsDataRoute.GET("/billing", controller.GetOpsBillingReport)
	}

	dataRoute := apiRouter.Group("/data")
	dataRoute.Use(middleware.AdminAuth())
	{
		dataRoute.GET("/billing", controller.GetUserBillingReport)
		dataRoute.GET("/reconciliation", controller.GetReconciliationReport)
	}

	// 聚合 API（对外第三方收敛接口，见 controller/aggregated_api.go）。
	// 双路径注册（"" + "/"）防止 Gin 尾斜杠 307 重定向：POST 重定向
	// 多数客户端不跟随，会丢 body。
	aggregatedUserRoute := apiRouter.Group("/users")
	aggregatedUserRoute.Use(middleware.AdminAuth())
	{
		aggregatedUserRoute.POST("", controller.AggregatedCreateUser)
		aggregatedUserRoute.POST("/", controller.AggregatedCreateUser)
		aggregatedUserRoute.POST("/:user_id/suspend", controller.AggregatedSuspendUser)
		aggregatedUserRoute.POST("/:user_id/reactivate", controller.AggregatedReactivateUser)
		aggregatedUserRoute.POST("/:user_id/reset-password", controller.AggregatedResetUserPassword)
		aggregatedUserRoute.POST("/:user_id/adjust-quota", controller.AggregatedAdjustQuota)
		aggregatedUserRoute.GET("/:user_id/status", controller.AggregatedGetUserStatus)
		aggregatedUserRoute.POST("/:user_id/bind-subscription", controller.AggregatedBindSubscription)
		aggregatedUserRoute.POST("/:user_id/delete", controller.AggregatedDeleteUser)
	}
	aggregatedPlanRoute := apiRouter.Group("/plans")
	aggregatedPlanRoute.Use(middleware.AdminAuth())
	{
		aggregatedPlanRoute.POST("", controller.AggregatedCreatePlan)
		aggregatedPlanRoute.POST("/", controller.AggregatedCreatePlan)
	}
}
