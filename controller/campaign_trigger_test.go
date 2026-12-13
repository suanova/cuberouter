package controller

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegisterTriggersCampaigns(t *testing.T) {
	setupCampaignTestDB(t) // defined in controller/campaign_test.go (same package)
	gin.SetMode(gin.TestMode)

	// The shared-cache in-memory DSN repeats across -count=N iterations and the
	// seeded ids below are fixed (960001), so the DB must die with this test for
	// the next iteration to start empty. Cleanup order is LIFO: this close runs
	// first, then setupCampaignTestDB restores the global DB handles.
	testDB, err := model.DB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = testDB.Close() })

	oldRegister, oldPwdReg := common.RegisterEnabled, common.PasswordRegisterEnabled
	oldEmailVerify, oldTurnstile := common.EmailVerificationEnabled, common.TurnstileCheckEnabled
	oldSmsVerify := common.SmsVerificationEnabled
	oldQuota, oldGenToken := common.QuotaForNewUser, constant.GenerateDefaultToken
	common.RegisterEnabled, common.PasswordRegisterEnabled = true, true
	common.EmailVerificationEnabled, common.TurnstileCheckEnabled, common.SmsVerificationEnabled = false, false, false
	common.QuotaForNewUser, constant.GenerateDefaultToken = 0, false
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled = oldRegister, oldPwdReg
		common.EmailVerificationEnabled, common.TurnstileCheckEnabled = oldEmailVerify, oldTurnstile
		common.SmsVerificationEnabled = oldSmsVerify
		common.QuotaForNewUser, constant.GenerateDefaultToken = oldQuota, oldGenToken
	})

	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("campaign-trigger-test"))))
	engine.POST("/api/user/register", Register)

	inviter := &model.User{
		Id: 960001, Username: "trig-inviter", Password: "x", DisplayName: "trig-inviter",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "AFF-TRIG",
	}
	require.NoError(t, model.DB.Create(inviter).Error)

	invCampaign := &model.Campaign{Name: "trig-inv", Type: model.CampaignTypeInvitation,
		Status: model.CampaignStatusActive, StartAt: common.GetTimestamp() - 60,
		ConfigJson: fmt.Sprintf(`{"quota":200,"invitee_user_id":%d,"code_count":2}`, inviter.Id)}
	require.NoError(t, invCampaign.Insert())
	n, err := service.CampaignEngineInstance.GenerateInvitationCodes(invCampaign)
	require.NoError(t, err)
	require.Equal(t, 2, n)

	phoneCampaign := &model.Campaign{Name: "trig-phone", Type: model.CampaignTypePhoneFilled,
		Status: model.CampaignStatusActive, StartAt: common.GetTimestamp() - 60,
		ConfigJson: `{"quota":50}`}
	require.NoError(t, phoneCampaign.Insert())

	doRegister := func(t *testing.T, username, phone, code string) {
		t.Helper()
		payload := map[string]any{
			"username": username, "password": "Secret-password1",
			"phone": phone, "aff_code": inviter.AffCode,
		}
		if code != "" {
			payload["verification_code"] = code
			payload["verification_channel"] = "sms"
		}
		body, err := common.Marshal(payload)
		require.NoError(t, err)
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/user/register", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)

		var resp struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		require.True(t, resp.Success, resp.Message)
	}

	// --- 未验证的手机号：号码作为资料保存，但「填写手机号」类奖励不能触发 ---
	doRegister(t, "trig-unverified", "13800009999", "")

	var unverified model.User
	require.NoError(t, model.DB.Where("username = ?", "trig-unverified").First(&unverified).Error)
	assert.Equal(t, "+8613800009999", unverified.Phone, "号码归一化为 E.164 后落库")
	assert.Equal(t, int64(0), unverified.PhoneVerifiedAt, "未经短信验证的号码不能标记为已验证")

	require.Eventually(t, func() bool {
		var participants, rewards int64
		model.DB.Model(&model.CampaignParticipant{}).Count(&participants)
		model.DB.Model(&model.CampaignReward{}).Count(&rewards)
		return participants == 1 && rewards == 1
	}, 3*time.Second, 20*time.Millisecond)

	var codes int64
	require.NoError(t, model.DB.Model(&model.Redemption{}).
		Where("user_id = ? AND owner_admin_id = 0", unverified.Id).Count(&codes).Error)
	assert.Equal(t, int64(0), codes, "未验证的手机号不应铸造兑换码")

	// --- 通过短信验证码注册：奖励正常触发 ---
	common.SmsVerificationEnabled = true
	const verifiedPhone = "13800007777"
	require.NoError(t, common.RegisterVerificationCodeWithKey(
		common.NormalizePhone(verifiedPhone), "246810", common.SmsVerificationPurpose))

	doRegister(t, "trig-verified", verifiedPhone, "246810")

	var verified model.User
	require.NoError(t, model.DB.Where("username = ?", "trig-verified").First(&verified).Error)
	assert.Equal(t, "+8613800007777", verified.Phone)
	assert.Greater(t, verified.PhoneVerifiedAt, int64(0), "验证码通过后必须标记为已验证")

	// 用户 1 只触发邀请奖励；用户 2 通过短信验证，邀请与手机号两个奖励各触发一次。
	require.Eventually(t, func() bool {
		var participants, rewards int64
		model.DB.Model(&model.CampaignParticipant{}).Count(&participants)
		model.DB.Model(&model.CampaignReward{}).Count(&rewards)
		return participants == 3 && rewards == 3
	}, 3*time.Second, 20*time.Millisecond)

	// Invitation dispatch credits the pool quota; phone_filled only mints a code.
	var after model.User
	require.NoError(t, model.DB.First(&after, verified.Id).Error)
	assert.Equal(t, 200, after.Quota)

	available, err := model.CountAvailableRedemptionCodesByOwner(invCampaign.Id, inviter.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(0), available, "both invitation codes consumed, the pool held two")

	require.NoError(t, model.DB.Model(&model.Redemption{}).
		Where("user_id = ? AND owner_admin_id = 0", verified.Id).Count(&codes).Error)
	assert.Equal(t, int64(1), codes, "phone_filled minted one code directly to the new user")
}
