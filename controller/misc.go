package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/console_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

func TestStatus(c *gin.Context) {
	err := model.PingDB()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"message": "数据库连接失败",
		})
		return
	}
	// 获取HTTP统计信息
	httpStats := middleware.GetStats()
	c.JSON(http.StatusOK, gin.H{
		"success":    true,
		"message":    "Server is running",
		"http_stats": httpStats,
	})
	return
}

func GetStatus(c *gin.Context) {

	cs := console_setting.GetConsoleSetting()
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	passkeySetting := system_setting.GetPasskeySettings()
	legalSetting := system_setting.GetLegalSettings()

	data := gin.H{
		"version":                     common.Version,
		"start_time":                  common.StartTime,
		"email_verification":          common.EmailVerificationEnabled,
		"sms_verification":            common.SmsVerificationEnabled,
		"github_oauth":                common.GitHubOAuthEnabled,
		"github_client_id":            common.GitHubClientId,
		"discord_oauth":               system_setting.GetDiscordSettings().Enabled,
		"discord_client_id":           system_setting.GetDiscordSettings().ClientId,
		"linuxdo_oauth":               common.LinuxDOOAuthEnabled,
		"linuxdo_client_id":           common.LinuxDOClientId,
		"linuxdo_minimum_trust_level": common.LinuxDOMinimumTrustLevel,
		"telegram_oauth":              common.TelegramOAuthEnabled,
		"telegram_bot_name":           common.TelegramBotName,
		"theme":                       "default",
		"system_name":                 common.SystemName,
		"logo":                        common.Logo,
		"footer_html":                 common.Footer,
		"wechat_qrcode":               common.WeChatAccountQRCodeImageURL,
		"wechat_login":                common.WeChatAuthEnabled,
		"server_address":              system_setting.ServerAddress,
		"site_counterpart_enabled":    system_setting.GetSiteSettings().CounterpartEnabled,
		"site_counterpart_url":        system_setting.GetSiteSettings().CounterpartURL,
		"site_counterpart_label":      system_setting.GetSiteSettings().CounterpartLabel,
		"turnstile_check":             common.TurnstileCheckEnabled,
		"turnstile_site_key":          common.TurnstileSiteKey,
		"docs_link":                   operation_setting.GetGeneralSetting().DocsLink,
		"admin_docs_link":             operation_setting.GetGeneralSetting().AdminDocsLink,
		"quota_per_unit":              common.QuotaPerUnit,
		// 兼容旧前端：保留 display_in_currency，同时提供新的 quota_display_type
		"display_in_currency":           operation_setting.IsCurrencyDisplay(),
		"quota_display_type":            operation_setting.GetQuotaDisplayType(),
		"custom_currency_symbol":        operation_setting.GetGeneralSetting().CustomCurrencySymbol,
		"custom_currency_exchange_rate": operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate,
		"enable_batch_update":           common.BatchUpdateEnabled,
		"enable_drawing":                common.DrawingEnabled,
		"enable_task":                   common.TaskEnabled,
		"enable_data_export":            common.DataExportEnabled,
		"data_export_default_time":      common.DataExportDefaultTime,
		"default_collapse_sidebar":      common.DefaultCollapseSidebar,
		"mj_notify_enabled":             setting.MjNotifyEnabled,
		"chats":                         setting.Chats,
		"demo_site_enabled":             operation_setting.DemoSiteEnabled,
		"self_use_mode_enabled":         operation_setting.SelfUseModeEnabled,
		"register_enabled":              common.RegisterEnabled,
		"password_login_enabled":        common.PasswordLoginEnabled,
		"password_register_enabled":     common.PasswordRegisterEnabled,
		"default_use_auto_group":        setting.DefaultUseAutoGroup,

		"password_login_encryption_enabled": common.PasswordLoginEncryptionEnabled,

		"usd_exchange_rate": operation_setting.USDExchangeRate,
		"price":             operation_setting.Price,
		"stripe_unit_price": setting.StripeUnitPrice,

		// 面板启用开关
		"api_info_enabled":      cs.ApiInfoEnabled,
		"uptime_kuma_enabled":   cs.UptimeKumaEnabled,
		"announcements_enabled": cs.AnnouncementsEnabled,
		"faq_enabled":           cs.FAQEnabled,

		// 模块管理配置
		"HeaderNavModules":    common.OptionMap["HeaderNavModules"],
		"SidebarModulesAdmin": common.OptionMap["SidebarModulesAdmin"],

		"oidc_enabled":                system_setting.GetOIDCSettings().Enabled,
		"oidc_client_id":              system_setting.GetOIDCSettings().ClientId,
		"oidc_authorization_endpoint": system_setting.GetOIDCSettings().AuthorizationEndpoint,
		"oidc_display_name":           system_setting.GetOIDCSettings().GetEffectiveDisplayName(),
		"passkey_login":               passkeySetting.Enabled,
		"passkey_display_name":        passkeySetting.RPDisplayName,
		"passkey_rp_id":               passkeySetting.RPID,
		"passkey_origins":             passkeySetting.Origins,
		"passkey_allow_insecure":      passkeySetting.AllowInsecureOrigin,
		"passkey_user_verification":   passkeySetting.UserVerification,
		"passkey_attachment":          passkeySetting.AttachmentPreference,
		"setup":                       constant.Setup,
		"user_agreement_enabled":      legalSetting.UserAgreement != "",
		"privacy_policy_enabled":      legalSetting.PrivacyPolicy != "",
		"checkin_enabled":             operation_setting.GetCheckinSetting().Enabled,
		// 两侧邀请奖励都为 0 时视为未启用推荐计划,前端据此隐藏邀请入口
		"affiliate_enabled": common.QuotaForInviter > 0 || common.QuotaForInvitee > 0,
	}

	// 根据启用状态注入可选内容
	if cs.ApiInfoEnabled {
		data["api_info"] = console_setting.GetApiInfo()
	}
	if cs.AnnouncementsEnabled {
		data["announcements"] = console_setting.GetAnnouncements()
	}
	if cs.FAQEnabled {
		data["faq"] = console_setting.GetFAQ()
	}

	// Add enabled custom OAuth providers
	customProviders := oauth.GetEnabledCustomProviders()
	if len(customProviders) > 0 {
		type CustomOAuthInfo struct {
			Id                    int    `json:"id"`
			Name                  string `json:"name"`
			Slug                  string `json:"slug"`
			Icon                  string `json:"icon"`
			ClientId              string `json:"client_id"`
			AuthorizationEndpoint string `json:"authorization_endpoint"`
			Scopes                string `json:"scopes"`
		}
		providersInfo := make([]CustomOAuthInfo, 0, len(customProviders))
		for _, p := range customProviders {
			config := p.GetConfig()
			providersInfo = append(providersInfo, CustomOAuthInfo{
				Id:                    config.Id,
				Name:                  config.Name,
				Slug:                  config.Slug,
				Icon:                  config.Icon,
				ClientId:              config.ClientId,
				AuthorizationEndpoint: config.AuthorizationEndpoint,
				Scopes:                config.Scopes,
			})
		}
		data["custom_oauth_providers"] = providersInfo
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    data,
	})
	return
}

func GetNotice(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	notice := common.OptionMap["Notice"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, notice)
}

func GetAbout(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	about := common.OptionMap["About"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, about)
}

func GetUserAgreement(c *gin.Context) {
	serveRevalidatedJSON(c, system_setting.GetLegalSettings().UserAgreement)
}

func GetPrivacyPolicy(c *gin.Context) {
	serveRevalidatedJSON(c, system_setting.GetLegalSettings().PrivacyPolicy)
}

func GetMidjourney(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    common.OptionMap["Midjourney"],
	})
	return
}

func GetHomePageContent(c *gin.Context) {
	common.OptionMapRWMutex.RLock()
	homePageContent := common.OptionMap["HomePageContent"]
	common.OptionMapRWMutex.RUnlock()
	serveRevalidatedJSON(c, homePageContent)
}

func SendEmailVerification(c *gin.Context) {
	email := model.NormalizeEmail(c.Query("email"))
	// Issue #91: 邮箱长度上限 50，与 User.Email validate:"max=50" 对齐
	if err := common.Validate.Var(email, "required,email,max=50"); err != nil {
		if strings.Contains(err.Error(), "max") {
			common.ApiErrorI18n(c, i18n.MsgUserEmailTooLong)
			return
		}
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := service.ValidateEmailRestrictions(email); err != nil {
		common.ApiErrorI18n(c, emailRestrictionI18nKey(err))
		return
	}

	if model.IsEmailAlreadyTaken(email) {
		common.ApiErrorI18n(c, i18n.MsgUserEmailAlreadyTaken)
		return
	}
	code := common.GenerateVerificationCode(6)
	if err := common.RegisterVerificationCodeWithKey(email, code, common.EmailVerificationPurpose); err != nil {
		common.ApiError(c, err)
		return
	}
	subject := common.WrapBilingualSubject(
		fmt.Sprintf("%s Email Verification", common.SystemName),
		fmt.Sprintf("%s邮箱验证邮件", common.SystemName),
	)
	zhContent := fmt.Sprintf("<p>您好，你正在进行%s邮箱验证。</p>"+
		"<p>您的验证码为: <strong>%s</strong></p>"+
		"<p>验证码 %d 分钟内有效，如果不是本人操作，请忽略。</p>", common.SystemName, code, common.VerificationValidMinutes)
	enContent := fmt.Sprintf("<p>Hello, you are verifying your email for %s.</p>"+
		"<p>Your verification code is: <strong>%s</strong></p>"+
		"<p>This code is valid for %d minutes. If you did not request this, please ignore this email.</p>", common.SystemName, code, common.VerificationValidMinutes)
	content := common.WrapBilingualContent(enContent, zhContent)
	err := common.SendEmail(subject, email, content)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

// SendSmsVerification issues a registration code over SMS.
//
// It mirrors the email endpoint: an already-registered number is reported
// (the registration form needs that answer), and a code that could not be
// delivered is deleted immediately instead of remaining redeemable.
func SendSmsVerification(c *gin.Context) {
	phone := common.NormalizePhone(c.Query("phone"))
	if !common.IsValidPhone(phone) {
		common.ApiError(c, errors.New("请输入正确的手机号"))
		return
	}
	if !common.SmsVerificationEnabled {
		common.ApiError(c, errors.New("短信验证未开启"))
		return
	}
	if model.IsPhoneAlreadyTaken(phone) {
		common.ApiError(c, errors.New("该手机号已被注册"))
		return
	}

	code := common.GenerateVerificationCode(6)
	if err := common.RegisterVerificationCodeWithKey(phone, code, common.SmsVerificationPurpose); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := common.SendSmsVerificationCode(phone, code); err != nil {
		common.DeleteKey(phone, common.SmsVerificationPurpose)
		logger.LogError(c.Request.Context(), "failed to send verification sms to "+common.MaskPhone(phone)+": "+err.Error())
		common.ApiError(c, errors.New("短信发送失败，请稍后重试"))
		return
	}
	common.SysLog("verification sms submitted to " + common.MaskPhone(phone))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func SendPasswordResetEmail(c *gin.Context) {
	email := model.NormalizeEmail(c.Query("email"))
	// Issue #91: 邮箱长度上限 50，与 User.Email validate:"max=50" 对齐
	if err := common.Validate.Var(email, "required,email,max=50"); err != nil {
		if strings.Contains(err.Error(), "max") {
			common.ApiErrorI18n(c, i18n.MsgUserEmailTooLong)
			return
		}
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if _, err := model.GetUniqueUserByEmail(email); err == nil {
		code := common.GenerateVerificationCode(0)
		if err := common.RegisterVerificationCodeWithKey(email, code, common.PasswordResetPurpose); err != nil {
			// This branch only runs when the account exists, so reporting the
			// failure would turn the endpoint into an account-existence oracle.
			// Log without the address for the same reason.
			common.SysError("密码重置验证码写入失败: " + err.Error())
		} else {
			link := fmt.Sprintf("%s/user/reset?email=%s&token=%s", system_setting.ServerAddress, url.QueryEscape(email), url.QueryEscape(code))
			// 链接用于 href 属性与可见文本：HTML 转义防止 &、引号等破坏属性或注入标签。
			// 模板以 {{.Link}} 原样插入，故传入已转义链接。
			escapedLink := html.EscapeString(link)
			subject, content := common.RenderPasswordResetEmail(common.SystemName, escapedLink, common.VerificationValidMinutes)
			err := common.SendEmail(subject, email, content)
			if err != nil {
				logger.LogError(c.Request.Context(), fmt.Sprintf("failed to send password reset email to %s: %s", email, err.Error()))
			}
		}
	} else if err != nil && !errors.Is(err, model.ErrEmailNotFound) {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("skip password reset email for %s: %s", email, err.Error()))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
}

type PasswordResetRequest struct {
	Email string `json:"email"`
	Token string `json:"token"`
}

// resetLinkInvalidCode 标记重置链接失效（token 缺失/过期/已消费），前端据此
// 切换到无效链接状态而不是停留在表单
const resetLinkInvalidCode = "PASSWORD_RESET_LINK_INVALID"

// resetLinkInvalidResponse 返回带 code 的失效链接响应（区别于普通业务错误）
func resetLinkInvalidResponse(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"success": false,
		"code":    resetLinkInvalidCode,
		"message": common.TranslateMessage(c, i18n.MsgUserPasswordResetLinkInvalid),
	})
}
func ResetPassword(c *gin.Context) {
	var req PasswordResetRequest
	err := json.NewDecoder(c.Request.Body).Decode(&req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	req.Email = model.NormalizeEmail(req.Email)
	if req.Email == "" || req.Token == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	// 原子地 claim token：同一 token 的并发请求只有第一个能通过，其余立即
	// 视为链接失效——避免两个请求各自投递不同新密码、后落库者作废先投者。
	if !common.ClaimVerificationCodeWithKey(req.Email, req.Token, common.PasswordResetPurpose) {
		resetLinkInvalidResponse(c)
		return
	}
	password := common.GenerateVerificationCode(12)

	// 先发送邮件，投递成功后再落库新密码并消费重置 token：SMTP 失败时
	// 旧密码与 token 都保持原样，用户可重试，不会被锁在门外。
	subject, content := common.RenderPasswordResetSuccessEmail(common.SystemName, password)
	emailErr := common.SendEmail(subject, req.Email, content)
	if emailErr != nil {
		// 邮件未投出，释放 claim：旧密码与 token 都保持原样，用户可重试，
		// 不会被锁在门外。
		common.ReleaseVerificationCodeClaim(req.Email, req.Token, common.PasswordResetPurpose)
		// 不记录用户邮箱：邮箱属于用户标识，落日志会形成 PII 留存路径
		common.SysError(fmt.Sprintf("密码重置邮件发送失败: %v", emailErr))
		common.ApiErrorI18n(c, i18n.MsgUserPasswordResetEmailSendFailed)
		return
	}

	committed, err := model.ResetUserPasswordByEmail(req.Email, password)
	if committed {
		// 密码更新已提交即消费重置 token：即使 post-commit 步骤（缓存发布/
		// 会话撤销）失败返回 error，token 也不能保留——否则可被重放再次
		// 轮换密码
		common.DeleteKey(req.Email, common.PasswordResetPurpose)
	} else if err != nil {
		// 密码未落库（用户不存在/数据库错误），释放 claim 让用户可重试。
		common.ReleaseVerificationCodeClaim(req.Email, req.Token, common.PasswordResetPurpose)
	}
	if err != nil {
		if errors.Is(err, model.ErrEmailNotFound) || errors.Is(err, model.ErrEmailAmbiguous) {
			resetLinkInvalidResponse(c)
			return
		}
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": common.TranslateMessage(c, i18n.MsgUserPasswordResetEmailSent),
	})
	return
}
